package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"morde/server/internal/domain"
)

type openMausBotRoutineRuntimeStub struct {
	*openMausBotTaskRuntimeStub
	snapshot             OpenMausBotRuntimeRoutineSnapshot
	err                  error
	setEnabledCalls      int
	setEnabledOwnerID    string
	setEnabledBotID      string
	setEnabledRoutineID  string
	setEnabledEnabled    bool
	setEnabledExpectedAt int64
	setEnabledResult     OpenMausBotRuntimeRoutine
	setEnabledErr        error
	createCalls          int
	createOwnerID        string
	createBotID          string
	createRequestID      string
	createName           string
	createPrompt         string
	createSchedule       json.RawMessage
	createResult         OpenMausBotRuntimeRoutine
	createErr            error
	runCalls             int
	runOwnerID           string
	runBotID             string
	runRoutineID         string
	runRequestID         string
	runExpectedUpdatedAt int64
	runResult            OpenMausBotRuntimeRoutineRun
	runErr               error
}

func (r *openMausBotRoutineRuntimeStub) ListOpenMausBotRoutineSnapshot(_ context.Context, _, botID string) (OpenMausBotRuntimeRoutineSnapshot, error) {
	if r.err != nil {
		return OpenMausBotRuntimeRoutineSnapshot{}, r.err
	}
	if r.snapshot.BotID == "" {
		r.snapshot.BotID = botID
	}
	return r.snapshot, nil
}

func (r *openMausBotRoutineRuntimeStub) SetOpenMausBotRoutineEnabled(_ context.Context, ownerID, botID, routineID string,
	enabled bool, expectedUpdatedAt int64) (OpenMausBotRuntimeRoutine, error) {
	r.setEnabledCalls++
	r.setEnabledOwnerID, r.setEnabledBotID, r.setEnabledRoutineID = ownerID, botID, routineID
	r.setEnabledEnabled, r.setEnabledExpectedAt = enabled, expectedUpdatedAt
	return r.setEnabledResult, r.setEnabledErr
}

func (r *openMausBotRoutineRuntimeStub) CreateOpenMausBotRoutine(_ context.Context, ownerID, botID, requestID, name, prompt string,
	schedule json.RawMessage) (OpenMausBotRuntimeRoutine, error) {
	r.createCalls++
	r.createOwnerID, r.createBotID, r.createRequestID = ownerID, botID, requestID
	r.createName, r.createPrompt, r.createSchedule = name, prompt, append(json.RawMessage(nil), schedule...)
	return r.createResult, r.createErr
}

func (r *openMausBotRoutineRuntimeStub) RunOpenMausBotRoutine(_ context.Context, ownerID, botID, routineID, requestID string,
	expectedUpdatedAt int64) (OpenMausBotRuntimeRoutineRun, error) {
	r.runCalls++
	r.runOwnerID, r.runBotID, r.runRoutineID, r.runRequestID = ownerID, botID, routineID, requestID
	r.runExpectedUpdatedAt = expectedUpdatedAt
	return r.runResult, r.runErr
}

