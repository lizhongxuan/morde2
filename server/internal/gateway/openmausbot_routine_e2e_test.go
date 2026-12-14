package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/zap"

	"morde/server/internal/api"
	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
	"morde/server/internal/store/postgres"
)

func TestManagedOpenMausBotRoutineClockAndRecovery(t *testing.T) {
	t.Setenv("TZ", "Asia/Shanghai")
	testManagedOpenMausBotPostgresModelGateway(t, managedBotScenario{routine: true})
}

func runManagedRoutine(t *testing.T, ctx context.Context, principal identity.Principal, bot app.OpenMausBot,
	store *postgres.Store, pool *pgxpool.Pool, manager *OpenMausBotManager, options OpenMausBotManagerOptions,
	service *app.OpenMausBotService, capabilities *app.OpenMausBotModelCapabilityService, executions *managedModelExecutionVerifier) {
	t.Helper()
	due := time.Now().Add(4 * time.Second).Truncate(time.Millisecond)
	create := app.CreateOpenMausBotRoutineCommand{
		RequestID: "deadbeef-cafe-4123-babc-000000000001", Name: "Synthetic schedule", Prompt: "Synthetic check",
		Schedule: json.RawMessage(fmt.Sprintf(`{"type":"interval","everyMinutes":5,"anchorAt":%d}`, due.UnixMilli())),
	}
	plan, err := service.CreateRoutine(ctx, principal, bot.ID, create)
	if err != nil || plan.NextRunAt == nil || !plan.NextRunAt.Equal(due) {
		t.Fatalf("unexpected first scheduled time: %v, %v", plan.NextRunAt, err)
	}
	paused, err := service.SetRoutineEnabled(ctx, principal, bot.ID, plan.ID, false, plan.UpdatedAt.UnixMilli())
	if err != nil || paused.Enabled {
		t.Fatalf("pause: %v", err)
	}
	if _, err := service.SetRoutineEnabled(ctx, principal, bot.ID, plan.ID, true, plan.UpdatedAt.UnixMilli()); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("stale enable: %v", err)
	}
	enabled, err := service.SetRoutineEnabled(ctx, principal, bot.ID, plan.ID, true, paused.UpdatedAt)
	if err != nil || !enabled.Enabled || enabled.NextRunAt == nil || *enabled.NextRunAt != due.UnixMilli() {
		t.Fatalf("enable: %v", err)
	}

	waitCompleted := func() app.OpenMausBotRoutineRun {
		t.Helper()
		for {
			page, err := service.ListRoutines(ctx, principal, bot.ID)
			if err != nil || len(page.Items) != 1 {
				t.Fatalf("routine snapshot: count %d, %v", len(page.Items), err)
			}
			runs := page.Items[0].LastRuns
			if len(runs) > 1 {
				t.Fatal("scheduled occurrence duplicated")
			}
			if len(runs) == 1 && runs[0].FinishedAt != nil {
				run := runs[0]
				if run.Status != "completed" || !run.ScheduledAt.Equal(due) || run.StartedAt == nil || run.StartedAt.Before(due) ||
					page.Items[0].NextRunAt == nil || !page.Items[0].NextRunAt.Equal(due.Add(5*time.Minute)) {
					t.Fatalf("clock run: status=%s due=%v started=%v next=%v", run.Status, run.ScheduledAt, run.StartedAt, page.Items[0].NextRunAt)
				}
				return run
			}
			select {
			case <-ctx.Done():
				t.Fatal("scheduled occurrence never completed")
			case <-time.After(250 * time.Millisecond):
			}
		}
	}
	first := waitCompleted()
	t.Log("clock fired once and advanced to the next interval")
	stopTestManagerChildren(manager)
	next, err := NewOpenMausBotManager(options)
	if err != nil {
		t.Fatal(err)
	}
	defer stopTestManagerChildren(next)
	executions.manager.Store(next)
	service, err = app.NewOpenMausBotServiceWithModelCapabilities(store, next, capabilities)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if _, err := pool.Exec(ctx, `UPDATE openmausbot_routine_notification_scans SET next_scan_at=clock_timestamp() WHERE bot_id=$1`, bot.ID); err != nil {
			t.Fatal(err)
		}
		reconciler, err := app.NewOpenMausBotRoutineNotificationReconciler(store, next, fmt.Sprintf("worker-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		notifications, err := app.NewNotificationService(store, reconciler)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := notifications.ProcessPending(ctx, 10); err != nil || n != 1-i {
			t.Fatalf("notification pass %d: consumed=%d err=%v", i, n, err)
		}
		checkRoutineAPI(t, principal, service, notifications, bot.ID, first.ID)
	}
	if waitCompleted().ID != first.ID {
		t.Fatal("runtime restart changed the scheduled run")
	}
	replay, err := service.CreateRoutine(ctx, principal, bot.ID, create)
	if err != nil || replay.ID != plan.ID {
		t.Fatalf("creation replay after restart: %v", err)
	}
	var count, settled int
	if err := pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE l.state='settled' AND l.owner_id=$1
