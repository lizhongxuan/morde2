package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"morde/server/internal/domain"
)

func TestOpenMausBotRoutineNotificationSnapshotDoesNotStartUnloadedRuntime(t *testing.T) {
	dataRoot := filepath.Join(t.TempDir(), "runtime-data")
	manager := &OpenMausBotManager{dataRoot: dataRoot}
	snapshot, running, err := manager.ListOpenMausBotRoutineSnapshotIfRunning(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot)
	if err != nil || running || snapshot.BotID != "" {
		t.Fatalf("unloaded routine runtime snapshot=%#v running=%t err=%v", snapshot, running, err)
	}
	if _, err := os.Stat(dataRoot); !os.IsNotExist(err) {
		t.Fatalf("background routine poll created runtime data root: stat error=%v", err)
	}
}

func TestOpenMausBotRoutineSnapshotUsesReadOnlyOwnerScopedSummary(t *testing.T) {
	var sawRequest bool
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawRequest = true
		if r.Method != http.MethodGet || r.URL.Path != "/api/routines" || len(r.URL.Query()) != 1 ||
			len(r.URL.Query()["since"]) != 1 || r.Header.Get(OpenMausBotCapabilityHeader) == "" {
			t.Fatalf("routine snapshot request = %s %s, capability=%t", r.Method, r.URL.String(), r.Header.Get(OpenMausBotCapabilityHeader) != "")
		}
		since, err := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		if err != nil || since > time.Now().UnixMilli() || since < time.Now().Add(-8*24*time.Hour).UnixMilli() {
			t.Fatalf("routine history window = %q, %v", r.URL.Query().Get("since"), err)
		}
		writeOpenMausBotJSON(w, http.StatusOK, `{"routines":[`+
			`{"id":"routine-main-01","botId":"`+openMausBotMessageTestBot+`","target":"bot","name":"Morning","enabled":true,"schedule":{"type":"daily","time":"09:00"},"nextRunAt":1765000000000,"updatedAt":1764900000000,"prompt":"PRIVATE_PROMPT","attachments":[{"path":"/Users/private/file"}]},`+
			`{"id":"routine-other-01","botId":"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","target":"bot","name":"OTHER_BOT_SECRET","enabled":true,"schedule":{"type":"cron"},"updatedAt":1764900000000},`+
			`{"id":"routine-room-01","botId":"`+openMausBotMessageTestBot+`","target":"room-goal","name":"ROOM_SECRET","enabled":true,"schedule":{"type":"interval"},"updatedAt":1764900000000}],"runs":[`+
			`{"id":"run-main-01","routineId":"routine-main-01","botId":"`+openMausBotMessageTestBot+`","status":"completed","scheduledFor":1764800000000,"startedAt":1764800001000,"finishedAt":1764800002000,"output":"PRIVATE_OUTPUT","error":"PRIVATE_ERROR"},`+
			`{"id":"run-other-01","routineId":"routine-other-01","botId":"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","status":"failed","scheduledFor":1764800000000}],"runLimits":{"secret":"hidden"}}`)
	}))
	snapshot, err := manager.ListOpenMausBotRoutineSnapshot(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot)
	if err != nil {
		t.Fatal(err)
	}
	if !sawRequest || snapshot.BotID != openMausBotMessageTestBot || len(snapshot.Routines) != 1 || len(snapshot.Runs) != 1 {
		t.Fatalf("routine snapshot = %+v sawRequest=%t", snapshot, sawRequest)
	}
	if snapshot.Routines[0].ID != "routine-main-01" || snapshot.Routines[0].ScheduleType != "daily" ||
		snapshot.Routines[0].Name != "Morning" || snapshot.Runs[0].ID != "run-main-01" || snapshot.Runs[0].Status != "completed" {
		t.Fatalf("routine projection = %+v", snapshot)
	}
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "PRIVATE_PROMPT") || strings.Contains(string(encoded), "/Users/private/file") ||
		strings.Contains(string(encoded), "PRIVATE_OUTPUT") || strings.Contains(string(encoded), "PRIVATE_ERROR") ||
		strings.Contains(string(encoded), "OTHER_BOT_SECRET") || strings.Contains(string(encoded), "ROOM_SECRET") {
		t.Fatalf("routine projection leaked private or unrelated data: %s", encoded)
	}
}

