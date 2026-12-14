package api

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type openMausBotConversationActionService interface {
	ListConversationPreferences(context.Context, identity.Principal, string) ([]app.OpenMausBotConversation, error)
	PatchConversationPreferences(context.Context, identity.Principal, app.PatchOpenMausBotPreferencesCommand) (app.OpenMausBotConversation, error)
	ForkConversation(context.Context, identity.Principal, app.ForkOpenMausBotConversationCommand) (app.OpenMausBotConversation, bool, error)
}

type openMausBotPreferenceResponse struct {
	ConversationID string                          `json:"conversation_id"`
	Mark           app.OpenMausBotConversationMark `json:"mark"`
	Participants   []string                        `json:"participant_bot_ids"`
}

func toOpenMausBotPreference(value app.OpenMausBotConversation) openMausBotPreferenceResponse {
	return openMausBotPreferenceResponse{ConversationID: value.ID, Mark: value.Mark, Participants: append([]string{}, value.ParticipantBotIDs...)}
}

func registerOpenMausBotConversationActions(group *gin.RouterGroup, service OpenMausBotBusinessService) {
	actions, _ := service.(openMausBotConversationActionService)
	unavailable := func(c *gin.Context) bool {
		c.Header("Cache-Control", "private, no-store")
		if actions == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "conversation actions unavailable"))
			return true
		}
		return false
	}
	group.GET("/bots/:id/conversation-preferences", func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		botID, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok || unavailable(c) {
			return
		}
		values, err := actions.ListConversationPreferences(c.Request.Context(), principal, botID)
		if err != nil {
			writeError(c, err)
			return
		}
		items := make([]openMausBotPreferenceResponse, 0, len(values))
		for _, value := range values {
			if value.State == app.OpenMausBotConversationActive {
				items = append(items, toOpenMausBotPreference(value))
			}
		}
		c.JSON(http.StatusOK, struct {
			Items []openMausBotPreferenceResponse `json:"items"`
		}{Items: items})
	})
	group.PATCH("/bots/:id/conversations/:conversation_id/preferences", openMausBotConversationHandler(service, func(c *gin.Context, principal identity.Principal, botID, conversationID string) {
		var body struct {
			Mark         *app.OpenMausBotConversationMark `json:"mark"`
			Participants []string                         `json:"participant_bot_ids"`
		}
		if unavailable(c) || !decodeStrictTaskJSON(c, &body) {
			return
		}
		value, err := actions.PatchConversationPreferences(c.Request.Context(), principal, app.PatchOpenMausBotPreferencesCommand{
			BotID: botID, ConversationID: conversationID, Mark: body.Mark, ParticipantBotIDs: body.Participants,
		})
		if err != nil {
			writeError(c, err)
			return
		}
		c.JSON(http.StatusOK, toOpenMausBotPreference(value))
	}))
	group.POST("/bots/:id/conversations/:conversation_id/forks", openMausBotConversationHandler(service, func(c *gin.Context, principal identity.Principal, botID, conversationID string) {
		if unavailable(c) {
			return
		}
		if c.Request.ContentLength != 0 || c.Request.URL.RawQuery != "" {
			writeError(c, domain.InvalidArgument("fork", "fork takes no body or query"))
			return
		}
		keys := c.Request.Header.Values("Idempotency-Key")
		if len(keys) != 1 {
			writeError(c, domain.InvalidArgument("Idempotency-Key", "exactly one fork idempotency key is required"))
			return
		}
		value, replay, err := actions.ForkConversation(c.Request.Context(), principal, app.ForkOpenMausBotConversationCommand{
			BotID: botID, ConversationID: conversationID, IdempotencyKey: keys[0],
		})
		if err != nil {
			writeError(c, err)
			return
		}
		status := http.StatusCreated
		if replay {
			status = http.StatusOK
		}
		c.JSON(status, toOpenMausBotConversationResponse(value))
	}))
}
