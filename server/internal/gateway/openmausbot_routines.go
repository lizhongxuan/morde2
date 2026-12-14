package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

const (
	openMausBotRoutineHistoryWindow = 7 * 24 * time.Hour
	openMausBotRoutineSnapshotLimit = 100
	openMausBotRoutineWireRowLimit  = 20_000
	maxOpenMausBotRoutineTimeMS     = int64(253402300799999)
)

// ListOpenMausBotRoutineSnapshot performs a read-only, owner-scoped snapshot
// request. The upstream routine payload contains prompts, attachments and
// execution output; only the fields needed for a Morde status summary are
// projected here.
func (m *OpenMausBotManager) ListOpenMausBotRoutineSnapshot(ctx context.Context, ownerID, botID string) (app.OpenMausBotRuntimeRoutineSnapshot, error) {
	if !domain.ValidBotProfileID(botID) {
		return app.OpenMausBotRuntimeRoutineSnapshot{}, errors.New("OpenMausBot Bot id is invalid")
	}
	since := strconv.FormatInt(time.Now().Add(-openMausBotRoutineHistoryWindow).UnixMilli(), 10)
	path := "/api/routines?since=" + url.QueryEscape(since)
	response, status, err := m.doForUser(ctx, ownerID, http.MethodGet, path, nil)
	if err != nil {
		return app.OpenMausBotRuntimeRoutineSnapshot{}, err
	}
	if status == http.StatusNotFound {
		return app.OpenMausBotRuntimeRoutineSnapshot{}, domain.NewError(domain.CodeNotFound, "Routine snapshot not found")
	}
	if status != http.StatusOK {
		return app.OpenMausBotRuntimeRoutineSnapshot{}, fmt.Errorf("OpenMausBot routine snapshot read returned status %d", status)
	}
	var envelope struct {
		Routines json.RawMessage `json:"routines"`
		Runs     json.RawMessage `json:"runs"`
	}
	if err := decodeOpenMausBotJSON(response, &envelope); err != nil {
		return app.OpenMausBotRuntimeRoutineSnapshot{}, fmt.Errorf("decode OpenMausBot routine snapshot: %w", err)
	}
	if !isOpenMausBotJSONArray(envelope.Routines) || !isOpenMausBotJSONArray(envelope.Runs) {
		return app.OpenMausBotRuntimeRoutineSnapshot{}, errors.New("OpenMausBot routine snapshot omitted its collections")
	}
	var routines []openMausBotRoutineWire
	if err := json.Unmarshal(envelope.Routines, &routines); err != nil {
		return app.OpenMausBotRuntimeRoutineSnapshot{}, fmt.Errorf("decode OpenMausBot routines: %w", err)
	}
	var runs []openMausBotRoutineRunWire
	if err := json.Unmarshal(envelope.Runs, &runs); err != nil {
		return app.OpenMausBotRuntimeRoutineSnapshot{}, fmt.Errorf("decode OpenMausBot routine runs: %w", err)
	}
	if len(routines) > openMausBotRoutineWireRowLimit || len(runs) > openMausBotRoutineWireRowLimit {
		return app.OpenMausBotRuntimeRoutineSnapshot{}, errors.New("OpenMausBot routine snapshot contains too many rows")
	}

	snapshot := app.OpenMausBotRuntimeRoutineSnapshot{BotID: botID,
		Routines: make([]app.OpenMausBotRuntimeRoutine, 0), Runs: make([]app.OpenMausBotRuntimeRoutineRun, 0)}
	seenRoutineIDs := make(map[string]struct{})
	routineIDs := make(map[string]struct{})
	for _, routine := range routines {
		if !domain.ValidBotProfileID(routine.BotID) {
			return app.OpenMausBotRuntimeRoutineSnapshot{}, errors.New("OpenMausBot returned a routine without a valid Bot identity")
		}
		if routine.BotID != botID {
			continue
		}
		if routine.Target != "bot" && routine.Target != "room-goal" {
			return app.OpenMausBotRuntimeRoutineSnapshot{}, errors.New("OpenMausBot returned an unknown routine target")
		}
		if routine.Target != "bot" {
			continue
		}
		if !validOpenMausBotRequestID(routine.ID) || routine.Schedule == nil || !validRoutineScheduleType(routine.Schedule.Type) ||
			!validOpenMausBotRoutineTimestamp(routine.UpdatedAt) || !validOpenMausBotRoutineOptionalTimestamp(routine.NextRunAt) {
			return app.OpenMausBotRuntimeRoutineSnapshot{}, errors.New("OpenMausBot returned an invalid routine identity or schedule")
		}
		if _, duplicate := seenRoutineIDs[routine.ID]; duplicate {
			return app.OpenMausBotRuntimeRoutineSnapshot{}, errors.New("OpenMausBot returned duplicate routine identities")
		}
		seenRoutineIDs[routine.ID] = struct{}{}
		routineIDs[routine.ID] = struct{}{}
		snapshot.Routines = append(snapshot.Routines, app.OpenMausBotRuntimeRoutine{ID: routine.ID, BotID: routine.BotID,
			Target: routine.Target, Name: routine.Name, Enabled: routine.Enabled, ScheduleType: routine.Schedule.Type,
			NextRunAt: routine.NextRunAt, UpdatedAt: routine.UpdatedAt})
	}

	seenRunIDs := make(map[string]struct{})
	for _, run := range runs {
		if !domain.ValidBotProfileID(run.BotID) {
			return app.OpenMausBotRuntimeRoutineSnapshot{}, errors.New("OpenMausBot returned a routine run without a valid Bot identity")
		}
		if run.BotID != botID {
			continue
		}
		if _, found := routineIDs[run.RoutineID]; !found {
			continue
		}
		if !validOpenMausBotRequestID(run.ID) || !validRoutineRunStatusToken(run.Status) || !validOpenMausBotRoutineTimestamp(run.ScheduledFor) ||
			!validOpenMausBotRoutineOptionalTimestamp(run.StartedAt) || !validOpenMausBotRoutineOptionalTimestamp(run.FinishedAt) {
			return app.OpenMausBotRuntimeRoutineSnapshot{}, errors.New("OpenMausBot returned an invalid routine run")
		}
		if _, duplicate := seenRunIDs[run.ID]; duplicate {
			return app.OpenMausBotRuntimeRoutineSnapshot{}, errors.New("OpenMausBot returned duplicate routine run identities")
		}
		seenRunIDs[run.ID] = struct{}{}
		snapshot.Runs = append(snapshot.Runs, app.OpenMausBotRuntimeRoutineRun{ID: run.ID, RoutineID: run.RoutineID,
			BotID: run.BotID, Status: run.Status, ScheduledAt: run.ScheduledFor, StartedAt: run.StartedAt, FinishedAt: run.FinishedAt})
	}
	sort.SliceStable(snapshot.Routines, func(i, j int) bool {
		if snapshot.Routines[i].UpdatedAt != snapshot.Routines[j].UpdatedAt {
			return snapshot.Routines[i].UpdatedAt > snapshot.Routines[j].UpdatedAt
		}
		return snapshot.Routines[i].ID < snapshot.Routines[j].ID
	})
	if len(snapshot.Routines) > openMausBotRoutineSnapshotLimit {
		snapshot.Routines = snapshot.Routines[:openMausBotRoutineSnapshotLimit]
		snapshot.Truncated = true
	}
	sort.SliceStable(snapshot.Runs, func(i, j int) bool {
		if snapshot.Runs[i].ScheduledAt != snapshot.Runs[j].ScheduledAt {
			return snapshot.Runs[i].ScheduledAt > snapshot.Runs[j].ScheduledAt
		}
		return snapshot.Runs[i].ID < snapshot.Runs[j].ID
	})
	if len(snapshot.Runs) > openMausBotRoutineWireRowLimit/4 {
		snapshot.Runs = snapshot.Runs[:openMausBotRoutineWireRowLimit/4]
		snapshot.Truncated = true
	}
	return snapshot, nil
}

