package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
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

type OpenMausBotConversationTaskService interface {
	ListDelegatedTasks(context.Context, identity.Principal, string, string) (app.OpenMausBotDelegatedTaskPage, error)
}

type OpenMausBotTaskFeedService interface {
	ListTaskFeed(context.Context, identity.Principal, string) (app.OpenMausBotTaskFeedPage, error)
}

const (
	openMausBotTaskFeedDefaultPageSize = 50
	openMausBotTaskFeedMaxPageSize     = 100
	openMausBotTaskFeedHistoryDays     = 7
	openMausBotTaskFeedCursorVersion   = 1
)

type openMausBotDelegatedTaskWaitingOnResponse struct {
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
}

type openMausBotDelegatedTaskEvidenceResponse struct {
	MessageID string `json:"message_id"`
	ToolName  string `json:"tool_name"`
	OK        bool   `json:"ok"`
	TurnID    string `json:"turn_id,omitempty"`
}

type openMausBotDelegatedTaskResponse struct {
	DelegationID       string                                     `json:"delegation_id"`
	ParentMessageID    string                                     `json:"parent_message_id"`
	CollaboratorBotID  string                                     `json:"collaborator_bot_id"`
	CollaboratorName   string                                     `json:"collaborator_name"`
	Title              string                                     `json:"title"`
	State              app.OpenMausBotDelegatedTaskState          `json:"state"`
	StateAt            time.Time                                  `json:"state_at"`
	WaitingOn          *openMausBotDelegatedTaskWaitingOnResponse `json:"waiting_on"`
	Why                string                                     `json:"why"`
	DetailsAvailable   bool                                       `json:"details_available"`
	StatusConsistent   bool                                       `json:"status_consistent"`
	ResultReport       string                                     `json:"result_report"`
	ResultVerified     bool                                       `json:"result_verified"`
	Evidence           []openMausBotDelegatedTaskEvidenceResponse `json:"evidence"`
	EvidenceTruncated  bool                                       `json:"evidence_truncated"`
	CanStop            bool                                       `json:"can_stop"`
	StopGuard          string                                     `json:"stop_guard,omitempty"`
	StopUnavailableWhy string                                     `json:"stop_unavailable_reason"`
}

type openMausBotDelegatedTaskPageResponse struct {
	MainBotID      string                             `json:"main_bot_id"`
	ConversationID string                             `json:"conversation_id"`
	Items          []openMausBotDelegatedTaskResponse `json:"items"`
	Truncated      bool                               `json:"truncated"`
	AsOf           time.Time                          `json:"as_of"`
}

type openMausBotTaskFeedWaitingOnResponse struct {
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
}

type openMausBotTaskFeedItemResponse struct {
	ID                 string                                `json:"id"`
	Source             app.OpenMausBotTaskFeedSource         `json:"source"`
	BotID              string                                `json:"bot_id"`
	BotName            string                                `json:"bot_name"`
	Title              string                                `json:"title"`
	Status             string                                `json:"status"`
	StatusDetail       string                                `json:"status_detail"`
	UpdatedAt          *time.Time                            `json:"updated_at,omitempty"`
	ThreadID           string                                `json:"thread_id,omitempty"`
	ConversationID     string                                `json:"conversation_id,omitempty"`
	MainBotID          string                                `json:"main_bot_id,omitempty"`
	MainConversationID string                                `json:"main_conversation_id,omitempty"`
	DelegationID       string                                `json:"delegation_id,omitempty"`
	RoutineID          string                                `json:"routine_id,omitempty"`
	RoutineRunID       string                                `json:"routine_run_id,omitempty"`
	WaitingOn          *openMausBotTaskFeedWaitingOnResponse `json:"waiting_on,omitempty"`
	Why                string                                `json:"why,omitempty"`
}

type openMausBotTaskFeedPageResponse struct {
	Items             []openMausBotTaskFeedItemResponse `json:"items"`
	NextCursor        string                            `json:"next_cursor,omitempty"`
	HasMore           bool                              `json:"has_more"`
	Truncated         bool                              `json:"truncated"`
	HistoryWindowDays int                               `json:"history_window_days"`
	AsOf              time.Time                         `json:"as_of"`
}