func TestOpenMausBotRoutinesProjectCurrentBotStatusWithoutPrivateFields(t *testing.T) {
	service, runtime, principal, mainBot, childBot, _ := newOpenMausBotTaskServiceForTest(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	next := now.Add(time.Hour).UnixMilli()
	snapshot := OpenMausBotRuntimeRoutineSnapshot{BotID: mainBot.RuntimeID, Routines: []OpenMausBotRuntimeRoutine{
		{ID: "routine-main-01", BotID: mainBot.RuntimeID, Target: "bot", Name: "Morning check", Enabled: true,
			ScheduleType: "daily", NextRunAt: &next, UpdatedAt: now.UnixMilli()},
		{ID: "routine-child-01", BotID: childBot.RuntimeID, Target: "bot", Name: "Other Bot secret", Enabled: true,
			ScheduleType: "cron", UpdatedAt: now.UnixMilli()},
		{ID: "routine-room-01", BotID: mainBot.RuntimeID, Target: "room-goal", Name: "Team secret", Enabled: true,
			ScheduleType: "interval", UpdatedAt: now.UnixMilli()},
	}}
	for index := int64(0); index < 7; index++ {
		scheduled := now.Add(-time.Duration(index) * time.Hour).UnixMilli()
		snapshot.Runs = append(snapshot.Runs, OpenMausBotRuntimeRoutineRun{ID: "run-main-0" + string(rune('1'+index)),
			RoutineID: "routine-main-01", BotID: mainBot.RuntimeID, Status: "completed", ScheduledAt: scheduled})
	}
	snapshot.Runs = append(snapshot.Runs,
		OpenMausBotRuntimeRoutineRun{ID: "run-child-01", RoutineID: "routine-child-01", BotID: childBot.RuntimeID,
			Status: "failed", ScheduledAt: now.UnixMilli()})
	routineRuntime := &openMausBotRoutineRuntimeStub{openMausBotTaskRuntimeStub: runtime, snapshot: snapshot}
	service.runtime = routineRuntime

	page, err := service.ListRoutines(context.Background(), principal, mainBot.ID)
	if err != nil {
		t.Fatal(err)
	}
	if page.BotID != mainBot.ID || len(page.Items) != 1 || page.Items[0].ID != "routine-main-01" || !page.Items[0].Enabled ||
		page.Items[0].ScheduleType != "daily" || page.Items[0].NextRunAt == nil || page.Items[0].LastRuns[0].Status != "completed" ||
		len(page.Items[0].LastRuns) != openMausBotRoutineRunsPerItem || !page.Truncated {
		t.Fatalf("routine projection = %+v", page)
	}
	if page.Items[0].LastRuns[0].ScheduledAt.Before(page.Items[0].LastRuns[1].ScheduledAt) {
		t.Fatalf("runs were not sorted newest first: %+v", page.Items[0].LastRuns)
	}
	encoded, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "Other Bot secret") || strings.Contains(string(encoded), "Team secret") ||
		strings.Contains(string(encoded), "prompt") || strings.Contains(string(encoded), "attachment") || strings.Contains(string(encoded), "private output") {
		t.Fatalf("routine projection leaked unapproved fields: %s", encoded)
	}
}

func TestOpenMausBotRoutinesRejectForeignOwnerAndMismatchedRuntimeIdentity(t *testing.T) {
	service, runtime, principal, mainBot, _, _ := newOpenMausBotTaskServiceForTest(t)
	routineRuntime := &openMausBotRoutineRuntimeStub{openMausBotTaskRuntimeStub: runtime,
		snapshot: OpenMausBotRuntimeRoutineSnapshot{BotID: "bot_ffffffffffffffffffffffffffffffff"}}
	service.runtime = routineRuntime
	if _, err := service.ListRoutines(context.Background(), openMausBotTestPrincipal("u8765432"), mainBot.ID); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("foreign owner list error = %v", err)
	}
	if _, err := service.ListRoutines(context.Background(), principal, mainBot.ID); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("mismatched runtime identity error = %v", err)
	}
}

