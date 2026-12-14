package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

const (
	openMausBotMessageTestOwner  = "u1234567"
	openMausBotMessageTestBot    = "bot_0123456789abcdef0123456789abcdef"
	openMausBotMessageTestThread = "thread_12345678"
	openMausBotMessageTestSendID = "morde_0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
)

func newOpenMausBotMessageTestManager(t *testing.T, handler http.Handler) (*OpenMausBotManager, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	_, portText, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	manager := &OpenMausBotManager{instances: map[string]*openMausBotManagedInstance{}}
	manager.instances[openMausBotUserKey(openMausBotMessageTestOwner)] = &openMausBotManagedInstance{
		handler: http.NotFoundHandler(),
		state:   openMausBotInstanceState{Port: port, Capability: "morde_test_message_capability_0123456789abcdef"},
		done:    make(chan struct{}), checked: time.Now(),
	}
	return manager, server
}

func writeOpenMausBotJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

func openMausBotMessageBotEnvelope() string {
	return `{"bot":{"id":"` + openMausBotMessageTestBot + `","name":"Test Bot","tasks":[{"threadId":"` + openMausBotMessageTestThread + `","title":"Test thread"}]}}`
}

func TestOpenMausBotMessagesListUsesBoundThreadAndPreservesNullableLeaf(t *testing.T) {
	var sawBotRead, sawMessages bool
	manager, server := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(OpenMausBotCapabilityHeader) != "morde_test_message_capability_0123456789abcdef" {
			t.Errorf("capability header = %q", r.Header.Get(OpenMausBotCapabilityHeader))
		}
		switch r.URL.Path {
		case "/api/bots/" + openMausBotMessageTestBot:
			sawBotRead = true
			if r.URL.Query().Get("messages") != "0" {
				t.Errorf("Bot metadata query = %q", r.URL.RawQuery)
			}
			writeOpenMausBotJSON(w, http.StatusOK, openMausBotMessageBotEnvelope())
		case "/api/threads/" + openMausBotMessageTestThread + "/messages":
			sawMessages = true
			if r.Method != http.MethodGet || r.URL.Query().Get("limit") != "25" || r.URL.Query().Get("before") != "cursor_12345678" {
				t.Errorf("message request = %s %s", r.Method, r.URL.RequestURI())
			}
			writeOpenMausBotJSON(w, http.StatusOK, `{"messages":[{"id":"message_12345678","sendId":"`+openMausBotMessageTestSendID+`","role":"user","kind":"text","text":"hello"}],"hasMore":true,"activeLeafId":null,"activeSendId":"`+openMausBotMessageTestSendID+`"}`)
		default:
			t.Errorf("unexpected path %s", r.URL.RequestURI())
			http.NotFound(w, r)
		}
	}))
	page, err := manager.ListOpenMausBotMessages(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot, openMausBotMessageTestThread, "cursor_12345678", 25)
	if err != nil {
		t.Fatal(err)
	}
	if !sawBotRead || !sawMessages || !page.HasMore || page.ActiveLeafID != nil || page.ActiveSendID == nil || *page.ActiveSendID != openMausBotMessageTestSendID || len(page.Items) != 1 {
		t.Fatalf("page = %#v botRead=%t messages=%t", page, sawBotRead, sawMessages)
	}
	if page.Items[0].SendID != openMausBotMessageTestSendID || !json.Valid(page.Items[0].Payload) || !strings.Contains(string(page.Items[0].Payload), `"text":"hello"`) {
		t.Fatalf("message = %#v", page.Items[0])
	}
	if !strings.HasPrefix(server.URL, "http://127.0.0.1:") && !strings.HasPrefix(server.URL, "http://[::1]:") {
		// httptest may choose a non-loopback hostname only when explicitly configured;
		// requests are still sent to the manager's fixed loopback address.
		t.Logf("test server listener: %s", server.URL)
	}
}