type openMausBotTaskFeedCursor struct {
	Version     int    `json:"v"`
	BotID       string `json:"bot_id"`
	Status      string `json:"status"`
	UpdatedAtMS int64  `json:"updated_at_ms"`
	ItemID      string `json:"id"`
}

// registerOpenMausBotTaskRoutes is intentionally separate so the existing
// business route assembly can opt into the task service without widening the
// existing API dependency interface.
func registerOpenMausBotTaskRoutes(group *gin.RouterGroup, service OpenMausBotConversationTaskService) {
	group.GET("/bots/:id/conversations/:conversation_id/delegated-tasks", listOpenMausBotDelegatedTasks(service))
	stop, _ := service.(openMausBotDelegationStopper)
	group.POST("/bots/:id/conversations/:conversation_id/delegated-tasks/stop", stopOpenMausBotDelegation(stop))
}

func registerOpenMausBotTaskFeedRoutes(group *gin.RouterGroup, service OpenMausBotTaskFeedService) {
	group.GET("/bot-tasks", listOpenMausBotTaskFeed(service))
	timeline, _ := service.(openMausBotTimelineService)
	group.GET("/bot-tasks/timeline", getOpenMausBotTimeline(timeline))
}

func listOpenMausBotTaskFeed(service OpenMausBotTaskFeedService) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot task feed is unavailable"))
			return
		}
		botID, limit, cursor, ok := parseOpenMausBotTaskFeedQuery(c)
		if !ok {
			return
		}
		if cursor != nil && cursor.BotID != botID {
			writeError(c, domain.InvalidArgument("cursor", "task feed cursor does not match the Bot filter"))
			return
		}

		page, err := service.ListTaskFeed(c.Request.Context(), principal, botID)
		if err != nil {
			writeError(c, err)
			return
		}
		items := page.Items
		if cursor != nil {
			filtered := make([]app.OpenMausBotTaskFeedItem, 0, len(items))
			for _, item := range items {
				if openMausBotTaskFeedAfterCursor(item, *cursor) {
					filtered = append(filtered, item)
				}
			}
			items = filtered
		}

		hasMore := len(items) > limit
		if hasMore {
			items = items[:limit]
		}
		response := openMausBotTaskFeedPageResponse{Items: make([]openMausBotTaskFeedItemResponse, 0, len(items)),
			HasMore: hasMore, Truncated: page.Truncated, HistoryWindowDays: openMausBotTaskFeedHistoryDays, AsOf: page.AsOf}
		for _, item := range items {
			if !validOpenMausBotTaskFeedResponseItem(item) {
				writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid task feed item"))
				return
			}
			projected := openMausBotTaskFeedItemResponse{ID: item.ID, Source: item.Source, BotID: item.BotID, BotName: item.BotName,
				Title: item.Title, Status: item.Status, StatusDetail: item.StatusDetail, UpdatedAt: item.UpdatedAt,
				ThreadID: item.ThreadID, ConversationID: item.ConversationID, RoutineID: item.RoutineID, RoutineRunID: item.RoutineRunID,
				MainBotID: item.MainBotID, MainConversationID: item.MainConversationID, DelegationID: item.DelegationID, Why: item.Why}
			if item.WaitingOn != nil {
				projected.WaitingOn = &openMausBotTaskFeedWaitingOnResponse{Kind: item.WaitingOn.Kind, Name: item.WaitingOn.Name}
			}
			response.Items = append(response.Items, projected)
		}
		if hasMore && len(items) > 0 {
			response.NextCursor = encodeOpenMausBotTaskFeedCursor(botID, items[len(items)-1])
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, response)
	}
}

