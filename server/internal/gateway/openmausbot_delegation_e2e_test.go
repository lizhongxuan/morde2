package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/zap"

	"morde/server/internal/api"
	"morde/server/internal/app"
	"morde/server/internal/domain/identity"
)

// The upstream verification harness owns a temporary home, SQLite database
// and gated fake CLI. Only the fixture itself sees the agents' turn tokens.
// This tests upstream coordination and Morde's read side, not managed model
// capability issuance. No internal coordination routes are exposed to Morde.
const delegationFixture = `
import {launchVerificationServer} from "./scripts/control-omb.ts";
import {join} from "node:path";
import {readFileSync,writeFileSync} from "node:fs";
import {pathToFileURL} from "node:url";
import {setTimeout as pause} from "node:timers/promises";

const fixture = await launchVerificationServer();
try {
  const {url,dataDir} = fixture.info;
  const api = async (path, body, token, method=body?"POST":"GET") => {
    const res = await fetch(url+path,{method,headers:{"content-type":"application/json",...(token?{authorization:"Bearer "+token}:{origin:url})},body:JSON.stringify(body)});
    if (!res.ok) throw Error(method+" "+path+" "+res.status);
    return res.json();
  };
  const wait = async (label, fn) => {
    for (let i=0;i<150;i++) {
      const value = await fn();
      if (value) return value;
      await pause(100);
    }
    throw Error("timeout: "+label);
  };
  const bots = [];
  for (const name of ["Main","Research","Code"]) bots.push((await api("/api/bots",{id:"bot_"+String(bots.length+1).repeat(32),name})).bot);
  const [main,...peers] = bots;
  const cli = join(dataDir,"delegation.mjs");
  writeFileSync(cli, [
    "#!/usr/bin/env node",
    'import {readFileSync} from "node:fs";',
    'const i = process.argv.indexOf("--mcp-config");',
    'const id = i<0?"probe":JSON.parse(readFileSync(process.argv[i+1],"utf8")).mcpServers?.agents?.env?.OMB_THREAD_ID??"probe";',
    'const base = '+JSON.stringify(dataDir+'/')+'+id;',
    'process.env.FAKE_CLAUDE_MODE = id==="probe"?"happy":"slow";',
    'process.env.FAKE_CLAUDE_SLOW_FINISH_GATE = base+".gate";',
    'process.env.FAKE_CLAUDE_DUMP = base+".dump";',
    'await import('+JSON.stringify(pathToFileURL(join(process.cwd(),"server/testing/fake-claude-cli.ts")).href)+');'
  ].join("\n"), {mode:0o700});
  await api("/api/instances/claude",{cli},null,"PATCH");
  const id = main.threadId || main.activeTaskId;
  const token = thread => wait("turn "+thread,()=>{
    try { return JSON.parse(readFileSync(join(dataDir,thread+".dump"),"utf8")).mcpConfig.mcpServers.agents.env.OMB_COMMS_TOKEN; } catch {return null;}
  });
  const finish = (thread, outcome="done") => writeFileSync(join(dataDir,thread+".gate"), outcome);
  const snapshot = async bot => (await api("/api/bots/"+bot.id+"?messages=0")).bot;
  const messages = async thread => (await api("/api/threads/"+thread+"/messages?limit=100")).messages;
  await api("/api/bots/"+main.id+"/messages",{threadId:id,text:"Delegate both synthetic checks."});
  const result = await api("/api/internal/coordinate-bots",{botIds:peers.map(bot=>bot.id),message:"Produce a synthetic report."},await token(id));
  if (result.receipts.length!==2) throw Error("missing handoff");
  finish(id);
  await Promise.all(result.receipts.map(r=>token(r.threadId)));
  const [one,two]=result.receipts;
  const turn = async r => wait("active child", async () => (await messages(r.threadId)).find(m=>m.kind==="activity" && m.turnId)?.turnId);
  const firstTurn = await turn(one);
  await turn(two);
  const readline = await import("node:readline");
  const lines = readline.createInterface({input:process.stdin})[Symbol.asyncIterator]();
  const emit = data => console.log(JSON.stringify(data));
  emit({url,id,receipts:result.receipts});
  const command = (await lines.next()).value;
  if (command === "stop") {
    await wait("isolated stop", async () => (await messages(id)).some(m=>m.handoff?.id===one.requestId && m.handoff?.state==="failed"));
    if (!(await snapshot(peers[1])).tasks.some(t=>t.threadId===two.threadId && t.busy)) throw Error("other child stopped");
  } else if (command === "finish") finish(one.threadId);
  else if (command === "fail") finish(one.threadId,"fail");
  else throw Error("fixture aborted");
  finish(two.threadId);
  await wait("two settled tasks", async () => (await messages(id)).filter(m=>["done","failed"].includes(m.handoff?.state)).length===2);
  await wait("parent resumed", async () => (await messages(id)).some(m=>m.tool?.name?.startsWith("Resumed with")));
  emit({done:true});
  await lines.next();
} finally {await fixture.close();}
`

