package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

func (m *OpenMausBotManager) ForkOpenMausBotConversation(ctx context.Context, ownerID, botID, threadID string) (app.OpenMausBotRuntimeConversation, error) {
	if !domain.ValidBotProfileID(botID) || !validOpenMausBotThreadID(threadID) {
		return app.OpenMausBotRuntimeConversation{}, domain.InvalidArgument("conversation_id", "invalid fork source")
	}
	response, status, err := m.doForUser(ctx, ownerID, http.MethodPost, "/api/bots/"+botID+"/tasks/"+threadID+"/forks", []byte(`{"latest":true}`))
	if err != nil {
		return app.OpenMausBotRuntimeConversation{}, err
	}
	switch status {
	case http.StatusConflict, http.StatusNotFound:
		return app.OpenMausBotRuntimeConversation{}, domain.NewError(domain.CodeConflict, "conversation busy or no completed text to fork")
	case http.StatusForbidden:
		return app.OpenMausBotRuntimeConversation{}, domain.NewError(domain.CodeForbidden, "conversation fork refused")
	case http.StatusCreated:
	default:
		return app.OpenMausBotRuntimeConversation{}, fmt.Errorf("fork conversation returned status %d", status)
	}
	var envelope struct {
		Bot struct {
			ID string `json:"id"`
		} `json:"bot"`
		Task struct {
			ThreadID  string `json:"threadId"`
			Title     string `json:"title"`
			CreatedAt int64  `json:"createdAt"`
			UpdatedAt int64  `json:"updatedAt"`
			Busy      bool   `json:"busy"`
		} `json:"task"`
	}
	if json.Unmarshal(response, &envelope) != nil || envelope.Bot.ID != botID || !validOpenMausBotThreadID(envelope.Task.ThreadID) || envelope.Task.ThreadID == threadID {
		return app.OpenMausBotRuntimeConversation{}, errors.New("unconfirmed conversation fork identity")
	}
	task := envelope.Task
	return wireOpenMausBotConversation(task.ThreadID, task.Title, task.CreatedAt, task.UpdatedAt, task.Busy), nil
}