func parseOpenMausBotTaskFeedQuery(c *gin.Context) (string, int, *openMausBotTaskFeedCursor, bool) {
	query := c.Request.URL.Query()
	for name, values := range query {
		if (name != "bot_id" && name != "limit" && name != "cursor") || len(values) != 1 {
			writeError(c, domain.InvalidArgument("query", "task feed query is invalid"))
			return "", 0, nil, false
		}
	}
	botID := ""
	if values, found := query["bot_id"]; found {
		botID = strings.TrimSpace(values[0])
		if !domain.ValidBotProfileID(botID) {
			writeError(c, domain.InvalidArgument("bot_id", "Bot id is invalid"))
			return "", 0, nil, false
		}
	}
	limit := openMausBotTaskFeedDefaultPageSize
	if values, found := query["limit"]; found {
		if len(values[0]) == 0 || len(values[0]) > 3 {
			writeError(c, domain.InvalidArgument("limit", "task feed page size is invalid"))
			return "", 0, nil, false
		}
		parsed, err := strconv.Atoi(values[0])
		if err != nil || parsed < 1 || parsed > openMausBotTaskFeedMaxPageSize {
			writeError(c, domain.InvalidArgument("limit", "task feed page size is invalid"))
			return "", 0, nil, false
		}
		limit = parsed
	}
	var cursor *openMausBotTaskFeedCursor
	if values, found := query["cursor"]; found {
		parsed, ok := decodeOpenMausBotTaskFeedCursor(values[0])
		if !ok {
			writeError(c, domain.InvalidArgument("cursor", "task feed cursor is invalid"))
			return "", 0, nil, false
		}
		cursor = &parsed
	}
	return botID, limit, cursor, true
}

