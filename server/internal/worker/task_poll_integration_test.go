package worker

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"morde/server/internal/app"
)

// GetTask uses NOWAIT for the privacy check. A commit can briefly own that
// row while a test polls. Never retry a write, authorization error or worker
// failure, and retain the last lock error if contention persists.
func pollTaskDetails(ctx context.Context, store interface {
	GetTask(context.Context, string, string) (app.TaskDetails, error)
}, taskID, ownerID string) (app.TaskDetails, error) {
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for {
		details, err := store.GetTask(readCtx, taskID, ownerID)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
			return details, err
		}
		select {
		case <-readCtx.Done():
			return app.TaskDetails{}, errors.Join(readCtx.Err(), err)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

type taskPollReader struct {
	calls int
	err   error
}

func (r *taskPollReader) GetTask(context.Context, string, string) (app.TaskDetails, error) {
	r.calls++
	if r.calls == 1 {
		return app.TaskDetails{}, r.err
	}
	return app.TaskDetails{}, nil
}

func TestTaskPollRetriesOnlyLockContention(t *testing.T) {
	lock := fmt.Errorf("poll task: %w", &pgconn.PgError{Code: "55P03"})
	reader := &taskPollReader{err: lock}
	if _, err := pollTaskDetails(t.Context(), reader, "task", "owner"); err != nil || reader.calls != 2 {
		t.Fatalf("lock retry: calls=%d err=%v", reader.calls, err)
	}
	denied := &pgconn.PgError{Code: "42501"}
	reader = &taskPollReader{err: denied}
	if _, err := pollTaskDetails(t.Context(), reader, "task", "owner"); !errors.Is(err, denied) || reader.calls != 1 {
		t.Fatalf("authorization failure: calls=%d err=%v", reader.calls, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	reader = &taskPollReader{err: lock}
	if _, err := pollTaskDetails(ctx, reader, "task", "owner"); !errors.Is(err, context.Canceled) || !errors.Is(err, lock) || reader.calls != 1 {
		t.Fatalf("cancelled retry: calls=%d err=%v", reader.calls, err)
	}
}
