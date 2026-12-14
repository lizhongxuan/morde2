package postgres

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sync"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

func TestOpenMausBotMappingsAreIdempotentAndOwnerScoped(t *testing.T) {
	store, _ := newTemporaryStore(t)
	ctx := context.Background()
	owner := createPreRetirementTestUser(t, store, 2, 2000, 4096)
	other := createPreRetirementTestUser(t, store, 2, 2000, 4096)
	const botID = "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hash := sha256.Sum256([]byte("synthetic name and description"))
	created, replayed, err := store.ReserveOpenMausBot(ctx, owner.ID, botID, "morde-create-001", hash[:], "Synthetic Bot", "Test mapping")
	if err != nil || replayed || created.ID != botID || created.RuntimeID != botID || created.State != app.OpenMausBotCreating {
		t.Fatalf("reserve first Bot: value=%+v replayed=%t err=%v", created, replayed, err)
	}
	replay, replayed, err := store.ReserveOpenMausBot(ctx, owner.ID, botID, "morde-create-001", hash[:], "Synthetic Bot", "Test mapping")
	if err != nil || !replayed || replay.ID != created.ID {
		t.Fatalf("reserve Bot replay: value=%+v replayed=%t err=%v", replay, replayed, err)
	}
	changedHash := sha256.Sum256([]byte("changed request"))
	if _, _, err := store.ReserveOpenMausBot(ctx, owner.ID, botID, "morde-create-001", changedHash[:], "Different Bot", "Different payload"); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("idempotency conflict error = %v", err)
	}
	if _, err := store.GetOpenMausBot(ctx, other.ID, botID); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("cross-owner Bot lookup error = %v", err)
	}
	if _, err := store.SetOpenMausBotState(ctx, owner.ID, botID, app.OpenMausBotActive); err != nil {
		t.Fatalf("activate mapping: %v", err)
	}
	operation, syncCreated, err := store.BeginOpenMausBotProfileSync(ctx, owner.ID, botID, created.ProfileVersion, "Renamed Bot", "Updated description")
	if err != nil || !syncCreated || operation.TargetVersion != 2 {
		t.Fatalf("begin profile sync: operation=%+v created=%t err=%v", operation, syncCreated, err)
	}
	if _, err := store.TransitionOpenMausBotState(ctx, owner.ID, botID, app.OpenMausBotActive, app.OpenMausBotDeleting); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("delete transition with pending profile sync error = %v", err)
	}
	updated, err := store.CompleteOpenMausBotProfileSync(ctx, operation)
	if err != nil || updated.Name != "Renamed Bot" || updated.Description != "Updated description" ||
		updated.State != app.OpenMausBotActive || updated.ProfileVersion != 2 {
		t.Fatalf("complete profile sync: value=%+v err=%v", updated, err)
	}
	if _, err := store.CompleteOpenMausBotProfileSync(ctx, operation); err != nil {
		t.Fatalf("repeat profile sync completion: %v", err)
	}
	if _, _, err := store.BeginOpenMausBotProfileSync(ctx, owner.ID, botID, 1, "Stale write", "Stale write"); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("stale profile version error = %v", err)
	}
	listed, err := store.ListOpenMausBots(ctx, owner.ID)
	if err != nil || len(listed) != 1 || listed[0].ID != botID {
		t.Fatalf("owner list = %+v err=%v", listed, err)
	}
	otherList, err := store.ListOpenMausBots(ctx, other.ID)
	if err != nil || len(otherList) != 0 {
		t.Fatalf("other owner list = %+v err=%v", otherList, err)
	}
	if _, err := store.SetOpenMausBotState(ctx, owner.ID, botID, app.OpenMausBotDeleting); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetOpenMausBotState(ctx, owner.ID, botID, app.OpenMausBotDeleted); err != nil {
		t.Fatal(err)
	}
	deleted, err := store.GetOpenMausBot(ctx, owner.ID, botID)
	if err != nil || deleted.State != app.OpenMausBotDeleted {
		t.Fatalf("deleted mapping: value=%+v err=%v", deleted, err)
	}
	var profileState string
	if err := store.pool.QueryRow(ctx, `SELECT state FROM bot_profiles WHERE id=$1 AND owner_id=$2`, botID, owner.ID).Scan(&profileState); err != nil || profileState != "disabled" {
		t.Fatalf("deleted Bot profile state=%q err=%v", profileState, err)
	}
}