// ListOpenMausBotRoutineSnapshotIfRunning observes an already attached user
// runtime without starting one. This is the background-notification path: a
// periodic sweep must not launch every owner's Bot process just to check for
// completed runs.
func (m *OpenMausBotManager) ListOpenMausBotRoutineSnapshotIfRunning(ctx context.Context, ownerID, botID string) (
	app.OpenMausBotRuntimeRoutineSnapshot, bool, error) {
	if !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) {
		return app.OpenMausBotRuntimeRoutineSnapshot{}, false, errors.New("OpenMausBot routine notification identity is invalid")
	}
	since := strconv.FormatInt(time.Now().Add(-openMausBotRoutineHistoryWindow).UnixMilli(), 10)
	response, status, running, err := m.doForRunningUser(ctx, ownerID, http.MethodGet,
		"/api/routines?since="+url.QueryEscape(since))
	if err != nil || !running {
		return app.OpenMausBotRuntimeRoutineSnapshot{}, running, err
	}
	if status == http.StatusNotFound {
		return app.OpenMausBotRuntimeRoutineSnapshot{}, true, domain.NewError(domain.CodeNotFound, "Routine snapshot not found")
	}
	if status != http.StatusOK {
		return app.OpenMausBotRuntimeRoutineSnapshot{}, true, fmt.Errorf("OpenMausBot routine notification snapshot read returned status %d", status)
	}
	var envelope struct {
		Routines json.RawMessage `json:"routines"`
		Runs     json.RawMessage `json:"runs"`
	}
	if err := decodeOpenMausBotJSON(response, &envelope); err != nil {
		return app.OpenMausBotRuntimeRoutineSnapshot{}, true, fmt.Errorf("decode OpenMausBot routine notification snapshot: %w", err)
	}
	if !isOpenMausBotJSONArray(envelope.Routines) || !isOpenMausBotJSONArray(envelope.Runs) {
		return app.OpenMausBotRuntimeRoutineSnapshot{}, true, errors.New("OpenMausBot routine notification snapshot omitted its collections")
	}
	var routines []openMausBotRoutineWire
	if err := json.Unmarshal(envelope.Routines, &routines); err != nil {
		return app.OpenMausBotRuntimeRoutineSnapshot{}, true, fmt.Errorf("decode OpenMausBot routine notification plans: %w", err)
	}
	var runs []openMausBotRoutineRunWire
	if err := json.Unmarshal(envelope.Runs, &runs); err != nil {
		return app.OpenMausBotRuntimeRoutineSnapshot{}, true, fmt.Errorf("decode OpenMausBot routine notification runs: %w", err)
	}
	if len(routines) > openMausBotRoutineWireRowLimit || len(runs) > openMausBotRoutineWireRowLimit {
		return app.OpenMausBotRuntimeRoutineSnapshot{}, true, errors.New("OpenMausBot routine notification snapshot contains too many rows")
	}
	snapshot := app.OpenMausBotRuntimeRoutineSnapshot{BotID: botID, Routines: make([]app.OpenMausBotRuntimeRoutine, 0), Runs: make([]app.OpenMausBotRuntimeRoutineRun, 0)}
	routineIDs := make(map[string]struct{}, len(routines))
	for _, routine := range routines {
		if !domain.ValidBotProfileID(routine.BotID) {
			return app.OpenMausBotRuntimeRoutineSnapshot{}, true, errors.New("OpenMausBot returned a routine without a valid Bot identity")
		}
		if routine.BotID != botID {
			continue
		}
		if routine.Target != "bot" && routine.Target != "room-goal" {
			return app.OpenMausBotRuntimeRoutineSnapshot{}, true, errors.New("OpenMausBot returned an unknown routine target")
		}
		if routine.Target != "bot" {
			continue
		}
		if !validOpenMausBotRequestID(routine.ID) || routine.Schedule == nil || !validRoutineScheduleType(routine.Schedule.Type) ||
			!validOpenMausBotRoutineTimestamp(routine.UpdatedAt) || !validOpenMausBotRoutineOptionalTimestamp(routine.NextRunAt) {
			return app.OpenMausBotRuntimeRoutineSnapshot{}, true, errors.New("OpenMausBot returned an invalid routine notification identity")
		}
		if _, duplicate := routineIDs[routine.ID]; duplicate {
			return app.OpenMausBotRuntimeRoutineSnapshot{}, true, errors.New("OpenMausBot returned duplicate routine notification identities")
		}
		routineIDs[routine.ID] = struct{}{}
		snapshot.Routines = append(snapshot.Routines, app.OpenMausBotRuntimeRoutine{ID: routine.ID, BotID: routine.BotID, Target: routine.Target})
	}
	seenRuns := make(map[string]struct{}, len(runs))
	for _, run := range runs {
		if !domain.ValidBotProfileID(run.BotID) {
			return app.OpenMausBotRuntimeRoutineSnapshot{}, true, errors.New("OpenMausBot returned a routine run without a valid Bot identity")
		}
		if run.BotID != botID {
			continue
		}
		if _, found := routineIDs[run.RoutineID]; !found {
			continue
		}
		if !validOpenMausBotRequestID(run.ID) || !validRoutineRunStatusToken(run.Status) || !validOpenMausBotRoutineTimestamp(run.ScheduledFor) ||
			!validOpenMausBotRoutineOptionalTimestamp(run.StartedAt) || !validOpenMausBotRoutineOptionalTimestamp(run.FinishedAt) {
			return app.OpenMausBotRuntimeRoutineSnapshot{}, true, errors.New("OpenMausBot returned an invalid routine run notification")
		}
		if _, duplicate := seenRuns[run.ID]; duplicate {
			return app.OpenMausBotRuntimeRoutineSnapshot{}, true, errors.New("OpenMausBot returned duplicate routine run notification identities")
		}
		seenRuns[run.ID] = struct{}{}
		snapshot.Runs = append(snapshot.Runs, app.OpenMausBotRuntimeRoutineRun{ID: run.ID, RoutineID: run.RoutineID,
			BotID: run.BotID, Status: run.Status, ScheduledAt: run.ScheduledFor, StartedAt: run.StartedAt, FinishedAt: run.FinishedAt})
	}
	return snapshot, true, nil
}

