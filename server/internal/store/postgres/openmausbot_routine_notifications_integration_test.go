package postgres

import (
	"context"
	"crypto/sha256"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/notification"
)

func TestPostgresOpenMausBotRoutineNotificationScansAreLeasedAndRunNoticesDeduplicate(t *testing.T) {
	ctx := context.Background()
	store, _ := newTemporaryStore(t)
	owner := createTestUser(t, store, 4, 20_000, 40_000)
	const botID = "bot_0123456789abcdef0123456789abcdef"
	botHash := sha256.Sum256([]byte("synthetic routine notification Bot"))
	if _, _, err := store.ReserveOpenMausBot(ctx, owner.ID, botID, "routine-notice-bot-01", botHash[:], "Routine Bot", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetOpenMausBotState(ctx, owner.ID, botID, app.OpenMausBotActive); err != nil {
		t.Fatal(err)
	}

	claimed, err := store.ClaimOpenMausBotRoutineNotificationScans(ctx, "routine-worker-a", 2*time.Minute, 10)
	if err != nil || len(claimed) != 1 || claimed[0].OwnerID != owner.ID || claimed[0].BotID != botID || claimed[0].RuntimeID != botID || claimed[0].Lease != 1 {
		t.Fatalf("first scan claim = %#v, %v", claimed, err)
	}
	if duplicate, err := store.ClaimOpenMausBotRoutineNotificationScans(ctx, "routine-worker-b", 2*time.Minute, 10); err != nil || len(duplicate) != 0 {
		t.Fatalf("concurrent scan claim = %#v, %v; want none while lease is held", duplicate, err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE openmausbot_routine_notification_scans
SET claim_expires_at=clock_timestamp()-interval '1 second' WHERE bot_id=$1`, botID); err != nil {
		t.Fatal(err)
	}
	reclaimed, err := store.ClaimOpenMausBotRoutineNotificationScans(ctx, "routine-worker-b", 2*time.Minute, 10)
	if err != nil || len(reclaimed) != 1 || reclaimed[0].Lease != 2 {
		t.Fatalf("reclaimed scan = %#v, %v", reclaimed, err)
	}
	if err := store.CompleteOpenMausBotRoutineNotificationScan(ctx, claimed[0], "routine-worker-a", time.Minute); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("stale worker completion = %v, want conflict", err)
	}
	if err := store.CompleteOpenMausBotRoutineNotificationScan(ctx, reclaimed[0], "routine-worker-b", time.Minute); err != nil {
		t.Fatalf("complete current scan = %v", err)
	}

	const runID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	if err := store.EnqueueOpenMausBotRoutineNotification(ctx, owner.ID, botID, runID, notification.KindRoutineRunCompleted); err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueOpenMausBotRoutineNotification(ctx, owner.ID, botID, runID, notification.KindRoutineRunFailed); err != nil {
		t.Fatal(err)
	}
	var eventCount int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM notification_source_events
WHERE recipient_id=$1 AND source_kind=$2 AND source_id=$3`, owner.ID, notification.SourceRoutineRun, botID+"_"+runID).Scan(&eventCount); err != nil || eventCount != 1 {
		t.Fatalf("durable routine source event count=%d err=%v; want one", eventCount, err)
	}
	service, err := app.NewNotificationService(store)
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := service.ProcessPending(ctx, 10); err != nil || processed != 1 {
		t.Fatalf("process routine notification = %d, %v; want one", processed, err)
	}
	page, err := store.ListNotifications(ctx, owner.ID, false, app.PageRequest{Limit: 10})
	if err != nil || len(page.Items) != 1 || page.Items[0].Kind != notification.KindRoutineRunCompleted ||
		page.Items[0].Summary != "Bot 计划已完成" || page.Items[0].SourceID != botID+"_"+runID || page.Items[0].TaskID != "" {
		t.Fatalf("routine notification projection = %#v, %v", page.Items, err)
	}
}
