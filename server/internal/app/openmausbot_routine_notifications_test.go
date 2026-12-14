package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"morde/server/internal/domain/notification"
)

type routineNotificationStoreFake struct {
	targets     []OpenMausBotRoutineNotificationTarget
	claimedBy   string
	lease       time.Duration
	limit       int
	completions []struct {
		target     OpenMausBotRoutineNotificationTarget
		workerID   string
		retryAfter time.Duration
	}
	events []struct {
		ownerID string
		botID   string
		runID   string
		kind    notification.Kind
	}
	claimErr    error
	completeErr error
	enqueueErr  error
}

func (s *routineNotificationStoreFake) ClaimOpenMausBotRoutineNotificationScans(_ context.Context, workerID string,
	lease time.Duration, limit int) ([]OpenMausBotRoutineNotificationTarget, error) {
	s.claimedBy, s.lease, s.limit = workerID, lease, limit
	return append([]OpenMausBotRoutineNotificationTarget(nil), s.targets...), s.claimErr
}

func (s *routineNotificationStoreFake) CompleteOpenMausBotRoutineNotificationScan(_ context.Context,
	target OpenMausBotRoutineNotificationTarget, workerID string, retryAfter time.Duration) error {
	s.completions = append(s.completions, struct {
		target     OpenMausBotRoutineNotificationTarget
		workerID   string
		retryAfter time.Duration
	}{target: target, workerID: workerID, retryAfter: retryAfter})
	return s.completeErr
}

func (s *routineNotificationStoreFake) EnqueueOpenMausBotRoutineNotification(_ context.Context, ownerID, botID, runID string,
	kind notification.Kind) error {
	s.events = append(s.events, struct {
		ownerID string
		botID   string
		runID   string
		kind    notification.Kind
	}{ownerID: ownerID, botID: botID, runID: runID, kind: kind})
	return s.enqueueErr
}

type routineNotificationRuntimeFake struct {
	snapshot   OpenMausBotRuntimeRoutineSnapshot
	err        error
	ownerID    string
	botID      string
	notRunning bool
}

func (*routineNotificationRuntimeFake) ResumeRegisteredRoutines(context.Context, string, string) (bool, error) {
	return false, nil
}

func (r *routineNotificationRuntimeFake) ListOpenMausBotRoutineSnapshotIfRunning(_ context.Context, ownerID, botID string) (OpenMausBotRuntimeRoutineSnapshot, bool, error) {
	r.ownerID, r.botID = ownerID, botID
	return r.snapshot, !r.notRunning, r.err
}

