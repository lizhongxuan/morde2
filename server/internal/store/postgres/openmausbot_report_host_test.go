package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"morde-runtime/contract"
	"morde-runtime/runtimecore"
	"morde-runtime/runtimefiles"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/task"
)

type countingReportHandler struct {
	runtimecore.ActionHandler
	executions atomic.Int32
}

func (h *countingReportHandler) Execute(ctx context.Context, req contract.ExecuteRequest) (json.RawMessage, error) {
	h.executions.Add(1)
	return h.ActionHandler.Execute(ctx, req)
}

// Only temporary files and synthetic database rows. No global Host or
// production grant. Pause between Submit and Execute to exercise revocation.
func TestOpenMausBotReportHost(t *testing.T) {
	for _, scenario := range []string{"verified", "revoke", "changed-content"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			host, err := domain.NewHostID()
			must(err)
			source, views, state := t.TempDir(), filepath.Join(t.TempDir(), "views"), t.TempDir()
			must(os.Chmod(state, 0700))
			w, err := runtimefiles.OpenTaskWorkspace(source, views, uint32(os.Geteuid()), uint32(os.Getegid()))
			must(err)
			defer func() { _ = w.Close() }()
			reached, resume := make(chan struct{}), make(chan struct{})
			var live runtimecore.BotAuthority
			var checks atomic.Int32
			handler := &countingReportHandler{ActionHandler: w.BotArtifactHandler()}
			manager, err := runtimecore.Open(runtimecore.Options{HostID: host, Generation: 1, StoreDir: state, ExpectedOwnerUID: uint32(os.Geteuid()),
				TaskWorkspaceViews: w, Handlers: []runtimecore.ActionHandler{handler}, BotAuthority: func(ctx context.Context, p runtimecore.BotPermit) error {
					if checks.Add(1) == 1 && scenario == "revoke" {
						close(reached)
						select {
						case <-resume:
						case <-ctx.Done():
							return ctx.Err()
						}
					}
					return live(ctx, p)
				}})
			must(err)
			defer func() { _ = manager.Close() }()
			c, err := manager.Capabilities(contract.CapabilitiesRequest{ProtocolVersion: contract.ProtocolVersion, HostID: host, RuntimeGeneration: 1})
			must(err)
			fence := contract.HostFence{HostID: host, RuntimeGeneration: 1, RuntimeInstanceID: c.RuntimeInstanceID, ControlVersion: c.ControlVersion}
			_, err = manager.SetControl(contract.SetControlRequest{ProtocolVersion: contract.ProtocolVersion, HostFence: fence, Mode: contract.ModeAI})
			must(err)
			const report = "暂缓发布，缺回退演练回执"
			store, input := newOpenMausBotReportHostFixture(t, host, c.RuntimeInstanceID, func(i *app.BeginOpenMausBotResourceOperation) {
				i.Parameters = json.RawMessage(`{"path":"reports/R17.md","content":"` + report + `"}`)
			})
			dir := filepath.Join(source, input.WorkspaceID)
			must(os.MkdirAll(filepath.Join(dir, "reports"), 0700))
			stamp := time.Unix(1700000000, 0)
			for _, p := range []string{dir, filepath.Join(dir, "reports")} {
				must(os.Chmod(p, 0700))
				must(os.Chtimes(p, stamp, stamp))
			}
			_, err = manager.SetWorkspaceBindings(ctx, contract.SetWorkspaceBindingsRequest{ProtocolVersion: contract.ProtocolVersion, HostFence: fence,
				Bindings: []contract.WorkspaceBinding{{WorkspaceID: input.WorkspaceID, BindingVersion: input.WorkspaceBindingVersion, Directory: input.WorkspaceID}}})
			must(err)
			view, err := manager.SetTaskWorkspaceView(ctx, input.NewRuntimeTaskID, contract.SetTaskWorkspaceViewRequest{ProtocolVersion: contract.ProtocolVersion, HostFence: fence,
				TaskID: input.NewRuntimeTaskID, WorkspaceID: input.WorkspaceID, BindingVersion: input.WorkspaceBindingVersion, InputRevision: input.InputRevision, ManifestSHA256: hex.EncodeToString(input.ManifestSHA256)})
			must(err)
			expiry := time.Now().UTC().Add(15 * time.Second)
			_, err = manager.SetTaskLease(input.NewRuntimeTaskID, contract.SetTaskLeaseRequest{ProtocolVersion: contract.ProtocolVersion, HostFence: fence, LeaseVersion: 1, WorkspaceTask: true, ExpiresAt: expiry})
			must(err)
			req := contract.ExecuteRequest{ProtocolVersion: contract.ProtocolVersion, HostFence: fence, TaskID: input.NewRuntimeTaskID, OperationID: input.NewOperationID, WorkspaceID: input.WorkspaceID,
				BindingVersion: input.WorkspaceBindingVersion, WorkspaceViewID: view.ViewID, LeaseVersion: 1, Capability: "file.create", Action: "create", Arguments: input.Parameters}
			if scenario == "changed-content" {
				req.Arguments = json.RawMessage(`{"path":"reports/R17.md","content":"另一份报告"}`)
			}
			digest, err := runtimecore.BotRequestDigest(req)
			must(err)
			permit := runtimecore.BotPermit{InputRevision: input.InputRevision, ManifestSHA256: hex.EncodeToString(input.ManifestSHA256), OperationID: req.OperationID, ActorID: input.Key.OwnerID, SpaceID: "personal:" + input.Key.OwnerID, BotID: input.BotID, TurnID: input.SendID,
				GrantVersion: input.ExpectedGrantVersion, ExpiresAt: expiry, RequestSHA256: digest}
			approval := app.OpenMausBotReportApproval{Key: input.Key, Permit: permit, ConversationID: input.ConversationID}
			live, err = app.NewOpenMausBotReportAuthority(store, approval, req)
			must(err)
			must(manager.BindBotPermit(req, permit))
			_, err = manager.Submit(ctx, req)
			must(err)
			if scenario == "revoke" {
				select {
				case <-reached:
				case <-time.After(3 * time.Second):
					t.Fatal("execution check missing")
				}
				_, err = store.RevokeOpenMausBotResourceGrant(ctx, input.Key.OwnerID, input.BotID, host, input.WorkspaceID, input.ExpectedGrantVersion)
				close(resume)
				must(err)
			}
			var op contract.Operation
			for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
				op, err = manager.QueryOperation(contract.ProtocolVersion, req.OperationID, contract.OperationQuery{HostFence: fence, TaskID: req.TaskID, LeaseVersion: 1})
				must(err)
				if op.Status != contract.OperationRunning {
					break
				}
				time.Sleep(time.Millisecond)
			}
			location := filepath.Join(views, req.TaskID, view.ViewID, "workspace", "reports")
			files, err := os.ReadDir(location)
			must(err)
			if scenario != "verified" {
				if op.Status != contract.OperationFailed || handler.executions.Load() != 0 || len(files) != 0 {
					t.Fatalf("denied action: %s, executions=%d, files=%v", op.Status, handler.executions.Load(), files)
				}
				return
			}
			if op.Status != contract.OperationSucceeded || handler.executions.Load() != 1 || len(files) != 1 {
				t.Fatalf("report %s %s, executions=%d, files=%v", op.Status, op.Result, handler.executions.Load(), files)
			}
			body, err := os.ReadFile(filepath.Join(location, "R17.md"))
			must(err)
			sum := sha256.Sum256(body)
			if string(body) != report || !bytes.Contains(op.Result, []byte(hex.EncodeToString(sum[:]))) || bytes.Contains(op.Result, body) {
				t.Fatal("receipt mismatch")
			}
			_, err = store.SettleOpenMausBotResourceOperation(ctx, input.Key, 1, task.OperationSucceeded, op.Result)
			must(err)
			if err = live(ctx, permit); err == nil {
				t.Fatal("settlement reused")
			}
			replay, err := manager.Submit(ctx, req)
			must(err)
			if !bytes.Equal(replay.Result, op.Result) || handler.executions.Load() != 1 {
				t.Fatal("duplicate execution")
			}
		})
	}
}