func TestOpenMausBotMessagesRejectsWrongBotThreadAndInvalidPaths(t *testing.T) {
	calls := 0
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path == "/api/bots/"+openMausBotMessageTestBot {
			writeOpenMausBotJSON(w, http.StatusOK, `{"bot":{"id":"`+openMausBotMessageTestBot+`","name":"Test Bot","tasks":[]}}`)
			return
		}
		t.Errorf("unexpected request %s", r.URL.RequestURI())
	}))
	_, err := manager.ListOpenMausBotMessages(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot, openMausBotMessageTestThread, "", 20)
	if domain.CodeOf(err) != domain.CodeNotFound || calls != 1 {
		t.Fatalf("wrong-thread error=%v code=%s calls=%d", err, domain.CodeOf(err), calls)
	}
	if _, err := manager.ListOpenMausBotMessages(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot, "../other-thread", "", 20); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("invalid thread error = %v", err)
	}
	for _, path := range []string{
		"/api/threads/" + openMausBotMessageTestThread + "/messages?limit=20&before=x",
		"/api/threads/" + openMausBotMessageTestThread + "/messages?limit=20&before=cursor_12345678&bot=other",
		"/api/events?frames=whole&screens=off&since=cursor",
		"/api/events?frames=thread&screens=off&since=x%0d%0a",
	} {
		if validOpenMausBotClientPath(path) {
			t.Errorf("unsafe client path accepted: %q", path)
		}
	}
}

func TestOpenMausBotMessagesResponseSizeIsBounded(t *testing.T) {
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/bots/"+openMausBotMessageTestBot {
			writeOpenMausBotJSON(w, http.StatusOK, openMausBotMessageBotEnvelope())
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"messages":[{"text":"%s"}]}`, strings.Repeat("x", openMausBotResponseLimit))
	}))
	_, err := manager.ListOpenMausBotMessages(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot, openMausBotMessageTestThread, "", 50)
	if err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("oversized response error = %v", err)
	}
}

func TestOpenMausBotMessagesSendNormalizesImmediateAndQueuedReceipts(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		queued  bool
		message string
		queue   string
	}{
		{name: "immediate", body: `{"ok":true,"threadId":"` + openMausBotMessageTestThread + `","message":{"id":"message_12345678","sendId":"` + openMausBotMessageTestSendID + `"}}`, message: "message_12345678"},
		{name: "queued", body: `{"ok":true,"queued":true,"queueId":"queue_12345678","threadId":"` + openMausBotMessageTestThread + `"}`, queued: true, queue: "queue_12345678"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/bots/"+openMausBotMessageTestBot+"/messages" {
					t.Errorf("request = %s %s", r.Method, r.URL.RequestURI())
				}
				if got := r.Header.Get("Content-Type"); got != "application/json" {
					t.Errorf("Content-Type = %q", got)
				}
				var body struct {
					ThreadID string `json:"threadId"`
					SendID   string `json:"sendId"`
					Text     string `json:"text"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ThreadID != openMausBotMessageTestThread || body.SendID != openMausBotMessageTestSendID || body.Text != "hello" {
					t.Errorf("request body = %#v, err=%v", body, err)
				}
				writeOpenMausBotJSON(w, http.StatusAccepted, test.body)
			}))
			receipt, err := manager.SendOpenMausBotMessage(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot, openMausBotMessageTestThread, openMausBotMessageTestSendID, "hello")
			if err != nil {
				t.Fatal(err)
			}
			if receipt.Queued != test.queued || receipt.QueueID != test.queue || receipt.RuntimeMessageID != test.message {
				t.Fatalf("receipt = %#v", receipt)
			}
		})
	}
}