func TestOpenMausBotRoutineSnapshotRejectsMalformedCurrentBotRows(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "missing collection", body: `{"routines":[],"runLimits":{}}`},
		{name: "unknown schedule type", body: `{"routines":[{"id":"routine-main-01","botId":"` + openMausBotMessageTestBot + `","target":"bot","name":"Routine","enabled":true,"schedule":{"type":"surprise"},"updatedAt":1}],"runs":[]}`},
		{name: "out of range next run time", body: `{"routines":[{"id":"routine-main-01","botId":"` + openMausBotMessageTestBot + `","target":"bot","name":"Routine","enabled":true,"schedule":{"type":"daily"},"nextRunAt":253402300800000,"updatedAt":1}],"runs":[]}`},
		{name: "out of range run time", body: `{"routines":[{"id":"routine-main-01","botId":"` + openMausBotMessageTestBot + `","target":"bot","name":"Routine","enabled":true,"schedule":{"type":"daily"},"updatedAt":1}],"runs":[{"id":"run-main-01","routineId":"routine-main-01","botId":"` + openMausBotMessageTestBot + `","status":"completed","scheduledFor":253402300800000}]}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				writeOpenMausBotJSON(w, http.StatusOK, test.body)
			}))
			if _, err := manager.ListOpenMausBotRoutineSnapshot(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot); err == nil {
				t.Fatal("malformed routine response was accepted")
			}
		})
	}
}

func TestOpenMausBotRoutineSnapshotPreservesUnknownStatusForConservativeProjection(t *testing.T) {
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeOpenMausBotJSON(w, http.StatusOK, `{"routines":[{"id":"routine-main-01","botId":"`+openMausBotMessageTestBot+
			`","target":"bot","name":"Routine","enabled":true,"schedule":{"type":"daily"},"updatedAt":1}],"runs":[{"id":"run-main-01","routineId":"routine-main-01","botId":"`+
			openMausBotMessageTestBot+`","status":"new-state","scheduledFor":1},{"id":"run-main-02","routineId":"routine-main-01","botId":"`+
			openMausBotMessageTestBot+`","scheduledFor":2}]}`)
	}))
	snapshot, err := manager.ListOpenMausBotRoutineSnapshot(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Runs) != 2 || snapshot.Runs[0].ID != "run-main-02" || snapshot.Runs[0].Status != "" ||
		snapshot.Runs[1].ID != "run-main-01" || snapshot.Runs[1].Status != "new-state" {
		t.Fatalf("unknown run state was not preserved for conservative mapping: %+v", snapshot.Runs)
	}
}

func TestOpenMausBotRoutinePathAllowlistIsReadOnlyAndNarrow(t *testing.T) {
	for _, test := range []struct {
		name   string
		method string
		path   string
		valid  bool
	}{
		{name: "valid get", method: http.MethodGet, path: "/api/routines?since=1764900000000", valid: true},
		{name: "managed enable write", method: http.MethodPatch, path: "/api/routines/routine-main-01", valid: true},
		{name: "managed routine create", method: http.MethodPost, path: "/api/bots/" + openMausBotMessageTestBot + "/routines", valid: true},
		{name: "managed routine run", method: http.MethodPost, path: "/api/bots/" + openMausBotMessageTestBot + "/routines/routine-main-01/runs", valid: true},
		{name: "routine create get rejected", method: http.MethodGet, path: "/api/bots/" + openMausBotMessageTestBot + "/routines"},
		{name: "routine run get rejected", method: http.MethodGet, path: "/api/bots/" + openMausBotMessageTestBot + "/routines/routine-main-01/runs"},
		{name: "routine run query rejected", method: http.MethodPost, path: "/api/bots/" + openMausBotMessageTestBot + "/routines/routine-main-01/runs?retry=true"},
		{name: "generic routine create rejected", method: http.MethodPost, path: "/api/routines"},
		{name: "generic routine run rejected", method: http.MethodPost, path: "/api/routines/routine-main-01/run"},
		{name: "routine patch query rejected", method: http.MethodPatch, path: "/api/routines/routine-main-01?enabled=false"},
		{name: "routine patch nested path rejected", method: http.MethodPatch, path: "/api/routines/routine-main-01/run"},
		{name: "routine patch other method rejected", method: http.MethodDelete, path: "/api/routines/routine-main-01"},
		{name: "post denied", method: http.MethodPost, path: "/api/routines?since=1764900000000"},
		{name: "missing since", method: http.MethodGet, path: "/api/routines"},
		{name: "duplicate since", method: http.MethodGet, path: "/api/routines?since=1764900000000&since=1764800000000"},
		{name: "extra query", method: http.MethodGet, path: "/api/routines?since=1764900000000&history=secret"},
		{name: "nondecimal since", method: http.MethodGet, path: "/api/routines?since=now"},
		{name: "too long since", method: http.MethodGet, path: "/api/routines?since=12345678901234"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := validOpenMausBotClientPath(test.path) && validOpenMausBotClientMethod(test.method, test.path)
			if got != test.valid {
				t.Fatalf("path allowed=%t; expected %t for %s %s", got, test.valid, test.method, test.path)
			}
		})
	}
}