type delegationMappings struct {
	app.OpenMausBotStore
	app.OpenMausBotConversationStore
	bots []app.OpenMausBot
	main app.OpenMausBotConversation
}

func (m delegationMappings) GetOpenMausBot(_ context.Context, owner, id string) (app.OpenMausBot, error) {
	for _, bot := range m.bots {
		if bot.OwnerID == owner && bot.ID == id {
			return bot, nil
		}
	}
	return app.OpenMausBot{}, fmt.Errorf("unmapped Bot %s", id)
}

func (m delegationMappings) ListOpenMausBots(context.Context, string) ([]app.OpenMausBot, error) {
	return m.bots, nil
}

func (m delegationMappings) GetOpenMausBotProfileSync(context.Context, string, string) (app.OpenMausBotProfileSyncOperation, bool, error) {
	return app.OpenMausBotProfileSyncOperation{}, false, nil
}

func (m delegationMappings) GetOpenMausBotConversation(_ context.Context, owner, botID, id string) (app.OpenMausBotConversation, error) {
	if m.main.OwnerID != owner || m.main.BotID != botID || m.main.ID != id {
		return app.OpenMausBotConversation{}, fmt.Errorf("unmapped conversation %s", id)
	}
	return m.main, nil
}

func (m delegationMappings) ListOpenMausBotConversations(_ context.Context, owner, botID string) ([]app.OpenMausBotConversation, error) {
	if m.main.OwnerID == owner && m.main.BotID == botID {
		return []app.OpenMausBotConversation{m.main}, nil
	}
	return nil, nil
}

func TestOpenMausBotDelegationEndToEnd(t *testing.T) {
	if os.Getenv("MORDE_OPENMAUSBOT_DELEGATION_E2E") != "1" {
		t.Skip("set MORDE_OPENMAUSBOT_DELEGATION_E2E=1 to run the isolated OpenMausBot verification server")
	}
	for _, action := range []string{"finish", "stop", "fail"} {
		t.Run(action, func(t *testing.T) {
			runOpenMausBotDelegation(t, action)
		})
	}
}

