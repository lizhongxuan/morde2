package api

import (
	"context"
	"net/http"
	"net/url"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type openMausBotTimelineService interface {
	TaskTimeline(context.Context, identity.Principal, string, string) (app.OpenMausBotTaskTimeline, error)
}

type taskTimelineResponse struct {
	BotID     string              `json:"bot_id"`
	TaskID    string              `json:"task_id"`
	Linked    bool                `json:"linked"`
	Truncated bool                `json:"truncated"`
	Items     []taskTimelineEvent `json:"items"`
}

type taskTimelineEvent struct {
	Kind       string     `json:"kind"`
	Title      string     `json:"title"`
	At         *time.Time `json:"at,omitempty"`
	ToolName   string     `json:"tool_name,omitempty"`
	Detail     string     `json:"detail,omitempty"`
	Outcome    string     `json:"outcome,omitempty"`
	InputSize  *int       `json:"input_size,omitempty"`
	OutputSize *int       `json:"output_size,omitempty"`
	Clipped    bool       `json:"clipped,omitempty"`
}

func getOpenMausBotTimeline(service openMausBotTimelineService) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		q, err := url.ParseQuery(c.Request.URL.RawQuery)
		botID, taskID := q.Get("bot_id"), q.Get("task_id")
		if err != nil || len(q) != 2 || len(q["bot_id"]) != 1 || len(q["task_id"]) != 1 || !domain.ValidBotProfileID(botID) ||
			taskID == "" || len(taskID) > 512 || !utf8.ValidString(taskID) {
			writeError(c, domain.InvalidArgument("task_id", "expected one Bot and one task"))
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "task timeline unavailable"))
			return
		}
		page, err := service.TaskTimeline(c.Request.Context(), principal, botID, taskID)
		if err != nil {
			writeError(c, err)
			return
		}
		response := taskTimelineResponse{BotID: botID, TaskID: taskID, Linked: page.Linked, Truncated: page.Truncated, Items: make([]taskTimelineEvent, 0, len(page.Items))}
		for _, e := range page.Items {
			response.Items = append(response.Items, taskTimelineEvent{Kind: e.Kind, Title: e.Title, At: e.At, ToolName: e.ToolName, Outcome: e.Outcome, Detail: e.Detail, InputSize: e.InputSize, OutputSize: e.OutputSize, Clipped: e.Clipped})
		}
		c.JSON(http.StatusOK, response)
	}
}