func (m *OpenMausBotManager) SetOpenMausBotRoutineEnabled(ctx context.Context, ownerID, botID, routineID string,
	enabled bool, expectedUpdatedAt int64) (app.OpenMausBotRuntimeRoutine, error) {
	if !domain.ValidBotProfileID(botID) || !validOpenMausBotRequestID(routineID) || !validOpenMausBotRoutineTimestamp(expectedUpdatedAt) {
		return app.OpenMausBotRuntimeRoutine{}, errors.New("OpenMausBot routine update is invalid")
	}
	body, err := json.Marshal(struct {
		BotID             string `json:"botId"`
		Enabled           bool   `json:"enabled"`
		ExpectedUpdatedAt int64  `json:"expectedUpdatedAt"`
	}{BotID: botID, Enabled: enabled, ExpectedUpdatedAt: expectedUpdatedAt})
	if err != nil {
		return app.OpenMausBotRuntimeRoutine{}, fmt.Errorf("encode OpenMausBot routine update: %w", err)
	}
	response, status, err := m.doForUser(ctx, ownerID, http.MethodPatch, "/api/routines/"+routineID, body)
	if err != nil {
		return app.OpenMausBotRuntimeRoutine{}, err
	}
	switch status {
	case http.StatusNotFound:
		return app.OpenMausBotRuntimeRoutine{}, domain.NewError(domain.CodeNotFound, "OpenMausBot routine not found")
	case http.StatusConflict:
		return app.OpenMausBotRuntimeRoutine{}, domain.NewError(domain.CodeConflict, "OpenMausBot routine changed since it was read")
	case http.StatusBadRequest:
		return app.OpenMausBotRuntimeRoutine{}, domain.InvalidArgument("routine", "OpenMausBot routine update is invalid")
	case http.StatusOK:
	default:
		return app.OpenMausBotRuntimeRoutine{}, fmt.Errorf("OpenMausBot routine update returned status %d", status)
	}
	var envelope struct {
		Routine openMausBotRoutineEnabledWire `json:"routine"`
	}
	if err := decodeOpenMausBotJSON(response, &envelope); err != nil {
		return app.OpenMausBotRuntimeRoutine{}, fmt.Errorf("decode OpenMausBot routine update: %w", err)
	}
	routine := envelope.Routine
	if routine.ID != routineID || routine.BotID != botID || routine.Target != "bot" || !validOpenMausBotRoutineTimestamp(routine.UpdatedAt) ||
		!validOpenMausBotRoutineOptionalTimestamp(routine.NextRunAt) {
		return app.OpenMausBotRuntimeRoutine{}, errors.New("OpenMausBot returned an invalid routine update")
	}
	return app.OpenMausBotRuntimeRoutine{ID: routine.ID, BotID: routine.BotID, Target: routine.Target, Enabled: routine.Enabled,
		UpdatedAt: routine.UpdatedAt, NextRunAt: routine.NextRunAt}, nil
}