func TestOpenMausBotRoutinesRejectUnknownStatusAndScheduleTypes(t *testing.T) {
	for _, test := range []struct {
		name    string
		routine OpenMausBotRuntimeRoutine
		run     *OpenMausBotRuntimeRoutineRun
	}{
		{name: "schedule", routine: OpenMausBotRuntimeRoutine{ID: "routine-main-01", Target: "bot", Name: "Routine", Enabled: true, ScheduleType: "unknown", UpdatedAt: 1}},
		{name: "updated time overflow", routine: OpenMausBotRuntimeRoutine{ID: "routine-main-01", Target: "bot", Name: "Routine", Enabled: true, ScheduleType: "daily", UpdatedAt: maxOpenMausBotRoutineTimeMS + 1}},
		{name: "next run time overflow", routine: OpenMausBotRuntimeRoutine{ID: "routine-main-01", Target: "bot", Name: "Routine", Enabled: true, ScheduleType: "daily", NextRunAt: routineInt64Pointer(maxOpenMausBotRoutineTimeMS + 1), UpdatedAt: 1}},
		{name: "invalid utf8 name", routine: OpenMausBotRuntimeRoutine{ID: "routine-main-01", Target: "bot", Name: string([]byte{0xff}), Enabled: true, ScheduleType: "daily", UpdatedAt: 1}},
		{name: "run status", routine: OpenMausBotRuntimeRoutine{ID: "routine-main-01", Target: "bot", Name: "Routine", Enabled: true, ScheduleType: "daily", UpdatedAt: 1},
			run: &OpenMausBotRuntimeRoutineRun{ID: "run-main-01", RoutineID: "routine-main-01", Status: "unknown", ScheduledAt: 1}},
		{name: "run time overflow", routine: OpenMausBotRuntimeRoutine{ID: "routine-main-01", Target: "bot", Name: "Routine", Enabled: true, ScheduleType: "daily", UpdatedAt: 1},
			run: &OpenMausBotRuntimeRoutineRun{ID: "run-main-01", RoutineID: "routine-main-01", Status: "completed", ScheduledAt: maxOpenMausBotRoutineTimeMS + 1}},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, runtime, principal, mainBot, _, _ := newOpenMausBotTaskServiceForTest(t)
			test.routine.BotID = mainBot.RuntimeID
			snapshot := OpenMausBotRuntimeRoutineSnapshot{BotID: mainBot.RuntimeID, Routines: []OpenMausBotRuntimeRoutine{test.routine}}
			if test.run != nil {
				test.run.BotID = mainBot.RuntimeID
				snapshot.Runs = []OpenMausBotRuntimeRoutineRun{*test.run}
			}
			service.runtime = &openMausBotRoutineRuntimeStub{openMausBotTaskRuntimeStub: runtime, snapshot: snapshot}
			if _, err := service.ListRoutines(context.Background(), principal, mainBot.ID); domain.CodeOf(err) != domain.CodeHostNotReady {
				t.Fatalf("invalid runtime row error = %v", err)
			}
		})
	}
}

func TestOpenMausBotRoutineEnabledUsesExpectedRevisionAndSafeRetry(t *testing.T) {
	service, runtime, principal, mainBot, _, _ := newOpenMausBotTaskServiceForTest(t)
	now := time.Date(2026, 12, 13, 1, 2, 3, 0, time.UTC)
	currentRevision := now.UnixMilli()
	updatedRevision := currentRevision + 1
	nextRun := now.Add(time.Hour).UnixMilli()
	const routineID = "routine-main-01"
	routine := OpenMausBotRuntimeRoutine{ID: routineID, BotID: mainBot.RuntimeID, Target: "bot", Name: "Morning",
		Enabled: true, ScheduleType: "daily", NextRunAt: &nextRun, UpdatedAt: currentRevision}
	routineRuntime := &openMausBotRoutineRuntimeStub{openMausBotTaskRuntimeStub: runtime,
		snapshot: OpenMausBotRuntimeRoutineSnapshot{BotID: mainBot.RuntimeID, Routines: []OpenMausBotRuntimeRoutine{routine}},
		setEnabledResult: OpenMausBotRuntimeRoutine{ID: routineID, BotID: mainBot.RuntimeID, Target: "bot", Enabled: false,
			ScheduleType: "daily", UpdatedAt: updatedRevision}}
	service.runtime = routineRuntime

	// A retry after a lost response succeeds from the observed desired state,
	// even when its original revision is now stale.
	routine.Enabled = false
	routineRuntime.snapshot.Routines[0] = routine
	retried, err := service.SetRoutineEnabled(context.Background(), principal, mainBot.ID, routineID, false, currentRevision)
	if err != nil || retried.BotID != mainBot.ID || retried.ID != routineID || retried.Enabled || retried.UpdatedAt != currentRevision ||
		routineRuntime.setEnabledCalls != 0 {
		t.Fatalf("same-state retry = %+v calls=%d err=%v", retried, routineRuntime.setEnabledCalls, err)
	}

	// A concurrent edit with a different desired state must not overwrite a
	// newer revision.
	routine.Enabled = true
	routineRuntime.snapshot.Routines[0] = routine
	if _, err := service.SetRoutineEnabled(context.Background(), principal, mainBot.ID, routineID, false, currentRevision-1); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("stale expected revision error = %v", err)
	}
	if routineRuntime.setEnabledCalls != 0 {
		t.Fatalf("stale update reached runtime: calls=%d", routineRuntime.setEnabledCalls)
	}

	updated, err := service.SetRoutineEnabled(context.Background(), principal, mainBot.ID, routineID, false, currentRevision)
	if err != nil || updated.BotID != mainBot.ID || updated.ID != routineID || updated.Enabled || updated.UpdatedAt != updatedRevision ||
		updated.NextRunAt != nil || routineRuntime.setEnabledCalls != 1 || routineRuntime.setEnabledOwnerID != principal.UserID ||
		routineRuntime.setEnabledBotID != mainBot.RuntimeID || routineRuntime.setEnabledRoutineID != routineID ||
		routineRuntime.setEnabledEnabled || routineRuntime.setEnabledExpectedAt != currentRevision {
		t.Fatalf("routine disable = %+v runtime=%+v err=%v", updated, routineRuntime, err)
	}
}