func decodeOpenMausBotTaskFeedCursor(value string) (openMausBotTaskFeedCursor, bool) {
	if len(value) == 0 || len(value) > 2048 {
		return openMausBotTaskFeedCursor{}, false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(decoded) > 1536 {
		return openMausBotTaskFeedCursor{}, false
	}
	var cursor openMausBotTaskFeedCursor
	if err := json.Unmarshal(decoded, &cursor); err != nil || cursor.Version != openMausBotTaskFeedCursorVersion ||
		(cursor.BotID != "" && !domain.ValidBotProfileID(cursor.BotID)) || !validOpenMausBotTaskFeedCursorStatus(cursor.Status) ||
		cursor.UpdatedAtMS < 0 || cursor.UpdatedAtMS > maxOpenMausBotTaskFeedCursorTimeMS || len(cursor.ItemID) < 1 || len(cursor.ItemID) > 512 {
		return openMausBotTaskFeedCursor{}, false
	}
	return cursor, true
}

func encodeOpenMausBotTaskFeedCursor(botID string, item app.OpenMausBotTaskFeedItem) string {
	updatedAtMS := int64(0)
	if item.UpdatedAt != nil {
		updatedAtMS = item.UpdatedAt.UnixMilli()
	}
	payload, _ := json.Marshal(openMausBotTaskFeedCursor{Version: openMausBotTaskFeedCursorVersion,
		BotID: botID, Status: item.Status, UpdatedAtMS: updatedAtMS, ItemID: item.ID})
	return base64.RawURLEncoding.EncodeToString(payload)
}

func openMausBotTaskFeedAfterCursor(item app.OpenMausBotTaskFeedItem, cursor openMausBotTaskFeedCursor) bool {
	itemRank, cursorRank := taskFeedStatusRank(item.Status), taskFeedStatusRank(cursor.Status)
	if itemRank != cursorRank {
		return itemRank > cursorRank
	}
	updatedAtMS := int64(0)
	if item.UpdatedAt != nil {
		updatedAtMS = item.UpdatedAt.UnixMilli()
	}
	if updatedAtMS != cursor.UpdatedAtMS {
		return updatedAtMS < cursor.UpdatedAtMS
	}
	return item.ID > cursor.ItemID
}

func taskFeedStatusRank(status string) int {
	switch status {
	case "running":
		return 0
	case "ended":
		return 1
	default:
		return 2
	}
}

func validOpenMausBotTaskFeedCursorStatus(value string) bool {
	return value == "running" || value == "ended" || value == "unknown"
}

func validOpenMausBotTaskFeedResponseItem(item app.OpenMausBotTaskFeedItem) bool {
	if item.ID == "" || len(item.ID) > 512 || !domain.ValidBotProfileID(item.BotID) || item.BotName == "" || item.Title == "" ||
		!validOpenMausBotTaskFeedCursorStatus(item.Status) || !validTaskFeedBoundedText(item.BotName, 80) ||
		!validTaskFeedBoundedText(item.Title, 512) || !validTaskFeedBoundedText(item.Why, 160) {
		return false
	}
	if item.UpdatedAt != nil {
		updatedAtMS := item.UpdatedAt.UnixMilli()
		if item.UpdatedAt.IsZero() || updatedAtMS < 1 || updatedAtMS > maxOpenMausBotTaskFeedCursorTimeMS {
			return false
		}
	}
	if item.ConversationID != "" && !domain.ValidConversationID(item.ConversationID) {
		return false
	}
	if item.MainBotID != "" || item.MainConversationID != "" || item.DelegationID != "" {
		if item.Source != app.OpenMausBotTaskFeedHandoff || !domain.ValidBotProfileID(item.MainBotID) ||
			!domain.ValidConversationID(item.MainConversationID) || !validOpenMausBotAPIRequestID(item.DelegationID) {
			return false
		}
	}
	if item.ThreadID != "" && !validOpenMausBotTaskFeedAPIThreadID(item.ThreadID) {
		return false
	}
	if item.RoutineID != "" && len(item.RoutineID) > 128 || item.RoutineRunID != "" && len(item.RoutineRunID) > 128 {
		return false
	}
	switch item.Source {
	case app.OpenMausBotTaskFeedHandoff, app.OpenMausBotTaskFeedWireTask, app.OpenMausBotTaskFeedRoutineRun:
	default:
		return false
	}
	if (item.Source == app.OpenMausBotTaskFeedHandoff || item.Source == app.OpenMausBotTaskFeedWireTask) && item.ThreadID == "" {
		return false
	}
	if item.Source == app.OpenMausBotTaskFeedRoutineRun && (item.RoutineID == "" || item.RoutineRunID == "") {
		return false
	}
	if item.Source != app.OpenMausBotTaskFeedHandoff && (item.WaitingOn != nil || item.Why != "") {
		return false
	}
	if item.Source == app.OpenMausBotTaskFeedHandoff && (item.RoutineID != "" || item.RoutineRunID != "") {
		return false
	}
	if item.Source == app.OpenMausBotTaskFeedWireTask && (item.RoutineID != "" || item.RoutineRunID != "") {
		return false
	}
	switch item.StatusDetail {
	case "claimed", "working", "waiting", "done", "failed", "queued", "running", "completed", "cancelled", "missed", "closed", "archived", "unknown":
	default:
		return false
	}
	if item.Source == app.OpenMausBotTaskFeedHandoff {
		if (item.Status == "running" && item.StatusDetail != "claimed" && item.StatusDetail != "working" && item.StatusDetail != "waiting") ||
			(item.Status == "ended" && item.StatusDetail != "done" && item.StatusDetail != "failed") ||
			(item.Status == "unknown" && item.StatusDetail != "unknown") {
			return false
		}
	}
	if item.Source == app.OpenMausBotTaskFeedRoutineRun {
		if (item.Status == "running" && item.StatusDetail != "queued" && item.StatusDetail != "running" && item.StatusDetail != "waiting") ||
			(item.Status == "ended" && item.StatusDetail != "completed" && item.StatusDetail != "failed" && item.StatusDetail != "cancelled" && item.StatusDetail != "missed") ||
			(item.Status == "unknown" && item.StatusDetail != "unknown") {
			return false
		}
	}
	if item.Source == app.OpenMausBotTaskFeedWireTask {
		if item.Status == "running" && item.StatusDetail != "working" && item.StatusDetail != "waiting" {
			return false
		}
		if item.Status == "ended" || (item.Status == "unknown" && item.StatusDetail != "unknown" && item.StatusDetail != "closed" && item.StatusDetail != "archived") {
			return false
		}
	}
	if item.WaitingOn != nil && item.WaitingOn.Kind != "bot" && item.WaitingOn.Kind != "person" {
		return false
	}
	if item.WaitingOn != nil && !validTaskFeedBoundedText(item.WaitingOn.Name, 80) {
		return false
	}
	return true
}

func validTaskFeedBoundedText(value string, maxRunes int) bool {
	return utf8.ValidString(value) && utf8.RuneCountInString(value) <= maxRunes
}

func validOpenMausBotTaskFeedAPIThreadID(value string) bool {
	if len(value) < 8 || len(value) > 128 {
		return false
	}
	for index := range value {
		char := value[index]
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') && char != '_' && char != '-' {
			return false
		}
	}
	return true
}

