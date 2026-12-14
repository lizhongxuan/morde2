package app

import (
	"context"
	"testing"
	"time"
)

func TestOpenMausBotTaskFeedLinksOnlyOwnerMappedHandoffs(t *testing.T) {
	service, base, principal, main, child, conversation := newOpenMausBotTaskServiceForTest(t)
	service.runtime = &openMausBotTaskFeedRuntimeStub{openMausBotTaskRuntimeStub: base,
		routineSnapshots: map[string]OpenMausBotRuntimeRoutineSnapshot{
			main.RuntimeID: {BotID: main.RuntimeID}, child.RuntimeID: {BotID: child.RuntimeID},
		}}
	base.snapshots[main.RuntimeID] = OpenMausBotRuntimeTaskSnapshot{BotID: main.RuntimeID}
	task := OpenMausBotRuntimeTask{
		ThreadID: "child_work_01", Title: "Review", OpenedByBotID: main.RuntimeID, OpenedByThreadID: conversation.RuntimeID,
		Handoff: &OpenMausBotRuntimeTaskHandoff{ID: "check_001", State: "working", At: time.Now().UnixMilli()},
	}
	other := task
	other.ThreadID, other.OpenedByThreadID = "child_work_02", "unknown_parent_thread"
	other.Handoff = &OpenMausBotRuntimeTaskHandoff{ID: "check_002", State: "working", At: task.Handoff.At}
	base.snapshots[child.RuntimeID] = OpenMausBotRuntimeTaskSnapshot{BotID: child.RuntimeID, Tasks: []OpenMausBotRuntimeTask{other, task}}
	for _, filter := range []string{"", child.ID} {
		page, err := service.ListTaskFeed(context.Background(), principal, filter)
		if err != nil || len(page.Items) != 2 {
			t.Fatalf("filter=%q count=%d err=%v", filter, len(page.Items), err)
		}
		for _, item := range page.Items {
			if item.BotID != child.ID || item.ConversationID != "" {
				t.Fatalf("parent mapped as child: %+v", item)
			}
			if item.ThreadID == task.ThreadID {
				if item.MainBotID != main.ID || item.MainConversationID != conversation.ID || item.DelegationID != task.Handoff.ID {
					t.Fatalf("wrong link: %+v", item)
				}
			} else if item.DelegationID != "" || item.MainBotID != "" || item.MainConversationID != "" {
				t.Fatalf("unmapped parent leaked a link: %+v", item)
			}
		}
	}
}

func TestOpenMausBotDelegationReceiptsExcludeOtherAssignmentsAndPartialReplies(t *testing.T) {
	message := func(body map[string]any) OpenMausBotRuntimeMessage {
		body["role"] = "bot"
		return openMausBotTaskMessage(t, body)
	}
	page := OpenMausBotRuntimeMessagePage{HasMore: true, Items: []OpenMausBotRuntimeMessage{
		message(map[string]any{"kind": "text", "text": "old report", "turnTerminal": true}),
		message(map[string]any{"kind": "activity", "id": "tool_previous", "tool": map[string]any{"name": "Write", "ok": true}}),
		message(map[string]any{"kind": "text", "roomRequest": map[string]any{"id": "current", "phase": "request"}, "text": "assignment"}),
		message(map[string]any{"kind": "text", "turnId": "turn_current", "text": "streaming draft"}),
		message(map[string]any{"kind": "text", "turnId": "turn_current", "turnTerminal": true, "turnSucceeded": false, "text": "interrupted"}),
		message(map[string]any{"kind": "activity", "id": "tool_current", "tool": map[string]any{"name": "Read", "ok": true}}),
	}}
	if report, evidence, truncated := projectOpenMausBotTaskReceipts(page, "current"); report != "" || len(evidence) != 1 ||
		evidence[0].MessageID != "tool_current" || truncated {
		t.Fatalf("unexpected partial result: %q %+v truncated=%v", report, evidence, truncated)
	}
	if report, evidence, _ := projectOpenMausBotTaskReceipts(page, "different"); report != "" || len(evidence) != 0 {
		t.Fatalf("cross-assignment receipt: %q %+v", report, evidence)
	}
	page.Items = page.Items[3:]
	if report, evidence, truncated := projectOpenMausBotTaskReceipts(page, "current"); report != "" || len(evidence) != 0 || !truncated {
		t.Fatalf("unbound partial history: %q %+v truncated=%v", report, evidence, truncated)
	}
}