func TestOpenMausBotMessagesSendModelCapabilityOnlyInDedicatedHeader(t *testing.T) {
	token := app.OpenMausBotModelCapabilityPrefix + strings.Repeat("A", 43)
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/bots/"+openMausBotMessageTestBot+"/messages" {
			t.Fatalf("request target = %s %s", r.Method, r.URL.RequestURI())
		}
		if r.Header.Get(openMausBotModelCapabilityHeader) != token || r.Header.Get(OpenMausBotCapabilityHeader) == "" {
			t.Fatalf("capability headers = %#v", r.Header)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || strings.Contains(string(body), token) || strings.Contains(string(body), app.OpenMausBotModelCapabilityPrefix) {
			t.Fatalf("capability leaked into request body %q: %v", body, err)
		}
		writeOpenMausBotJSON(w, http.StatusAccepted, `{"ok":true,"threadId":"`+openMausBotMessageTestThread+`","message":{"id":"message_12345678","sendId":"`+openMausBotMessageTestSendID+`"}}`)
	}))
	if _, err := manager.SendOpenMausBotMessageWithModelCapability(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot,
		openMausBotMessageTestThread, openMausBotMessageTestSendID, "hello", token); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.SendOpenMausBotMessageWithModelCapability(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot,
		openMausBotMessageTestThread, openMausBotMessageTestSendID, "hello", token+"bad"); err == nil {
		t.Fatal("invalid capability was accepted")
	}
}

func TestOpenMausBotMessagesSendResourceCapabilityOnlyToTrustedDirectMessage(t *testing.T) {
	modelCapability := app.OpenMausBotModelCapabilityPrefix + strings.Repeat("A", 43)
	resourceCapability := app.OpenMausBotResourceCapabilityPrefix + strings.Repeat("B", 43)
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/bots/"+openMausBotMessageTestBot+"/messages" {
			t.Fatalf("request target = %s %s", r.Method, r.URL.RequestURI())
		}
		if r.Header.Get(openMausBotModelCapabilityHeader) != modelCapability ||
			r.Header.Get(openMausBotResourceCapabilityHeader) != resourceCapability || r.Header.Get(OpenMausBotCapabilityHeader) == "" {
			t.Fatalf("capability headers = %#v", r.Header)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || strings.Contains(string(body), modelCapability) || strings.Contains(string(body), resourceCapability) ||
			strings.Contains(string(body), app.OpenMausBotResourceCapabilityPrefix) {
			t.Fatalf("capability leaked into request body %q: %v", body, err)
		}
		writeOpenMausBotJSON(w, http.StatusAccepted, `{"ok":true,"threadId":"`+openMausBotMessageTestThread+`","message":{"id":"message_12345678","sendId":"`+openMausBotMessageTestSendID+`"}}`)
	}))
	if _, err := manager.SendOpenMausBotMessageWithCapabilities(context.Background(), openMausBotMessageTestOwner,
		openMausBotMessageTestBot, openMausBotMessageTestThread, openMausBotMessageTestSendID, "hello", modelCapability, resourceCapability); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.SendOpenMausBotMessageWithCapabilities(context.Background(), openMausBotMessageTestOwner,
		openMausBotMessageTestBot, openMausBotMessageTestThread, openMausBotMessageTestSendID, "hello", modelCapability, resourceCapability+"!"); err == nil {
		t.Fatal("invalid resource capability was accepted")
	}
}

func TestOpenMausBotMessagesSendMapsRefusalAndKeepsAmbiguousErrorsGeneric(t *testing.T) {
	for _, test := range []struct {
		status int
		code   domain.ErrorCode
	}{
		{status: http.StatusBadRequest, code: domain.CodeInvalidArgument},
		{status: http.StatusForbidden, code: domain.CodeForbidden},
		{status: http.StatusNotFound, code: domain.CodeNotFound},
		{status: http.StatusConflict, code: domain.CodeConflict},
	} {
		manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(test.status)
		}))
		_, err := manager.SendOpenMausBotMessage(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot, openMausBotMessageTestThread, openMausBotMessageTestSendID, "hello")
		if domain.CodeOf(err) != test.code {
			t.Errorf("status %d error=%v code=%s want=%s", test.status, err, domain.CodeOf(err), test.code)
		}
	}
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	if _, err := manager.SendOpenMausBotMessage(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot, openMausBotMessageTestThread, openMausBotMessageTestSendID, "hello"); err == nil || domain.CodeOf(err) != domain.CodeInternal {
		t.Fatalf("ambiguous upstream failure = %v code=%s", err, domain.CodeOf(err))
	}
}

