package api

import (
	"context"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type OpenMausBotConversationRequestService interface {
	GetConversationRequest(context.Context, identity.Principal, string, string, string) (app.OpenMausBotConversationRequest, error)
	RespondConversationRequest(context.Context, identity.Principal, string, string, string, string, string, string) (app.OpenMausBotRequestActionResult, error)
	StopConversationMessage(context.Context, identity.Principal, string, string, string) (app.OpenMausBotRequestActionResult, error)
}

type openMausBotConversationRequestResponse struct {
	Revision       string                      `json:"revision"`
	BotID          string                      `json:"bot_id"`
	ConversationID string                      `json:"conversation_id"`
	RequestID      string                      `json:"request_id"`
	MessageID      string                      `json:"message_id"`
	Kind           app.OpenMausBotRequestKind  `json:"kind"`
	State          app.OpenMausBotRequestState `json:"state"`
	Title          string                      `json:"title"`
	Summary        string                      `json:"summary"`
	Options        []string                    `json:"options"`
	Tool           string                      `json:"tool"`
	Answered       string                      `json:"answered"`
	AnsweredText   string                      `json:"answered_text"`
	ReadOnlyReason string                      `json:"read_only_reason"`
}

type openMausBotRequestActionResponse struct {
	RequestID       string `json:"request_id,omitempty"`
	ClientMessageID string `json:"client_message_id,omitempty"`
	State           string `json:"state"`
}

func registerOpenMausBotRequestRoutes(group *gin.RouterGroup, service OpenMausBotConversationRequestService) {
	group.GET("/bots/:id/conversations/:conversation_id/requests/:request_id", getOpenMausBotConversationRequest(service))
	group.POST("/bots/:id/conversations/:conversation_id/requests/:request_id/responses", respondOpenMausBotConversationRequest(service))
	group.POST("/bots/:id/conversations/:conversation_id/stop", stopOpenMausBotConversationMessage(service))
}

func openMausBotRequestHandler(service OpenMausBotConversationRequestService,
	handle func(*gin.Context, identity.Principal, string, string)) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot requests are unavailable"))
			return
		}
		botID, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok {
			return
		}
		conversationID, ok := safeIDParam(c, "conversation_id", "conversation_id", domain.ValidConversationID)
		if !ok {
			return
		}
		handle(c, principal, botID, conversationID)
	}
}

func getOpenMausBotConversationRequest(service OpenMausBotConversationRequestService) gin.HandlerFunc {
	return openMausBotRequestHandler(service, func(c *gin.Context, principal identity.Principal, botID, conversationID string) {
		requestID, ok := safeIDParam(c, "request_id", "request_id", validOpenMausBotAPIRequestID)
		if !ok {
			return
		}
		value, err := service.GetConversationRequest(c.Request.Context(), principal, botID, conversationID, requestID)
		if err != nil {
			writeError(c, err)
			return
		}
		c.Header("Cache-Control", "private, no-store")
		body := toOpenMausBotConversationRequestResponse(value)
		body.Revision = value.Revision(principal.UserID)
		c.JSON(http.StatusOK, body)
	})
}

func respondOpenMausBotConversationRequest(service OpenMausBotConversationRequestService) gin.HandlerFunc {
	type request struct {
		Revision string `json:"revision"`
		Behavior string `json:"behavior"`
		Message  string `json:"message"`
	}
	return openMausBotRequestHandler(service, func(c *gin.Context, principal identity.Principal, botID, conversationID string) {
		requestID, ok := safeIDParam(c, "request_id", "request_id", validOpenMausBotAPIRequestID)
		if !ok {
			return
		}
		var body request
		if !decodeStrictTaskJSON(c, &body) {
			return
		}
		if _, err := hex.DecodeString(body.Revision); err != nil || len(body.Revision) != 64 || strings.ToLower(body.Revision) != body.Revision {
			writeError(c, domain.InvalidArgument("revision", "refresh the request before responding"))
			return
		}
		value, err := service.RespondConversationRequest(c.Request.Context(), principal, botID, conversationID,
			requestID, body.Revision, body.Behavior, body.Message)
		if err != nil {
			writeError(c, err)
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusAccepted, openMausBotRequestActionResponse{RequestID: value.RequestID, State: value.State})
	})
}

func stopOpenMausBotConversationMessage(service OpenMausBotConversationRequestService) gin.HandlerFunc {
	type request struct {
		ClientMessageID string `json:"client_message_id"`
	}
	return openMausBotRequestHandler(service, func(c *gin.Context, principal identity.Principal, botID, conversationID string) {
		var body request
		if !decodeStrictTaskJSON(c, &body) {
			return
		}
		value, err := service.StopConversationMessage(c.Request.Context(), principal, botID, conversationID, body.ClientMessageID)
		if err != nil {
			writeError(c, err)
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusAccepted, openMausBotRequestActionResponse{ClientMessageID: value.ClientMessageID, State: value.State})
	})
}

func toOpenMausBotConversationRequestResponse(value app.OpenMausBotConversationRequest) openMausBotConversationRequestResponse {
	options := make([]string, len(value.Options))
	copy(options, value.Options)
	return openMausBotConversationRequestResponse{BotID: value.BotID, ConversationID: value.ConversationID,
		RequestID: value.RequestID, MessageID: value.MessageID, Kind: value.Kind, State: value.State, Title: value.Title,
		Summary: value.Summary, Options: options, Tool: value.Tool, Answered: value.Answered, AnsweredText: value.AnsweredText,
		ReadOnlyReason: value.ReadOnlyReason}
}

func validOpenMausBotAPIRequestID(value string) bool {
	if len(value) < 1 || len(value) > 128 {
		return false
	}
	for index := range value {
		char := value[index]
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') &&
			char != '_' && char != '-' && char != '.' && char != ':' {
			return false
		}
	}
	return true
}