func TestOpenMausBotRoutineEnabledWriteUsesNarrowRuntimeRoute(t *testing.T) {
	var sawRequest bool
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawRequest = true
		if r.Method != http.MethodPatch || r.URL.Path != "/api/routines/routine-main-01" || r.URL.RawQuery != "" ||
			r.Header.Get(OpenMausBotCapabilityHeader) == "" {
			t.Fatalf("routine enabled request = %s %s, capability=%t", r.Method, r.URL.String(), r.Header.Get(OpenMausBotCapabilityHeader) != "")
		}
		var body struct {
			BotID             string `json:"botId"`
			Enabled           bool   `json:"enabled"`
			ExpectedUpdatedAt int64  `json:"expectedUpdatedAt"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.BotID != openMausBotMessageTestBot || body.Enabled || body.ExpectedUpdatedAt != 1764900000000 {
			t.Fatalf("routine enabled request body = %+v", body)
		}
		writeOpenMausBotJSON(w, http.StatusOK, `{"routine":{"id":"routine-main-01","botId":"`+openMausBotMessageTestBot+
			`","target":"bot","enabled":false,"updatedAt":1764900000001,"nextRunAt":null,"prompt":"PRIVATE"}}`)
	}))
	routine, err := manager.SetOpenMausBotRoutineEnabled(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot,
		"routine-main-01", false, 1764900000000)
	if err != nil || !sawRequest || routine.ID != "routine-main-01" || routine.BotID != openMausBotMessageTestBot ||
		routine.Target != "bot" || routine.Enabled || routine.UpdatedAt != 1764900000001 || routine.NextRunAt != nil {
		t.Fatalf("routine enabled result = %+v sawRequest=%t err=%v", routine, sawRequest, err)
	}
}

func TestOpenMausBotRoutineEnabledWritePreservesRuntimeConflict(t *testing.T) {
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeOpenMausBotJSON(w, http.StatusConflict, `{"error":"routine changed"}`)
	}))
	if _, err := manager.SetOpenMausBotRoutineEnabled(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot,
		"routine-main-01", false, 1764900000000); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("routine conflict error = %v", err)
	}
}