// CreateOpenMausBotRoutine creates a personal Bot routine through the narrow
// managed route. The only returned fields are the safe status summary.
func (m *OpenMausBotManager) CreateOpenMausBotRoutine(ctx context.Context, ownerID, botID, requestID, name, prompt string,
	schedule json.RawMessage) (app.OpenMausBotRuntimeRoutine, error) {
	scheduleType := routineScheduleType(schedule)
	if !domain.ValidBotProfileID(botID) || !validOpenMausBotRoutineRequestID(requestID) || len(name) == 0 || len(name) > 320 ||
		len(prompt) == 0 || len(prompt) > 80_000 || len(schedule) == 0 || len(schedule) > 4_096 || !json.Valid(schedule) {
		return app.OpenMausBotRuntimeRoutine{}, errors.New("OpenMausBot routine create request is invalid")
	}
	if scheduleType != "once" && scheduleType != "daily" && scheduleType != "interval" {
		return app.OpenMausBotRuntimeRoutine{}, errors.New("OpenMausBot routine create schedule is invalid")
	}
	body, err := json.Marshal(struct {
		RequestID string          `json:"requestId"`
		BotID     string          `json:"botId"`
		Target    string          `json:"target"`
		Name      string          `json:"name"`
		Prompt    string          `json:"prompt"`
		Schedule  json.RawMessage `json:"schedule"`
		Enabled   bool            `json:"enabled"`
	}{RequestID: requestID, BotID: botID, Target: "bot", Name: name, Prompt: prompt, Schedule: schedule, Enabled: true})
	if err != nil {
		return app.OpenMausBotRuntimeRoutine{}, fmt.Errorf("encode OpenMausBot routine request: %w", err)
	}
	response, status, err := m.doForUser(ctx, ownerID, http.MethodPost, "/api/routines", body)
	if err != nil {
		return app.OpenMausBotRuntimeRoutine{}, err
	}
	switch status {
	case http.StatusNotFound:
		return app.OpenMausBotRuntimeRoutine{}, domain.NewError(domain.CodeNotFound, "OpenMausBot Bot not found")
	case http.StatusConflict:
		return app.OpenMausBotRuntimeRoutine{}, domain.NewError(domain.CodeConflict, "OpenMausBot routine request conflicts with an earlier request or Routine revision")
	case http.StatusForbidden:
		return app.OpenMausBotRuntimeRoutine{}, domain.NewError(domain.CodeForbidden, "OpenMausBot routine creation is not permitted")
	case http.StatusBadRequest:
		return app.OpenMausBotRuntimeRoutine{}, domain.InvalidArgument("routine", "OpenMausBot routine request is invalid")
	case http.StatusOK, http.StatusCreated:
	default:
		return app.OpenMausBotRuntimeRoutine{}, fmt.Errorf("OpenMausBot routine create returned status %d", status)
	}
	var envelope struct {
		Routine openMausBotRoutineMutationWire `json:"routine"`
	}
	if err := decodeOpenMausBotJSON(response, &envelope); err != nil {
		return app.OpenMausBotRuntimeRoutine{}, fmt.Errorf("decode OpenMausBot routine create result: %w", err)
	}
	routine := envelope.Routine
	if !validOpenMausBotRequestID(routine.ID) || routine.BotID != botID || routine.Target != "bot" ||
		routine.Name != name || !routine.Enabled || routine.Schedule == nil || routine.Schedule.Type != scheduleType ||
		!validOpenMausBotRoutineTimestamp(routine.UpdatedAt) || !validOpenMausBotRoutineOptionalTimestamp(routine.NextRunAt) {
		return app.OpenMausBotRuntimeRoutine{}, errors.New("OpenMausBot returned an invalid routine create result")
	}
	if err := m.registerRoutine(ownerID, botID); err != nil {
		return app.OpenMausBotRuntimeRoutine{}, fmt.Errorf("register durable routine owner: %w", err)
	}
	return app.OpenMausBotRuntimeRoutine{ID: routine.ID, BotID: routine.BotID, Target: routine.Target, Name: routine.Name,
		Enabled: routine.Enabled, ScheduleType: routine.Schedule.Type, NextRunAt: routine.NextRunAt, UpdatedAt: routine.UpdatedAt}, nil
}

