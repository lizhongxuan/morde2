package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"morde/server/internal/domain"
)

type timelinePages struct {
	OpenMausBotMessageRuntime
	calls []string
	pages map[string]OpenMausBotRuntimeMessagePage
}

func (p *timelinePages) ListOpenMausBotMessages(_ context.Context, owner, bot, thread, before string, limit int) (OpenMausBotRuntimeMessagePage, error) {
	if owner != "u1234567" || bot != "test-bot" || thread != "test-thread" || limit != 200 {
		return OpenMausBotRuntimeMessagePage{}, fmt.Errorf("wrong reader binding")
	}
	p.calls = append(p.calls, before)
	return p.pages[before], nil
}

func traceRow(id, parent, fields string) OpenMausBotRuntimeMessage {
	return OpenMausBotRuntimeMessage{Payload: json.RawMessage(fmt.Sprintf(`{"id":%q,"parentId":%q,"at":123456789,%s}`, id, parent, fields))}
}

func TestOpenMausBotTaskTimelineBranchReceipts(t *testing.T) {
	leaf := "final_0001"
	p := &timelinePages{pages: map[string]OpenMausBotRuntimeMessagePage{
		"": {ActiveLeafID: &leaf, HasMore: true, Items: []OpenMausBotRuntimeMessage{
			traceRow("tool_00002", "tool_00001", `"role":"bot","kind":"activity","tool":{"name":"Read","ok":false,"output":"private","clipped":true}`),
			traceRow("fork_00001", "tool_00002", `"role":"bot","kind":"activity","tool":{"name":"Sibling","ok":true}`),
			traceRow(leaf, "tool_00002", `"role":"bot","kind":"text","turnTerminal":true,"turnSucceeded":true,"text":"private"`),
		}},
		"tool_00002": {Items: []OpenMausBotRuntimeMessage{
			traceRow("user_00001", "", `"role":"user","kind":"text","text":"private"`),
			traceRow("auth_00001", "user_00001", `"role":"bot","kind":"options","card":{"requestType":"permission","tool":"Read","answered":"allow"}`),
			traceRow("tool_00001", "auth_00001", `"role":"bot","kind":"activity","tool":{"name":"Read","ok":true,"input":"private","output":""}`),
		}},
	}}
	item := OpenMausBotTaskFeedItem{runtimeBotID: "test-bot", ThreadID: "test-thread"}
	read := func() ([]OpenMausBotTaskEvent, bool, error) { return readTaskBranch(t.Context(), p, "u1234567", item) }
	events, partial, err := read()
	if err != nil || partial || len(events) != 5 || len(p.calls) != 2 || p.calls[1] != "tool_00002" {
		t.Fatalf("history: %#v %v %v", events, partial, err)
	}
	raw, _ := json.Marshal(events)
	if strings.Contains(string(raw), "private") || strings.Contains(string(raw), "Sibling") || events[0].Kind != "request" || events[1].Title != "已允许本次操作" ||
		events[2].ToolName != "Read" || events[2].Outcome != "ok" || *events[2].InputSize != 7 || *events[2].OutputSize != 0 ||
		events[3].ToolName != "Read" || events[3].Outcome != "failed" || !events[3].Clipped || events[4].Kind != "reply" || events[4].At.UnixMilli() != 123456789 {
		t.Fatal(string(raw))
	}
	p.pages["tool_00002"] = p.pages[""]
	if _, _, err = read(); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatal("repeated cursor accepted")
	}
	delete(p.pages, "tool_00002")
	if events, partial, err = read(); err != nil || !partial || len(events) != 2 {
		t.Fatal("missing page not marked")
	}
	item.assignmentID = "handoff_01"
	if events, partial, err = read(); err != nil || !partial || len(events) != 0 {
		t.Fatal("unverified assignment exposed")
	}
	page := OpenMausBotRuntimeMessagePage{Items: []OpenMausBotRuntimeMessage{
		traceRow("prior_0001", "", `"role":"bot","kind":"activity","tool":{"name":"Prior"}`),
		traceRow("tool_00001", "prior_0001", `"role":"bot","kind":"activity","roomRequest":{"id":"handoff_01","phase":"request"}`),
	}}
	p.pages["tool_00002"] = page
	if events, partial, err = read(); err != nil || partial || len(events) != 3 || events[0].Kind != "handoff" {
		t.Fatal("assignment boundary missed")
	}
	item.assignmentID = "other"
	if events, partial, err = read(); err != nil || !partial || len(events) != 0 {
		t.Fatal("wrong assignment exposed")
	}
}

