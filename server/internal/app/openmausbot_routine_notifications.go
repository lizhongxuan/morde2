package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"morde/server/internal/domain"
	"morde/server/internal/domain/notification"
)

const (
	openMausBotRoutineNotificationBatch  = 10
	openMausBotRoutineNotificationPoll   = 15 * time.Second
	openMausBotRoutineNotificationLease  = 2 * time.Minute
	openMausBotRoutineNotificationRescan = time.Minute
	openMausBotRoutineNotificationRetry  = 20 * time.Second
)

type OpenMausBotRoutineNotificationTarget struct {
	OwnerID   string
	BotID     string
	RuntimeID string
	Lease     int64
}

// OpenMausBotRoutineNotificationStore owns the durable scan lease and outbox.
// Routine payloads are never copied into notification storage.
type OpenMausBotRoutineNotificationStore interface {
	ClaimOpenMausBotRoutineNotificationScans(context.Context, string, time.Duration, int) ([]OpenMausBotRoutineNotificationTarget, error)
	CompleteOpenMausBotRoutineNotificationScan(context.Context, OpenMausBotRoutineNotificationTarget, string, time.Duration) error
	EnqueueOpenMausBotRoutineNotification(context.Context, string, string, string, notification.Kind) error
}

type OpenMausBotRoutineNotificationRuntime interface {
	ResumeRegisteredRoutines(context.Context, string, string) (bool, error)
	ListOpenMausBotRoutineSnapshotIfRunning(context.Context, string, string) (OpenMausBotRuntimeRoutineSnapshot, bool, error)
}

type OpenMausBotRoutineNotificationReconciler struct {
	store     OpenMausBotRoutineNotificationStore
	runtime   OpenMausBotRoutineNotificationRuntime
	workerID  string
	sweepMu   sync.Mutex
	nextSweep time.Time
}

func NewOpenMausBotRoutineNotificationReconciler(store OpenMausBotRoutineNotificationStore,
	runtime OpenMausBotRoutineNotificationRuntime, workerID string) (*OpenMausBotRoutineNotificationReconciler, error) {
	if store == nil || runtime == nil || boundedOpenMausBotTaskID(workerID, 128) == "" {
		return nil, errors.New("OpenMausBot routine notification dependencies are invalid")
	}
	return &OpenMausBotRoutineNotificationReconciler{store: store, runtime: runtime, workerID: workerID}, nil
}

// ProcessPending reconciles a small, leased set of Bot snapshots. A durable
// per-Bot rescan schedule keeps the work bounded and prevents starvation across
// worker restarts. The source-event unique key makes repeated snapshots safe.
func (s *OpenMausBotRoutineNotificationReconciler) ProcessPending(ctx context.Context, _ int32) (int, error) {
	if ctx == nil {
		return 0, errors.New("OpenMausBot routine notification context is required")
	}
	s.sweepMu.Lock()
	if time.Now().Before(s.nextSweep) {
		s.sweepMu.Unlock()
		return 0, nil
	}
	s.nextSweep = time.Now().Add(openMausBotRoutineNotificationPoll)
	s.sweepMu.Unlock()
	targets, err := s.store.ClaimOpenMausBotRoutineNotificationScans(ctx, s.workerID,
		openMausBotRoutineNotificationLease, openMausBotRoutineNotificationBatch)
	if err != nil {
		return 0, fmt.Errorf("claim OpenMausBot routine notification scans: %w", err)
	}
	var firstErr error
	for _, target := range targets {
		if err := s.reconcileBot(ctx, target); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			if completeErr := s.store.CompleteOpenMausBotRoutineNotificationScan(ctx, target, s.workerID,
				openMausBotRoutineNotificationRetry); completeErr != nil {
				firstErr = errors.Join(firstErr, fmt.Errorf("release failed OpenMausBot routine notification scan: %w", completeErr))
			}
			continue
		}
		if err := s.store.CompleteOpenMausBotRoutineNotificationScan(ctx, target, s.workerID,
			openMausBotRoutineNotificationRescan); err != nil {
			firstErr = errors.Join(firstErr, fmt.Errorf("complete OpenMausBot routine notification scan: %w", err))
		}
	}
	return 0, firstErr
}