// RunOpenMausBotRoutine requests one run using the runtime's durable request
// receipt. A conflict is never converted to success; unknown transport outcomes
// remain errors so the caller can retry with the same request_id and body.
func (m *OpenMausBotManager) RunOpenMausBotRoutine(ctx context.Context, ownerID, botID, routineID, requestID string,
	expectedUpdatedAt int64) (app.OpenMausBotRuntimeRoutineRun, error) {
	if !domain.ValidBotProfileID(botID) || !validOpenMausBotRequestID(routineID) || !validOpenMausBotRoutineRequestID(requestID) ||
		!validOpenMausBotRoutineTimestamp(expectedUpdatedAt) {
		return app.OpenMausBotRuntimeRoutineRun{}, errors.New("OpenMausBot routine run request is invalid")
	}
	body, err := json.Marshal(struct {
		RequestID         string `json:"requestId"`
		BotID             string `json:"botId"`
		ExpectedUpdatedAt int64  `json:"expectedUpdatedAt"`
	}{RequestID: requestID, BotID: botID, ExpectedUpdatedAt: expectedUpdatedAt})
	if err != nil {
		return app.OpenMausBotRuntimeRoutineRun{}, fmt.Errorf("encode OpenMausBot routine run request: %w", err)
	}
	path := "/api/routines/" + routineID + "/run"
	response, status, err := m.doForUser(ctx, ownerID, http.MethodPost, path, body)
	if err != nil {
		return app.OpenMausBotRuntimeRoutineRun{}, err
	}
	switch status {
	case http.StatusNotFound:
		return app.OpenMausBotRuntimeRoutineRun{}, domain.NewError(domain.CodeNotFound, "OpenMausBot routine not found")
	case http.StatusConflict:
		return app.OpenMausBotRuntimeRoutineRun{}, domain.NewError(domain.CodeConflict, "OpenMausBot routine changed or the request id was reused with different input")
	case http.StatusForbidden:
		return app.OpenMausBotRuntimeRoutineRun{}, domain.NewError(domain.CodeForbidden, "OpenMausBot routine run is not permitted")
	case http.StatusBadRequest:
		return app.OpenMausBotRuntimeRoutineRun{}, domain.InvalidArgument("routine", "OpenMausBot routine run request is invalid")
	case http.StatusOK, http.StatusCreated:
	default:
		return app.OpenMausBotRuntimeRoutineRun{}, fmt.Errorf("OpenMausBot routine run returned status %d", status)
	}
	var envelope struct {
		Run openMausBotRoutineRunWire `json:"run"`
	}
	if err := decodeOpenMausBotJSON(response, &envelope); err != nil {
		return app.OpenMausBotRuntimeRoutineRun{}, fmt.Errorf("decode OpenMausBot routine run result: %w", err)
	}
	run := envelope.Run
	if !validOpenMausBotRequestID(run.ID) || run.RoutineID != routineID || run.BotID != botID ||
		!validRoutineRunStatusToken(run.Status) || !validOpenMausBotRoutineTimestamp(run.ScheduledFor) ||
		!validOpenMausBotRoutineOptionalTimestamp(run.StartedAt) || !validOpenMausBotRoutineOptionalTimestamp(run.FinishedAt) {
		return app.OpenMausBotRuntimeRoutineRun{}, errors.New("OpenMausBot returned an invalid routine run result")
	}
	return app.OpenMausBotRuntimeRoutineRun{ID: run.ID, RoutineID: run.RoutineID, BotID: run.BotID,
		Status: run.Status, ScheduledAt: run.ScheduledFor, StartedAt: run.StartedAt, FinishedAt: run.FinishedAt}, nil
}

