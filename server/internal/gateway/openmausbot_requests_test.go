package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

func TestValidOpenMausBotClientPathIncludesOnlyRequestActions(t *testing.T) {
	thread := openMausBotMessageTestThread
	bot := openMausBotMessageTestBot
	sendID := openMausBotMessageTestSendID
	for _, path := range []string{
		"/api/threads/" + thread + "/respond",
		"/api/bots/" + bot + "/requests/" + sendID + "?threadId=" + thread,
		"/api/bots/" + bot + "/requests/" + sendID + "/interrupt",
	} {
		if !validOpenMausBotClientPath(path) {
			t.Errorf("valid request path rejected: %q", path)
		}
	}
	for _, path := range []string{
		"/api/threads/" + thread + "/respond?requestId=x",
		"/api/threads/" + thread + "/respond/extra",
		"/api/bots/" + bot + "/requests/" + sendID + "?threadId=" + thread + "&threadId=" + thread,
		"/api/bots/" + bot + "/requests/" + sendID + "?threadId=other_thread_123&botId=" + bot,
		"/api/bots/" + bot + "/requests/" + sendID + "/interrupt?threadId=" + thread,
		"/api/bots/" + bot + "/requests/invalid-send-id?threadId=" + thread,
		"/api/bots/" + bot + "/requests/" + sendID + "/interrupt/extra",
	} {
		if validOpenMausBotClientPath(path) {
			t.Errorf("unsafe request path accepted: %q", path)
		}
	}
}

func TestOpenMausBotRespondRequestUsesThreadResponseContract(t *testing.T) {
	var responseCalled bool
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/bots/"+openMausBotMessageTestBot {
			writeOpenMausBotJSON(w, http.StatusOK, openMausBotMessageBotEnvelope())
			return
		}
		if r.URL.Path != "/api/threads/"+openMausBotMessageTestThread+"/respond" || r.Method != http.MethodPost {
			t.Errorf("unexpected response route: %s %s", r.Method, r.URL.RequestURI())
			http.NotFound(w, r)
			return
		}
		responseCalled = true
		if r.URL.RawQuery != "" || r.Header.Get(OpenMausBotCapabilityHeader) == "" {
			t.Errorf("respond query/header = %q / %q", r.URL.RawQuery, r.Header.Get(OpenMausBotCapabilityHeader))
		}
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode respond body: %v", err)
		}
		if len(body) != 2 || string(body["requestId"]) != `"request_12345678"` || string(body["behavior"]) != `"allow"` {
			t.Errorf("respond body = %s", mustMarshalRequestTest(t, body))
		}
		writeOpenMausBotJSON(w, http.StatusOK, `{"ok":true,"outcome":"allowed-once","alreadySettled":false}`)
	}))
	receipt, unknown, err := manager.RespondOpenMausBotRequest(context.Background(), openMausBotMessageTestOwner,
		openMausBotMessageTestBot, openMausBotMessageTestThread, "request_12345678", "allow", "")
	if err != nil || unknown || receipt.AlreadySettled || !responseCalled {
		t.Fatalf("response receipt=%+v unknown=%t called=%t err=%v", receipt, unknown, responseCalled, err)
	}
}

func TestOpenMausBotRespondDoesNotRetryAmbiguousOutcome(t *testing.T) {
	respondCalls := 0
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/bots/"+openMausBotMessageTestBot {
			writeOpenMausBotJSON(w, http.StatusOK, openMausBotMessageBotEnvelope())
			return
		}
		if r.URL.Path == "/api/threads/"+openMausBotMessageTestThread+"/respond" {
			respondCalls++
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		t.Errorf("unexpected path %q", r.URL.RequestURI())
	}))
	_, unknown, err := manager.RespondOpenMausBotRequest(context.Background(), openMausBotMessageTestOwner,
		openMausBotMessageTestBot, openMausBotMessageTestThread, "request_12345678", "deny", "")
	if unknown || err == nil || respondCalls != 1 {
		t.Fatalf("unknown respond: unknown=%t calls=%d err=%v", unknown, respondCalls, err)
	}
	var unknownOutcome *app.OpenMausBotUnknownActionOutcomeError
	if !errorAs(err, &unknownOutcome) {
		t.Fatalf("respond error is not marked ambiguous: %v", err)
	}
}

