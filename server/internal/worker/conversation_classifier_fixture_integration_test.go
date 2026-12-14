package worker

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"morde/server/internal/app"
)

// These synthetic classifiers emit the v1 direct New decision. Model a
// pending, never-claimed v1 receipt, as in the PostgreSQL dispatch fixture.
// Never change an active lease or a main Agent tool handoff.
func prepareClassifierReceipt(t *testing.T, ctx context.Context, pool *pgxpool.Pool, messageID string) {
	t.Helper()
	tag, err := pool.Exec(ctx, `UPDATE conversation_message_routes
SET execution_version=1, main_agent_tools_enabled=false
WHERE message_id=$1 AND state='pending' AND lease_version=0 AND NOT main_agent_dispatch_closed`, messageID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("prepare pending classifier receipt: updated=%d err=%v", tag.RowsAffected(), err)
	}
}

// The asynchronous worker must not claim the message between acceptance
// and fixture setup. Result reviews still use the unmodified store protocol.
type classifierFixtureQueue struct {
	app.ConversationRouteQueue
	mu sync.Mutex
}

func (q *classifierFixtureQueue) ClaimConversationRoute(ctx context.Context, worker string, lease time.Duration) (app.ConversationRouteClaim, bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.ConversationRouteQueue.ClaimConversationRoute(ctx, worker, lease)
}

func (q *classifierFixtureQueue) holdClaims() func() {
	q.mu.Lock()
	return sync.OnceFunc(q.mu.Unlock)
}
