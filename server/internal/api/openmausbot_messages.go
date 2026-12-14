package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type OpenMausBotConversationMessageService interface {
	ListConversationMessages(context.Context, identity.Principal, string, string, string, int) (app.OpenMausBotConversationMessagePage, error)
	SendConversationMessage(context.Context, identity.Principal, app.SendOpenMausBotMessageCommand) (app.OpenMausBotMessageDelivery, bool, error)
	StreamConversationEvents(context.Context, identity.Principal, string, string, string, func(app.OpenMausBotRuntimeEvent) error) error
}

type openMausBotMessageDeliveryResponse struct {
	ClientMessageID string                      `json:"client_message_id"`
	State           app.OpenMausBotMessageState `json:"state"`
	Queued          bool                        `json:"queued"`
	UpdatedAt       time.Time                   `json:"updated_at"`
}

type openMausBotMessagePageResponse struct {
	Items                 []json.RawMessage                    `json:"items"`
	Deliveries            []openMausBotMessageDeliveryResponse `json:"deliveries"`
	HasMore               bool                                 `json:"has_more"`
	ActiveLeafID          *string                              `json:"active_leaf_id"`
	ActiveClientMessageID *string                              `json:"active_client_message_id"`
}

type openMausBotSendMessageResponse struct {
	ClientMessageID string                      `json:"client_message_id"`
	State           app.OpenMausBotMessageState `json:"state"`
	Queued          bool                        `json:"queued"`
}

func registerOpenMausBotMessageRoutes(group *gin.RouterGroup, business OpenMausBotBusinessService,
	service OpenMausBotConversationMessageService, proxy *openMausBotProxy) {
	group.POST("/bots/:id/conversations/:conversation_id/workspace-files", readOpenMausBotWorkspaceFiles(service))
	group.GET("/bots/:id/conversations/:conversation_id/messages", listOpenMausBotMessages(service))
	group.POST("/bots/:id/conversations/:conversation_id/messages", sendOpenMausBotMessage(service))
	group.GET("/bots/:id/conversations/:conversation_id/events", streamOpenMausBotConversationEvents(business, service, proxy))
}

func openMausBotMessageHandler(service OpenMausBotConversationMessageService,
	handle func(*gin.Context, identity.Principal, string, string)) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot messaging is unavailable"))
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

func listOpenMausBotMessages(service OpenMausBotConversationMessageService) gin.HandlerFunc {
	return openMausBotMessageHandler(service, func(c *gin.Context, principal identity.Principal, botID, conversationID string) {
		limit := 100
		if raw := c.Query("limit"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < 1 || parsed > 200 {
				writeError(c, domain.InvalidArgument("limit", "message page limit must be between 1 and 200"))
				return
			}
			limit = parsed
		}
		page, err := service.ListConversationMessages(c.Request.Context(), principal, botID, conversationID, c.Query("before"), limit)
		if err != nil {
			writeError(c, err)
			return
		}
		response := openMausBotMessagePageResponse{Items: page.Items, Deliveries: make([]openMausBotMessageDeliveryResponse, 0, len(page.Deliveries)),
			HasMore: page.HasMore, ActiveLeafID: page.ActiveLeafID, ActiveClientMessageID: page.ActiveClientMessageID}
		if response.Items == nil {
			response.Items = make([]json.RawMessage, 0)
		}
		for _, delivery := range page.Deliveries {
			response.Deliveries = append(response.Deliveries, openMausBotMessageDeliveryResponse{
				ClientMessageID: delivery.ClientMessageID, State: delivery.State, Queued: delivery.Queued, UpdatedAt: delivery.UpdatedAt,
			})
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, response)
	})
}

func sendOpenMausBotMessage(service OpenMausBotConversationMessageService) gin.HandlerFunc {
	type request struct {
		ClientMessageID string                                 `json:"client_message_id"`
		Text            string                                 `json:"text"`
		DelegatedBotIDs []string                               `json:"delegated_bot_ids"`
		WorkspaceFile   *app.OpenMausBotWorkspaceFileReference `json:"workspace_file"`
	}
	return openMausBotMessageHandler(service, func(c *gin.Context, principal identity.Principal, botID, conversationID string) {
		var body request
		if !decodeStrictTaskJSON(c, &body) {
			return
		}
		keys := c.Request.Header.Values("Idempotency-Key")
		if len(keys) != 1 || strings.TrimSpace(keys[0]) == "" {
			writeError(c, domain.InvalidArgument("Idempotency-Key", "exactly one message idempotency key is required"))
			return
		}
		key := strings.TrimSpace(keys[0])
		delivery, _, err := service.SendConversationMessage(c.Request.Context(), principal, app.SendOpenMausBotMessageCommand{
			BotID: botID, ConversationID: conversationID, ClientMessageID: body.ClientMessageID, IdempotencyKey: key, Text: body.Text, WorkspaceFile: body.WorkspaceFile, DelegatedBotIDs: body.DelegatedBotIDs,
		})
		if err != nil {
			writeError(c, err)
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusAccepted, openMausBotSendMessageResponse{
			ClientMessageID: delivery.ClientMessageID, State: delivery.State, Queued: delivery.Queued,
		})
	})
}

func streamOpenMausBotConversationEvents(business OpenMausBotBusinessService,
	service OpenMausBotConversationMessageService, proxy *openMausBotProxy) gin.HandlerFunc {
	return openMausBotMessageHandler(service, func(c *gin.Context, principal identity.Principal, botID, conversationID string) {
		if business == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot runtime is unavailable"))
			return
		}
		requestProxy := proxy
		if requestProxy == nil {
			requestProxy = &openMausBotProxy{}
		}
		ctx, cancel, valid := requestProxy.requestContext(c, principal)
		if !valid {
			unauthenticated(c)
			return
		}
		defer cancel()
		if _, err := business.GetConversation(ctx, principal, botID, conversationID); err != nil {
			writeError(c, err)
			return
		}
		cursor := c.GetHeader("Last-Event-ID")
		if cursor == "" {
			cursor = c.Query("since")
		}
		c.Header("Content-Type", "text/event-stream; charset=utf-8")
		c.Header("Cache-Control", "private, no-cache, no-store")
		c.Header("Connection", "keep-alive")
		c.Header("X-Accel-Buffering", "no")
		_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{})
		c.Status(http.StatusOK)
		c.Writer.Flush()
		err := service.StreamConversationEvents(ctx, principal, botID, conversationID, cursor, func(event app.OpenMausBotRuntimeEvent) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if _, err := business.GetConversation(ctx, principal, botID, conversationID); err != nil {
				return err
			}
			if event.Kind != "ready" && event.Kind != "changed" && event.Kind != "ping" {
				return fmt.Errorf("OpenMausBot emitted an unsupported event")
			}
			payload := map[string]any{"conversation_id": conversationID}
			if event.Cursor != "" {
				payload["cursor"] = event.Cursor
			}
			if event.Kind == "ready" {
				payload["resumed"] = event.Resumed
				payload["resync"] = event.Resync
			}
			encoded, err := json.Marshal(payload)
			if err != nil {
				return err
			}
			if event.Cursor != "" {
				if _, err := fmt.Fprintf(c.Writer, "id: %s\n", event.Cursor); err != nil {
					return err
				}
			}
			if _, err := fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", event.Kind, encoded); err != nil {
				return err
			}
			c.Writer.Flush()
			return nil
		})
		if err != nil && ctx.Err() == nil {
			// The client reconciles by reading the conversation's authoritative message page after reconnect.
			return
		}
	})
}
