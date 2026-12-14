package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

const (
	openMausBotRoutineLimit       = 100
	openMausBotRoutineRunsPerItem = 5
	maxOpenMausBotRoutineTimeMS   = int64(253402300799999)
	openMausBotRoutineNameUnits   = 80
	openMausBotRoutinePromptUnits = 20_000
	openMausBotRoutineNameBytes   = 320
	openMausBotRoutinePromptBytes = 80_000
	openMausBotRoutineScheduleMax = 4_096
)

var openMausBotRoutineRequestIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

type OpenMausBotRoutineRun struct {
	ID          string
	Status      string
	ScheduledAt time.Time
	StartedAt   *time.Time
	FinishedAt  *time.Time
}

type OpenMausBotRoutine struct {
	ID           string
	Name         string
	Enabled      bool
	ScheduleType string
	NextRunAt    *time.Time
	UpdatedAt    time.Time
	LastRuns     []OpenMausBotRoutineRun
}

type OpenMausBotRoutinePage struct {
	BotID     string
	Items     []OpenMausBotRoutine
	Truncated bool
	AsOf      time.Time
}

type OpenMausBotRoutineEnabledResult struct {
	BotID     string
	ID        string
	Enabled   bool
	UpdatedAt int64
	NextRunAt *int64
}

type CreateOpenMausBotRoutineCommand struct {
	RequestID string
	Name      string
	Prompt    string
	Schedule  json.RawMessage
}

type OpenMausBotRoutineRunNowResult struct {
	BotID     string
	RoutineID string
	Run       OpenMausBotRoutineRun
}

type OpenMausBotRuntimeRoutine struct {
	ID           string
	BotID        string
	Target       string
	Name         string
	Enabled      bool
	ScheduleType string
	NextRunAt    *int64
	UpdatedAt    int64
}

type OpenMausBotRuntimeRoutineRun struct {
	ID          string
	RoutineID   string
	BotID       string
	Status      string
	ScheduledAt int64
	StartedAt   *int64
	FinishedAt  *int64
}

type OpenMausBotRuntimeRoutineSnapshot struct {
	BotID     string
	Routines  []OpenMausBotRuntimeRoutine
	Runs      []OpenMausBotRuntimeRoutineRun
	Truncated bool
}

// OpenMausBotRoutineRuntime reads a bounded routine snapshot from the
// owner's isolated OpenMausBot instance. It deliberately has no write methods.
type OpenMausBotRoutineRuntime interface {
	ListOpenMausBotRoutineSnapshot(context.Context, string, string) (OpenMausBotRuntimeRoutineSnapshot, error)
}

type OpenMausBotRoutineWriter interface {
	SetOpenMausBotRoutineEnabled(context.Context, string, string, string, bool, int64) (OpenMausBotRuntimeRoutine, error)
}

type OpenMausBotRoutineCreator interface {
	CreateOpenMausBotRoutine(context.Context, string, string, string, string, string, json.RawMessage) (OpenMausBotRuntimeRoutine, error)
}

type OpenMausBotRoutineRunner interface {
	RunOpenMausBotRoutine(context.Context, string, string, string, string, int64) (OpenMausBotRuntimeRoutineRun, error)
}

