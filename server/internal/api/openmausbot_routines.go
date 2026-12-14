package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type OpenMausBotRoutineService interface {
	ListRoutines(context.Context, identity.Principal, string) (app.OpenMausBotRoutinePage, error)
	SetRoutineEnabled(context.Context, identity.Principal, string, string, bool, int64) (app.OpenMausBotRoutineEnabledResult, error)
	CreateRoutine(context.Context, identity.Principal, string, app.CreateOpenMausBotRoutineCommand) (app.OpenMausBotRoutine, error)
	RunRoutineNow(context.Context, identity.Principal, string, string, string, int64) (app.OpenMausBotRoutineRunNowResult, error)
}

type setOpenMausBotRoutineEnabledRequest struct {
	Enabled           *bool `json:"enabled"`
	ExpectedUpdatedAt int64 `json:"expected_updated_at"`
}

type createOpenMausBotRoutineRequest struct {
	RequestID string          `json:"request_id"`
	Name      string          `json:"name"`
	Prompt    string          `json:"prompt"`
	Schedule  json.RawMessage `json:"schedule"`
}

type runOpenMausBotRoutineRequest struct {
	RequestID         string `json:"request_id"`
	ExpectedUpdatedAt int64  `json:"expected_updated_at"`
}

type openMausBotRoutineRunResponse struct {
	ID          string     `json:"id"`
	Status      string     `json:"status"`
	ScheduledAt time.Time  `json:"scheduled_at"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
}

type openMausBotRoutineResponse struct {
	ID           string                          `json:"id"`
	Name         string                          `json:"name"`
	Enabled      bool                            `json:"enabled"`
	ScheduleType string                          `json:"schedule_type"`
	NextRunAt    *time.Time                      `json:"next_run_at"`
	UpdatedAt    time.Time                       `json:"updated_at"`
	LastRuns     []openMausBotRoutineRunResponse `json:"last_runs"`
}

type openMausBotRoutinePageResponse struct {
	BotID     string                       `json:"bot_id"`
	Items     []openMausBotRoutineResponse `json:"items"`
	Truncated bool                         `json:"truncated"`
	AsOf      time.Time                    `json:"as_of"`
}

type openMausBotRoutineEnabledResponse struct {
	BotID     string `json:"bot_id"`
	ID        string `json:"id"`
	Enabled   bool   `json:"enabled"`
	UpdatedAt int64  `json:"updated_at"`
	NextRunAt *int64 `json:"next_run_at"`
}

type openMausBotRoutineRunNowResponse struct {
	BotID     string                               `json:"bot_id"`
	RoutineID string                               `json:"routine_id"`
	Run       openMausBotRoutineRunNowItemResponse `json:"run"`
}

type openMausBotRoutineRunNowItemResponse struct {
	ID          string     `json:"id"`
	Status      string     `json:"status"`
	ScheduledAt time.Time  `json:"scheduled_at"`
	StartedAt   *time.Time `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at"`
}

const (
	openMausBotRoutineCreateBodyLimit = 256 << 10
	openMausBotRoutineRunBodyLimit    = 2 << 10
)

func registerOpenMausBotRoutineRoutes(group *gin.RouterGroup, service OpenMausBotRoutineService) {
	group.GET("/bots/:id/routines", listOpenMausBotRoutines(service))
	group.POST("/bots/:id/routines", createOpenMausBotRoutine(service))
	group.POST("/bots/:id/routines/:routine_id/runs", runOpenMausBotRoutineNow(service))
	group.PATCH("/bots/:id/routines/:routine_id/enabled", setOpenMausBotRoutineEnabled(service))
}