func runOpenMausBotDelegation(t *testing.T, action string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "--input-type=module", "-e", delegationFixture)
	cmd.Dir = "../../../runtime/openmausbot"
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = input.Close()
		if err := cmd.Wait(); err != nil {
			t.Errorf("verification fixture: %v %s", err, stderr.String())
		}
	}()
	lines := bufio.NewScanner(output)
	var fixture struct {
		URL      string
		ID       string
		Receipts []struct{ BotID, RequestID, ThreadID string }
	}
	if !lines.Scan() || json.Unmarshal(lines.Bytes(), &fixture) != nil || len(fixture.Receipts) != 2 ||
		!strings.HasPrefix(fixture.URL, "http://127.0.0.1:") {
		t.Fatal("missing loopback verification server or child assignments")
	}

	// Translate the test manager's owner-scoped GETs to the verification
	// server's origin authentication. Never forward the test bridge header.
	client := &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	defer client.CloseIdleConnections()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		interrupt := r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/active-delegation")
		if (r.Method != http.MethodGet && !interrupt) || r.Header.Get(OpenMausBotCapabilityHeader) == "" || strings.HasPrefix(r.URL.Path, "/api/internal/") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), r.Method, fixture.URL+r.URL.RequestURI(), r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		req.Header.Set("Origin", fixture.URL)
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer func() { _ = res.Body.Close() }()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(res.StatusCode)
		_, _ = io.Copy(w, res.Body)
	})
	principal := identity.Principal{UserID: openMausBotMessageTestOwner, Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	var store delegationMappings
	for i, name := range []string{"Main", "Research", "Code"} {
		id := "bot_" + strings.Repeat(fmt.Sprint(i+1), 32)
		store.bots = append(store.bots, app.OpenMausBot{ID: id, RuntimeID: id, Name: name, OwnerID: principal.UserID, State: app.OpenMausBotActive})
	}
	store.main = app.OpenMausBotConversation{ID: "c1234567", RuntimeID: fixture.ID, BotID: store.bots[0].ID,
		OwnerID: principal.UserID, State: app.OpenMausBotConversationActive}

	// Reconnect with a fresh reader after the parent has resumed. All joins
	// and result ownership must be recoverable from the stored identities.
	for _, settled := range []bool{false, true} {
		manager, _ := newOpenMausBotMessageTestManager(t, handler)
		// Exercise a health recheck even on fast machines. An Electron cold
		// start can outlast the five-second health cache.
		manager.instances[openMausBotUserKey(principal.UserID)].checked = time.Time{}
		service, err := app.NewOpenMausBotService(store, manager)
		if err != nil {
			t.Fatal(err)
		}
		feed, err := service.ListTaskFeed(ctx, principal, "")
		if err != nil || len(feed.Items) != 2 {
			t.Fatalf("feed: count=%d err=%v", len(feed.Items), err)
		}
		page, err := service.ListDelegatedTasks(ctx, principal, store.main.BotID, store.main.ID)
		if err != nil || len(page.Items) != 2 {
			t.Fatalf("delegations: count=%d err=%v", len(page.Items), err)
		}
		for index, receipt := range fixture.Receipts {
			if receipt.BotID != store.bots[index+1].ID {
				t.Fatal("unexpected receipt owner")
			}
			var match app.OpenMausBotDelegatedTask
			for _, detail := range page.Items {
				if detail.DelegationID == receipt.RequestID {
					match = detail
				}
			}
			if match.CollaboratorBotID != receipt.BotID || !match.DetailsAvailable || !match.StatusConsistent || match.CanStop == settled || match.ResultVerified {
				t.Fatalf("invalid delegation identity or capabilities: %s stop=%t settled=%t", match.DelegationID, match.CanStop, settled)
			}
			state, status := app.OpenMausBotDelegationWorking, "running"
			if settled {
				state, status = app.OpenMausBotDelegationDone, "ended"
				if action != "finish" && index == 0 {
					state = app.OpenMausBotDelegationFailed
				}
			}
			if match.State != state || (state == app.OpenMausBotDelegationDone) != (match.ResultReport != "") || (state == app.OpenMausBotDelegationDone && len(match.Evidence) == 0) {
				t.Fatalf("child %d: state=%s want=%s reportLength=%d receipts=%d", index, match.State, state, len(match.ResultReport), len(match.Evidence))
			}
			var row app.OpenMausBotTaskFeedItem
			for _, item := range feed.Items {
				if item.DelegationID == receipt.RequestID {
					row = item
				}
			}
			if row.BotID != receipt.BotID || row.ThreadID != receipt.ThreadID || row.MainBotID != store.main.BotID ||
				row.MainConversationID != store.main.ID || row.Status != status {
				t.Fatalf("child %d: wrong handoff row %s (%s)", index, row.ID, row.Status)
			}
			timeline, timelineErr := service.TaskTimeline(ctx, principal, row.BotID, row.ID)
			if timelineErr != nil || !timeline.Linked || timeline.Truncated || len(timeline.Items) < 2 || timeline.Items[0].Kind != "handoff" {
				t.Fatalf("timeline for child %d linked=%t partial=%t count=%d err=%v", index, timeline.Linked, timeline.Truncated, len(timeline.Items), timelineErr)
			}
			tools := 0
			for _, event := range timeline.Items {
				if event.Kind == "tool" && event.ToolName == "Bash" {
					tools++
				}
			}
			if tools != 1 || (timeline.Items[len(timeline.Items)-1].Kind == "finish") != settled {
				t.Fatalf("unexpected timeline for child %d: Bash=%d, events=%d", index, tools, len(timeline.Items))
			}
			t.Logf("child %d: %s, report bytes=%d, tool receipts=%d", index, state, len(match.ResultReport), len(match.Evidence))
		}
		if settled && os.Getenv("MORDE_OPENMAUSBOT_PC_E2E") == "1" {
			checkDelegationDesktop(t, ctx, service, principal, action)
		}
		if !settled {
			if action == "stop" {
				target := fixture.Receipts[0]
				cmd := app.StopOpenMausBotDelegationCommand{BotID: store.main.BotID, ConversationID: store.main.ID, CollaboratorBotID: target.BotID, DelegationID: target.RequestID, Guard: strings.Repeat("0", 64)}
				if err := service.StopDelegation(ctx, principal, cmd); err == nil {
					t.Fatal("stale guard accepted")
				}
				for _, item := range page.Items {
					if item.DelegationID == cmd.DelegationID {
						cmd.Guard = item.StopGuard
					}
				}
				if os.Getenv("MORDE_OPENMAUSBOT_PC_E2E") == "1" {
					checkDelegationDesktop(t, ctx, service, principal, "interrupt")
				} else if err := service.StopDelegation(ctx, principal, cmd); err != nil {
					t.Fatal(err)
				}
				if err := service.StopDelegation(ctx, principal, cmd); err == nil {
					t.Fatal("duplicate stop accepted")
				}
			}
			if _, err := fmt.Fprintln(input, action); err != nil || !lines.Scan() || lines.Text() != `{"done":true}` {
				t.Fatalf("fixture did not settle: %v", err)
			}
		}
	}
}

