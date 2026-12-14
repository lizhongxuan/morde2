package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"morde/server/internal/app"
)

func TestOpenMausBotSettingsSnapshotProjectsOnlySafeBotOwnedFields(t *testing.T) {
	var calls []string
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		if r.Method != http.MethodGet || r.Header.Get(OpenMausBotCapabilityHeader) == "" {
			t.Errorf("settings request was not an authenticated GET: %s %s", r.Method, r.URL.RequestURI())
		}
		switch r.URL.Path {
		case "/api/bots/" + openMausBotMessageTestBot:
			writeOpenMausBotJSON(w, http.StatusOK, `{"bot":{"id":"`+openMausBotMessageTestBot+`","name":"Synthetic","modelSelection":{"instanceId":"claude","model":"claude-sonnet-5","apiKey":"SECRET_MODEL_KEY"},"resumeCursors":{"token":"SECRET_CURSOR"}}}`)
		case "/api/bots/" + openMausBotMessageTestBot + "/skills":
			writeOpenMausBotJSON(w, http.StatusOK, `{"skills":[{"name":"private-skill","enabled":true,"origin":"private","description":"PRIVATE_DESCRIPTION","source":"PRIVATE_SOURCE"},{"name":"shared-skill","enabled":true,"origin":"library","via":{"department":"secret"}},{"name":"global-skill","enabled":false,"origin":"imported"}],"library":[{"name":"GLOBAL_LIBRARY_SECRET","description":"GLOBAL_LIBRARY_DESCRIPTION"}],"staged":[{"name":"STAGED_SECRET"}]}`)
		case "/api/bots/" + openMausBotMessageTestBot + "/memory/capacity":
			writeOpenMausBotJSON(w, http.StatusOK, `{"index":{"bytes":420,"hash":"SECRET_MEMORY_HASH","lines":9,"text":"SECRET_MEMORY_TEXT"}}`)
		default:
			t.Errorf("unexpected settings path %s", r.URL.RequestURI())
			http.NotFound(w, r)
		}
	}))

	snapshot, err := manager.GetOpenMausBotSettingsSnapshot(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.BotID != openMausBotMessageTestBot || snapshot.ModelID != "claude-sonnet-5" || !snapshot.SkillsComplete ||
		snapshot.MemoryIndexBytes != 420 || len(snapshot.Skills) != 1 || snapshot.Skills[0].Name != "private-skill" || !snapshot.Skills[0].Enabled {
		t.Fatalf("settings snapshot = %+v", snapshot)
	}
	if len(calls) != 3 || !strings.Contains(calls[0], "messages=0") {
		t.Fatalf("settings calls = %v", calls)
	}
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"SECRET", "GLOBAL_LIBRARY", "GLOBAL_LIBRARY_DESCRIPTION", "PRIVATE_DESCRIPTION", "PRIVATE_SOURCE", "STAGED_SECRET", "shared-skill", "global-skill", "apiKey", "resumeCursors"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("settings projection leaked %q: %s", forbidden, encoded)
		}
	}
}
func TestOpenMausBotSettingsSnapshotOmitsSkillsWithoutReliableOrigin(t *testing.T) {
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/bots/" + openMausBotMessageTestBot:
			writeOpenMausBotJSON(w, http.StatusOK, `{"bot":{"id":"`+openMausBotMessageTestBot+`","name":"Synthetic","modelSelection":{"model":"model-id"}}}`)
		case "/api/bots/" + openMausBotMessageTestBot + "/skills":
			writeOpenMausBotJSON(w, http.StatusOK, `{"skills":[{"name":"unmarked-skill","enabled":true,"description":"do not expose"}],"staged":[]}`)
		case "/api/bots/" + openMausBotMessageTestBot + "/memory/capacity":
			writeOpenMausBotJSON(w, http.StatusOK, `{"index":{"bytes":0,"hash":"unused"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	snapshot, err := manager.GetOpenMausBotSettingsSnapshot(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.ModelID != "model-id" || snapshot.SkillsComplete || len(snapshot.Skills) != 0 || snapshot.MemoryIndexBytes != 0 {
		t.Fatalf("unmarked skill summary = %+v", snapshot)
	}
}

func TestOpenMausBotSettingsSnapshotRejectsInvalidBotIdentityAndMemoryMetadata(t *testing.T) {
	for _, test := range []struct {
		name string
		bot  string
		mem  string
	}{
		{name: "bot identity", bot: `{"bot":{"id":"bot_ffffffffffffffffffffffffffffffff","name":"Synthetic"}}`, mem: `{"index":{"bytes":0}}`},
		{name: "memory missing", bot: `{"bot":{"id":"` + openMausBotMessageTestBot + `","name":"Synthetic"}}`, mem: `{"index":{}}`},
		{name: "negative memory", bot: `{"bot":{"id":"` + openMausBotMessageTestBot + `","name":"Synthetic"}}`, mem: `{"index":{"bytes":-1}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/bots/" + openMausBotMessageTestBot:
					writeOpenMausBotJSON(w, http.StatusOK, test.bot)
				case "/api/bots/" + openMausBotMessageTestBot + "/skills":
					writeOpenMausBotJSON(w, http.StatusOK, `{"skills":[]}`)
				case "/api/bots/" + openMausBotMessageTestBot + "/memory/capacity":
					writeOpenMausBotJSON(w, http.StatusOK, test.mem)
				default:
					http.NotFound(w, r)
				}
			}))
			if _, err := manager.GetOpenMausBotSettingsSnapshot(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot); err == nil {
				t.Fatal("invalid settings snapshot was accepted")
			}
		})
	}
}