func TestOpenMausBotMessagesSendIdentifiesOnlyExplicitManagedBusy(t *testing.T) {
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeOpenMausBotJSON(w, http.StatusConflict, `{"code":"morde_busy","error":"no message accepted"}`)
	}))
	_, err := manager.SendOpenMausBotMessage(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot,
		openMausBotMessageTestThread, openMausBotMessageTestSendID, "hello")
	if !errors.Is(err, app.ErrOpenMausBotRuntimeBusy) {
		t.Fatalf("explicit busy error = %v", err)
	}
	manager, _ = newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeOpenMausBotJSON(w, http.StatusConflict, `{"code":"guarded_branch","error":"conversation changed"}`)
	}))
	_, err = manager.SendOpenMausBotMessage(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot,
		openMausBotMessageTestThread, openMausBotMessageTestSendID, "hello")
	if errors.Is(err, app.ErrOpenMausBotRuntimeBusy) || domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("non-busy conflict was misclassified: %v", err)
	}
}

func TestOpenMausBotMessagesSendDoesNotForwardCapabilityAcrossRedirects(t *testing.T) {
	targetHits := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits++
	}))
	t.Cleanup(target.Close)
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/capture", http.StatusFound)
	}))
	_, err := manager.SendOpenMausBotMessage(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot, openMausBotMessageTestThread, openMausBotMessageTestSendID, "hello")
	if err == nil || targetHits != 0 {
		t.Fatalf("redirect error=%v targetHits=%d", err, targetHits)
	}
}

func TestOpenMausBotMessagesStreamParsesAndFiltersMinimalEvents(t *testing.T) {
	var eventQuery string
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/bots/"+openMausBotMessageTestBot {
			writeOpenMausBotJSON(w, http.StatusOK, openMausBotMessageBotEnvelope())
			return
		}
		if r.URL.Path != "/api/events" {
			t.Errorf("unexpected path %s", r.URL.RequestURI())
			http.NotFound(w, r)
			return
		}
		eventQuery = r.URL.RawQuery
		if r.Header.Get("Accept") != "text/event-stream" || r.Header.Get(OpenMausBotCapabilityHeader) == "" {
			t.Errorf("SSE headers = %#v", r.Header)
		}
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		_, _ = fmt.Fprint(w, "data: {\"kind\":\"hello\",\"cursor\":\"a1b2c3d4:8\",\"resumed\":true}\n\n")
		_, _ = fmt.Fprint(w, ": keepalive\n\ndata: {\"kind\":\"ping\"}\n\n")
		_, _ = fmt.Fprint(w, "id: a1b2c3d4:9\nevent: message\ndata: {\"kind\":\"message\",\ndata: \"threadId\":\""+openMausBotMessageTestThread+"\",\"message\":{\"text\":\"private words\"}}\n\n")
		_, _ = fmt.Fprint(w, "id: a1b2c3d4:10\ndata: {\"kind\":\"message\",\"threadId\":\"other_thread_123\",\"message\":{}}\n\n")
		_, _ = fmt.Fprint(w, "id: a1b2c3d4:11\ndata: {\"kind\":\"message\",\"botId\":\"other_bot\",\"threadId\":\""+openMausBotMessageTestThread+"\",\"message\":{}}\n\n")
		_, _ = fmt.Fprint(w, "id: a1b2c3d4:12\ndata: {\"kind\":\"runtime\",\"event\":{\"threadId\":\""+openMausBotMessageTestThread+"\",\"type\":\"turn.completed\"}}\n\n")
		_, _ = fmt.Fprint(w, "id: a1b2c3d4:13\ndata: {\"kind\":\"bot\",\"bot\":{\"id\":\"other_bot\",\"tasks\":[{\"threadId\":\""+openMausBotMessageTestThread+"\"}]}}\n\n")
		_, _ = fmt.Fprint(w, "id: a1b2c3d4:14\ndata: {\"kind\":\"bot\",\"bot\":{\"id\":\""+openMausBotMessageTestBot+"\",\"tasks\":[{\"threadId\":\""+openMausBotMessageTestThread+"\"}]}}\n\n")
	}))
	var events []app.OpenMausBotRuntimeEvent
	err := manager.StreamOpenMausBotEvents(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot, openMausBotMessageTestThread, "a1b2c3d4:7", func(event app.OpenMausBotRuntimeEvent) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	query, err := url.ParseQuery(eventQuery)
	if err != nil || query.Get("frames") != "thread" || query.Get("screens") != "off" || query.Get("since") != "a1b2c3d4:7" {
		t.Fatalf("event query=%q parsed=%v err=%v", eventQuery, query, err)
	}
	if len(events) != 6 {
		t.Fatalf("events = %#v", events)
	}
	if events[0].Kind != "ready" || !events[0].Resumed || events[0].Resync || events[0].Cursor != "a1b2c3d4:8" {
		t.Errorf("ready = %#v", events[0])
	}
	if events[1].Kind != "ping" || events[1].Cursor != "a1b2c3d4:8" {
		t.Errorf("ping = %#v", events[1])
	}
	if events[2].Kind != "changed" || events[2].Cursor != "a1b2c3d4:9" || events[3].Kind != "changed" || events[3].Cursor != "a1b2c3d4:12" || events[4].Kind != "changed" || events[4].Cursor != "a1b2c3d4:14" {
		t.Errorf("filtered changes = %#v", events)
	}
	if events[len(events)-1].Kind != "ready" || !events[len(events)-1].Resync {
		t.Errorf("EOF must request reconciliation: %#v", events[len(events)-1])
	}
}