func listOpenMausBotRoutines(service OpenMausBotRoutineService) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot routine reads are unavailable"))
			return
		}
		botID, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok {
			return
		}
		page, err := service.ListRoutines(c.Request.Context(), principal, botID)
		if err != nil {
			writeError(c, err)
			return
		}
		response := openMausBotRoutinePageResponse{BotID: page.BotID, Items: make([]openMausBotRoutineResponse, 0, len(page.Items)),
			Truncated: page.Truncated, AsOf: page.AsOf}
		for _, routine := range page.Items {
			item := openMausBotRoutineResponse{ID: routine.ID, Name: routine.Name, Enabled: routine.Enabled,
				ScheduleType: routine.ScheduleType, NextRunAt: routine.NextRunAt, UpdatedAt: routine.UpdatedAt,
				LastRuns: make([]openMausBotRoutineRunResponse, 0, len(routine.LastRuns))}
			for _, run := range routine.LastRuns {
				item.LastRuns = append(item.LastRuns, openMausBotRoutineRunResponse{ID: run.ID, Status: run.Status,
					ScheduledAt: run.ScheduledAt, StartedAt: run.StartedAt, FinishedAt: run.FinishedAt})
			}
			response.Items = append(response.Items, item)
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, response)
	}
}

func setOpenMausBotRoutineEnabled(service OpenMausBotRoutineService) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot routine updates are unavailable"))
			return
		}
		botID, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok {
			return
		}
		routineID, ok := safeIDParam(c, "routine_id", "routine_id", validOpenMausBotAPIRequestID)
		if !ok {
			return
		}
		var body setOpenMausBotRoutineEnabledRequest
		if !decodeStrictJSON(c, &body) {
			return
		}
		if body.Enabled == nil || body.ExpectedUpdatedAt < 1 || body.ExpectedUpdatedAt > maxOpenMausBotRoutineExpectedUpdatedAt {
			writeError(c, domain.InvalidArgument("routine", "routine update is invalid"))
			return
		}
		value, err := service.SetRoutineEnabled(c.Request.Context(), principal, botID, routineID, *body.Enabled, body.ExpectedUpdatedAt)
		if err != nil {
			writeError(c, err)
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, openMausBotRoutineEnabledResponse{BotID: value.BotID, ID: value.ID, Enabled: value.Enabled,
			UpdatedAt: value.UpdatedAt, NextRunAt: value.NextRunAt})
	}
}

func createOpenMausBotRoutine(service OpenMausBotRoutineService) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot routine creation is unavailable"))
			return
		}
		botID, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok {
			return
		}
		var body createOpenMausBotRoutineRequest
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, openMausBotRoutineCreateBodyLimit)
		if !decodeStrictOpenMausBotRoutineJSON(c, &body) {
			return
		}
		routine, err := service.CreateRoutine(c.Request.Context(), principal, botID, app.CreateOpenMausBotRoutineCommand{
			RequestID: body.RequestID, Name: body.Name, Prompt: body.Prompt, Schedule: body.Schedule,
		})
		if err != nil {
			writeError(c, err)
			return
		}
		if !validOpenMausBotRoutineSummary(routine) {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid routine summary"))
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusCreated, openMausBotRoutineSummaryResponse(routine))
	}
}

func decodeStrictOpenMausBotRoutineJSON(c *gin.Context, target any) bool {
	data, err := io.ReadAll(c.Request.Body)
	if err != nil {
		writeDecodeError(c, err)
		return false
	}
	if err := rejectDuplicateOpenMausBotRoutineRequestKeys(data); err != nil {
		writeError(c, domain.InvalidArgument("body", "invalid json request"))
		return false
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(data))
	return decodeStrictJSON(c, target)
}

func rejectDuplicateOpenMausBotRoutineRequestKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return domain.InvalidArgument("body", "invalid json request")
	}
	seen := make(map[string]struct{})
	for decoder.More() {
		keyToken, err := decoder.Token()
		key, ok := keyToken.(string)
		if err != nil || !ok {
			return domain.InvalidArgument("body", "invalid json request")
		}
		if _, duplicate := seen[key]; duplicate {
			return domain.InvalidArgument("body", "invalid json request")
		}
		seen[key] = struct{}{}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return domain.InvalidArgument("body", "invalid json request")
		}
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') {
		return domain.InvalidArgument("body", "invalid json request")
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return domain.InvalidArgument("body", "invalid json request")
	}
	return nil
}