func TestOpenMausBotTaskTimelineReceiptBranch(t *testing.T) {
	leaf := "tool_00002"
	page := OpenMausBotRuntimeMessagePage{ActiveLeafID: &leaf, Items: []OpenMausBotRuntimeMessage{
		traceRow("assign_001", "", `"role":"bot","kind":"activity","roomRequest":{"id":"current","phase":"request"}`),
		traceRow("fork_00001", "assign_001", `"role":"bot","kind":"activity","tool":{"name":"Write","ok":true}`),
		traceRow("fork_00002", "fork_00001", `"role":"bot","kind":"text","text":"unrelated"`),
		traceRow(leaf, "assign_001", `"role":"bot","kind":"activity","tool":{"name":"Read","ok":true}`),
	}}
	if report, events, partial := projectOpenMausBotTaskReceipts(page, "current"); report != "" || partial || len(events) != 1 || events[0].ToolName != "Read" {
		t.Fatal("wrong receipt branch")
	}
	page.Items = page.Items[1:]
	if report, events, partial := projectOpenMausBotTaskReceipts(page, "current"); report != "" || !partial || len(events) != 0 {
		t.Fatal("unbound receipts exposed")
	}
}

func TestOpenMausBotTaskTimelineRequiresVisibleWork(t *testing.T) {
	s, base, principal, bot, _, conversation := newOpenMausBotTaskServiceForTest(t)
	now := time.Now().UnixMilli()
	runtime := &openMausBotTaskFeedRuntimeStub{openMausBotTaskRuntimeStub: base, routineSnapshots: map[string]OpenMausBotRuntimeRoutineSnapshot{
		bot.RuntimeID: {BotID: bot.RuntimeID, Routines: []OpenMausBotRuntimeRoutine{{BotID: bot.RuntimeID, Target: "bot", ID: "routine-main-01", Name: "Test"}},
			Runs: []OpenMausBotRuntimeRoutineRun{{BotID: bot.RuntimeID, RoutineID: "routine-main-01", ID: "run-main-01", ScheduledAt: now, StartedAt: &now, FinishedAt: &now, Status: "failed"}}},
	}}
	s.runtime = runtime
	base.snapshots[bot.RuntimeID] = OpenMausBotRuntimeTaskSnapshot{BotID: bot.RuntimeID, Tasks: []OpenMausBotRuntimeTask{
		{ThreadID: conversation.RuntimeID}, {ThreadID: "work_thread", OpenedByKind: "work", CreatedAt: &now},
	}}
	id := bot.ID + ":wire_task:work_thread"
	if _, err := s.TaskTimeline(t.Context(), openMausBotTestPrincipal("u8765432"), bot.ID, id); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatal(err)
	}
	for _, forged := range []string{bot.ID + ":wire_task:" + conversation.RuntimeID, "work_thread", bot.ID + ":handoff:work_thread"} {
		if _, err := s.TaskTimeline(t.Context(), principal, bot.ID, forged); domain.CodeOf(err) != domain.CodeNotFound {
			t.Fatal(err)
		}
	}
	page, err := s.TaskTimeline(t.Context(), principal, bot.ID, bot.ID+":routine_run:run-main-01")
	if err != nil || page.Linked || len(page.Items) != 2 || page.Items[1].Outcome != "failed" || len(base.messageCalls) != 0 {
		t.Fatalf("unlinked run: %+v %v", page, err)
	}
	page, err = s.TaskTimeline(t.Context(), principal, bot.ID, id)
	if err != nil || !page.Linked || page.Truncated || len(page.Items) != 1 || len(base.messageCalls) != 1 || base.messageCalls[0] != bot.RuntimeID+"/work_thread" {
		t.Fatalf("work: %+v %v", page, err)
	}
}

func TestOpenMausBotTaskTimelineUsesRedactedStepOnly(t *testing.T) {
	for _, tc := range []struct{ activity, target, want string }{
		{"command", "npm test", "程序 · npm"},
		{"read", "说明.md", "文件 · 说明.md"},
		{"read", "/private/user/.env", ""},
		{"fetch", "example.org", "站点 · example.org"},
		{"web", "public docs", "检索 · public docs"},
		{"read", "secret=example", ""},
		{"web", "Bearer synthetic", ""},
		{"tool", "opaque", ""},
	} {
		step := taskToolStep{Activity: tc.activity, Target: tc.target}
		if got := step.description(); got != tc.want {
			t.Fatalf("%s target: %q", tc.activity, got)
		}
	}
}

func TestOpenMausBotTaskTimelineClassifiesActivity(t *testing.T) {
	for _, tc := range []struct{ name, kind, outcome string }{
		{"Bash", "tool", "unknown"}, {"mcp__docs__search", "tool", "unknown"},
		{"notice: private", "activity", ""}, {"error: private", "activity", "failed"}, {"stopped: private", "activity", "cancelled"},
		{"Resumed with private", "activity", ""}, {"morde__file_read__private", "activity", ""},
	} {
		var row taskTraceMessage
		if err := json.Unmarshal(traceRow("tool_00001", "", fmt.Sprintf(`"role":"bot","kind":"activity","tool":{"name":%q}`, tc.name)).Payload, &row); err != nil {
			t.Fatal(err)
		}
		e := row.event()
		if e.Kind != tc.kind || e.Outcome != tc.outcome || strings.Contains(fmt.Sprint(e), "private") {
			t.Fatalf("unexpected event %+v", e)
		}
	}
}