func TestOpenMausBotMessagesStreamRequestsResyncForUnresumableAndOversizedFrames(t *testing.T) {
	t.Run("unresumable", func(t *testing.T) {
		manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/bots/"+openMausBotMessageTestBot {
				writeOpenMausBotJSON(w, http.StatusOK, openMausBotMessageBotEnvelope())
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"kind\":\"hello\",\"cursor\":\"9abcdef0:3\",\"resumed\":false}\n\n")
		}))
		var events []app.OpenMausBotRuntimeEvent
		err := manager.StreamOpenMausBotEvents(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot, openMausBotMessageTestThread, "a1b2c3d4:12", func(event app.OpenMausBotRuntimeEvent) error {
			events = append(events, event)
			return nil
		})
		if err != nil || len(events) < 1 || events[0].Kind != "ready" || events[0].Resumed || !events[0].Resync {
			t.Fatalf("events=%#v err=%v", events, err)
		}
	})

	t.Run("oversized", func(t *testing.T) {
		manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/bots/"+openMausBotMessageTestBot {
				writeOpenMausBotJSON(w, http.StatusOK, openMausBotMessageBotEnvelope())
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"kind\":\"hello\",\"cursor\":\"a1b2c3d4:1\",\"resumed\":true}\n\n")
			_, _ = fmt.Fprint(w, "data: "+strings.Repeat("x", openMausBotSSEEventLimit+1)+"\n\n")
		}))
		var events []app.OpenMausBotRuntimeEvent
		err := manager.StreamOpenMausBotEvents(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot, openMausBotMessageTestThread, "", func(event app.OpenMausBotRuntimeEvent) error {
			events = append(events, event)
			return nil
		})
		if err == nil || !strings.Contains(err.Error(), "size limit") {
			t.Fatalf("oversized SSE error = %v", err)
		}
		if len(events) < 2 || events[len(events)-1].Kind != "ready" || !events[len(events)-1].Resync {
			t.Fatalf("oversized stream did not emit resync: %#v", events)
		}
	})
}

func TestOpenMausBotMessagesSSERequiresThreadBelongingToBot(t *testing.T) {
	eventsRequested := false
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/bots/"+openMausBotMessageTestBot {
			writeOpenMausBotJSON(w, http.StatusOK, `{"bot":{"id":"`+openMausBotMessageTestBot+`","name":"Test Bot","tasks":[]}}`)
			return
		}
		eventsRequested = true
	}))
	err := manager.StreamOpenMausBotEvents(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot, openMausBotMessageTestThread, "", func(app.OpenMausBotRuntimeEvent) error { return nil })
	if domain.CodeOf(err) != domain.CodeNotFound || eventsRequested {
		t.Fatalf("wrong-thread stream err=%v code=%s eventsRequested=%t", err, domain.CodeOf(err), eventsRequested)
	}
}