func (s *OpenMausBotRoutineNotificationReconciler) reconcileBot(ctx context.Context, target OpenMausBotRoutineNotificationTarget) error {
	if !domain.ValidUserID(target.OwnerID) || !domain.ValidBotProfileID(target.BotID) ||
		!domain.ValidBotProfileID(target.RuntimeID) || target.Lease < 1 {
		return errors.New("OpenMausBot routine notification scan identity is invalid")
	}
	snapshot, running, err := s.runtime.ListOpenMausBotRoutineSnapshotIfRunning(ctx, target.OwnerID, target.RuntimeID)
	if err != nil {
		return fmt.Errorf("read OpenMausBot routine notification snapshot: %w", err)
	}
	if !running {
		resumed, err := s.runtime.ResumeRegisteredRoutines(ctx, target.OwnerID, target.RuntimeID)
		if err != nil || !resumed {
			return err
		}
		snapshot, running, err = s.runtime.ListOpenMausBotRoutineSnapshotIfRunning(ctx, target.OwnerID, target.RuntimeID)
		if err != nil || !running {
			return errors.New("registered routine snapshot unavailable after restart")
		}
	}
	if snapshot.BotID != target.RuntimeID {
		return errors.New("OpenMausBot routine notification snapshot Bot identity changed")
	}
	routineIDs := make(map[string]struct{}, len(snapshot.Routines))
	for _, routine := range snapshot.Routines {
		if routine.BotID != target.RuntimeID || routine.Target != "bot" || !validOpenMausBotRoutineID(routine.ID) {
			return errors.New("OpenMausBot routine notification snapshot contains an invalid routine")
		}
		if _, duplicate := routineIDs[routine.ID]; duplicate {
			return errors.New("OpenMausBot routine notification snapshot contains a duplicate routine")
		}
		routineIDs[routine.ID] = struct{}{}
	}
	seenRuns := make(map[string]struct{}, len(snapshot.Runs))
	type pendingNotification struct {
		runID string
		kind  notification.Kind
	}
	pending := make([]pendingNotification, 0)
	for _, run := range snapshot.Runs {
		if run.BotID != target.RuntimeID {
			continue
		}
		if _, found := routineIDs[run.RoutineID]; !found {
			continue
		}
		if !validOpenMausBotRoutineID(run.ID) || !validOpenMausBotRoutineTimestamp(run.ScheduledAt) ||
			!validOpenMausBotRoutineOptionalTimestamp(run.StartedAt) || !validOpenMausBotRoutineOptionalTimestamp(run.FinishedAt) {
			return errors.New("OpenMausBot routine notification snapshot contains an invalid run")
		}
		if _, duplicate := seenRuns[run.ID]; duplicate {
			return errors.New("OpenMausBot routine notification snapshot contains a duplicate run")
		}
		seenRuns[run.ID] = struct{}{}
		kind := routineRunNotificationKind(run.Status)
		if kind == "" || run.FinishedAt == nil {
			continue
		}
		pending = append(pending, pendingNotification{runID: run.ID, kind: kind})
	}
	for _, item := range pending {
		if err := s.store.EnqueueOpenMausBotRoutineNotification(ctx, target.OwnerID, target.BotID, item.runID, item.kind); err != nil {
			return fmt.Errorf("enqueue OpenMausBot routine notification: %w", err)
		}
	}
	return nil
}

func routineRunNotificationKind(status string) notification.Kind {
	switch status {
	case "completed":
		return notification.KindRoutineRunCompleted
	case "failed":
		return notification.KindRoutineRunFailed
	default:
		return ""
	}
}