func runOpenMausBotRoutineNow(service OpenMausBotRoutineService) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot routine runs are unavailable"))
			return
		}
		botID, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok {
			return
		}
		routineID, ok := safeIDParam(c, "routine_id", "routine_id", validOpenMausBotAPIRequestID)
		if !ok {
			return
		}
		var body runOpenMausBotRoutineRequest
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, openMausBotRoutineRunBodyLimit)
		if !decodeStrictOpenMausBotRoutineJSON(c, &body) {
			return
		}
		if body.ExpectedUpdatedAt < 1 || body.ExpectedUpdatedAt > maxOpenMausBotRoutineExpectedUpdatedAt {
			writeError(c, domain.InvalidArgument("expected_updated_at", "routine revision is invalid"))
			return
		}
		result, err := service.RunRoutineNow(c.Request.Context(), principal, botID, routineID, body.RequestID, body.ExpectedUpdatedAt)
		if err != nil {
			writeError(c, err)
			return
		}
		if result.BotID != botID || result.RoutineID != routineID || !validOpenMausBotRoutineID(result.Run.ID) ||
			!validOpenMausBotRoutineRunStatus(result.Run.Status) || !validRoutineTime(result.Run.ScheduledAt) ||
			!validOptionalRoutineTime(result.Run.StartedAt) || !validOptionalRoutineTime(result.Run.FinishedAt) {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid routine run"))
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusCreated, openMausBotRoutineRunNowResponse{BotID: result.BotID, RoutineID: result.RoutineID,
			Run: openMausBotRoutineRunNowItemResponse{ID: result.Run.ID, Status: result.Run.Status, ScheduledAt: result.Run.ScheduledAt,
				StartedAt: result.Run.StartedAt, FinishedAt: result.Run.FinishedAt}})
	}
}

func openMausBotRoutineSummaryResponse(value app.OpenMausBotRoutine) openMausBotRoutineResponse {
	response := openMausBotRoutineResponse{ID: value.ID, Name: value.Name, Enabled: value.Enabled, ScheduleType: value.ScheduleType,
		NextRunAt: value.NextRunAt, UpdatedAt: value.UpdatedAt, LastRuns: make([]openMausBotRoutineRunResponse, 0, len(value.LastRuns))}
	for _, run := range value.LastRuns {
		response.LastRuns = append(response.LastRuns, openMausBotRoutineRunResponse{ID: run.ID, Status: run.Status,
			ScheduledAt: run.ScheduledAt, StartedAt: run.StartedAt, FinishedAt: run.FinishedAt})
	}
	return response
}

func validOpenMausBotRoutineSummary(value app.OpenMausBotRoutine) bool {
	if !validOpenMausBotRoutineID(value.ID) || !validOpenMausBotRoutineSummaryText(value.Name) ||
		(value.ScheduleType != "once" && value.ScheduleType != "daily" && value.ScheduleType != "interval") ||
		!validRoutineTime(value.UpdatedAt) || !validOptionalRoutineTime(value.NextRunAt) || len(value.LastRuns) > maxOpenMausBotRoutineSummaryRuns {
		return false
	}
	for _, run := range value.LastRuns {
		if !validOpenMausBotRoutineID(run.ID) || !validOpenMausBotRoutineRunStatus(run.Status) ||
			!validRoutineTime(run.ScheduledAt) || !validOptionalRoutineTime(run.StartedAt) || !validOptionalRoutineTime(run.FinishedAt) {
			return false
		}
	}
	return true
}

func validOpenMausBotRoutineSummaryText(value string) bool {
	return value != "" && len(value) <= 320 && len([]rune(value)) <= 80
}

func validOpenMausBotRoutineID(value string) bool {
	return validOpenMausBotAPIRequestID(value)
}

func validOpenMausBotRoutineRunStatus(value string) bool {
	switch value {
	case "queued", "running", "waiting", "completed", "failed", "cancelled", "missed":
		return true
	default:
		return false
	}
}

func validRoutineTime(value time.Time) bool {
	if value.IsZero() {
		return false
	}
	return value.UnixMilli() > 0 && value.UnixMilli() <= maxOpenMausBotRoutineExpectedUpdatedAt
}

func validOptionalRoutineTime(value *time.Time) bool {
	return value == nil || validRoutineTime(*value)
}

const maxOpenMausBotRoutineExpectedUpdatedAt = int64(253402300799999)
const maxOpenMausBotRoutineSummaryRuns = 5