func TestOpenMausBotStateTransitionCASAllowsOnlyOneConcurrentDelete(t *testing.T) {
	store, _ := newTemporaryStore(t)
	ctx := context.Background()
	owner := createPreRetirementTestUser(t, store, 2, 2000, 4096)
	const botID = "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaab"
	hash := sha256.Sum256([]byte("synthetic state race"))
	if _, _, err := store.ReserveOpenMausBot(ctx, owner.ID, botID, "morde-cas-001", hash[:], "CAS Bot", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.TransitionOpenMausBotState(ctx, owner.ID, botID, app.OpenMausBotCreating, app.OpenMausBotActive); err != nil {
		t.Fatal(err)
	}
	var wait sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, err := store.TransitionOpenMausBotState(ctx, owner.ID, botID, app.OpenMausBotActive, app.OpenMausBotDeleting)
			results <- err
		}()
	}
	wait.Wait()
	close(results)
	succeeded, conflicted := 0, 0
	for err := range results {
		if err == nil {
			succeeded++
		} else if domain.CodeOf(err) == domain.CodeConflict {
			conflicted++
		} else {
			t.Fatalf("concurrent CAS error = %v", err)
		}
	}
	if succeeded != 1 || conflicted != 1 {
		t.Fatalf("concurrent delete CAS results: success=%d conflict=%d", succeeded, conflicted)
	}
	value, err := store.GetOpenMausBot(ctx, owner.ID, botID)
	if err != nil || value.State != app.OpenMausBotDeleting {
		t.Fatalf("state after concurrent delete = %+v err=%v", value, err)
	}
}

func TestOpenMausBotProfileSyncSerializesConcurrentTargets(t *testing.T) {
	store, _ := newTemporaryStore(t)
	ctx := context.Background()
	owner := createPreRetirementTestUser(t, store, 2, 2000, 4096)
	const botID = "bot_cccccccccccccccccccccccccccccccc"
	hash := sha256.Sum256([]byte("synthetic profile sync race"))
	created, _, err := store.ReserveOpenMausBot(ctx, owner.ID, botID, "morde-profile-race-001", hash[:], "Before", "Base")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.TransitionOpenMausBotState(ctx, owner.ID, botID, app.OpenMausBotCreating, app.OpenMausBotActive); err != nil {
		t.Fatal(err)
	}
	type result struct {
		operation app.OpenMausBotProfileSyncOperation
		created   bool
		err       error
	}
	results := make(chan result, 2)
	var wait sync.WaitGroup
	for _, target := range []struct{ name, description string }{{"First target", "Base"}, {"Before", "Second target"}} {
		wait.Add(1)
		go func(name, description string) {
			defer wait.Done()
			operation, created, err := store.BeginOpenMausBotProfileSync(ctx, owner.ID, botID, created.ProfileVersion, name, description)
			results <- result{operation: operation, created: created, err: err}
		}(target.name, target.description)
	}
	wait.Wait()
	close(results)
	createdCount := 0
	var pending app.OpenMausBotProfileSyncOperation
	for item := range results {
		if item.err != nil {
			t.Fatalf("concurrent profile sync reservation: %v", item.err)
		}
		if item.created {
			createdCount++
		}
		if pending.BotID == "" {
			pending = item.operation
		} else if pending != item.operation {
			t.Fatalf("concurrent profile sync returned different pending targets: %+v / %+v", pending, item.operation)
		}
	}
	if createdCount != 1 || pending.BotID != botID {
		t.Fatalf("pending operation reservation: created=%d operation=%+v", createdCount, pending)
	}
	if _, err := store.TransitionOpenMausBotState(ctx, owner.ID, botID, app.OpenMausBotActive, app.OpenMausBotDeleting); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("delete with concurrent pending profile target = %v", err)
	}
	if _, err := store.CompleteOpenMausBotProfileSync(ctx, pending); err != nil {
		t.Fatal(err)
	}
	final, err := store.GetOpenMausBot(ctx, owner.ID, botID)
	if err != nil || final.ProfileVersion != 2 || (final.Name != "First target" && final.Description != "Second target") {
		t.Fatalf("profile after serialized concurrent requests: value=%+v err=%v", final, err)
	}
}