AND t.bot_id=$2 AND t.routine_id=$3 AND t.routine_run_id=$4 AND t.runtime_execution_id IS NOT NULL)
FROM model_call_ledger l LEFT JOIN openmausbot_routine_model_turns t ON l.openmausbot_routine_turn_id=t.id`,
		principal.UserID, bot.ID, plan.ID, first.ID).Scan(&count, &settled); err != nil || count != 1 || settled != 1 {
		t.Fatalf("routine ledger: total=%d settled=%d err=%v", count, settled, err)
	}
	t.Log("one persisted run, one settlement, one task and one notification after restart and repeated scans")
	checkDailyRoutine(t, ctx, principal, bot, service, pool)
	checkMissedRoutine(t, ctx, principal, bot, service, pool, store, next, options, executions)
}

func checkMissedRoutine(t *testing.T, ctx context.Context, principal identity.Principal, bot app.OpenMausBot,
	service *app.OpenMausBotService, pool *pgxpool.Pool, store *postgres.Store, manager *OpenMausBotManager,
	options OpenMausBotManagerOptions, executions *managedModelExecutionVerifier) {
	t.Helper()
	due := time.Now().Add(4 * time.Second).Truncate(time.Millisecond)
	plan, err := service.CreateRoutine(ctx, principal, bot.ID, app.CreateOpenMausBotRoutineCommand{
		RequestID: "deadbeef-cafe-4123-babc-000000000004", Name: "Offline interval", Prompt: "Synthetic recovery check",
		Schedule: json.RawMessage(fmt.Sprintf(`{"type":"interval","everyMinutes":5,"anchorAt":%d}`, due.UnixMilli())),
	})
	if err != nil {
		t.Fatal(err)
	}
	stopTestManagerChildren(manager)
	if !time.Now().Before(due) {
		t.Fatal("runtime did not stop before scheduled occurrence")
	}
	select {
	case <-time.After(time.Until(due)):
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	next, err := NewOpenMausBotManager(options)
	if err != nil {
		t.Fatal(err)
	}
	defer stopTestManagerChildren(next)
	executions.manager.Store(next)
	if _, err := pool.Exec(ctx, `UPDATE openmausbot_routine_notification_scans SET next_scan_at=clock_timestamp() WHERE bot_id=$1`, bot.ID); err != nil {
		t.Fatal(err)
	}
	scan, err := app.NewOpenMausBotRoutineNotificationReconciler(store, next, "recover-missed")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scan.ProcessPending(ctx, 10); err != nil {
		t.Fatal(err)
	}
	for {
		page, running, err := next.ListOpenMausBotRoutineSnapshotIfRunning(ctx, principal.UserID, bot.RuntimeID)
		if err != nil || !running {
			t.Fatalf("offline recovery did not resume the registered runtime: %v", err)
		}
		for _, row := range page.Runs {
			if row.RoutineID == plan.ID && row.FinishedAt != nil {
				var count int
				if err := pool.QueryRow(ctx, `SELECT count(*) FROM model_call_ledger WHERE source='openmausbot_routine' AND state='settled'`).Scan(&count); err != nil ||
					count != 3 || row.Status != "completed" || row.ScheduledAt != due.UnixMilli() || len(page.Runs) != 3 {
					t.Fatalf("missed occurrence: status=%s runs=%d settled=%d err=%v", row.Status, len(page.Runs), count, err)
				}
				t.Log("interval elapsed while stopped, recovered once without a client request")
				return
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("missed occurrence did not complete")
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func checkDailyRoutine(t *testing.T, ctx context.Context, principal identity.Principal, bot app.OpenMausBot, service *app.OpenMausBotService, pool *pgxpool.Pool) {
	t.Helper()
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	due := time.Now().In(shanghai).Add(2 * time.Hour).Truncate(time.Minute)
	plan, err := service.CreateRoutine(ctx, principal, bot.ID, app.CreateOpenMausBotRoutineCommand{
		RequestID: "deadbeef-cafe-4123-babc-000000000002", Name: "Daily local time", Prompt: "Synthetic daily check",
		Schedule: json.RawMessage(fmt.Sprintf(`{"type":"daily","time":"%s"}`, due.Format("15:04"))),
	})
	if err != nil || plan.NextRunAt == nil || !plan.NextRunAt.Equal(due) {
		t.Fatalf("daily execution time %v, want %v: %v", plan.NextRunAt, due, err)
	}
	const requestID = "deadbeef-cafe-4123-babc-000000000003"
	run, err := service.RunRoutineNow(ctx, principal, bot.ID, plan.ID, requestID, plan.UpdatedAt.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := service.RunRoutineNow(ctx, principal, bot.ID, plan.ID, requestID, plan.UpdatedAt.UnixMilli())
	if err != nil || replayed.Run.ID != run.Run.ID {
		t.Fatalf("manual replay did not recover original receipt: %v", err)
	}
	for {
		page, err := service.ListRoutines(ctx, principal, bot.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, current := range page.Items {
			if current.ID != plan.ID {
				continue
			}
			if len(current.LastRuns) != 1 || current.LastRuns[0].ID != run.Run.ID ||
				current.NextRunAt == nil || !current.NextRunAt.Equal(due) {
				t.Fatal("manual execution changed its schedule or ran twice")
			}
			if current.LastRuns[0].FinishedAt != nil {
				var settled int
				if err := pool.QueryRow(ctx, `SELECT count(*) FROM model_call_ledger WHERE source='openmausbot_routine' AND state='settled'`).Scan(&settled); err != nil ||
					settled != 2 || current.LastRuns[0].Status != "completed" {
					t.Fatalf("manual execution status=%s, settlements=%d err=%v", current.LastRuns[0].Status, settled, err)
				}
				t.Log("Asia/Shanghai daily schedule preserved and repeated manual request settled once")
				return
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("manual execution did not finish")
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func checkRoutineAPI(t *testing.T, principal identity.Principal, bots *app.OpenMausBotService, notifications *app.NotificationService, botID, runID string) {
	t.Helper()
	credential := "chs_t1234567_" + strings.Repeat("A", 43)
	hosts := managedModelGatewayHostStub{}
	router, err := api.New(api.Deps{Hosts: hosts, TLSAuthorizer: hosts, Auth: managedModelGatewayAuthStub{},
		Verifier:     managedOpenMausBotSessionVerifier{credential: credential, principal: principal},
		OpenMausBots: bots, Notifications: notifications, MCPDisabled: true}, api.Options{
		Logger: zap.NewNop(), Metrics: prometheus.NewRegistry(), APIMaxBodyBytes: 1 << 20, MCPMaxBodyBytes: 1 << 20,
		SessionTTL: time.Hour, HostScheme: "http", PortalDomain: "portal.example.test", HostSuffix: "hosts.invalid", PreviewPortMin: 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/bot-tasks", "/api/notifications"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(&http.Cookie{Name: "ch_portal", Value: credential})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		var result struct {
			Items []struct {
				Status       string `json:"status"`
				StatusDetail string `json:"status_detail"`
				RoutineRunID string `json:"routine_run_id"`
				Kind         string `json:"kind"`
				SourceID     string `json:"source_id"`
			} `json:"items"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Items) != 1 {
			t.Fatalf("projection %s: status=%d count=%d", path, w.Code, len(result.Items))
		}
		item := result.Items[0]
		if path == "/api/bot-tasks" && (item.Status != "ended" || item.StatusDetail != "completed" || item.RoutineRunID != runID) ||
			path == "/api/notifications" && (item.Kind != "routine_run_completed" || item.SourceID != botID+"_"+runID) {
			t.Fatalf("projection %s does not match the completed scheduled run, status=%s kind=%s", path, item.Status, item.Kind)
		}
	}
}

func (v *managedModelExecutionVerifier) CheckRoutineAdmission(ctx context.Context, scope app.OpenMausBotRoutineScope, bridge string) error {
	return v.manager.Load().CheckRoutineAdmission(ctx, scope, bridge)
}

func (v *managedModelExecutionVerifier) ActiveRoutineExecution(ctx context.Context, scope app.OpenMausBotRoutineScope, digest [32]byte) (string, error) {
	return v.manager.Load().ActiveRoutineExecution(ctx, scope, digest)
}