func TestOpenMausBotGuardedStopUsesExactSnapshotAndAcceptsAlreadyStopped(t *testing.T) {
	tests := []struct {
		name    string
		outcome string
		already bool
	}{
		{name: "stopped", outcome: "stopped"},
		{name: "already stopped", outcome: "already-stopped", already: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var gotSnapshot, gotInterrupt bool
			manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/bots/" + openMausBotMessageTestBot:
					writeOpenMausBotJSON(w, http.StatusOK, openMausBotMessageBotEnvelope())
				case "/api/bots/" + openMausBotMessageTestBot + "/requests/" + openMausBotMessageTestSendID:
					gotSnapshot = true
					if r.Method != http.MethodGet || r.URL.Query().Get("threadId") != openMausBotMessageTestThread || len(r.URL.Query()) != 1 {
						t.Errorf("snapshot request = %s %s", r.Method, r.URL.RequestURI())
					}
					writeOpenMausBotJSON(w, http.StatusOK, mustMarshalRequestTest(t, openMausBotStopSnapshotForTest()))
				case "/api/bots/" + openMausBotMessageTestBot + "/requests/" + openMausBotMessageTestSendID + "/interrupt":
					gotInterrupt = true
					if r.Method != http.MethodPost || r.URL.RawQuery != "" {
						t.Errorf("interrupt request = %s %s", r.Method, r.URL.RequestURI())
					}
					var body map[string]json.RawMessage
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("decode interrupt body: %v", err)
					}
					want := map[string]string{"threadId": `"` + openMausBotMessageTestThread + `"`,
						"messageId": `"` + openMausBotStopTestMessageID + `"`, "expectedActiveLeafId": `"message_12345678"`,
						"expectedTurnId": `"turn_12345678"`, "expectedExecutionId": `"exec_12345678"`}
					if len(body) != len(want) {
						t.Errorf("interrupt body keys = %v", body)
					}
					for key, expected := range want {
						if string(body[key]) != expected {
							t.Errorf("interrupt body[%s]=%s want %s", key, body[key], expected)
						}
					}
					writeOpenMausBotJSON(w, http.StatusOK, `{"ok":true,"outcome":"`+test.outcome+`"}`)
				default:
					t.Errorf("unexpected path %q", r.URL.RequestURI())
					http.NotFound(w, r)
				}
			}))
			receipt, unknown, err := manager.StopOpenMausBotTurn(context.Background(), openMausBotMessageTestOwner,
				openMausBotMessageTestBot, openMausBotMessageTestThread, openMausBotMessageTestSendID)
			if err != nil || unknown || !receipt.Stopped || receipt.AlreadyStopped != test.already || !gotSnapshot || !gotInterrupt {
				t.Fatalf("stop receipt=%+v unknown=%t snapshot=%t interrupt=%t err=%v", receipt, unknown, gotSnapshot, gotInterrupt, err)
			}
		})
	}
}