func TestOpenMausBotRoutineNotificationReconcilerEnqueuesOnlyFinishedRuns(t *testing.T) {
	finished := time.Now().UnixMilli()
	botID := "bot_00000000000000000000000000000001"
	routineID := "12345678-1234-4234-8234-123456789abc"
	runtime := &routineNotificationRuntimeFake{snapshot: OpenMausBotRuntimeRoutineSnapshot{
		BotID:    botID,
		Routines: []OpenMausBotRuntimeRoutine{{ID: routineID, BotID: botID, Target: "bot"}},
		Runs: []OpenMausBotRuntimeRoutineRun{
			{ID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", RoutineID: routineID, BotID: botID, Status: "completed", ScheduledAt: finished, FinishedAt: &finished},
			{ID: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", RoutineID: routineID, BotID: botID, Status: "failed", ScheduledAt: finished, FinishedAt: &finished},
			{ID: "cccccccc-cccc-4ccc-8ccc-cccccccccccc", RoutineID: routineID, BotID: botID, Status: "running", ScheduledAt: finished},
			{ID: "dddddddd-dddd-4ddd-8ddd-dddddddddddd", RoutineID: routineID, BotID: botID, Status: "missed", ScheduledAt: finished, FinishedAt: &finished},
			{ID: "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee", RoutineID: routineID, BotID: "bot_00000000000000000000000000000002", Status: "completed", ScheduledAt: finished, FinishedAt: &finished},
		},
	}}
	store := &routineNotificationStoreFake{targets: []OpenMausBotRoutineNotificationTarget{{
		OwnerID: "u1234567", BotID: botID, RuntimeID: botID, Lease: 4,
	}}}
	reconciler, err := NewOpenMausBotRoutineNotificationReconciler(store, runtime, "worker-routines")
	if err != nil {
		t.Fatal(err)
	}
	processed, err := reconciler.ProcessPending(context.Background(), 100)
	if err != nil || processed != 0 || store.claimedBy != "worker-routines" || store.limit != openMausBotRoutineNotificationBatch ||
		store.lease != openMausBotRoutineNotificationLease || runtime.ownerID != "u1234567" || runtime.botID != botID {
		t.Fatalf("ProcessPending()=%d err=%v claim=%#v runtime=%#v", processed, err, store, runtime)
	}
	if len(store.events) != 2 || store.events[0].ownerID != "u1234567" || store.events[0].botID != botID ||
		store.events[0].kind != notification.KindRoutineRunCompleted || store.events[1].kind != notification.KindRoutineRunFailed ||
		len(store.completions) != 1 || store.completions[0].retryAfter != openMausBotRoutineNotificationRescan {
		t.Fatalf("routine reconciliation events=%#v completions=%#v", store.events, store.completions)
	}
}

func TestOpenMausBotRoutineNotificationReconcilerRetriesUnavailableSnapshot(t *testing.T) {
	wantErr := errors.New("runtime unavailable")
	botID := "bot_00000000000000000000000000000001"
	store := &routineNotificationStoreFake{targets: []OpenMausBotRoutineNotificationTarget{{
		OwnerID: "u1234567", BotID: botID, RuntimeID: botID, Lease: 2,
	}}}
	runtime := &routineNotificationRuntimeFake{err: wantErr}
	reconciler, err := NewOpenMausBotRoutineNotificationReconciler(store, runtime, "worker-routines")
	if err != nil {
		t.Fatal(err)
	}
	_, err = reconciler.ProcessPending(context.Background(), 10)
	if !errors.Is(err, wantErr) || len(store.events) != 0 || len(store.completions) != 1 ||
		store.completions[0].retryAfter != openMausBotRoutineNotificationRetry {
		t.Fatalf("ProcessPending() error=%v events=%#v completions=%#v", err, store.events, store.completions)
	}
}

func TestOpenMausBotRoutineNotificationReconcilerDoesNotStartUnloadedRuntime(t *testing.T) {
	botID := "bot_00000000000000000000000000000001"
	store := &routineNotificationStoreFake{targets: []OpenMausBotRoutineNotificationTarget{{
		OwnerID: "u1234567", BotID: botID, RuntimeID: botID, Lease: 3,
	}}}
	runtime := &routineNotificationRuntimeFake{notRunning: true}
	reconciler, err := NewOpenMausBotRoutineNotificationReconciler(store, runtime, "worker-routines")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.ProcessPending(context.Background(), 10); err != nil || len(store.events) != 0 ||
		len(store.completions) != 1 || store.completions[0].retryAfter != openMausBotRoutineNotificationRescan {
		t.Fatalf("unloaded runtime scan error=%v events=%#v completions=%#v", err, store.events, store.completions)
	}
}

func TestOpenMausBotRoutineNotificationReconcilerRejectsAmbiguousSnapshot(t *testing.T) {
	finished := time.Now().UnixMilli()
	botID := "bot_00000000000000000000000000000001"
	routineID := "12345678-1234-4234-8234-123456789abc"
	store := &routineNotificationStoreFake{targets: []OpenMausBotRoutineNotificationTarget{{
		OwnerID: "u1234567", BotID: botID, RuntimeID: botID, Lease: 1,
	}}}
	runtime := &routineNotificationRuntimeFake{snapshot: OpenMausBotRuntimeRoutineSnapshot{
		BotID:    botID,
		Routines: []OpenMausBotRuntimeRoutine{{ID: routineID, BotID: botID, Target: "bot"}},
		Runs: []OpenMausBotRuntimeRoutineRun{
			{ID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", RoutineID: routineID, BotID: botID, Status: "completed", ScheduledAt: finished, FinishedAt: &finished},
			{ID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", RoutineID: routineID, BotID: botID, Status: "failed", ScheduledAt: finished, FinishedAt: &finished},
		},
	}}
	reconciler, err := NewOpenMausBotRoutineNotificationReconciler(store, runtime, "worker-routines")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.ProcessPending(context.Background(), 10); err == nil || len(store.events) != 0 ||
		len(store.completions) != 1 || store.completions[0].retryAfter != openMausBotRoutineNotificationRetry {
		t.Fatalf("ambiguous snapshot error=%v events=%#v completions=%#v", err, store.events, store.completions)
	}
}