func TestOpenMausBotRoutineEnabledRejectsForeignAndRoomRoutines(t *testing.T) {
	for _, test := range []struct {
		name    string
		routine OpenMausBotRuntimeRoutine
	}{
		{name: "foreign runtime bot", routine: OpenMausBotRuntimeRoutine{ID: "routine-main-01", BotID: "bot_ffffffffffffffffffffffffffffffff", Target: "bot", Enabled: true, ScheduleType: "daily", UpdatedAt: 1}},
		{name: "room goal", routine: OpenMausBotRuntimeRoutine{ID: "routine-main-01", Target: "room-goal", Enabled: true, ScheduleType: "daily", UpdatedAt: 1}},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, runtime, principal, mainBot, _, _ := newOpenMausBotTaskServiceForTest(t)
			if test.routine.BotID == "" {
				test.routine.BotID = mainBot.RuntimeID
			}
			runtimeValue := &openMausBotRoutineRuntimeStub{openMausBotTaskRuntimeStub: runtime,
				snapshot: OpenMausBotRuntimeRoutineSnapshot{BotID: mainBot.RuntimeID, Routines: []OpenMausBotRuntimeRoutine{test.routine}}}
			service.runtime = runtimeValue
			if _, err := service.SetRoutineEnabled(context.Background(), principal, mainBot.ID, test.routine.ID, false, test.routine.UpdatedAt); domain.CodeOf(err) != domain.CodeNotFound {
				t.Fatalf("foreign routine error = %v", err)
			}
			if runtimeValue.setEnabledCalls != 0 {
				t.Fatalf("foreign routine reached runtime: calls=%d", runtimeValue.setEnabledCalls)
			}
		})
	}
}

func TestOpenMausBotRoutineEnabledRejectsInvalidRuntimeResult(t *testing.T) {
	service, runtime, principal, mainBot, _, _ := newOpenMausBotTaskServiceForTest(t)
	currentRevision := time.Now().UTC().UnixMilli()
	const routineID = "routine-main-01"
	routineRuntime := &openMausBotRoutineRuntimeStub{openMausBotTaskRuntimeStub: runtime,
		snapshot: OpenMausBotRuntimeRoutineSnapshot{BotID: mainBot.RuntimeID, Routines: []OpenMausBotRuntimeRoutine{{
			ID: routineID, BotID: mainBot.RuntimeID, Target: "bot", Enabled: true, ScheduleType: "daily", UpdatedAt: currentRevision,
		}}},
		setEnabledResult: OpenMausBotRuntimeRoutine{ID: routineID, BotID: mainBot.RuntimeID, Target: "bot", Enabled: false,
			ScheduleType: "daily", UpdatedAt: currentRevision}}
	service.runtime = routineRuntime
	if _, err := service.SetRoutineEnabled(context.Background(), principal, mainBot.ID, routineID, false, currentRevision); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("non-monotonic runtime update error = %v", err)
	}
}

