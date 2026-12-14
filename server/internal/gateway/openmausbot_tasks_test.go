package gateway

import (
	"context"
	"net/http"
	"testing"
)

func TestOpenMausBotTaskSnapshotUsesOwnerScopedPublicBotRead(t *testing.T) {
	const collaborator = openMausBotMessageTestBot
	const parent = "bot_abcdef0123456789abcdef0123456789"
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/bots/"+collaborator || r.URL.Query().Get("messages") != "0" {
			t.Fatalf("task snapshot request = %s %s", r.Method, r.URL.String())
		}
		if r.Header.Get(OpenMausBotCapabilityHeader) == "" {
			t.Fatal("owner-isolated capability was not set")
		}
		writeOpenMausBotJSON(w, http.StatusOK, `{"bot":{"id":"`+collaborator+`","tasks":[{"threadId":"delegated_thread_1","title":"Review","busy":true,"activity":"working","createdAt":1764800000000,"updatedAt":1764900000000,"openedBy":{"botId":"`+parent+`","threadId":"parent_thread_1","kind":"work","oneShot":true},"outside":true,"botApi":true,"handoff":{"id":"handoff_12345678","state":"working","waitingOn":{"kind":"bot","name":"Reviewer"},"at":1234,"why":"ignored when active"},"providerSecret":"never expose"}]}}`)
	}))
	snapshot, err := manager.GetOpenMausBotTaskSnapshot(context.Background(), openMausBotMessageTestOwner, collaborator)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.BotID != collaborator || len(snapshot.Tasks) != 1 {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	task := snapshot.Tasks[0]
	if task.ThreadID != "delegated_thread_1" || task.OpenedByBotID != parent || task.OpenedByThreadID != "parent_thread_1" ||
		!task.Busy || task.Activity != "working" || task.OpenedByKind != "work" || !task.OpenedByOneShot || !task.Outside || !task.BotAPI ||
		task.CreatedAt == nil || *task.CreatedAt != 1764800000000 || task.UpdatedAt == nil || *task.UpdatedAt != 1764900000000 || task.Handoff == nil || task.Handoff.ID != "handoff_12345678" ||
		task.Handoff.State != "working" || task.Handoff.WaitingOn == nil || task.Handoff.WaitingOn.Name != "Reviewer" {
		t.Fatalf("task projection = %+v", task)
	}
}

func TestOpenMausBotTaskSnapshotRejectsMismatchedBotAndMalformedTaskIdentity(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "different bot", body: `{"bot":{"id":"bot_ffffffffffffffffffffffffffffffff","tasks":[]}}`},
		{name: "invalid thread id", body: `{"bot":{"id":"` + openMausBotMessageTestBot + `","tasks":[{"threadId":"bad/thread"}]}}`},
		{name: "invalid parent thread id", body: `{"bot":{"id":"` + openMausBotMessageTestBot + `","tasks":[{"threadId":"delegated_thread_1","openedBy":{"botId":"bot_abcdef0123456789abcdef0123456789","threadId":"bad/thread"}}]}}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				writeOpenMausBotJSON(w, http.StatusOK, test.body)
			}))
			if _, err := manager.GetOpenMausBotTaskSnapshot(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot); err == nil {
				t.Fatal("malformed task snapshot was accepted")
			}
		})
	}
}

func TestOpenMausBotTaskSnapshotExcludesChatsAndBotPairThreads(t *testing.T) {
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeOpenMausBotJSON(w, http.StatusOK, `{"bot":{"id":"`+openMausBotMessageTestBot+`","tasks":[`+
			`{"threadId":"ordinary_thread_01","title":"Chat","busy":true,"activity":"working"},`+
			`{"threadId":"pair_thread_001","title":"Bot pair","busy":true,"activity":"working","openedBy":{"kind":"pair"}},`+
			`{"threadId":"work_thread_001","title":"Explicit work","busy":true,"activity":"working","openedBy":{"kind":"work"}}]}}`)
	}))
	snapshot, err := manager.GetOpenMausBotTaskSnapshot(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Tasks) != 1 || snapshot.Tasks[0].ThreadID != "work_thread_001" {
		t.Fatalf("non-work rows entered the internal task snapshot: %+v", snapshot.Tasks)
	}
}