func TestOpenMausBotGuardedStopRejectsStaleSnapshotAndNeverInterrupts(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{name: "settled", mutate: func(value map[string]any) { value["phase"] = "settled" }},
		{name: "untracked", mutate: func(value map[string]any) { value["phase"] = "untracked" }},
		{name: "different message", mutate: func(value map[string]any) { value["messageId"] = "another_message_123" }},
		{name: "different send", mutate: func(value map[string]any) { stopSnapshotMessages(value)[0]["sendId"] = "another_send_12345678" }},
		{name: "missing source", mutate: func(value map[string]any) { value["messages"] = []map[string]any{} }},
		{name: "wrong role", mutate: func(value map[string]any) { stopSnapshotMessages(value)[0]["role"] = "bot" }},
		{name: "wrong kind", mutate: func(value map[string]any) { stopSnapshotMessages(value)[0]["kind"] = "activity" }},
		{name: "steered source", mutate: func(value map[string]any) { stopSnapshotMessages(value)[0]["steered"] = true }},
		{name: "peer request", mutate: func(value map[string]any) { stopSnapshotMessages(value)[0]["peerAsk"] = map[string]any{"id": "peer"} }},
		{name: "duplicate message", mutate: func(value map[string]any) { stopSnapshotMessages(value)[1]["id"] = openMausBotStopTestMessageID }},
		{name: "duplicate send", mutate: func(value map[string]any) { stopSnapshotMessages(value)[1]["sendId"] = openMausBotMessageTestSendID }},
		{name: "another user request", mutate: func(value map[string]any) { stopSnapshotMessages(value)[1]["role"] = "user" }},
		{name: "different parent", mutate: func(value map[string]any) { stopSnapshotMessages(value)[1]["parentId"] = "different_parent_123" }},
		{name: "different leaf", mutate: func(value map[string]any) { value["activeLeafId"] = "different_leaf_123" }},
		{name: "missing leaf", mutate: func(value map[string]any) { value["activeLeafId"] = nil }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			interruptCalls := 0
			manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/bots/"+openMausBotMessageTestBot {
					writeOpenMausBotJSON(w, http.StatusOK, openMausBotMessageBotEnvelope())
					return
				}
				if r.URL.Path == "/api/bots/"+openMausBotMessageTestBot+"/requests/"+openMausBotMessageTestSendID {
					snapshot := openMausBotStopSnapshotForTest()
					test.mutate(snapshot)
					writeOpenMausBotJSON(w, http.StatusOK, mustMarshalRequestTest(t, snapshot))
					return
				}
				if strings.HasSuffix(r.URL.Path, "/interrupt") {
					interruptCalls++
				}
				t.Errorf("unexpected path %q", r.URL.RequestURI())
				http.NotFound(w, r)
			}))
			_, _, err := manager.StopOpenMausBotTurn(context.Background(), openMausBotMessageTestOwner,
				openMausBotMessageTestBot, openMausBotMessageTestThread, openMausBotMessageTestSendID)
			if domain.CodeOf(err) != domain.CodeConflict || interruptCalls != 0 {
				t.Fatalf("stale snapshot err=%v code=%s interruptCalls=%d", err, domain.CodeOf(err), interruptCalls)
			}
		})
	}
}

func TestOpenMausBotGuardedStopPropagatesUpstreamSnapshotDriftAsConflict(t *testing.T) {
	interruptCalls := 0
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/bots/"+openMausBotMessageTestBot {
			writeOpenMausBotJSON(w, http.StatusOK, openMausBotMessageBotEnvelope())
			return
		}
		if strings.HasSuffix(r.URL.Path, "/interrupt") {
			interruptCalls++
			_, _ = io.Copy(io.Discard, r.Body)
			writeOpenMausBotJSON(w, http.StatusConflict, `{"error":"request snapshot changed"}`)
			return
		}
		if strings.Contains(r.URL.Path, "/requests/") {
			snapshot := openMausBotStopSnapshotForTest()
			snapshot["phase"] = "waiting"
			snapshot["activeTurnId"] = nil
			snapshot["executionId"] = nil
			writeOpenMausBotJSON(w, http.StatusOK, mustMarshalRequestTest(t, snapshot))
			return
		}
		t.Errorf("unexpected path %q", r.URL.RequestURI())
	}))
	_, _, err := manager.StopOpenMausBotTurn(context.Background(), openMausBotMessageTestOwner,
		openMausBotMessageTestBot, openMausBotMessageTestThread, openMausBotMessageTestSendID)
	if domain.CodeOf(err) != domain.CodeConflict || interruptCalls != 1 {
		t.Fatalf("snapshot drift err=%v code=%s interruptCalls=%d", err, domain.CodeOf(err), interruptCalls)
	}
}

func TestOpenMausBotGuardedStopRejectsWrongBotAndThread(t *testing.T) {
	for _, test := range []struct {
		name     string
		envelope string
		want     domain.ErrorCode
	}{
		{name: "wrong bot", envelope: `{"bot":{"id":"bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","name":"Other","tasks":[]}}`, want: domain.CodeConflict},
		{name: "wrong thread", envelope: `{"bot":{"id":"` + openMausBotMessageTestBot + `","name":"Test","tasks":[]}}`, want: domain.CodeNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			requests := 0
			manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/bots/"+openMausBotMessageTestBot {
					writeOpenMausBotJSON(w, http.StatusOK, test.envelope)
					return
				}
				requests++
				http.NotFound(w, r)
			}))
			_, _, err := manager.StopOpenMausBotTurn(context.Background(), openMausBotMessageTestOwner,
				openMausBotMessageTestBot, openMausBotMessageTestThread, openMausBotMessageTestSendID)
			if domain.CodeOf(err) != test.want || requests != 0 {
				t.Fatalf("wrong target: err=%v code=%s subsequent requests=%d", err, domain.CodeOf(err), requests)
			}
		})
	}
}