func TestOpenMausBotRoutineCreateUsesNarrowMappedBotAndSanitizedSummary(t *testing.T) {
	service, runtime, principal, mainBot, _, _ := newOpenMausBotTaskServiceForTest(t)
	now := time.Now().UTC().UnixMilli()
	const requestID = "123e4567-e89b-42d3-a456-426614174000"
	const schedule = `{"type":"once","at":4102444800000}`
	routineRuntime := &openMausBotRoutineRuntimeStub{openMausBotTaskRuntimeStub: runtime,
		createResult: OpenMausBotRuntimeRoutine{ID: "routine-new-01", BotID: mainBot.RuntimeID, Target: "bot", Name: "Nightly",
			Enabled: true, ScheduleType: "once", NextRunAt: routineInt64Pointer(4102444800000), UpdatedAt: now}}
	service.runtime = routineRuntime
	result, err := service.CreateRoutine(context.Background(), principal, mainBot.ID, CreateOpenMausBotRoutineCommand{
		RequestID: requestID, Name: " Nightly ", Prompt: "  check the latest report  ", Schedule: json.RawMessage(schedule),
	})
	if err != nil || result.ID != "routine-new-01" || result.Name != "Nightly" || result.ScheduleType != "once" ||
		!result.Enabled || result.NextRunAt == nil || len(result.LastRuns) != 0 || routineRuntime.createCalls != 1 ||
		routineRuntime.createOwnerID != principal.UserID || routineRuntime.createBotID != mainBot.RuntimeID ||
		routineRuntime.createRequestID != requestID || routineRuntime.createPrompt != "check the latest report" ||
		string(routineRuntime.createSchedule) != schedule {
		t.Fatalf("routine create = %+v runtime=%+v err=%v", result, routineRuntime, err)
	}
	if strings.Contains(result.Name, "prompt") || strings.Contains(result.Name, "report") {
		t.Fatalf("routine summary exposed private prompt text: %+v", result)
	}
}

func TestOpenMausBotRoutineCreateAllowsElapsedOnceScheduleToReachReceipt(t *testing.T) {
	service, runtime, principal, mainBot, _, _ := newOpenMausBotTaskServiceForTest(t)
	past := time.Now().Add(-time.Hour).UTC().UnixMilli()
	updatedAt := time.Now().UTC().UnixMilli()
	const requestID = "123e4567-e89b-42d3-a456-426614174000"
	schedule, err := json.Marshal(struct {
		Type string `json:"type"`
		At   int64  `json:"at"`
	}{Type: "once", At: past})
	if err != nil {
		t.Fatal(err)
	}
	routineRuntime := &openMausBotRoutineRuntimeStub{openMausBotTaskRuntimeStub: runtime,
		createResult: OpenMausBotRuntimeRoutine{ID: "routine-replayed-01", BotID: mainBot.RuntimeID, Target: "bot", Name: "Reminder",
			Enabled: true, ScheduleType: "once", UpdatedAt: updatedAt}}
	service.runtime = routineRuntime
	result, err := service.CreateRoutine(context.Background(), principal, mainBot.ID, CreateOpenMausBotRoutineCommand{
		RequestID: requestID, Name: "Reminder", Prompt: "Prompt", Schedule: schedule,
	})
	if err != nil || result.ID != "routine-replayed-01" || routineRuntime.createCalls != 1 {
		t.Fatalf("elapsed once schedule did not reach receipt lookup: result=%+v calls=%d err=%v", result, routineRuntime.createCalls, err)
	}
}

