package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type openMausBotTaskRuntimeStub struct {
	*openMausBotMessageRuntimeStub
	snapshots        map[string]OpenMausBotRuntimeTaskSnapshot
	messagesByThread map[string]OpenMausBotRuntimeMessagePage
	messageCalls     []string
}

type openMausBotTaskFeedRuntimeStub struct {
	*openMausBotTaskRuntimeStub
	routineSnapshots map[string]OpenMausBotRuntimeRoutineSnapshot
}

func (r *openMausBotTaskFeedRuntimeStub) ListOpenMausBotRoutineSnapshot(_ context.Context, _, botID string) (OpenMausBotRuntimeRoutineSnapshot, error) {
	snapshot, found := r.routineSnapshots[botID]
	if !found {
		return OpenMausBotRuntimeRoutineSnapshot{BotID: botID, Routines: []OpenMausBotRuntimeRoutine{}, Runs: []OpenMausBotRuntimeRoutineRun{}}, nil
	}
	return snapshot, nil
}

func newOpenMausBotTaskRuntimeStub() *openMausBotTaskRuntimeStub {
	return &openMausBotTaskRuntimeStub{openMausBotMessageRuntimeStub: newOpenMausBotMessageRuntimeStub(),
		snapshots: map[string]OpenMausBotRuntimeTaskSnapshot{}, messagesByThread: map[string]OpenMausBotRuntimeMessagePage{}}
}

