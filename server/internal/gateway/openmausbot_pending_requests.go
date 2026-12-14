package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

const openMausBotPendingRequestBotLimit = 100

// ListOpenMausBotPendingRequests reads the dedicated pending-request projection
// from the caller's isolated runtime. The route and query are constructed here;
// callers cannot supply an arbitrary path or runtime filter.
func (m *OpenMausBotManager) ListOpenMausBotPendingRequests(ctx context.Context, ownerID string, botIDs []string,
	limit int, cursor string) (app.OpenMausBotRuntimePendingRequestPage, error) {
	if !domain.ValidUserID(ownerID) || len(botIDs) == 0 || len(botIDs) > openMausBotPendingRequestBotLimit ||
		limit < 1 || limit > app.OpenMausBotPendingRequestMaxLimit || !validOpenMausBotPendingRequestCursor(cursor) {
		return app.OpenMausBotRuntimePendingRequestPage{}, domain.InvalidArgument("request", "pending request query is invalid")
	}
	allowed := make(map[string]struct{}, len(botIDs))
	for _, botID := range botIDs {
		if !domain.ValidBotProfileID(botID) {
			return app.OpenMausBotRuntimePendingRequestPage{}, domain.InvalidArgument("bot_id", "Bot id is invalid")
		}
		if _, duplicate := allowed[botID]; duplicate {
			return app.OpenMausBotRuntimePendingRequestPage{}, domain.InvalidArgument("bot_id", "Bot filter contains a duplicate")
		}
		allowed[botID] = struct{}{}
	}
	// Stable ordering makes the runtime's HMAC-bound cursor independent of map
	// iteration order while preserving a strict allowlist.
	orderedBotIDs := append([]string(nil), botIDs...)
	sort.Strings(orderedBotIDs)
	query := url.Values{}
	query.Set("projection", "pending-requests")
	query.Set("limit", fmt.Sprintf("%d", limit))
	for _, botID := range orderedBotIDs {
		query.Add("bot_id", botID)
	}
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	path := "/api/inbox?" + query.Encode()
	response, status, err := m.doForUser(ctx, ownerID, http.MethodGet, path, nil)
	if err != nil {
		return app.OpenMausBotRuntimePendingRequestPage{}, err
	}
	if status != http.StatusOK {
		return app.OpenMausBotRuntimePendingRequestPage{}, openMausBotPendingRequestStatusError(status)
	}

	var wire struct {
		Items []struct {
			BotID     string   `json:"botId"`
			ThreadID  string   `json:"threadId"`
			RequestID string   `json:"requestId"`
			MessageID string   `json:"messageId"`
			Kind      string   `json:"kind"`
			Title     string   `json:"title"`
			Summary   string   `json:"summary"`
			Tool      string   `json:"tool"`
			Options   []string `json:"options"`
			CreatedAt int64    `json:"createdAt"`
		} `json:"items"`
		PendingCount *int            `json:"pending_count"`
		NextCursor   json.RawMessage `json:"next_cursor"`
		HasMore      *bool           `json:"has_more"`
		AsOf         *int64          `json:"as_of"`
	}
	if err := decodeOpenMausBotJSON(response, &wire); err != nil {
		return app.OpenMausBotRuntimePendingRequestPage{}, fmt.Errorf("decode OpenMausBot pending request page: %w", err)
	}
	var nextCursor string
	if len(wire.NextCursor) == 0 {
		return app.OpenMausBotRuntimePendingRequestPage{}, fmt.Errorf("OpenMausBot omitted the pending request cursor field")
	}
	if string(wire.NextCursor) != "null" {
		if err := json.Unmarshal(wire.NextCursor, &nextCursor); err != nil {
			return app.OpenMausBotRuntimePendingRequestPage{}, fmt.Errorf("OpenMausBot returned an invalid pending request cursor")
		}
	}
	if wire.Items == nil || len(wire.Items) > limit || wire.PendingCount == nil || *wire.PendingCount < len(wire.Items) ||
		*wire.PendingCount > 1_000_000 || wire.HasMore == nil || wire.AsOf == nil || !validOpenMausBotWireTimestamp(*wire.AsOf) ||
		len(nextCursor) > app.OpenMausBotPendingRequestMaxCursor || *wire.HasMore != (nextCursor != "") {
		return app.OpenMausBotRuntimePendingRequestPage{}, fmt.Errorf("OpenMausBot returned invalid pending request page metadata")
	}
	page := app.OpenMausBotRuntimePendingRequestPage{Items: make([]app.OpenMausBotRuntimePendingRequest, 0, len(wire.Items)),
		PendingCount: *wire.PendingCount, NextCursor: nextCursor, HasMore: *wire.HasMore,
		AsOf: timeFromOpenMausBotMillis(*wire.AsOf)}
	for _, item := range wire.Items {
		if _, ok := allowed[item.BotID]; !ok {
			return app.OpenMausBotRuntimePendingRequestPage{}, fmt.Errorf("OpenMausBot returned a request outside the Bot allowlist")
		}
		if !validOpenMausBotWireTimestamp(item.CreatedAt) || item.Options == nil || len(item.Options) > 8 {
			return app.OpenMausBotRuntimePendingRequestPage{}, fmt.Errorf("OpenMausBot returned an invalid pending request item")
		}
		page.Items = append(page.Items, app.OpenMausBotRuntimePendingRequest{BotID: item.BotID, ThreadID: item.ThreadID,
			RequestID: item.RequestID, MessageID: item.MessageID, Kind: app.OpenMausBotRequestKind(item.Kind),
			Title: item.Title, Summary: item.Summary, Tool: item.Tool, Options: append([]string{}, item.Options...),
			CreatedAt: timeFromOpenMausBotMillis(item.CreatedAt)})
	}
	return page, nil
}

func validOpenMausBotPendingRequestCursor(cursor string) bool {
	return len(cursor) <= app.OpenMausBotPendingRequestMaxCursor && utf8.ValidString(cursor) && !strings.ContainsAny(cursor, "\x00\r\n")
}

func validOpenMausBotWireTimestamp(value int64) bool {
	return value >= 946684800000 && value <= maxOpenMausBotRoutineTimeMS
}

func timeFromOpenMausBotMillis(value int64) time.Time {
	return time.UnixMilli(value).UTC()
}

func openMausBotPendingRequestStatusError(status int) error {
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return domain.InvalidArgument("cursor", "OpenMausBot rejected the pending request query")
	case http.StatusUnauthorized:
		return domain.NewError(domain.CodeUnauthenticated, "OpenMausBot bridge authentication failed")
	case http.StatusForbidden:
		return domain.NewError(domain.CodeForbidden, "OpenMausBot refused the pending request query")
	case http.StatusNotFound:
		return domain.NewError(domain.CodeNotFound, "OpenMausBot inbox is unavailable")
	case http.StatusConflict:
		return domain.NewError(domain.CodeConflict, "OpenMausBot pending request cursor conflicts with current state")
	case http.StatusTooManyRequests:
		return domain.NewError(domain.CodeRateLimited, "OpenMausBot is rate limited")
	default:
		return fmt.Errorf("OpenMausBot pending request read returned status %d", status)
	}
}
