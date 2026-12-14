package postgres

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
	"morde/server/internal/domain/project"
)

func TestOpenMausBotProjectSpaceAndAccounting(t *testing.T) {
	store, pool := newTemporaryStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	principal := func() identity.Principal {
		u := createTestUser(t, store, 2, 2000, 4096)
		return identity.Principal{UserID: u.ID, Kind: identity.KindSession, Role: identity.RoleUser, TokenID: "t1234567"}
	}
	owner, member, outsider, viewer := principal(), principal(), principal(), principal()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	denied := func(err error) {
		t.Helper()
		switch domain.CodeOf(err) {
		case domain.CodeForbidden, domain.CodeNotFound, domain.CodeIdempotencyConflict, domain.CodeConflict, domain.CodeInvalidState:
		default:
			t.Fatalf("expected authorization or state denial, got: %v", err)
		}
	}
	projects, err := app.NewProjectService(store)
	must(err)
	spaces := app.NewOpenMausBotProjectService(store, projects)
	create := func(name string) string {
		value, _, err := projects.Create(ctx, owner, app.CreateProjectCommand{Name: name, IdempotencyKey: "create-project-" + name})
		must(err)
		return value.ID
	}
	projectID, otherID := create("alpha"), create("beta")
	join := func() {
		exec("INSERT INTO project_members(project_id,user_id,role) VALUES ($1,$2,'member')", projectID, member.UserID)
	}
	join()
	exec("INSERT INTO project_members(project_id,user_id,role) VALUES ($1,$2,'viewer')", projectID, viewer.UserID)
	read := func(p identity.Principal, id string) app.OpenMausBotProjectSpace {
		value, err := spaces.ReadOpenMausBotProjectSpace(ctx, p, id)
		must(err)
		if value.ActorID != p.UserID || value.ProjectID != id {
			t.Fatal("incorrect member")
		}
		return value
	}
	first := read(owner, projectID)
	if first.BudgetConfigured || first.SpaceID != read(member, projectID).SpaceID || first.SpaceID == read(owner, otherID).SpaceID ||
		read(viewer, projectID).Role != project.RoleViewer {
		t.Fatal("project identity isolation")
	}
	_, err = spaces.ReadOpenMausBotProjectSpace(ctx, outsider, projectID)
	denied(err)
	rates, err := app.NewConfiguredProjectRates([]project.RateSnapshot{{Provider: "synthetic", ModelID: "p1234567", Model: "local", Version: 1,
		Currency: "USD", InputMicrosPerMillion: 1000000, OutputMicrosPerMillion: 2000000}})
	must(err)
	accounting, err := app.NewOpenMausBotProjectAccounting(store, rates)
	must(err)
	const bot = "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const conversation = "c1234567"
	resolve := func(p identity.Principal) (app.OpenMausBotProjectThread, error) {
		return accounting.Resolve(ctx, p, projectID, bot, conversation)
	}
	_, err = resolve(owner)
	denied(err)
	// Synthetic identity and lease only. These fixtures do not start a Bot or
	// record any user/provider message as sent.
	writer := func(generation int64) {
		exec(`INSERT INTO openmausbot_project_writers(space_id,generation,instance_id,expires_at)
            VALUES ($1,$2,gen_random_uuid(),clock_timestamp()+interval '5 minutes')`, first.SpaceID, generation)
	}
	writer(1)
	exec(`INSERT INTO openmausbot_project_threads(space_id,bot_id,conversation_id,model_id,upstream_bot_id,upstream_thread_id)
        VALUES ($1,$2,$3,'p1234567',$2,'thread_project_only')`, first.SpaceID, bot, conversation)
	_, err = resolve(outsider)
	denied(err)
	_, err = resolve(viewer)
	denied(err)
	_, err = accounting.Resolve(ctx, owner, otherID, bot, conversation)
	denied(err)
	_, err = store.GetOpenMausBotConversation(ctx, owner.UserID, bot, conversation)
	denied(err)
	a, err := resolve(owner)
	must(err)
	b, err := resolve(member)
	must(err)
	if a.ActorID == b.ActorID || a.MemberEpoch == b.MemberEpoch || a.RuntimeThreadID != b.RuntimeThreadID || a.SpaceID != b.SpaceID || a.InstanceID != b.InstanceID {
		t.Fatal("shared conversation lost actor or space identity")
	}
	const content = "synthetic-private-utterance"
	usage := project.Usage{InputTokens: 10, OutputTokens: 5}
	hold := func(p identity.Principal, target app.OpenMausBotProjectThread, key, body string) (app.OpenMausBotProjectCall, bool, error) {
		return accounting.Reserve(ctx, p, target, key, []byte(body), usage)
	}
	_, _, err = hold(owner, a, "actor-key-01", content)
	if domain.CodeOf(err) != domain.CodeQuotaExceeded {
		t.Fatalf("missing project budget: %v", err)
	}
	_, err = store.SetProjectBudget(ctx, owner.UserID, projectID, project.Budget{Currency: "USD", Version: 1, LimitMicros: 40}, 0, "space-budget-01")
	must(err)
	if !read(member, projectID).BudgetConfigured {
		t.Fatal("budget not detected")
	}
	_, _, err = hold(member, a, "actor-key-01", content)
	denied(err)
	firstCall, replay, err := hold(owner, a, "actor-key-01", content)
	must(err)
	secondCall, again, err := hold(member, b, "actor-key-01", content)
	must(err)
	if replay || again || firstCall.CallID == secondCall.CallID {
		t.Fatal("actor call IDs collapsed")
	}
	prior, replay, err := hold(member, b, "actor-key-01", content)
	must(err)
	if !replay || prior != secondCall {
		t.Fatal("lost replay identity")
	}
	_, _, err = hold(member, b, "actor-key-01", "changed")
	if domain.CodeOf(err) != domain.CodeIdempotencyConflict {
		t.Fatalf("altered replay: %v", err)
	}
	_, _, err = hold(owner, a, "actor-key-02", content)
	if domain.CodeOf(err) != domain.CodeQuotaExceeded {
		t.Fatalf("over budget: %v", err)
	}
	must(accounting.Check(ctx, owner, firstCall))
	must(accounting.Check(ctx, member, secondCall))
	denied(accounting.Check(ctx, owner, secondCall))
	swapped := secondCall
	swapped.Thread = a
	denied(accounting.Check(ctx, owner, swapped))
	denied(accounting.Settle(ctx, swapped, &usage))

	exec("DELETE FROM project_members WHERE project_id=$1 AND user_id=$2", projectID, member.UserID)
	_, err = spaces.ReadOpenMausBotProjectSpace(ctx, member, projectID)
	denied(err)
	denied(accounting.Check(ctx, member, secondCall))
	must(accounting.Check(ctx, owner, firstCall))
	join()
	rejoined, err := resolve(member)
	must(err)
	if rejoined.MemberEpoch == b.MemberEpoch {
		t.Fatal("old membership restored")
	}
	denied(accounting.Check(ctx, member, secondCall))
	_, _, err = hold(member, b, "actor-key-02", content)
	denied(err)
	_, _, err = hold(member, rejoined, "actor-key-01", content)
	denied(err)
	exec("UPDATE project_members SET role='viewer' WHERE project_id=$1 AND user_id=$2", projectID, member.UserID)
	_, err = resolve(member)
	denied(err)
	exec("UPDATE project_members SET role='member' WHERE project_id=$1 AND user_id=$2", projectID, member.UserID)
	restored, err := resolve(member)
	must(err)
	if restored.MemberEpoch == rejoined.MemberEpoch {
		t.Fatal("role restoration reused prior authority")
	}
	_, _, err = hold(member, rejoined, "role-restored-01", content)
	denied(err)
	exec("UPDATE users SET status='disabled' WHERE id=$1", member.UserID)
	_, err = spaces.ReadOpenMausBotProjectSpace(ctx, member, projectID)
	denied(err)
	exec("UPDATE users SET status='approved' WHERE id=$1", member.UserID)
	reactivated, err := resolve(member)
	must(err)
	if reactivated.MemberEpoch == restored.MemberEpoch {
		t.Fatal("account reactivation reused prior authority")
	}
	_, _, err = hold(member, restored, "status-restored-01", content)
	denied(err)
	actual := project.Usage{InputTokens: 3, OutputTokens: 1}
	must(accounting.Settle(ctx, secondCall, &actual))
	must(accounting.Settle(ctx, secondCall, &actual))
	denied(accounting.Settle(ctx, secondCall, &usage))
	exec("UPDATE openmausbot_project_writers SET retired_at=clock_timestamp() WHERE space_id=$1", first.SpaceID)
	writer(2)
	denied(accounting.Check(ctx, owner, firstCall))
	next, err := resolve(owner)
	must(err)
	if next.Generation != 2 {
		t.Fatal("old instance selected")
	}
	denied(accounting.Settle(ctx, firstCall, &project.Usage{InputTokens: 11, OutputTokens: 1}))
	verify := func(spent, reserved int64, unknown bool) {
		t.Helper()
		view, err := store.GetProjectBudget(ctx, owner.UserID, projectID)
		must(err)
		if view.SpentMicros != spent || view.ReservedMicros != reserved || view.HasUnknown != unknown {
			t.Fatalf("incorrect project budget: %+v", view)
		}
	}
	verify(5, 20, true)
	_, _, err = hold(owner, next, "actor-key-03", content)
	if domain.CodeOf(err) != domain.CodeInvalidState {
		t.Fatalf("unknown did not block project: %v", err)
	}
	must(accounting.Settle(ctx, firstCall, &actual))
	verify(10, 0, false)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, key := range []string{"new-call-A", "new-call-B"} {
		wg.Add(1)
		go func() { defer wg.Done(); _, _, err := hold(owner, next, key, content); results <- err }()
	}
	wg.Wait()
	close(results)
	accepted := 0
	for err := range results {
		if err == nil {
			accepted++
		} else if domain.CodeOf(err) != domain.CodeQuotaExceeded {
			t.Fatal(err)
		}
	}
	if accepted != 1 {
		t.Fatal("project overspend")
	}
	verify(10, 20, false)
	exec("UPDATE openmausbot_project_writers SET expires_at=clock_timestamp()-interval '1 second' WHERE space_id=$1 AND generation=2", first.SpaceID)
	_, err = resolve(owner)
	denied(err)
	_, _, err = hold(owner, next, "expired-call", content)
	denied(err)
	if _, err := pool.Exec(ctx, `INSERT INTO openmausbot_project_writers(space_id,generation,instance_id,expires_at)
		VALUES ($1,3,gen_random_uuid(),clock_timestamp()+interval '1 minute')`, first.SpaceID); !isProjectUniqueViolation(err) {
		t.Fatalf("second writer allowed before retirement: %v", err)
	}
	page, err := store.ListProjectLedgerEntries(ctx, owner.UserID, projectID, app.PageRequest{})
	must(err)
	if len(page.Items) != 3 {
		t.Fatal("missing project ledger entries")
	}
	for _, entry := range page.Items {
		if (entry.CallID == secondCall.CallID) != (entry.ActorID == member.UserID) || entry.Source != app.ModelCallChat ||
			entry.ModelID != a.ModelID || entry.RateVersion != 1 || entry.ReservedMicros != 20 {
			t.Fatal("incorrect project ledger speaker or model")
		}
	}
	var accountRows, actors, events int
	var detail string
	must(pool.QueryRow(ctx, `SELECT count(*) FROM model_call_ledger WHERE owner_id=ANY($1)`, []string{owner.UserID, member.UserID}).Scan(&accountRows))
	must(pool.QueryRow(ctx, `SELECT count(DISTINCT actor_id),count(*),string_agg(detail::text,' ') FROM audit_logs
        WHERE action='openmausbot.project.model' AND detail->>'project_id'=$1`, projectID).Scan(&actors, &events, &detail))
	if accountRows != 0 || actors != 2 || events != 6 || strings.Contains(detail, content) || strings.Contains(detail, b.MemberEpoch) ||
		strings.Contains(detail, b.RuntimeThreadID) || strings.Contains(detail, "actor-key-01") {
		t.Fatalf("account attribution or audit isolation: %d %d %d", accountRows, actors, events)
	}
}
