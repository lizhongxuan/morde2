package postgres

import (
	"context"
	"fmt"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/notification"
)

func (s *Store) ClaimOpenMausBotRoutineNotificationScans(ctx context.Context, workerID string, lease time.Duration,
	limit int) ([]app.OpenMausBotRoutineNotificationTarget, error) {
	if !validRoutineNotificationWorkerID(workerID) || lease <= 0 || lease > 5*time.Minute || limit < 1 || limit > 100 {
		return nil, domain.InvalidArgument("scan", "OpenMausBot routine scan request is invalid")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin OpenMausBot routine notification scan claim: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO openmausbot_routine_notification_scans(owner_id,bot_id)
SELECT owner_id,bot_id FROM openmausbot_bot_mappings WHERE state='active' AND scope_key=''
ON CONFLICT (bot_id) DO NOTHING`); err != nil {
		return nil, fmt.Errorf("seed OpenMausBot routine notification scans: %w", err)
	}
	rows, err := tx.Query(ctx, `WITH due AS (
  SELECT scan.bot_id
  FROM openmausbot_routine_notification_scans scan
  JOIN openmausbot_bot_mappings mapping ON mapping.bot_id=scan.bot_id AND mapping.owner_id=scan.owner_id
  JOIN users u ON u.id=scan.owner_id AND u.status='approved'
  WHERE mapping.state='active' AND mapping.scope_key='' AND scan.next_scan_at<=clock_timestamp()
    AND (scan.claim_expires_at IS NULL OR scan.claim_expires_at<=clock_timestamp())
  ORDER BY scan.next_scan_at,scan.bot_id
  LIMIT $2 FOR UPDATE OF scan SKIP LOCKED
)
UPDATE openmausbot_routine_notification_scans scan
SET claim_owner=$1,claim_version=scan.claim_version+1,
  claim_expires_at=clock_timestamp()+$3::double precision * interval '1 second'
FROM due,openmausbot_bot_mappings mapping
WHERE scan.bot_id=due.bot_id AND mapping.bot_id=scan.bot_id AND mapping.owner_id=scan.owner_id AND mapping.state='active' AND mapping.scope_key=''
RETURNING mapping.owner_id,mapping.bot_id,mapping.upstream_bot_id,scan.claim_version`,
		workerID, limit, lease.Seconds())
	if err != nil {
		return nil, fmt.Errorf("claim due OpenMausBot routine notification scans: %w", err)
	}
	targets := make([]app.OpenMausBotRoutineNotificationTarget, 0, limit)
	for rows.Next() {
		var target app.OpenMausBotRoutineNotificationTarget
		if err := rows.Scan(&target.OwnerID, &target.BotID, &target.RuntimeID, &target.Lease); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan claimed OpenMausBot routine notification target: %w", err)
		}
		targets = append(targets, target)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterate claimed OpenMausBot routine notification targets: %w", err)
	}
	rows.Close()
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit OpenMausBot routine notification scan claim: %w", err)
	}
	return targets, nil
}

func (s *Store) CompleteOpenMausBotRoutineNotificationScan(ctx context.Context, target app.OpenMausBotRoutineNotificationTarget,
	workerID string, retryAfter time.Duration) error {
	if !domain.ValidUserID(target.OwnerID) || !domain.ValidBotProfileID(target.BotID) || !validRoutineNotificationWorkerID(workerID) ||
		target.Lease < 1 || retryAfter <= 0 || retryAfter > 24*time.Hour {
		return domain.InvalidArgument("scan", "OpenMausBot routine scan completion is invalid")
	}
	result, err := s.pool.Exec(ctx, `UPDATE openmausbot_routine_notification_scans
SET next_scan_at=clock_timestamp()+$5::double precision * interval '1 second',claim_owner=NULL,claim_expires_at=NULL
WHERE owner_id=$1 AND bot_id=$2 AND claim_owner=$3 AND claim_version=$4`,
		target.OwnerID, target.BotID, workerID, target.Lease, retryAfter.Seconds())
	if err != nil {
		return fmt.Errorf("complete OpenMausBot routine notification scan: %w", err)
	}
	if result.RowsAffected() != 1 {
		return domain.NewError(domain.CodeConflict, "OpenMausBot routine scan lease is stale")
	}
	return nil
}

func (s *Store) EnqueueOpenMausBotRoutineNotification(ctx context.Context, ownerID, botID, runID string, kind notification.Kind) error {
	if !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) || !validRoutineNotificationSourceID(runID) ||
		(kind != notification.KindRoutineRunCompleted && kind != notification.KindRoutineRunFailed) {
		return domain.InvalidArgument("notification", "OpenMausBot routine notification identity is invalid")
	}
	sourceID := botID + "_" + runID
	if !validRoutineNotificationSourceID(sourceID) {
		return domain.InvalidArgument("notification", "OpenMausBot routine notification identity is invalid")
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO notification_source_events
(source_kind,source_id,source_version,event_kind,recipient_id)
VALUES ($1,$2,1,$3,$4) ON CONFLICT DO NOTHING`, notification.SourceRoutineRun, sourceID, string(kind), ownerID)
	if err != nil {
		return fmt.Errorf("enqueue OpenMausBot routine notification: %w", err)
	}
	return nil
}

func validRoutineNotificationWorkerID(value string) bool {
	return validRoutineNotificationSourceID(value) && len(value) <= 128
}

func validRoutineNotificationSourceID(value string) bool {
	if len(value) < 1 || len(value) > 128 {
		return false
	}
	for i := range value {
		char := value[i]
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') &&
			(char < '0' || char > '9') && char != '_' && char != '-' {
			return false
		}
	}
	return true
}