type delegationSession struct {
	managedModelGatewayVerifierStub
	principal identity.Principal
	cookie    string
}

func (v delegationSession) VerifySession(_ context.Context, cookie string) (identity.Principal, error) {
	if cookie != v.cookie {
		return identity.Principal{}, identity.ErrInvalidCredential
	}
	return v.principal, nil
}

// Serve only the task read routes under the fixture identity. The desktop
// harness supplies the remaining system and login endpoints locally.
func checkDelegationDesktop(t *testing.T, ctx context.Context, service *app.OpenMausBotService, principal identity.Principal, action string) {
	t.Helper()
	mode := gin.Mode()
	gin.SetMode(gin.ReleaseMode)
	defer gin.SetMode(mode)
	cookie, _, err := identity.NewCredential(identity.KindSession, principal.TokenID)
	if err != nil {
		t.Fatal(err)
	}
	hosts := managedModelGatewayHostStub{}
	router, err := api.New(api.Deps{
		Hosts: hosts, TLSAuthorizer: hosts, Verifier: delegationSession{principal: principal, cookie: cookie},
		Auth: managedModelGatewayAuthStub{}, OpenMausBots: service, MCPDisabled: true,
	}, api.Options{
		Logger: zap.NewNop(), Metrics: prometheus.NewRegistry(), APIMaxBodyBytes: 1 << 20, MCPMaxBodyBytes: 1 << 20,
		SessionTTL: time.Hour, HostScheme: "http", PortalDomain: "portal.example.test", HostSuffix: "hosts.invalid", PreviewPortMin: 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		interrupt := r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/delegated-tasks/stop")
		if !interrupt && (r.Method != http.MethodGet || (r.URL.Path != "/api/bot-tasks" && r.URL.Path != "/api/bot-tasks/timeline" && !strings.HasSuffix(r.URL.Path, "/delegated-tasks"))) {
			http.NotFound(w, r)
			return
		}
		r.AddCookie(&http.Cookie{Name: "ch_portal", Value: cookie})
		router.ServeHTTP(w, r)
	}))
	defer server.Close()
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	runDesktopMode(t, ctx, root, server.URL, "delegations", "MORDE_TEST_DELEGATION="+action)
	t.Log("Electron checked both task details, reports and evidence after reconnect")
}
