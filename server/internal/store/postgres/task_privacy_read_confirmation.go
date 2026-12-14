package postgres

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"morde/server/internal/domain"
	"morde/server/internal/domain/project"
)

type taskPrivacyReadTarget struct {
	id             string
	ownerID        string
	projectID      string
	initiatorID    string
	conversationID string
}

// confirmTaskConversationPrivacyReads is the final read fence for Task
// projections. The content snapshot is loaded first; this short transaction
// then shares each conversation row with readers so a concurrent privacy
// revocation either precedes this check and is observed, or follows the
// completed read. Project locks are acquired before conversation locks to
// match membership-revocation lock order.
func (s *Store) confirmTaskConversationPrivacyReads(ctx context.Context, actorID string, taskIDs []string) (map[string]string, error) {
	if s == nil || ctx == nil || !domain.ValidUserID(actorID) {
		return nil, domain.InvalidArgument("task_privacy_read", "Task privacy read identity is invalid")
	}
	uniqueIDs := make([]string, 0, len(taskIDs))
	seenIDs := make(map[string]struct{}, len(taskIDs))
	for _, id := range taskIDs {
		if !domain.ValidTaskID(id) {
			return nil, domain.InvalidArgument("task_privacy_read", "Task privacy read identity is invalid")
		}
		if _, exists := seenIDs[id]; exists {
			continue
		}
		seenIDs[id] = struct{}{}
		uniqueIDs = append(uniqueIDs, id)
	}
	if len(uniqueIDs) == 0 {
		return map[string]string{}, nil
	}
	sort.Strings(uniqueIDs)
	// Two tasks may finish in the same conversation concurrently. NOWAIT
	// prevents a lock inversion, but a short collision must not strand a
	// completed execution. Roll back before waiting, then revalidate ownership,
	// project membership and privacy together. Never retry a write or commit.
	for delay := 5 * time.Millisecond; ; delay *= 2 {
		blocked, err := s.confirmTaskPrivacyOnce(ctx, actorID, uniqueIDs)
		var busy *taskPrivacyLockError
		if !errors.As(err, &busy) {
			return blocked, err
		}
		if delay > 80*time.Millisecond {
			conflict := domain.NewError(domain.CodeConflict, "task conversation is being updated")
			conflict.Err = busy.cause
			return nil, conflict
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
}

type taskPrivacyLockError struct{ cause error }

func (e *taskPrivacyLockError) Error() string { return "task conversation lock busy" }
func (e *taskPrivacyLockError) Unwrap() error { return e.cause }

// pgx can report a failed NOWAIT lock either at Query or while reading rows.
func taskPrivacyLockFailure(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "55P03" {
		return &taskPrivacyLockError{cause: err}
	}
	return fmt.Errorf("lock Task privacy read conversations: %w", err)
}

func (s *Store) confirmTaskPrivacyOnce(ctx context.Context, actorID string, uniqueIDs []string) (map[string]string, error) {
	blocked := make(map[string]string)
	err := s.WithTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id,owner_id,COALESCE(project_id,''),initiator_id,conversation_id
FROM tasks WHERE id=ANY($1::text[]) ORDER BY owner_id,project_id,conversation_id,id`, uniqueIDs)
		if err != nil {
			return fmt.Errorf("load Task privacy read targets: %w", err)
		}
		targets := make([]taskPrivacyReadTarget, 0, len(uniqueIDs))
		for rows.Next() {
			var target taskPrivacyReadTarget
			if err := rows.Scan(&target.id, &target.ownerID, &target.projectID, &target.initiatorID, &target.conversationID); err != nil {
				rows.Close()
				return fmt.Errorf("scan Task privacy read target: %w", err)
			}
			targets = append(targets, target)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate Task privacy read targets: %w", err)
		}
		rows.Close()
		if len(targets) != len(uniqueIDs) {
			return missingTaskError()
		}
		projects := make(map[string]struct{})
		for _, target := range targets {
			ownerID, err := taskOwnerIDForActor(ctx, tx, target.id, actorID, false, false)
			if err != nil {
				return err
			}
			if ownerID != target.ownerID {
				return missingTaskError()
			}
			if target.projectID != "" {
				projects[target.projectID] = struct{}{}
			}
		}
		projectIDs := make([]string, 0, len(projects))
		for id := range projects {
			projectIDs = append(projectIDs, id)
		}
		sort.Strings(projectIDs)
		for _, projectID := range projectIDs {
			if _, _, err := lockProjectForActorInTx(ctx, tx, actorID, projectID, project.RoleViewer, false); err != nil {
				return err
			}
		}
		owners, conversations := make([]string, 0, len(targets)), make([]string, 0, len(targets))
		targetConversationKeys := make(map[string]struct{}, len(targets))
		for _, target := range targets {
			key := target.ownerID + "\x00" + target.conversationID
			if _, exists := targetConversationKeys[key]; exists {
				continue
			}
			targetConversationKeys[key] = struct{}{}
			owners = append(owners, target.ownerID)
			conversations = append(conversations, target.conversationID)
		}
		rows, err = tx.Query(ctx, `SELECT c.owner_id,c.id FROM conversations c
JOIN unnest($1::text[],$2::text[]) requested(owner_id,conversation_id)
  ON requested.owner_id=c.owner_id AND requested.conversation_id=c.id
ORDER BY c.owner_id,c.id FOR SHARE OF c NOWAIT`, owners, conversations)
		if err != nil {
			return taskPrivacyLockFailure(err)
		}
		locked := make(map[string]struct{}, len(targetConversationKeys))
		for rows.Next() {
			var ownerID, conversationID string
			if err := rows.Scan(&ownerID, &conversationID); err != nil {
				rows.Close()
				return fmt.Errorf("scan locked Task privacy conversation: %w", err)
			}
			locked[ownerID+"\x00"+conversationID] = struct{}{}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return taskPrivacyLockFailure(err)
		}
		rows.Close()
		if len(locked) != len(targetConversationKeys) {
			return domain.NewError(domain.CodeConflict, "task conversation is unavailable")
		}
		for _, target := range targets {
			reason, err := taskConversationDeliveryBlockedReason(ctx, tx, target.id, target.ownerID)
			if err != nil {
				return fmt.Errorf("confirm Task privacy read: %w", err)
			}
			if reason == "" {
				continue
			}
			_, err = markTaskConversationDeliveryBlockedInTx(ctx, tx, target.id, target.ownerID)
			if err != nil {
				return err
			}
			blocked[target.id] = reason
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return blocked, nil
}