func (s *OpenMausBotService) ListRoutines(ctx context.Context, principal identity.Principal, botID string) (OpenMausBotRoutinePage, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskRead); err != nil {
		return OpenMausBotRoutinePage{}, err
	}
	bot, err := s.activeBot(ctx, principal.UserID, botID)
	if err != nil {
		return OpenMausBotRoutinePage{}, err
	}
	runtime, ok := s.runtime.(OpenMausBotRoutineRuntime)
	if !ok {
		return OpenMausBotRoutinePage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot routine reads are unavailable")
	}
	snapshot, err := runtime.ListOpenMausBotRoutineSnapshot(ctx, principal.UserID, bot.RuntimeID)
	if err != nil {
		return OpenMausBotRoutinePage{}, openMausBotUnavailable(err)
	}
	if snapshot.BotID != bot.RuntimeID {
		return OpenMausBotRoutinePage{}, domain.NewError(domain.CodeConflict, "OpenMausBot returned a different Bot identity")
	}

	routines := make(map[string]OpenMausBotRoutine, len(snapshot.Routines))
	for _, routine := range snapshot.Routines {
		if routine.BotID != bot.RuntimeID || routine.Target != "bot" {
			continue
		}
		if !validOpenMausBotRoutineID(routine.ID) || !validOpenMausBotRoutineScheduleType(routine.ScheduleType) ||
			!validOpenMausBotRoutineTimestamp(routine.UpdatedAt) || !utf8.ValidString(routine.Name) {
			return OpenMausBotRoutinePage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid routine row")
		}
		if _, duplicate := routines[routine.ID]; duplicate {
			return OpenMausBotRoutinePage{}, domain.NewError(domain.CodeConflict, "OpenMausBot routine identity is ambiguous")
		}
		name := strings.TrimSpace(routine.Name)
		if name == "" {
			return OpenMausBotRoutinePage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an unnamed routine")
		}
		item := OpenMausBotRoutine{ID: routine.ID, Name: boundedOpenMausBotRoutineText(name, 120), Enabled: routine.Enabled,
			ScheduleType: routine.ScheduleType, UpdatedAt: time.UnixMilli(routine.UpdatedAt).UTC(), LastRuns: []OpenMausBotRoutineRun{}}
		if routine.NextRunAt != nil && !validOpenMausBotRoutineTimestamp(*routine.NextRunAt) {
			return OpenMausBotRoutinePage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid routine next run time")
		}
		if routine.NextRunAt != nil {
			next := time.UnixMilli(*routine.NextRunAt).UTC()
			item.NextRunAt = &next
		}
		routines[routine.ID] = item
	}

	runsByRoutine := make(map[string][]OpenMausBotRoutineRun, len(routines))
	seenRunIDs := make(map[string]struct{}, len(snapshot.Runs))
	for _, run := range snapshot.Runs {
		if run.BotID != bot.RuntimeID {
			continue
		}
		if _, belongs := routines[run.RoutineID]; !belongs {
			continue
		}
		if !validOpenMausBotRoutineID(run.ID) || !validOpenMausBotRoutineRunStatus(run.Status) || !validOpenMausBotRoutineTimestamp(run.ScheduledAt) ||
			!validOpenMausBotRoutineOptionalTimestamp(run.StartedAt) || !validOpenMausBotRoutineOptionalTimestamp(run.FinishedAt) {
			return OpenMausBotRoutinePage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid routine run")
		}
		if _, duplicate := seenRunIDs[run.ID]; duplicate {
			return OpenMausBotRoutinePage{}, domain.NewError(domain.CodeConflict, "OpenMausBot routine run identity is ambiguous")
		}
		seenRunIDs[run.ID] = struct{}{}
		projected := OpenMausBotRoutineRun{ID: run.ID, Status: run.Status, ScheduledAt: time.UnixMilli(run.ScheduledAt).UTC()}
		projected.StartedAt = openMausBotRoutineTime(run.StartedAt)
		projected.FinishedAt = openMausBotRoutineTime(run.FinishedAt)
		runsByRoutine[run.RoutineID] = append(runsByRoutine[run.RoutineID], projected)
	}

	items := make([]OpenMausBotRoutine, 0, len(routines))
	for id, item := range routines {
		runs := runsByRoutine[id]
		sort.SliceStable(runs, func(i, j int) bool { return runs[i].ScheduledAt.After(runs[j].ScheduledAt) })
		if len(runs) > openMausBotRoutineRunsPerItem {
			runs = runs[:openMausBotRoutineRunsPerItem]
			snapshot.Truncated = true
		}
		item.LastRuns = runs
		items = append(items, item)
	}
	sort.SliceStable(items, func(i, j int) bool {
		if !items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
			return items[i].UpdatedAt.After(items[j].UpdatedAt)
		}
		return items[i].ID < items[j].ID
	})
	if len(items) > openMausBotRoutineLimit {
		items = items[:openMausBotRoutineLimit]
		snapshot.Truncated = true
	}
	return OpenMausBotRoutinePage{BotID: botID, Items: items, Truncated: snapshot.Truncated, AsOf: time.Now().UTC()}, nil
}