func TestOpenMausBotSettingsPathAndMethodAllowlist(t *testing.T) {
	for _, test := range []struct {
		name   string
		method string
		path   string
		valid  bool
	}{
		{name: "managed model change", method: http.MethodPatch, path: "/api/bots/" + openMausBotMessageTestBot + "/model", valid: true},
		{name: "model post denied", method: http.MethodPost, path: "/api/bots/" + openMausBotMessageTestBot + "/model"},
		{name: "model query denied", method: http.MethodPatch, path: "/api/bots/" + openMausBotMessageTestBot + "/model?force=1"},
		{name: "get bot settings", method: http.MethodGet, path: "/api/bots/" + openMausBotMessageTestBot + "?messages=0", valid: true},
		{name: "get bot skills", method: http.MethodGet, path: "/api/bots/" + openMausBotMessageTestBot + "/skills", valid: true},
		{name: "get memory capacity", method: http.MethodGet, path: "/api/bots/" + openMausBotMessageTestBot + "/memory/capacity", valid: true},
		{name: "skills patch denied", method: http.MethodPatch, path: "/api/bots/" + openMausBotMessageTestBot + "/skills"},
		{name: "skills post denied", method: http.MethodPost, path: "/api/bots/" + openMausBotMessageTestBot + "/skills"},
		{name: "capacity put denied", method: http.MethodPut, path: "/api/bots/" + openMausBotMessageTestBot + "/memory/capacity"},
		{name: "whole memory denied", method: http.MethodGet, path: "/api/bots/" + openMausBotMessageTestBot + "/memory"},
		{name: "whole memory write denied", method: http.MethodPut, path: "/api/bots/" + openMausBotMessageTestBot + "/memory"},
		{name: "extra skill query denied", method: http.MethodGet, path: "/api/bots/" + openMausBotMessageTestBot + "/skills?threadId=thread_12345678"},
		{name: "global library denied", method: http.MethodGet, path: "/api/skills-library"},
		{name: "MCP details denied", method: http.MethodGet, path: "/api/bots/" + openMausBotMessageTestBot + "/mcp-servers"},
		{name: "existing bot create", method: http.MethodPost, path: "/api/bots", valid: true},
		{name: "existing bot profile write", method: http.MethodPatch, path: "/api/bots/" + openMausBotMessageTestBot + "/profile", valid: true},
		{name: "existing messages write", method: http.MethodPost, path: "/api/bots/" + openMausBotMessageTestBot + "/messages", valid: true},
		{name: "wrong bot method denied", method: http.MethodPut, path: "/api/bots/" + openMausBotMessageTestBot + "?messages=0"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := validOpenMausBotClientPath(test.path) && validOpenMausBotClientMethod(test.method, test.path)
			if got != test.valid {
				t.Fatalf("allowlist accepted=%t, expected %t for %s %s", got, test.valid, test.method, test.path)
			}
		})
	}
}

func TestOpenMausBotSettingsSkillRequiresIndependentReadback(t *testing.T) {
	const base = "/api/bots/" + openMausBotMessageTestBot
	for _, changed := range []bool{false, true} {
		manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case base + "/private-skills/review":
				var req struct {
					Enabled  *bool
					Revision string
				}
				if r.Method != http.MethodPatch || json.NewDecoder(r.Body).Decode(&req) != nil || req.Enabled == nil || *req.Enabled || req.Revision != strings.Repeat("a", 64) {
					t.Error("unexpected skill update")
				}
				writeOpenMausBotJSON(w, 200, `{"ok":true}`)
			case base:
				writeOpenMausBotJSON(w, 200, `{"bot":{"id":"`+openMausBotMessageTestBot+`"}}`)
			case base + "/skills":
				status := `true,"revision":"` + strings.Repeat("a", 64)
				if changed {
					status = `false,"revision":"` + strings.Repeat("b", 64)
				}
				writeOpenMausBotJSON(w, 200, `{"skills":[{"name":"review","origin":"private","enabled":`+status+`"}],"library":[]}`)
			case base + "/memory/capacity":
				writeOpenMausBotJSON(w, 200, `{"index":{"bytes":0}}`)
			default:
				t.Error("unexpected upstream request")
				http.NotFound(w, r)
			}
		}))
		err := manager.SetOpenMausBotSkill(context.Background(), openMausBotMessageTestOwner, openMausBotMessageTestBot, app.OpenMausBotSettingsSkill{Name: "review", Revision: strings.Repeat("a", 64)})
		if (err == nil) != changed {
			t.Fatalf("readback changed=%v error=%v", changed, err)
		}
	}
}