func TestOpenMausBotRoutineCreateStrictlyValidatesInputBeforeRuntime(t *testing.T) {
	service, runtime, principal, mainBot, _, _ := newOpenMausBotTaskServiceForTest(t)
	routineRuntime := &openMausBotRoutineRuntimeStub{openMausBotTaskRuntimeStub: runtime}
	service.runtime = routineRuntime
	tests := []struct {
		name      string
		requestID string
		nameText  string
		prompt    string
		schedule  string
	}{
		{name: "bad request id", requestID: "not-a-uuid", nameText: "Routine", prompt: "Prompt", schedule: `{"type":"once","at":4102444800000}`},
		{name: "name too long in bytes", requestID: "123e4567-e89b-42d3-a456-426614174000", nameText: strings.Repeat("界", 107), prompt: "Prompt", schedule: `{"type":"once","at":4102444800000}`},
		{name: "prompt too long", requestID: "123e4567-e89b-42d3-a456-426614174000", nameText: "Routine", prompt: strings.Repeat("p", openMausBotRoutinePromptBytes+1), schedule: `{"type":"once","at":4102444800000}`},
		{name: "unknown schedule field", requestID: "123e4567-e89b-42d3-a456-426614174000", nameText: "Routine", prompt: "Prompt", schedule: `{"type":"once","at":4102444800000,"attachments":[]}`},
		{name: "unsupported cron schedule", requestID: "123e4567-e89b-42d3-a456-426614174000", nameText: "Routine", prompt: "Prompt", schedule: `{"type":"cron","expression":"* * * * *"}`},
		{name: "duplicate schedule property", requestID: "123e4567-e89b-42d3-a456-426614174000", nameText: "Routine", prompt: "Prompt", schedule: `{"type":"once","at":4102444800000,"at":4102444800001}`},
		{name: "invalid interval window", requestID: "123e4567-e89b-42d3-a456-426614174000", nameText: "Routine", prompt: "Prompt", schedule: `{"type":"interval","everyMinutes":60,"anchorAt":4102444800000,"window":{"start":"09:00","end":"09:30"}}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := service.CreateRoutine(context.Background(), principal, mainBot.ID, CreateOpenMausBotRoutineCommand{
				RequestID: test.requestID, Name: test.nameText, Prompt: test.prompt, Schedule: json.RawMessage(test.schedule),
			})
			if domain.CodeOf(err) != domain.CodeInvalidArgument {
				t.Fatalf("invalid routine create error = %v", err)
			}
			if routineRuntime.createCalls != 0 {
				t.Fatalf("invalid routine create reached runtime: calls=%d", routineRuntime.createCalls)
			}
		})
	}
}

func TestOpenMausBotRoutineRunNowRequiresMappedPersonalRoutineAndForwardsRevision(t *testing.T) {
	service, runtime, principal, mainBot, _, _ := newOpenMausBotTaskServiceForTest(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	const requestID = "123e4567-e89b-42d3-a456-426614174000"
	const routineID = "routine-main-01"
	const expectedUpdatedAt = int64(1765590000123)
	routineRuntime := &openMausBotRoutineRuntimeStub{openMausBotTaskRuntimeStub: runtime,
		snapshot: OpenMausBotRuntimeRoutineSnapshot{BotID: mainBot.RuntimeID, Routines: []OpenMausBotRuntimeRoutine{{
			ID: routineID, BotID: mainBot.RuntimeID, Target: "bot", Name: "Routine", Enabled: true,
			ScheduleType: "daily", UpdatedAt: expectedUpdatedAt,
		}}},
		runResult: OpenMausBotRuntimeRoutineRun{ID: "run-main-01", RoutineID: routineID, BotID: mainBot.RuntimeID,
			Status: "queued", ScheduledAt: now.UnixMilli()}}
	service.runtime = routineRuntime
	result, err := service.RunRoutineNow(context.Background(), principal, mainBot.ID, routineID, requestID, expectedUpdatedAt)
	if err != nil || result.BotID != mainBot.ID || result.RoutineID != routineID || result.Run.ID != "run-main-01" ||
		result.Run.Status != "queued" || result.Run.ScheduledAt.IsZero() || routineRuntime.runCalls != 1 ||
		routineRuntime.runOwnerID != principal.UserID || routineRuntime.runBotID != mainBot.RuntimeID ||
		routineRuntime.runRoutineID != routineID || routineRuntime.runRequestID != requestID ||
		routineRuntime.runExpectedUpdatedAt != expectedUpdatedAt {
		t.Fatalf("routine manual run = %+v runtime=%+v err=%v", result, routineRuntime, err)
	}

	routineRuntime.snapshot.Routines[0].Target = "room-goal"
	if _, err := service.RunRoutineNow(context.Background(), principal, mainBot.ID, routineID, requestID, expectedUpdatedAt); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("non-personal routine run error = %v", err)
	}
	if routineRuntime.runCalls != 1 {
		t.Fatalf("non-personal routine reached runtime: calls=%d", routineRuntime.runCalls)
	}
}

func TestOpenMausBotRoutineWritesFailClosedWithoutManagedRuntimeMethods(t *testing.T) {
	service, runtime, principal, mainBot, _, _ := newOpenMausBotTaskServiceForTest(t)
	service.runtime = runtime
	if _, err := service.CreateRoutine(context.Background(), principal, mainBot.ID, CreateOpenMausBotRoutineCommand{
		RequestID: "123e4567-e89b-42d3-a456-426614174000", Name: "Routine", Prompt: "Prompt",
		Schedule: json.RawMessage(`{"type":"once","at":4102444800000}`),
	}); domain.CodeOf(err) != domain.CodeHostNotReady {
		t.Fatalf("missing routine writer error = %v", err)
	}
}

func TestOpenMausBotRoutineWritesKeepUnknownResultsUnconfirmed(t *testing.T) {
	service, runtime, principal, mainBot, _, _ := newOpenMausBotTaskServiceForTest(t)
	const requestID = "123e4567-e89b-42d3-a456-426614174000"
	const routineID = "routine-main-01"
	updatedAt := time.Now().UTC().UnixMilli()
	routineRuntime := &openMausBotRoutineRuntimeStub{openMausBotTaskRuntimeStub: runtime,
		createErr: errors.New("upstream response included private details"),
		snapshot: OpenMausBotRuntimeRoutineSnapshot{BotID: mainBot.RuntimeID, Routines: []OpenMausBotRuntimeRoutine{{
			ID: routineID, BotID: mainBot.RuntimeID, Target: "bot", Name: "Routine", Enabled: true, ScheduleType: "daily", UpdatedAt: updatedAt,
		}}},
		runErr: errors.New("upstream response included private details"),
	}
	service.runtime = routineRuntime

	_, err := service.CreateRoutine(context.Background(), principal, mainBot.ID, CreateOpenMausBotRoutineCommand{
		RequestID: requestID, Name: "Routine", Prompt: "Prompt", Schedule: json.RawMessage(`{"type":"daily","time":"09:00"}`),
	})
	if domain.CodeOf(err) != domain.CodeHostNotReady || strings.Contains(err.Error(), "private details") {
		t.Fatalf("unknown routine create result was not kept unconfirmed and private: %v", err)
	}
	_, err = service.RunRoutineNow(context.Background(), principal, mainBot.ID, routineID, requestID, updatedAt)
	if domain.CodeOf(err) != domain.CodeHostNotReady || strings.Contains(err.Error(), "private details") {
		t.Fatalf("unknown manual run result was not kept unconfirmed and private: %v", err)
	}
}

func routineInt64Pointer(value int64) *int64 { return &value }

var _ OpenMausBotRoutineRuntime = (*openMausBotRoutineRuntimeStub)(nil)