func (r *openMausBotTaskRuntimeStub) GetOpenMausBotTaskSnapshot(_ context.Context, _, botID string) (OpenMausBotRuntimeTaskSnapshot, error) {
	snapshot, ok := r.snapshots[botID]
	if !ok {
		return OpenMausBotRuntimeTaskSnapshot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	return snapshot, nil
}

func (r *openMausBotTaskRuntimeStub) ListOpenMausBotMessages(_ context.Context, _, botID, threadID, _ string, limit int) (OpenMausBotRuntimeMessagePage, error) {
	key := botID + "/" + threadID
	r.messageCalls = append(r.messageCalls, key)
	page := r.messagesByThread[key]
	if len(page.Items) > limit {
		page.Items = page.Items[len(page.Items)-limit:]
		page.HasMore = true
	}
	return page, nil
}

func TestOpenMausBotDelegatedTasksUseOwnerMappedBotsAndUpstreamReceipts(t *testing.T) {
	service, runtime, principal, mainBot, childBot, conversation := newOpenMausBotTaskServiceForTest(t)
	secondChildBot, _, err := service.Create(context.Background(), principal, CreateOpenMausBotCommand{
		Name: "Second collaborator", IdempotencyKey: "task-second-child-create-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	parentThread := conversation.RuntimeID
	childThread := "delegated_thread_001"
	secondChildThread := "delegated_thread_002"
	runtime.messagesByThread[mainBot.RuntimeID+"/"+parentThread] = OpenMausBotRuntimeMessagePage{Items: []OpenMausBotRuntimeMessage{
		openMausBotDelegationParentMessage(t, "sent_message_0001", childBot.RuntimeID, childThread, "handoff_00000001", "working", 10_000),
		openMausBotDelegationParentMessage(t, "sent_message_0002", secondChildBot.RuntimeID, secondChildThread, "handoff_00000002", "waiting", 11_000),
	}}
	runtime.snapshots[childBot.RuntimeID] = OpenMausBotRuntimeTaskSnapshot{BotID: childBot.RuntimeID, Tasks: []OpenMausBotRuntimeTask{{
		ThreadID: childThread, Title: "Verify branch", Busy: true, Activity: "working", OpenedByBotID: mainBot.RuntimeID,
		OpenedByThreadID: parentThread, Handoff: &OpenMausBotRuntimeTaskHandoff{ID: "handoff_00000001", State: "working", At: 10_000},
	}}}
	runtime.snapshots[secondChildBot.RuntimeID] = OpenMausBotRuntimeTaskSnapshot{BotID: secondChildBot.RuntimeID, Tasks: []OpenMausBotRuntimeTask{{
		ThreadID: secondChildThread, Title: "Wait for review", OpenedByBotID: mainBot.RuntimeID,
		OpenedByThreadID: parentThread, Handoff: &OpenMausBotRuntimeTaskHandoff{ID: "handoff_00000002", State: "waiting", At: 11_000},
	}}}
	runtime.messagesByThread[childBot.RuntimeID+"/"+childThread] = OpenMausBotRuntimeMessagePage{Items: []OpenMausBotRuntimeMessage{
		openMausBotTaskMessage(t, map[string]any{"id": "tool_message_0001", "role": "bot", "kind": "activity", "turnId": "turn_00000001",
			"tool": map[string]any{"name": "Bash", "ok": true, "input": "private input", "output": "private output"}}),
		openMausBotTaskMessage(t, map[string]any{"id": "notice_message_0001", "role": "bot", "kind": "activity",
			"tool": map[string]any{"name": "notice: queued", "ok": true}}),
		openMausBotTaskMessage(t, map[string]any{"id": "nested_handoff_0001", "role": "bot", "kind": "activity",
			"threadRef": map[string]any{"botId": mainBot.RuntimeID, "threadId": "nested_thread_0001"},
			"handoff":   map[string]any{"id": "nested_handoff_1", "state": "working"},
			"tool":      map[string]any{"name": "Sent to another Bot", "ok": true}}),
		openMausBotTaskMessage(t, map[string]any{"id": "progress_message_0001", "role": "bot", "kind": "text", "text": "I am checking the branch."}),
		openMausBotTaskMessage(t, map[string]any{"id": "reply_message_0001", "role": "bot", "kind": "text", "text": "The branch is clean.", "turnTerminal": true}),
	}}
	runtime.messagesByThread[secondChildBot.RuntimeID+"/"+secondChildThread] = OpenMausBotRuntimeMessagePage{Items: []OpenMausBotRuntimeMessage{
		openMausBotTaskMessage(t, map[string]any{"id": "reply_message_0002", "role": "bot", "kind": "text", "text": "Waiting on review."}),
	}}

	page, err := service.ListDelegatedTasks(context.Background(), principal, mainBot.ID, conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if page.MainBotID != mainBot.ID || page.ConversationID != conversation.ID || len(page.Items) != 2 {
		t.Fatalf("delegated page = %+v", page)
	}
	task := page.Items[1]
	if task.CollaboratorBotID != childBot.ID || task.State != OpenMausBotDelegationWorking || !task.DetailsAvailable ||
		!task.StatusConsistent || task.ResultReport != "The branch is clean." || task.ResultVerified || task.CanStop {
		t.Fatalf("delegated task projection = %+v", task)
	}
	secondTask := page.Items[0]
	if secondTask.CollaboratorBotID != secondChildBot.ID || secondTask.State != OpenMausBotDelegationWaiting ||
		!secondTask.DetailsAvailable || !secondTask.StatusConsistent || secondTask.ResultReport != "Waiting on review." {
		t.Fatalf("second delegated task projection = %+v", secondTask)
	}
	if len(task.Evidence) != 1 || task.Evidence[0].ToolName != "Bash" || !task.Evidence[0].OK || task.Evidence[0].TurnID != "turn_00000001" {
		t.Fatalf("tool receipts = %+v", task.Evidence)
	}
	encoded, err := json.Marshal(task)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(encoded); containsTaskTestSubstring(got, "private input", "private output", "runtime-private") {
		t.Fatalf("task projection leaked unapproved fields: %s", got)
	}
}

func TestOpenMausBotTaskFeedIncludesOnlyExplicitWorkAndDeduplicatesRoutineThreads(t *testing.T) {
	service, baseRuntime, principal, mainBot, childBot, conversation := newOpenMausBotTaskServiceForTest(t)
	runtime := &openMausBotTaskFeedRuntimeStub{openMausBotTaskRuntimeStub: baseRuntime,
		routineSnapshots: make(map[string]OpenMausBotRuntimeRoutineSnapshot)}
	now := time.Now().UTC().Truncate(time.Millisecond)
	createdAt := now.Add(-time.Hour).UnixMilli()
	updatedAt := now.Add(-time.Minute).UnixMilli()
	runtime.snapshots[mainBot.RuntimeID] = OpenMausBotRuntimeTaskSnapshot{BotID: mainBot.RuntimeID, Tasks: []OpenMausBotRuntimeTask{
		{ThreadID: "ordinary_chat_01", Title: "Normal conversation", Busy: true, Activity: "working", CreatedAt: &createdAt},
		{ThreadID: "pair_thread_001", Title: "Durable bot pair", Busy: true, Activity: "working", OpenedByKind: "pair"},
		{ThreadID: conversation.RuntimeID, Title: "Explicit work", Busy: false, Activity: "idle", OpenedByKind: "work", CreatedAt: &createdAt, UpdatedAt: &updatedAt},
		{ThreadID: "archived_work_01", Title: "Archived work", OpenedByKind: "work", ArchivedAt: &updatedAt, UpdatedAt: &updatedAt},
		{ThreadID: "handoff_thread_01", Title: "Review handoff", Handoff: &OpenMausBotRuntimeTaskHandoff{ID: "handoff_12345678", State: "waiting",
			WaitingOn: &OpenMausBotTaskWaitingOn{Kind: "person", Name: "Owner"}, Why: "Need a decision", At: updatedAt}},
		{ThreadID: "routine_thread_01", Title: "Routine result", OpenedByKind: "work", RoutineRunID: "run-main-01", CreatedAt: &createdAt},
	}}
	runtime.snapshots[childBot.RuntimeID] = OpenMausBotRuntimeTaskSnapshot{BotID: childBot.RuntimeID, Tasks: []OpenMausBotRuntimeTask{
		{ThreadID: "outside_work_01", Title: "Webhook task", Busy: true, Activity: "working", Outside: true, CreatedAt: &createdAt},
	}}
	runtime.routineSnapshots[mainBot.RuntimeID] = OpenMausBotRuntimeRoutineSnapshot{BotID: mainBot.RuntimeID,
		Routines: []OpenMausBotRuntimeRoutine{{ID: "routine-main-01", BotID: mainBot.RuntimeID, Target: "bot", Name: "Daily review"}},
		Runs: []OpenMausBotRuntimeRoutineRun{
			{ID: "run-main-01", RoutineID: "routine-main-01", BotID: mainBot.RuntimeID, Status: "completed", ScheduledAt: updatedAt},
			{ID: "run-main-02", RoutineID: "routine-main-01", BotID: mainBot.RuntimeID, Status: "future-state", ScheduledAt: updatedAt},
		}}
	runtime.routineSnapshots[childBot.RuntimeID] = OpenMausBotRuntimeRoutineSnapshot{BotID: childBot.RuntimeID,
		Routines: []OpenMausBotRuntimeRoutine{}, Runs: []OpenMausBotRuntimeRoutineRun{}}
	service.runtime = runtime

	page, err := service.ListTaskFeed(context.Background(), principal, "")
	if err != nil {
		t.Fatal(err)
	}
	if page.AsOf.IsZero() || len(page.Items) != 6 {
		t.Fatalf("task feed page = %+v", page)
	}
	if page.Items[0].Status != "running" || page.Items[1].Status != "running" ||
		page.Items[0].UpdatedAt == nil || page.Items[1].UpdatedAt == nil || page.Items[0].UpdatedAt.Before(*page.Items[1].UpdatedAt) {
		t.Fatalf("running task was not sorted first: %+v", page.Items)
	}
	var sawConversationMapping, sawArchivedUnknown, sawHandoff, sawRoutine, sawUnknownRun bool
	for _, item := range page.Items {
		switch item.Title {
		case "Explicit work":
			sawConversationMapping = item.Status == "unknown" && item.ConversationID == conversation.ID
		case "Archived work":
			sawArchivedUnknown = item.Status == "unknown" && item.StatusDetail == "archived"
		case "Review handoff":
			sawHandoff = item.Source == OpenMausBotTaskFeedHandoff && item.Status == "running" && item.StatusDetail == "waiting" &&
				item.WaitingOn != nil && item.WaitingOn.Kind == "person" && item.Why == "Need a decision"
		case "Daily review":
			sawRoutine = sawRoutine || (item.Source == OpenMausBotTaskFeedRoutineRun && item.Status == "ended" && item.RoutineRunID == "run-main-01")
			if item.RoutineRunID == "run-main-02" {
				sawUnknownRun = item.Status == "unknown" && item.StatusDetail == "unknown"
			}
		}
	}
	if !sawConversationMapping || !sawArchivedUnknown || !sawHandoff || !sawRoutine || !sawUnknownRun {
		t.Fatalf("task feed omitted or misclassified records: %+v", page.Items)
	}
	for _, item := range page.Items {
		if (item.ThreadID == "routine_thread_01" && item.Source != OpenMausBotTaskFeedRoutineRun) || item.Title == "Normal conversation" || item.Title == "Durable bot pair" {
			t.Fatalf("ordinary chat or duplicate routine thread became a task: %+v", item)
		}
	}
}

func TestOpenMausBotTaskFeedRejectsForeignBotFilterAndMismatchedSnapshot(t *testing.T) {
	service, runtime, principal, mainBot, _, _ := newOpenMausBotTaskServiceForTest(t)
	service.runtime = &openMausBotTaskFeedRuntimeStub{openMausBotTaskRuntimeStub: runtime, routineSnapshots: map[string]OpenMausBotRuntimeRoutineSnapshot{
		mainBot.RuntimeID: {BotID: mainBot.RuntimeID},
	}}
	if _, err := service.ListTaskFeed(context.Background(), openMausBotTestPrincipal("u8765432"), mainBot.ID); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("foreign Bot task feed error = %v", err)
	}
	runtime.snapshots[mainBot.RuntimeID] = OpenMausBotRuntimeTaskSnapshot{BotID: "bot_ffffffffffffffffffffffffffffffff"}
	if _, err := service.ListTaskFeed(context.Background(), principal, mainBot.ID); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("mismatched Bot task snapshot error = %v", err)
	}
}

func TestOpenMausBotDelegatedTasksReconcileFromFreshParentTranscript(t *testing.T) {
	service, runtime, principal, mainBot, childBot, conversation := newOpenMausBotTaskServiceForTest(t)
	parentKey := mainBot.RuntimeID + "/" + conversation.RuntimeID
	childThread := "delegated_thread_002"
	runtime.messagesByThread[parentKey] = OpenMausBotRuntimeMessagePage{Items: []OpenMausBotRuntimeMessage{
		openMausBotDelegationParentMessage(t, "sent_message_0002", childBot.RuntimeID, childThread, "handoff_00000002", "working", 20_000),
	}}
	runtime.snapshots[childBot.RuntimeID] = OpenMausBotRuntimeTaskSnapshot{BotID: childBot.RuntimeID, Tasks: []OpenMausBotRuntimeTask{{
		ThreadID: childThread, OpenedByBotID: mainBot.RuntimeID, OpenedByThreadID: conversation.RuntimeID,
		Handoff: &OpenMausBotRuntimeTaskHandoff{ID: "handoff_00000002", State: "working", At: 20_000},
	}}}
	first, err := service.ListDelegatedTasks(context.Background(), principal, mainBot.ID, conversation.ID)
	if err != nil || first.Items[0].State != OpenMausBotDelegationWorking {
		t.Fatalf("first reconciliation = %+v, %v", first, err)
	}
	runtime.messagesByThread[parentKey] = OpenMausBotRuntimeMessagePage{Items: []OpenMausBotRuntimeMessage{
		openMausBotDelegationParentMessage(t, "sent_message_0002", childBot.RuntimeID, childThread, "handoff_00000002", "failed", 21_000),
	}}
	runtime.snapshots[childBot.RuntimeID] = OpenMausBotRuntimeTaskSnapshot{BotID: childBot.RuntimeID, Tasks: []OpenMausBotRuntimeTask{{
		ThreadID: childThread, OpenedByBotID: mainBot.RuntimeID, OpenedByThreadID: conversation.RuntimeID,
		Handoff: &OpenMausBotRuntimeTaskHandoff{ID: "handoff_00000002", State: "failed", At: 21_000},
	}}}
	second, err := service.ListDelegatedTasks(context.Background(), principal, mainBot.ID, conversation.ID)
	if err != nil || second.Items[0].State != OpenMausBotDelegationFailed || second.Items[0].StateAt.UnixMilli() != 21_000 {
		t.Fatalf("refreshed reconciliation = %+v, %v", second, err)
	}
}

func TestOpenMausBotDelegatedTasksDoNotAttachUnmatchedChildTranscript(t *testing.T) {
	service, runtime, principal, mainBot, childBot, conversation := newOpenMausBotTaskServiceForTest(t)
	parentKey := mainBot.RuntimeID + "/" + conversation.RuntimeID
	childThread := "delegated_thread_003"
	runtime.messagesByThread[parentKey] = OpenMausBotRuntimeMessagePage{Items: []OpenMausBotRuntimeMessage{
		openMausBotDelegationParentMessage(t, "sent_message_0003", childBot.RuntimeID, childThread, "handoff_00000003", "done", 30_000),
	}}
	runtime.snapshots[childBot.RuntimeID] = OpenMausBotRuntimeTaskSnapshot{BotID: childBot.RuntimeID, Tasks: []OpenMausBotRuntimeTask{{
		ThreadID: childThread, OpenedByBotID: "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", OpenedByThreadID: conversation.RuntimeID,
		Handoff: &OpenMausBotRuntimeTaskHandoff{ID: "handoff_00000003", State: "done", At: 30_000},
	}}}
	runtime.messagesByThread[childBot.RuntimeID+"/"+childThread] = OpenMausBotRuntimeMessagePage{Items: []OpenMausBotRuntimeMessage{
		openMausBotTaskMessage(t, map[string]any{"id": "reply_message_0003", "role": "bot", "kind": "text", "text": "must not attach"}),
	}}

	page, err := service.ListDelegatedTasks(context.Background(), principal, mainBot.ID, conversation.ID)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("delegated page = %+v, %v", page, err)
	}
	if page.Items[0].DetailsAvailable || page.Items[0].ResultReport != "" || len(page.Items[0].Evidence) != 0 {
		t.Fatalf("unmatched child transcript was attached: %+v", page.Items[0])
	}
	for _, call := range runtime.messageCalls {
		if call == childBot.RuntimeID+"/"+childThread {
			t.Fatalf("read unmatched child transcript: %v", runtime.messageCalls)
		}
	}
}

func TestOpenMausBotDelegatedTasksRequireOwnerAndMappedConversation(t *testing.T) {
	service, _, principal, mainBot, _, conversation := newOpenMausBotTaskServiceForTest(t)
	if _, err := service.ListDelegatedTasks(context.Background(), openMausBotTestPrincipal("u8765432"), mainBot.ID, conversation.ID); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("foreign owner read error = %v", err)
	}
	if _, err := service.ListDelegatedTasks(context.Background(), principal, mainBot.ID, "c9999999"); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("foreign conversation read error = %v", err)
	}
}