func (s *OpenMausBotService) SetRoutineEnabled(ctx context.Context, principal identity.Principal, botID, routineID string,
	enabled bool, expectedUpdatedAt int64) (OpenMausBotRoutineEnabledResult, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeScheduleManage); err != nil {
		return OpenMausBotRoutineEnabledResult{}, err
	}
	if !validOpenMausBotRoutineID(routineID) || !validOpenMausBotRoutineTimestamp(expectedUpdatedAt) {
		return OpenMausBotRoutineEnabledResult{}, domain.InvalidArgument("routine", "routine identity or revision is invalid")
	}
	bot, err := s.activeBot(ctx, principal.UserID, botID)
	if err != nil {
		return OpenMausBotRoutineEnabledResult{}, err
	}
	runtime, ok := s.runtime.(OpenMausBotRoutineRuntime)
	if !ok {
		return OpenMausBotRoutineEnabledResult{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot routine reads are unavailable")
	}
	snapshot, err := runtime.ListOpenMausBotRoutineSnapshot(ctx, principal.UserID, bot.RuntimeID)
	if err != nil {
		return OpenMausBotRoutineEnabledResult{}, openMausBotUnavailable(err)
	}
	if snapshot.BotID != bot.RuntimeID {
		return OpenMausBotRoutineEnabledResult{}, domain.NewError(domain.CodeConflict, "OpenMausBot returned a different Bot identity")
	}
	var current *OpenMausBotRuntimeRoutine
	for index := range snapshot.Routines {
		routine := &snapshot.Routines[index]
		if routine.ID != routineID {
			continue
		}
		if routine.BotID != bot.RuntimeID || routine.Target != "bot" {
			return OpenMausBotRoutineEnabledResult{}, domain.NewError(domain.CodeNotFound, "OpenMausBot routine not found")
		}
		if current != nil {
			return OpenMausBotRoutineEnabledResult{}, domain.NewError(domain.CodeConflict, "OpenMausBot routine identity is ambiguous")
		}
		current = routine
	}
	if current == nil {
		return OpenMausBotRoutineEnabledResult{}, domain.NewError(domain.CodeNotFound, "OpenMausBot routine not found")
	}
	if !validOpenMausBotRoutineTimestamp(current.UpdatedAt) || !validOpenMausBotRoutineOptionalTimestamp(current.NextRunAt) {
		return OpenMausBotRoutineEnabledResult{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid routine revision")
	}
	if current.Enabled == enabled {
		return projectOpenMausBotRoutineEnabled(botID, *current), nil
	}
	if current.UpdatedAt != expectedUpdatedAt {
		return OpenMausBotRoutineEnabledResult{}, domain.NewError(domain.CodeConflict, "OpenMausBot routine changed since it was read")
	}
	writer, ok := s.runtime.(OpenMausBotRoutineWriter)
	if !ok {
		return OpenMausBotRoutineEnabledResult{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot routine updates are unavailable")
	}
	updated, err := writer.SetOpenMausBotRoutineEnabled(ctx, principal.UserID, bot.RuntimeID, routineID, enabled, expectedUpdatedAt)
	if err != nil {
		return OpenMausBotRoutineEnabledResult{}, openMausBotUnavailable(err)
	}
	if updated.ID != routineID || updated.BotID != bot.RuntimeID || updated.Target != "bot" || updated.Enabled != enabled ||
		updated.UpdatedAt <= current.UpdatedAt || !validOpenMausBotRoutineTimestamp(updated.UpdatedAt) ||
		!validOpenMausBotRoutineOptionalTimestamp(updated.NextRunAt) {
		return OpenMausBotRoutineEnabledResult{}, domain.NewError(domain.CodeConflict, "OpenMausBot returned an unexpected routine state")
	}
	return projectOpenMausBotRoutineEnabled(botID, updated), nil
}

func (s *OpenMausBotService) CreateRoutine(ctx context.Context, principal identity.Principal, botID string,
	command CreateOpenMausBotRoutineCommand) (OpenMausBotRoutine, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeScheduleManage); err != nil {
		return OpenMausBotRoutine{}, err
	}
	if !validOpenMausBotRoutineRequestID(command.RequestID) {
		return OpenMausBotRoutine{}, domain.InvalidArgument("request_id", "routine request id must be a UUIDv4")
	}
	name, err := cleanOpenMausBotRoutineText(command.Name, openMausBotRoutineNameUnits, openMausBotRoutineNameBytes)
	if err != nil {
		return OpenMausBotRoutine{}, domain.InvalidArgument("name", "routine name is required and must fit the size limit")
	}
	prompt, err := cleanOpenMausBotRoutineText(command.Prompt, openMausBotRoutinePromptUnits, openMausBotRoutinePromptBytes)
	if err != nil {
		return OpenMausBotRoutine{}, domain.InvalidArgument("prompt", "routine prompt is required and must fit the size limit")
	}
	scheduleJSON, scheduleType, err := validateOpenMausBotRoutineSchedule(command.Schedule)
	if err != nil {
		return OpenMausBotRoutine{}, domain.InvalidArgument("schedule", err.Error())
	}
	bot, err := s.activeBot(ctx, principal.UserID, botID)
	if err != nil {
		return OpenMausBotRoutine{}, err
	}
	creator, ok := s.runtime.(OpenMausBotRoutineCreator)
	if !ok {
		return OpenMausBotRoutine{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot routine creation is unavailable")
	}
	created, err := creator.CreateOpenMausBotRoutine(ctx, principal.UserID, bot.RuntimeID, command.RequestID, name, prompt, scheduleJSON)
	if err != nil {
		return OpenMausBotRoutine{}, openMausBotRoutineWriteUnavailable(err)
	}
	if !validOpenMausBotRoutineID(created.ID) || created.BotID != bot.RuntimeID || created.Target != "bot" ||
		created.Name != name || !created.Enabled || created.ScheduleType != scheduleType ||
		!validOpenMausBotRoutineTimestamp(created.UpdatedAt) || !validOpenMausBotRoutineOptionalTimestamp(created.NextRunAt) {
		return OpenMausBotRoutine{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid routine result")
	}
	item := OpenMausBotRoutine{ID: created.ID, Name: name, Enabled: true, ScheduleType: scheduleType,
		UpdatedAt: time.UnixMilli(created.UpdatedAt).UTC(), LastRuns: []OpenMausBotRoutineRun{}}
	item.NextRunAt = openMausBotRoutineTime(created.NextRunAt)
	return item, nil
}

func (s *OpenMausBotService) RunRoutineNow(ctx context.Context, principal identity.Principal, botID, routineID, requestID string,
	expectedUpdatedAt int64) (OpenMausBotRoutineRunNowResult, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeScheduleManage); err != nil {
		return OpenMausBotRoutineRunNowResult{}, err
	}
	if !validOpenMausBotRoutineRequestID(requestID) || !validOpenMausBotRoutineID(routineID) || !validOpenMausBotRoutineTimestamp(expectedUpdatedAt) {
		return OpenMausBotRoutineRunNowResult{}, domain.InvalidArgument("routine", "routine identity, request id, or revision is invalid")
	}
	bot, err := s.activeBot(ctx, principal.UserID, botID)
	if err != nil {
		return OpenMausBotRoutineRunNowResult{}, err
	}
	runtime, ok := s.runtime.(OpenMausBotRoutineRuntime)
	if !ok {
		return OpenMausBotRoutineRunNowResult{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot routine reads are unavailable")
	}
	snapshot, err := runtime.ListOpenMausBotRoutineSnapshot(ctx, principal.UserID, bot.RuntimeID)
	if err != nil {
		return OpenMausBotRoutineRunNowResult{}, openMausBotUnavailable(err)
	}
	if snapshot.BotID != bot.RuntimeID {
		return OpenMausBotRoutineRunNowResult{}, domain.NewError(domain.CodeConflict, "OpenMausBot returned a different Bot identity")
	}
	found := false
	for _, routine := range snapshot.Routines {
		if routine.ID != routineID {
			continue
		}
		if routine.BotID != bot.RuntimeID || routine.Target != "bot" {
			return OpenMausBotRoutineRunNowResult{}, domain.NewError(domain.CodeNotFound, "OpenMausBot routine not found")
		}
		if found {
			return OpenMausBotRoutineRunNowResult{}, domain.NewError(domain.CodeConflict, "OpenMausBot routine identity is ambiguous")
		}
		found = true
		if !validOpenMausBotRoutineTimestamp(routine.UpdatedAt) || !validOpenMausBotRoutineOptionalTimestamp(routine.NextRunAt) {
			return OpenMausBotRoutineRunNowResult{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid routine revision")
		}
	}
	if !found {
		return OpenMausBotRoutineRunNowResult{}, domain.NewError(domain.CodeNotFound, "OpenMausBot routine not found")
	}
	runner, ok := s.runtime.(OpenMausBotRoutineRunner)
	if !ok {
		return OpenMausBotRoutineRunNowResult{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot routine runs are unavailable")
	}
	// The runtime checks the request receipt before the expected revision. This lets an
	// identical retry recover an already committed run after the Routine has changed.
	run, err := runner.RunOpenMausBotRoutine(ctx, principal.UserID, bot.RuntimeID, routineID, requestID, expectedUpdatedAt)
	if err != nil {
		return OpenMausBotRoutineRunNowResult{}, openMausBotRoutineWriteUnavailable(err)
	}
	if !validOpenMausBotRoutineID(run.ID) || run.RoutineID != routineID || run.BotID != bot.RuntimeID ||
		!validOpenMausBotRoutineRunStatus(run.Status) || !validOpenMausBotRoutineTimestamp(run.ScheduledAt) ||
		!validOpenMausBotRoutineOptionalTimestamp(run.StartedAt) || !validOpenMausBotRoutineOptionalTimestamp(run.FinishedAt) {
		return OpenMausBotRoutineRunNowResult{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid routine run")
	}
	return OpenMausBotRoutineRunNowResult{BotID: botID, RoutineID: routineID, Run: OpenMausBotRoutineRun{
		ID: run.ID, Status: run.Status, ScheduledAt: time.UnixMilli(run.ScheduledAt).UTC(),
		StartedAt: openMausBotRoutineTime(run.StartedAt), FinishedAt: openMausBotRoutineTime(run.FinishedAt),
	}}, nil
}

func openMausBotRoutineWriteUnavailable(err error) error {
	if code := domain.CodeOf(err); code == domain.CodeNotFound || code == domain.CodeConflict || code == domain.CodeInvalidArgument || code == domain.CodeForbidden {
		return err
	}
	return domain.NewError(domain.CodeHostNotReady, "OpenMausBot could not confirm the routine request; retry with the same request_id and unchanged body")
}

func validOpenMausBotRoutineRequestID(value string) bool {
	return openMausBotRoutineRequestIDPattern.MatchString(value)
}

func cleanOpenMausBotRoutineText(value string, maxUTF16Units, maxBytes int) (string, error) {
	value = strings.TrimSpace(value)
	if !utf8.ValidString(value) || len(value) == 0 || len(value) > maxBytes || openMausBotRoutineUTF16Units(value) > maxUTF16Units {
		return "", fmt.Errorf("text exceeds limit")
	}
	return value, nil
}

func openMausBotRoutineUTF16Units(value string) int {
	units := 0
	for _, r := range value {
		if r > 0xFFFF {
			units += 2
		} else {
			units++
		}
	}
	return units
}

func validateOpenMausBotRoutineSchedule(raw json.RawMessage) (json.RawMessage, string, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || len(raw) > openMausBotRoutineScheduleMax || raw[0] != '{' {
		return nil, "", fmt.Errorf("schedule must be a supported object")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil, "", fmt.Errorf("schedule must be a valid object")
	}
	var header struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &header); err != nil || header.Type == "" {
		return nil, "", fmt.Errorf("schedule type is required")
	}
	maxTime := maxOpenMausBotRoutineTimeMS
	switch header.Type {
	case "once":
		var value struct {
			Type string `json:"type"`
			At   int64  `json:"at"`
		}
		// The runtime checks that a new once schedule is in the future after it
		// checks its durable request receipt. Do not reject an elapsed timestamp
		// here: a retry after an unknown result must still reach that receipt.
		if err := decodeOpenMausBotRoutineJSON(raw, &value); err != nil || value.Type != "once" || value.At < 1 || value.At > maxTime {
			return nil, "", fmt.Errorf("once schedule requires a valid at timestamp")
		}
	case "daily":
		var value struct {
			Type     string          `json:"type"`
			Time     string          `json:"time"`
			Weekdays json.RawMessage `json:"weekdays"`
		}
		if err := decodeOpenMausBotRoutineJSON(raw, &value); err != nil || value.Type != "daily" || !routineClockPattern.MatchString(value.Time) {
			return nil, "", fmt.Errorf("daily schedule requires a valid HH:MM time")
		}
		if days, exists := fields["weekdays"]; exists {
			if len(bytes.TrimSpace(days)) == 0 || bytes.TrimSpace(days)[0] != '[' {
				return nil, "", fmt.Errorf("daily weekdays must be an array")
			}
			var weekdays []int
			if err := json.Unmarshal(days, &weekdays); err != nil || !validRoutineWeekdays(weekdays) {
				return nil, "", fmt.Errorf("daily weekdays must contain unique days from 0 to 6")
			}
		}
	case "interval":
		anchorRaw, anchorExists := fields["anchorAt"]
		anchorValue := bytes.TrimSpace(anchorRaw)
		if !anchorExists || len(anchorValue) == 0 || anchorValue[0] < '0' || anchorValue[0] > '9' {
			return nil, "", fmt.Errorf("interval schedule requires an integer anchorAt")
		}
		var interval struct {
			Type         string          `json:"type"`
			EveryMinutes int             `json:"everyMinutes"`
			AnchorAt     int64           `json:"anchorAt"`
			Weekdays     json.RawMessage `json:"weekdays"`
			Window       json.RawMessage `json:"window"`
			EndsAt       json.RawMessage `json:"endsAt"`
		}
		if err := decodeOpenMausBotRoutineJSON(raw, &interval); err != nil || interval.Type != "interval" || interval.EveryMinutes < 5 || interval.EveryMinutes > 1_440 || interval.AnchorAt < 0 || interval.AnchorAt > maxTime {
			return nil, "", fmt.Errorf("interval schedule requires everyMinutes from 5 to 1440 and a valid anchorAt")
		}
		if days, exists := fields["weekdays"]; exists {
			if len(bytes.TrimSpace(days)) == 0 || bytes.TrimSpace(days)[0] != '[' {
				return nil, "", fmt.Errorf("interval weekdays must be an array")
			}
			var weekdays []int
			if err := json.Unmarshal(days, &weekdays); err != nil || !validRoutineWeekdays(weekdays) {
				return nil, "", fmt.Errorf("interval weekdays must contain unique days from 0 to 6")
			}
		}
		if window, exists := fields["window"]; exists {
			var value struct {
				Start string `json:"start"`
				End   string `json:"end"`
			}
			if err := decodeOpenMausBotRoutineJSON(window, &value); err != nil {
				return nil, "", fmt.Errorf("interval window is invalid")
			}
			start, end := routineClockMinutes(value.Start), routineClockMinutes(value.End)
			if start < 0 || end <= start || end-start < interval.EveryMinutes {
				return nil, "", fmt.Errorf("interval window must contain at least one interval")
			}
		}
		if endsAt, exists := fields["endsAt"]; exists {
			var end int64
			trimmed := bytes.TrimSpace(endsAt)
			if len(trimmed) == 0 || trimmed[0] < '0' || trimmed[0] > '9' ||
				json.Unmarshal(endsAt, &end) != nil || end < interval.AnchorAt || end > maxTime {
				return nil, "", fmt.Errorf("interval endsAt must be at or after anchorAt")
			}
		}
	default:
		return nil, "", fmt.Errorf("supported schedules are once, daily, and interval")
	}
	return append(json.RawMessage(nil), raw...), header.Type, nil
}

func decodeOpenMausBotRoutineJSON(raw []byte, target any) error {
	if err := rejectDuplicateOpenMausBotRoutineJSONKeys(raw); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("trailing JSON value")
	}
	return nil
}

func rejectDuplicateOpenMausBotRoutineJSONKeys(raw []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := walkOpenMausBotRoutineJSONValue(decoder); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return fmt.Errorf("trailing JSON value")
	}
	return nil
}

func walkOpenMausBotRoutineJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		seen := make(map[string]struct{})
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return fmt.Errorf("invalid object key")
			}
			if _, duplicate := seen[key]; duplicate {
				return fmt.Errorf("duplicate object key")
			}
			seen[key] = struct{}{}
			if err := walkOpenMausBotRoutineJSONValue(decoder); err != nil {
				return err
			}
		}
		end, err := decoder.Token()
		if err != nil || end != json.Delim('}') {
			return fmt.Errorf("invalid object")
		}
	case '[':
		for decoder.More() {
			if err := walkOpenMausBotRoutineJSONValue(decoder); err != nil {
				return err
			}
		}
		end, err := decoder.Token()
		if err != nil || end != json.Delim(']') {
			return fmt.Errorf("invalid array")
		}
	default:
		return fmt.Errorf("invalid JSON delimiter")
	}
	return nil
}