// The opt-in test starts a temporary OpenMausBot process and a local synthetic
// model endpoint. Run it with OS network policy restricting egress to loopback.
func TestOpenMausBotGuardedStopRealRuntime(t *testing.T) {
	if os.Getenv("MORDE_OPENMAUSBOT_STOP_E2E") != "1" {
		t.Skip("set MORDE_OPENMAUSBOT_STOP_E2E=1 to exercise an isolated local OpenMausBot process")
	}
	nodeBinary, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is not installed")
	}
	projectRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(projectRoot, "runtime", "openmausbot", "node_modules")); err != nil {
		t.Skip("vendored OpenMausBot dependencies are not installed")
	}
	started := make(chan struct{}, 1)
	cancelled := make(chan struct{}, 1)
	release := make(chan struct{})
	modelAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/model/v1/chat/completions" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
			select {
			case cancelled <- struct{}{}:
			default:
			}
		case <-release:
		}
	}))
	defer modelAPI.Close()
	defer close(release)

	const ownerID = "u1234567"
	const botID = "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	manager, err := NewOpenMausBotManager(OpenMausBotManagerOptions{
		ProjectRoot: projectRoot, DataRoot: t.TempDir(), NodeBinary: nodeBinary, StartupTimeout: 45 * time.Second,
		ModelGatewayURL: modelAPI.URL + "/api/model/v1",
		ModelIDsForUser: func(userID string) ([]string, error) {
			if userID == ownerID {
				return []string{"p1234567"}, nil
			}
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("initialize isolated OpenMausBot runtime: %v", err)
	}
	defer stopTestManagerChildren(manager)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	bot, err := manager.EnsureOpenMausBot(ctx, ownerID, botID, "Stop test", "Synthetic test")
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := manager.CreateOpenMausBotConversation(ctx, ownerID, bot.ID, "Stop test", "stop-test-conversation-001")
	if err != nil {
		t.Fatal(err)
	}
	sendID := "morde_" + strings.Repeat("a", 64)
	capability := app.OpenMausBotModelCapabilityPrefix + strings.Repeat("a", 43)
	sent, err := manager.SendOpenMausBotMessageWithModelCapability(ctx, ownerID, bot.ID, conversation.ID, sendID, "Synthetic stop test", capability)
	if err != nil || sent.RuntimeMessageID == "" || sent.RuntimeMessageID == sendID {
		t.Fatalf("runtime send identity: receipt=%+v err=%v", sent, err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatalf("synthetic model request did not start: %v", ctx.Err())
	}
	wrongSendID := "morde_" + strings.Repeat("b", 64)
	if _, _, err := manager.StopOpenMausBotTurn(ctx, ownerID, bot.ID, conversation.ID, wrongSendID); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("wrong request target was not rejected: %v", err)
	}
	select {
	case <-cancelled:
		t.Fatal("wrong request stopped the active model call")
	default:
	}
	receipt, unknown, err := manager.StopOpenMausBotTurn(ctx, ownerID, bot.ID, conversation.ID, sendID)
	if err != nil || unknown || !receipt.Stopped {
		t.Fatalf("real runtime stop: receipt=%+v unknown=%t err=%v", receipt, unknown, err)
	}
	select {
	case <-cancelled:
	case <-ctx.Done():
		t.Fatalf("stopped runtime did not cancel its local model request: %v", ctx.Err())
	}
}

const openMausBotStopTestMessageID = "e731686d-91bd-4fbe-83ad-e580e116ea00"

func openMausBotStopSnapshotForTest() map[string]any {
	return map[string]any{
		"messageId": openMausBotStopTestMessageID, "activeLeafId": "message_12345678", "phase": "working",
		"activeTurnId": "turn_12345678", "executionId": "exec_12345678",
		"messages": []map[string]any{
			{"id": openMausBotStopTestMessageID, "sendId": openMausBotMessageTestSendID, "role": "user", "kind": "text"},
			{"id": "message_12345678", "parentId": openMausBotStopTestMessageID, "role": "bot", "kind": "text"},
		},
	}
}

func stopSnapshotMessages(snapshot map[string]any) []map[string]any {
	return snapshot["messages"].([]map[string]any)
}

func mustMarshalRequestTest(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func errorAs(err error, target any) bool {
	return errors.As(err, target)
}