func newOpenMausBotTaskServiceForTest(t *testing.T) (*OpenMausBotService, *openMausBotTaskRuntimeStub,
	identity.Principal, OpenMausBot, OpenMausBot, OpenMausBotConversation) {
	t.Helper()
	store := newOpenMausBotMessageStoreStub()
	runtime := newOpenMausBotTaskRuntimeStub()
	service, err := NewOpenMausBotService(store, runtime)
	if err != nil {
		t.Fatal(err)
	}
	principal := openMausBotTestPrincipal("u1234567")
	mainBot, _, err := service.Create(context.Background(), principal, CreateOpenMausBotCommand{Name: "Main", IdempotencyKey: "task-main-create-1"})
	if err != nil {
		t.Fatal(err)
	}
	childBot, _, err := service.Create(context.Background(), principal, CreateOpenMausBotCommand{Name: "Collaborator", IdempotencyKey: "task-child-create-1"})
	if err != nil {
		t.Fatal(err)
	}
	conversation, _, err := service.CreateConversation(context.Background(), principal, CreateOpenMausBotConversationCommand{
		BotID: mainBot.ID, Title: "Main conversation", IdempotencyKey: "task-main-thread-create-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	return service, runtime, principal, mainBot, childBot, conversation
}

func openMausBotDelegationParentMessage(t *testing.T, messageID, childBotID, childThreadID, handoffID, state string,
	at int64) OpenMausBotRuntimeMessage {
	t.Helper()
	return openMausBotTaskMessage(t, map[string]any{"id": messageID, "role": "bot", "kind": "activity", "at": at,
		"tool":      map[string]any{"name": "Sent to collaborator", "ok": true},
		"threadRef": map[string]any{"botId": childBotID, "threadId": childThreadID, "title": "Delegated work"},
		"handoff":   map[string]any{"id": handoffID, "state": state, "at": at}})
}

func openMausBotTaskMessage(t *testing.T, value map[string]any) OpenMausBotRuntimeMessage {
	t.Helper()
	payload, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return OpenMausBotRuntimeMessage{Payload: payload}
}

func containsTaskTestSubstring(value string, substrings ...string) bool {
	for _, substring := range substrings {
		if strings.Contains(value, substring) {
			return true
		}
	}
	return false
}