const maxOpenMausBotTaskFeedCursorTimeMS = int64(253402300799999)

func listOpenMausBotDelegatedTasks(service OpenMausBotConversationTaskService) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot delegated task reads are unavailable"))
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
		page, err := service.ListDelegatedTasks(c.Request.Context(), principal, botID, conversationID)
		if err != nil {
			writeError(c, err)
			return
		}
		response := openMausBotDelegatedTaskPageResponse{MainBotID: page.MainBotID, ConversationID: page.ConversationID,
			Items: make([]openMausBotDelegatedTaskResponse, 0, len(page.Items)), Truncated: page.Truncated, AsOf: page.AsOf}
		for _, task := range page.Items {
			item := openMausBotDelegatedTaskResponse{DelegationID: task.DelegationID, ParentMessageID: task.ParentMessageID,
				CollaboratorBotID: task.CollaboratorBotID, CollaboratorName: task.CollaboratorName, Title: task.Title,
				State: task.State, StateAt: task.StateAt, Why: task.Why, DetailsAvailable: task.DetailsAvailable,
				StatusConsistent: task.StatusConsistent, ResultReport: task.ResultReport, ResultVerified: false,
				Evidence: make([]openMausBotDelegatedTaskEvidenceResponse, 0, len(task.Evidence)), EvidenceTruncated: task.EvidenceTruncated,
				CanStop: false, StopUnavailableWhy: "no_guarded_active_turn_snapshot"}
			if task.CanStop && task.StatusConsistent && task.DetailsAvailable && task.State == app.OpenMausBotDelegationWorking && app.ValidOpenMausBotDigest(task.StopGuard) {
				item.CanStop = true
				item.StopGuard = task.StopGuard
				item.StopUnavailableWhy = ""
			}
			if task.WaitingOn != nil {
				item.WaitingOn = &openMausBotDelegatedTaskWaitingOnResponse{Kind: task.WaitingOn.Kind, Name: task.WaitingOn.Name}
			}
			for _, receipt := range task.Evidence {
				item.Evidence = append(item.Evidence, openMausBotDelegatedTaskEvidenceResponse{MessageID: receipt.MessageID,
					ToolName: receipt.ToolName, OK: receipt.OK, TurnID: receipt.TurnID})
			}
			response.Items = append(response.Items, item)
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, response)
	}
}

type openMausBotDelegationStopper interface {
	StopDelegation(context.Context, identity.Principal, app.StopOpenMausBotDelegationCommand) error
}

func stopOpenMausBotDelegation(service openMausBotDelegationStopper) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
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
		var body struct {
			DelegationID      string `json:"delegation_id"`
			CollaboratorBotID string `json:"collaborator_bot_id"`
			Guard             string `json:"stop_guard"`
		}
		if !decodeStrictTaskJSON(c, &body) {
			return
		}
		if c.Request.URL.RawQuery != "" || c.Request.URL.ForceQuery {
			writeError(c, domain.InvalidArgument("query", "Unexpected query"))
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "Delegation control unavailable"))
			return
		}
		err := service.StopDelegation(c.Request.Context(), principal, app.StopOpenMausBotDelegationCommand{
			BotID: botID, ConversationID: conversationID, DelegationID: body.DelegationID, CollaboratorBotID: body.CollaboratorBotID, Guard: body.Guard,
		})
		if err != nil {
			writeError(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	}
}
