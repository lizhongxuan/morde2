package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type OpenMausBotPendingRequestService interface {
	ListPendingRequests(context.Context, identity.Principal, int, string) (app.OpenMausBotPendingRequestPage, error)
}

type openMausBotPendingRequestItemResponse struct {
	BotID          string                     `json:"bot_id"`
	BotName        string                     `json:"bot_name"`
	ConversationID string                     `json:"conversation_id"`
	RequestID      string                     `json:"request_id"`
	MessageID      string                     `json:"message_id"`
	Kind           app.OpenMausBotRequestKind `json:"kind"`
	Title          string                     `json:"title"`
	Summary        string                     `json:"summary"`
	Tool           string                     `json:"tool,omitempty"`
	Options        []string                   `json:"options"`
	At             time.Time                  `json:"at"`
}

type openMausBotPendingRequestPageResponse struct {
	Items        []openMausBotPendingRequestItemResponse `json:"items"`
	PendingCount int                                     `json:"pending_count"`
	NextCursor   string                                  `json:"next_cursor"`
	HasMore      bool                                    `json:"has_more"`
	AsOf         time.Time                               `json:"as_of"`
}

func registerOpenMausBotPendingRequestRoutes(group *gin.RouterGroup, service OpenMausBotPendingRequestService) {
	group.GET("/bot-requests", listOpenMausBotPendingRequests(service))
}

func listOpenMausBotPendingRequests(service OpenMausBotPendingRequestService) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot pending request reads are unavailable"))
			return
		}
		limit, cursor, ok := parseOpenMausBotPendingRequestQuery(c)
		if !ok {
			return
		}
		page, err := service.ListPendingRequests(c.Request.Context(), principal, limit, cursor)
		if err != nil {
			writeError(c, err)
			return
		}
		response := openMausBotPendingRequestPageResponse{Items: make([]openMausBotPendingRequestItemResponse, 0, len(page.Items)),
			PendingCount: page.PendingCount, NextCursor: page.NextCursor, HasMore: page.HasMore, AsOf: page.AsOf}
		for _, item := range page.Items {
			response.Items = append(response.Items, openMausBotPendingRequestItemResponse{BotID: item.BotID, BotName: item.BotName,
				ConversationID: item.ConversationID, RequestID: item.RequestID, MessageID: item.MessageID, Kind: item.Kind,
				Title: item.Title, Summary: item.Summary, Tool: item.Tool, Options: append([]string{}, item.Options...), At: item.At})
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, response)
	}
}

func parseOpenMausBotPendingRequestQuery(c *gin.Context) (int, string, bool) {
	query := c.Request.URL.Query()
	for key := range query {
		if key != "limit" && key != "cursor" {
			writeError(c, domain.InvalidArgument("query", "unknown pending request query parameter"))
			return 0, "", false
		}
	}
	limit := app.OpenMausBotPendingRequestDefaultLimit
	if values, found := query["limit"]; found {
		if len(values) != 1 || values[0] == "" {
			writeError(c, domain.InvalidArgument("limit", "pending request limit is invalid"))
			return 0, "", false
		}
		parsed, err := strconv.Atoi(values[0])
		if err != nil || parsed < 1 || parsed > app.OpenMausBotPendingRequestMaxLimit {
			writeError(c, domain.InvalidArgument("limit", "pending request limit is invalid"))
			return 0, "", false
		}
		limit = parsed
	}
	cursor := ""
	if values, found := query["cursor"]; found {
		if len(values) != 1 || values[0] == "" || len(values[0]) > app.OpenMausBotPendingRequestMaxCursor ||
			!utf8.ValidString(values[0]) || strings.ContainsAny(values[0], "\x00\r\n") {
			writeError(c, domain.InvalidArgument("cursor", "pending request cursor is invalid"))
			return 0, "", false
		}
		cursor = values[0]
	}
	return limit, cursor, true
}