func TestOpenMausBotRoutineCreateUsesBotScopedManagedRouteAndSafeProjection(t *testing.T) {
	var sawRequest bool
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawRequest = true
		if r.Method != http.MethodPost || r.URL.Path != "/api/bots/"+openMausBotMessageTestBot+"/routines" || r.URL.RawQuery != "" ||
			r.Header.Get(OpenMausBotCapabilityHeader) == "" {
			t.Fatalf("routine create request = %s %s, capability=%t", r.Method, r.URL.String(), r.Header.Get(OpenMausBotCapabilityHeader) != "")
		}
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if len(body) != 7 || string(body["requestId"]) != `"123e4567-e89b-42d3-a456-426614174000"` ||
			string(body["botId"]) != `"`+openMausBotMessageTestBot+`"` || string(body["target"]) != `"bot"` ||
			string(body["name"]) != `"Morning"` || string(body["prompt"]) != `"PRIVATE_PROMPT"` ||
			string(body["schedule"]) != `{"type":"daily","time":"09:00"}` || string(body["enabled"]) != "true" {
			encoded, _ := json.Marshal(body)
			t.Fatalf("routine create request body = %s", encoded)
		}
		writeOpenMausBotJSON(w, http.StatusCreated, `{"routine":{"id":"routine-main-01","botId":"`+openMausBotMessageTestBot+
			`","target":"bot","name":"Morning","enabled":true,"schedule":{"type":"daily"},"nextRunAt":1765000000000,"updatedAt":1764900000000,"prompt":"PRIVATE_PROMPT","attachments":["private"],"output":"PRIVATE_OUTPUT"}}`)
	}))
	created, err := manager.CreateOpenMausBotRoutine(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot,
		"123e4567-e89b-42d3-a456-426614174000", "Morning", "PRIVATE_PROMPT", json.RawMessage(`{"type":"daily","time":"09:00"}`))
	if err != nil || !sawRequest || created.ID != "routine-main-01" || created.BotID != openMausBotMessageTestBot ||
		created.Target != "bot" || created.Name != "Morning" || !created.Enabled || created.ScheduleType != "daily" ||
		created.UpdatedAt != 1764900000000 || created.NextRunAt == nil || *created.NextRunAt != 1765000000000 {
		t.Fatalf("routine create result = %+v sawRequest=%t err=%v", created, sawRequest, err)
	}
	encoded, err := json.Marshal(created)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"PRIVATE_PROMPT", "private", "PRIVATE_OUTPUT", "attachments", "output"} {
		if strings.Contains(string(encoded), private) {
			t.Fatalf("routine gateway projection leaked %q: %s", private, encoded)
		}
	}
}

func TestOpenMausBotRoutineRunUsesDurableRequestReceiptRouteAndPreservesConflict(t *testing.T) {
	var sawRequest bool
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawRequest = true
		if r.Method != http.MethodPost || r.URL.Path != "/api/bots/"+openMausBotMessageTestBot+"/routines/routine-main-01/runs" ||
			r.URL.RawQuery != "" || r.Header.Get(OpenMausBotCapabilityHeader) == "" {
			t.Fatalf("routine run request = %s %s, capability=%t", r.Method, r.URL.String(), r.Header.Get(OpenMausBotCapabilityHeader) != "")
		}
		var body struct {
			RequestID         string `json:"requestId"`
			BotID             string `json:"botId"`
			ExpectedUpdatedAt int64  `json:"expectedUpdatedAt"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.RequestID != "123e4567-e89b-42d3-a456-426614174000" || body.BotID != openMausBotMessageTestBot || body.ExpectedUpdatedAt != 1764900000000 {
			t.Fatalf("routine run request body = %+v", body)
		}
		writeOpenMausBotJSON(w, http.StatusCreated, `{"run":{"id":"run-main-01","routineId":"routine-main-01","botId":"`+
			openMausBotMessageTestBot+`","status":"queued","scheduledFor":1764900000001,"output":"PRIVATE_OUTPUT","error":"PRIVATE_ERROR"}}`)
	}))
	run, err := manager.RunOpenMausBotRoutine(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot,
		"routine-main-01", "123e4567-e89b-42d3-a456-426614174000", 1764900000000)
	if err != nil || !sawRequest || run.ID != "run-main-01" || run.RoutineID != "routine-main-01" || run.BotID != openMausBotMessageTestBot ||
		run.Status != "queued" || run.ScheduledAt != 1764900000001 || run.StartedAt != nil || run.FinishedAt != nil {
		t.Fatalf("routine run result = %+v sawRequest=%t err=%v", run, sawRequest, err)
	}

	manager, _ = newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeOpenMausBotJSON(w, http.StatusConflict, `{"error":"stale revision or different request payload"}`)
	}))
	if _, err := manager.RunOpenMausBotRoutine(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot,
		"routine-main-01", "123e4567-e89b-42d3-a456-426614174000", 1764900000000); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("routine run conflict = %v", err)
	}
}