func TestOpenMausBotListFiltersTombstonesBeforeLimit(t *testing.T) {
	store, _ := newTemporaryStore(t)
	ctx := context.Background()
	owner := createPreRetirementTestUser(t, store, 2, 2000, 4096)
	liveID := "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	hash := sha256.Sum256([]byte("synthetic list fixture"))
	if _, _, err := store.ReserveOpenMausBot(ctx, owner.ID, liveID, "morde-live-001", hash[:], "Live Bot", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.TransitionOpenMausBotState(ctx, owner.ID, liveID, app.OpenMausBotCreating, app.OpenMausBotActive); err != nil {
		t.Fatal(err)
	}
	const tombstoneCount = 500
	botIDs := make([]string, tombstoneCount)
	requestKeys := make([]string, tombstoneCount)
	for i := range botIDs {
		botIDs[i] = fmt.Sprintf("bot_%032x", i+1)
		requestKeys[i] = fmt.Sprintf("synthetic-tombstone-%03d", i)
	}
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO bot_profiles(id,owner_id,project_id,is_default,state,current_version)
SELECT bot_id,$2,NULL,false,'disabled',1 FROM unnest($1::text[]) AS source(bot_id)`, botIDs, owner.ID); err != nil {
		t.Fatalf("insert synthetic tombstone profiles: %v", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO bot_profile_versions(bot_id,version,display_name,description,created_by)
SELECT bot_id,1,'Tombstone Bot','synthetic fixture',$2 FROM unnest($1::text[]) AS source(bot_id)`, botIDs, owner.ID); err != nil {
		t.Fatalf("insert synthetic tombstone profile versions: %v", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO openmausbot_bot_mappings(bot_id,owner_id,scope_key,upstream_bot_id,create_request_key,request_hash,state)
SELECT bot_id,$2,'',bot_id,request_key,$3,'deleted'
FROM unnest($1::text[],$4::text[]) AS source(bot_id,request_key)`, botIDs, owner.ID, hash[:], requestKeys); err != nil {
		t.Fatalf("insert synthetic tombstone mappings: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	listed, err := store.ListOpenMausBots(ctx, owner.ID)
	if err != nil || len(listed) != 1 || listed[0].ID != liveID {
		t.Fatalf("live Bot hidden behind recent tombstones: list=%+v err=%v", listed, err)
	}
}

func TestOpenMausBotListKeysetPagesPast500WithStableOrderAndLiveStateFiltering(t *testing.T) {
	store, _ := newTemporaryStore(t)
	ctx := context.Background()
	owner := createPreRetirementTestUser(t, store, 2, 2000, 4096)
	other := createPreRetirementTestUser(t, store, 2, 2000, 4096)
	const liveCount = 503
	const tombstoneCount = 6
	createdAt := time.Date(2026, 12, 12, 10, 11, 12, 123456000, time.UTC)
	botIDs := make([]string, 0, liveCount+tombstoneCount)
	states := make([]string, 0, liveCount+tombstoneCount)
	for i := 1; i <= liveCount; i++ {
		botIDs = append(botIDs, fmt.Sprintf("bot_%032x", i))
		if i%2 == 0 {
			states = append(states, "creating")
		} else {
			states = append(states, "active")
		}
	}
	for i := 0; i < tombstoneCount; i++ {
		botIDs = append(botIDs, fmt.Sprintf("bot_%032x", 10001+i))
		if i%2 == 0 {
			states = append(states, "deleting")
		} else {
			states = append(states, "deleted")
		}
	}
	insertOpenMausBotListFixtures(t, store, owner.ID, botIDs, states, createdAt)

	request := app.PageRequest{Limit: 100}
	first, err := store.ListOpenMausBotPage(ctx, owner.ID, request)
	if err != nil || len(first.Items) != 100 || first.NextCursor == "" || first.Items[0].ID != fmt.Sprintf("bot_%032x", liveCount) {
		t.Fatalf("first owner page: count=%d cursor=%q first=%+v err=%v", len(first.Items), first.NextCursor, first.Items, err)
	}
	repeatedFirst, err := store.ListOpenMausBotPage(ctx, owner.ID, request)
	if err != nil || repeatedFirst.NextCursor != first.NextCursor || len(repeatedFirst.Items) != len(first.Items) || repeatedFirst.Items[0].ID != first.Items[0].ID {
		t.Fatalf("same-timestamp first page was not stable: first=%+v repeated=%+v err=%v", first, repeatedFirst, err)
	}
	if _, err := store.ListOpenMausBotPage(ctx, other.ID, app.PageRequest{Limit: request.Limit, Cursor: first.NextCursor}); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("foreign-owner cursor error = %v", err)
	}
	if _, err := store.ListOpenMausBotPage(ctx, owner.ID, app.PageRequest{Limit: request.Limit, Cursor: "%%%"}); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("malformed cursor error = %v", err)
	}

	deletedID := fmt.Sprintf("bot_%032x", 401)
	if _, err := store.TransitionOpenMausBotState(ctx, owner.ID, deletedID, app.OpenMausBotActive, app.OpenMausBotDeleting); err != nil {
		t.Fatalf("transition Bot to deleting during pagination: %v", err)
	}
	createdID := fmt.Sprintf("bot_%032x", 402)
	if _, err := store.TransitionOpenMausBotState(ctx, owner.ID, createdID, app.OpenMausBotCreating, app.OpenMausBotActive); err != nil {
		t.Fatalf("activate creating Bot during pagination: %v", err)
	}

	listed := append([]app.OpenMausBot(nil), first.Items...)
	cursor := first.NextCursor
	seenCursors := map[string]struct{}{cursor: {}}
	var lastPageCount int
	for cursor != "" {
		page, err := store.ListOpenMausBotPage(ctx, owner.ID, app.PageRequest{Limit: request.Limit, Cursor: cursor})
		if err != nil {
			t.Fatalf("next owner page cursor=%q: %v", cursor, err)
		}
		if len(page.Items) > int(request.Limit) {
			t.Fatalf("page exceeded requested bound: %d", len(page.Items))
		}
		listed = append(listed, page.Items...)
		lastPageCount = len(page.Items)
		if page.NextCursor != "" {
			if page.NextCursor == cursor {
				t.Fatalf("cursor did not advance: %q", cursor)
			}
			if _, found := seenCursors[page.NextCursor]; found {
				t.Fatalf("cursor repeated: %q", page.NextCursor)
			}
			seenCursors[page.NextCursor] = struct{}{}
		}
		cursor = page.NextCursor
	}
	if len(listed) != liveCount-1 || lastPageCount != 2 {
		t.Fatalf("keyset walk stopped at legacy boundary or missed final page: total=%d last_page=%d", len(listed), lastPageCount)
	}
	wantIDs := make([]string, 0, liveCount-1)
	for i := liveCount; i >= 1; i-- {
		id := fmt.Sprintf("bot_%032x", i)
		if id != deletedID {
			wantIDs = append(wantIDs, id)
		}
	}
	for i, value := range listed {
		wantID := wantIDs[i]
		if value.ID != wantID || value.State == app.OpenMausBotDeleting || value.State == app.OpenMausBotDeleted {
			t.Fatalf("unstable order or tombstone at index %d: got=%+v want_id=%s", i, value, wantID)
		}
		if value.ID == createdID && value.State != app.OpenMausBotActive {
			t.Fatalf("creating Bot did not remain visible after activation: %+v", value)
		}
	}
}

func insertOpenMausBotListFixtures(t *testing.T, store *Store, ownerID string, botIDs, states []string, createdAt time.Time) {
	t.Helper()
	if len(botIDs) == 0 || len(botIDs) != len(states) {
		t.Fatal("invalid OpenMausBot list fixture")
	}
	requestKeys := make([]string, len(botIDs))
	for i := range requestKeys {
		requestKeys[i] = fmt.Sprintf("synthetic-list-%04d", i)
	}
	hash := sha256.Sum256([]byte("synthetic owner-scoped Bot list"))
	tx, err := store.pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(context.Background(), `INSERT INTO bot_profiles(id,owner_id,project_id,is_default,state,current_version)
SELECT source.bot_id,$3,NULL,false,CASE WHEN source.state IN ('deleting','deleted') THEN 'disabled' ELSE 'active' END,1
FROM unnest($1::text[],$2::text[]) AS source(bot_id,state)`, botIDs, states, ownerID); err != nil {
		t.Fatalf("insert synthetic Bot profiles: %v", err)
	}
	if _, err := tx.Exec(context.Background(), `INSERT INTO bot_profile_versions(bot_id,version,display_name,description,created_by)
SELECT bot_id,1,'Synthetic list Bot','local fixture',$2 FROM unnest($1::text[]) AS source(bot_id)`, botIDs, ownerID); err != nil {
		t.Fatalf("insert synthetic Bot profile versions: %v", err)
	}
	if _, err := tx.Exec(context.Background(), `INSERT INTO openmausbot_bot_mappings(bot_id,owner_id,scope_key,upstream_bot_id,create_request_key,request_hash,state,created_at)
SELECT source.bot_id,$4,'',source.bot_id,source.request_key,$5,source.state,$6
FROM unnest($1::text[],$2::text[],$3::text[]) AS source(bot_id,request_key,state)`, botIDs, requestKeys, states, ownerID, hash[:], createdAt); err != nil {
		t.Fatalf("insert synthetic Bot mappings: %v", err)
	}
	if err := tx.Commit(context.Background()); err != nil {
		t.Fatalf("commit synthetic Bot list fixtures: %v", err)
	}
}

func TestOpenMausBotConversationMappingsAreConcurrentIdempotentAndBotScoped(t *testing.T) {
	store, _ := newTemporaryStore(t)
	ctx := context.Background()
	owner := createPreRetirementTestUser(t, store, 2, 2000, 4096)
	other := createPreRetirementTestUser(t, store, 2, 2000, 4096)
	const botA = "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const botB = "bot_cccccccccccccccccccccccccccccccc"
	botHash := sha256.Sum256([]byte("synthetic Bot profile"))
	for _, botID := range []string{botA, botB} {
		if _, _, err := store.ReserveOpenMausBot(ctx, owner.ID, botID, "bot-create-"+botID, botHash[:], botID, ""); err != nil {
			t.Fatalf("reserve Bot %s: %v", botID, err)
		}
		if _, err := store.SetOpenMausBotState(ctx, owner.ID, botID, app.OpenMausBotActive); err != nil {
			t.Fatalf("activate Bot %s: %v", botID, err)
		}
	}
	requestHash := sha256.Sum256([]byte("Bot A thread"))
	ids := make([]string, 2)
	for i := range ids {
		id, err := domain.NewConversationID()
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id
	}
	var wait sync.WaitGroup
	type reservation struct {
		value    app.OpenMausBotConversation
		replayed bool
		err      error
	}
	results := make([]reservation, len(ids))
	for i := range ids {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			results[index].value, results[index].replayed, results[index].err = store.ReserveOpenMausBotConversation(
				ctx, owner.ID, botA, ids[index], "conversation-create-a-001", requestHash[:], "Bot A thread")
		}(i)
	}
	wait.Wait()
	if results[0].err != nil || results[1].err != nil || results[0].value.ID != results[1].value.ID || results[0].replayed == results[1].replayed {
		t.Fatalf("concurrent same-key reservation = %+v", results)
	}
	conversationID := results[0].value.ID
	changedHash := sha256.Sum256([]byte("different thread"))
	if _, _, err := store.ReserveOpenMausBotConversation(ctx, owner.ID, botA, "c7654321", "conversation-create-a-001", changedHash[:], "Different title"); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("different-body idempotency error = %v", err)
	}
	if _, err := store.GetOpenMausBotConversation(ctx, other.ID, botA, conversationID); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("cross-owner conversation lookup error = %v", err)
	}
	if _, err := store.GetOpenMausBotConversation(ctx, owner.ID, botB, conversationID); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("wrong Bot/conversation lookup error = %v", err)
	}
	const runtimeThreadID = "thread_abcdef1234567890"
	if _, err := store.ActivateOpenMausBotConversation(ctx, owner.ID, botA, conversationID, runtimeThreadID, "Bot A thread"); err != nil {
		t.Fatalf("activate conversation mapping: %v", err)
	}
	updated, err := store.UpdateOpenMausBotConversationTitle(ctx, owner.ID, botA, conversationID, "Renamed thread")
	if err != nil || updated.Title != "Renamed thread" || updated.RuntimeID != runtimeThreadID {
		t.Fatalf("update conversation mapping: value=%+v err=%v", updated, err)
	}
	listed, err := store.ListOpenMausBotConversations(ctx, owner.ID, botA)
	if err != nil || len(listed) != 1 || listed[0].ID != conversationID {
		t.Fatalf("Bot A mapping list = %+v err=%v", listed, err)
	}
	otherList, err := store.ListOpenMausBotConversations(ctx, owner.ID, botB)
	if err != nil || len(otherList) != 0 {
		t.Fatalf("Bot B mapping list = %+v err=%v", otherList, err)
	}
	if err := store.SetOpenMausBotConversationState(ctx, owner.ID, botA, conversationID, app.OpenMausBotConversationDeleted); err != nil {
		t.Fatal(err)
	}
	listed, err = store.ListOpenMausBotConversations(ctx, owner.ID, botA)
	if err != nil || len(listed) != 0 {
		t.Fatalf("deleted conversation remained listed: values=%+v err=%v", listed, err)
	}
}