func validRoutineWeekdays(weekdays []int) bool {
	if len(weekdays) == 0 || len(weekdays) > 7 {
		return false
	}
	seen := make(map[int]struct{}, len(weekdays))
	for _, day := range weekdays {
		if day < 0 || day > 6 {
			return false
		}
		if _, ok := seen[day]; ok {
			return false
		}
		seen[day] = struct{}{}
	}
	return true
}

var routineClockPattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func routineClockMinutes(value string) int {
	if !routineClockPattern.MatchString(value) {
		return -1
	}
	return (int(value[0]-'0')*10+int(value[1]-'0'))*60 + int(value[3]-'0')*10 + int(value[4]-'0')
}

func projectOpenMausBotRoutineEnabled(botID string, routine OpenMausBotRuntimeRoutine) OpenMausBotRoutineEnabledResult {
	var nextRunAt *int64
	if routine.NextRunAt != nil {
		next := *routine.NextRunAt
		nextRunAt = &next
	}
	return OpenMausBotRoutineEnabledResult{BotID: botID, ID: routine.ID, Enabled: routine.Enabled, UpdatedAt: routine.UpdatedAt, NextRunAt: nextRunAt}
}

func validOpenMausBotRoutineID(value string) bool {
	return boundedOpenMausBotTaskID(value, 128) != ""
}

func validOpenMausBotRoutineScheduleType(value string) bool {
	switch value {
	case "cron", "limit_reset", "once", "daily", "interval":
		return true
	default:
		return false
	}
}

func validOpenMausBotRoutineRunStatus(value string) bool {
	switch value {
	case "queued", "running", "waiting", "completed", "failed", "cancelled", "missed":
		return true
	default:
		return false
	}
}

func validOpenMausBotRoutineTimestamp(value int64) bool {
	return value > 0 && value <= maxOpenMausBotRoutineTimeMS
}

func validOpenMausBotRoutineOptionalTimestamp(value *int64) bool {
	return value == nil || validOpenMausBotRoutineTimestamp(*value)
}

func boundedOpenMausBotRoutineText(value string, maxRunes int) string {
	runes := []rune(value)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes])
	}
	return value
}

func openMausBotRoutineTime(value *int64) *time.Time {
	if value == nil {
		return nil
	}
	result := time.UnixMilli(*value).UTC()
	return &result
}