type openMausBotRoutineWire struct {
	ID       string `json:"id"`
	BotID    string `json:"botId"`
	Target   string `json:"target"`
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
	Schedule *struct {
		Type string `json:"type"`
	} `json:"schedule"`
	NextRunAt *int64 `json:"nextRunAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

type openMausBotRoutineRunWire struct {
	ID           string `json:"id"`
	RoutineID    string `json:"routineId"`
	BotID        string `json:"botId"`
	Status       string `json:"status"`
	ScheduledFor int64  `json:"scheduledFor"`
	StartedAt    *int64 `json:"startedAt"`
	FinishedAt   *int64 `json:"finishedAt"`
}

type openMausBotRoutineEnabledWire struct {
	ID        string `json:"id"`
	BotID     string `json:"botId"`
	Target    string `json:"target"`
	Enabled   bool   `json:"enabled"`
	NextRunAt *int64 `json:"nextRunAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

type openMausBotRoutineMutationWire struct {
	ID       string `json:"id"`
	BotID    string `json:"botId"`
	Target   string `json:"target"`
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
	Schedule *struct {
		Type string `json:"type"`
	} `json:"schedule"`
	NextRunAt *int64 `json:"nextRunAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

func routineScheduleType(raw json.RawMessage) string {
	var schedule struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &schedule); err != nil {
		return ""
	}
	return schedule.Type
}

func validOpenMausBotRoutineRequestID(value string) bool {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' || value[14] != '4' {
		return false
	}
	for index, char := range value {
		if index == 8 || index == 13 || index == 18 || index == 23 {
			continue
		}
		if index == 19 {
			if char != '8' && char != '9' && char != 'a' && char != 'b' {
				return false
			}
			continue
		}
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}

func isOpenMausBotJSONArray(value json.RawMessage) bool {
	value = json.RawMessage(strings.TrimSpace(string(value)))
	return len(value) >= 2 && value[0] == '[' && value[len(value)-1] == ']'
}

func validRoutineScheduleType(value string) bool {
	switch value {
	case "cron", "limit_reset", "once", "daily", "interval":
		return true
	default:
		return false
	}
}

func validRoutineRunStatus(value string) bool {
	switch value {
	case "queued", "running", "waiting", "completed", "failed", "cancelled", "missed":
		return true
	default:
		return false
	}
}

func validRoutineRunStatusToken(value string) bool {
	if validRoutineRunStatus(value) {
		return true
	}
	if value == "" {
		return true
	}
	if len(value) > 32 {
		return false
	}
	for index := range value {
		char := value[index]
		if (char < 'a' || char > 'z') && char != '-' {
			return false
		}
	}
	return true
}

func validOpenMausBotRoutineTimestamp(value int64) bool {
	return value > 0 && value <= maxOpenMausBotRoutineTimeMS
}

func validOpenMausBotRoutineOptionalTimestamp(value *int64) bool {
	return value == nil || validOpenMausBotRoutineTimestamp(*value)
}

const routineExecutionPath = "/api/morde/routine-executions/"

func validRoutinePathID(id string) bool {
	return validOpenMausBotRequestID(id) && !strings.ContainsAny(id, ".:")
}
