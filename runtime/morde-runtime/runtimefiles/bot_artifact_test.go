package runtimefiles

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"morde-runtime/contract"
	"morde-runtime/runtimecore"
)

const reportBody = "暂缓发布，缺回退演练回执"

type botFixture struct {
	w          *Workspace
	m          *runtimecore.Manager
	store, dir string
	r          contract.ExecuteRequest
	p          runtimecore.BotPermit
}

func newBotFixture(t *testing.T, check runtimecore.BotAuthority) botFixture {
	t.Helper()
	w := openTestWorkspace(t)
	dir := filepath.Join(w.rootPath, "w1234567", "reports")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	m, f, view, store := openFileManagerWithAuthority(t, w, check)
	r := contract.ExecuteRequest{ProtocolVersion: contract.ProtocolVersion, HostFence: f, TaskID: "qabc1234", OperationID: "oreport1", WorkspaceID: "w1234567", BindingVersion: 1, WorkspaceViewID: view, LeaseVersion: 1, Capability: "file.create", Action: "create", Arguments: json.RawMessage(`{"path":"reports/R17.md","content":"` + reportBody + `"}`)}
	digest, err := runtimecore.BotRequestDigest(r)
	if err != nil {
		t.Fatal(err)
	}
	_, manifest, err := scanTaskWorkspace(t.Context(), filepath.Join(w.rootPath, r.WorkspaceID))
	if err != nil {
		t.Fatal(err)
	}
	p := runtimecore.BotPermit{ManifestSHA256: manifest, SpaceID: "space", ActorID: "actor", BotID: "bot", TurnID: "turn", GrantVersion: 1, OperationID: r.OperationID, RequestSHA256: digest, ExpiresAt: time.Now().Add(12 * time.Second)}
	return botFixture{w, m, store, filepath.Join(w.taskRootPath, r.TaskID, view, taskWorkspaceContentDirectory, "reports"), r, p}
}

func (b botFixture) start(t *testing.T) {
	t.Helper()
	if err := b.m.BindBotPermit(b.r, b.p); err != nil {
		t.Fatal(err)
	}
	if _, err := b.m.Submit(context.Background(), b.r); err != nil {
		t.Fatal(err)
	}
}
func (b botFixture) wait(t *testing.T, status contract.OperationStatus) contract.Operation {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		op, err := b.m.QueryOperation(contract.ProtocolVersion, b.r.OperationID, contract.OperationQuery{HostFence: b.r.HostFence, TaskID: b.r.TaskID, LeaseVersion: 1})
		if err != nil {
			t.Fatal(err)
		}
		if op.Status != contract.OperationRunning {
			if op.Status != status {
				t.Fatalf("got %s %s want %s", op.Status, op.Result, status)
			}
			return op
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("operation timeout")
	return contract.Operation{}
}
func TestBotReportReceiptAcrossRestart(t *testing.T) {
	var calls atomic.Int32
	check := func(_ context.Context, p runtimecore.BotPermit) error {
		calls.Add(1)
		if p.ActorID != "actor" || p.SpaceID != "space" || p.BotID != "bot" || p.TurnID != "turn" || p.GrantVersion != 1 {
			return runtimecore.ErrFenceRejected
		}
		return nil
	}
	b := newBotFixture(t, check)
	b.start(t)
	receipt := b.wait(t, contract.OperationSucceeded)
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(reportBody)))
	if !bytes.Contains(receipt.Result, []byte(digest)) || bytes.Contains(receipt.Result, []byte(reportBody)) {
		t.Fatal("wrong receipt")
	}
	before := calls.Load()
	replay, err := b.m.Submit(context.Background(), b.r)
	if err != nil || !bytes.Equal(receipt.Result, replay.Result) || before != calls.Load() {
		t.Fatal("lost receipt executed again")
	}
	changed := b.r
	changed.Arguments = json.RawMessage(`{"path":"reports/R17.md","content":"changed"}`)
	if _, err = b.m.Submit(context.Background(), changed); !errors.Is(err, runtimecore.ErrOperationConflict) {
		t.Fatal(err)
	}
	if err = b.m.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := runtimecore.Open(runtimecore.Options{StoreDir: b.store, ExpectedOwnerUID: uint32(os.Geteuid()), HostID: b.r.HostID, Generation: 1, Handlers: []runtimecore.ActionHandler{b.w.BotArtifactHandler()}, TaskWorkspaceViews: b.w, BotAuthority: check})
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	c, err := restarted.Capabilities(contract.CapabilitiesRequest{ProtocolVersion: contract.ProtocolVersion, HostID: b.r.HostID, RuntimeGeneration: 1})
	if err != nil {
		t.Fatal(err)
	}
	fence := b.r.HostFence
	fence.RuntimeInstanceID = c.RuntimeInstanceID
	fence.ControlVersion = c.ControlVersion
	restored, err := restarted.QueryOperation(contract.ProtocolVersion, b.r.OperationID, contract.OperationQuery{HostFence: fence, TaskID: b.r.TaskID, LeaseVersion: 1})
	if err != nil || !bytes.Equal(restored.Result, receipt.Result) || before != calls.Load() {
		t.Fatalf("restart receipt %s err=%v", restored.Result, err)
	}
	raw, err := os.ReadFile(filepath.Join(b.dir, "R17.md"))
	if err != nil || string(raw) != reportBody {
		t.Fatalf("readback: %v", err)
	}
	if files, err := os.ReadDir(b.dir); err != nil || len(files) != 2 {
		t.Fatalf("files: %v %v", files, err)
	}
	if _, err := os.Stat(filepath.Join(b.w.rootPath, "w1234567", "reports", "R17.md")); !os.IsNotExist(err) {
		t.Fatal("source modified")
	}
	if err := filepath.WalkDir(b.store, func(name string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		data, err := os.ReadFile(name)
		if bytes.Contains(data, []byte(reportBody)) {
			t.Error("plaintext report journaled")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
func TestBotReportRevocation(t *testing.T) {
	for _, stage := range []int32{1, 2, 3, 4} {
		t.Run(fmt.Sprint(stage), func(t *testing.T) {
			var calls atomic.Int32
			started, release := make(chan struct{}), make(chan struct{})
			b := newBotFixture(t, func(ctx context.Context, _ runtimecore.BotPermit) error {
				if calls.Add(1) == stage {
					close(started)
					select {
					case <-release:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				return nil
			})
			b.start(t)
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("check missing")
			}
			b.m.RevokeBotPermit(b.r.OperationID)
			close(release)
			status := contract.OperationFailed
			count := 1
			if stage == 4 {
				status = contract.OperationUnknown
				count = 2
			}
			op := b.wait(t, status)
			if stage == 4 && len(op.Result) != 0 {
				t.Fatal("released unverified receipt")
			}
			if files, err := os.ReadDir(b.dir); err != nil || len(files) != count || calls.Load() != stage {
				t.Fatalf("unexpected effects: %v %v %d", files, err, calls.Load())
			}
		})
	}
}

func TestBotReportCannotBroadenGrant(t *testing.T) {
	b := newBotFixture(t, func(context.Context, runtimecore.BotPermit) error { return nil })
	if _, err := b.m.Submit(context.Background(), b.r); !errors.Is(err, runtimecore.ErrFenceRejected) {
		t.Fatal("missing permit")
	}
	if err := b.m.RegisterHandlers(b.w.Handlers()); err == nil {
		t.Fatal("downgrade")
	}
	wrong := b.p
	wrong.ManifestSHA256 = strings.Repeat("a", 64)
	if err := b.m.BindBotPermit(b.r, wrong); err == nil {
		t.Fatal("stale manifest")
	}
	ambiguous := b.r
	ambiguous.Arguments = json.RawMessage(`{"path":"x","path":"reports/R17.md","content":"changed"}`)
	if _, err := runtimecore.BotRequestDigest(ambiguous); err == nil {
		t.Fatal("duplicate key")
	}
	stale := b.p
	stale.ExpiresAt = time.Now().Add(-time.Second)
	if err := b.m.BindBotPermit(b.r, stale); err == nil {
		t.Fatal("stale permit")
	}
	if err := b.m.BindBotPermit(b.r, b.p); err != nil {
		t.Fatal(err)
	}
	if err := b.m.BindBotPermit(b.r, b.p); err == nil {
		t.Fatal("duplicate permit")
	}
	modified := b.r
	modified.Arguments = json.RawMessage(`{"path":"reports/README.md","content":"changed"}`)
	if _, err := b.m.Submit(context.Background(), modified); !errors.Is(err, runtimecore.ErrFenceRejected) {
		t.Fatal("modified request")
	}
	modified.Capability = "file.write"
	modified.Action = "write"
	if _, err := b.m.Submit(context.Background(), modified); !errors.Is(err, runtimecore.ErrCapabilityUnavailable) {
		t.Fatal("downgrade")
	}
}

func TestBotReportCreateOnly(t *testing.T) {
	for _, name := range []string{"reports/README.md", "reports/../oops.md", "reports/link.md", "reports/sub/path.md", "reports/R17.txt"} {
		t.Run(name, func(t *testing.T) {
			b := newBotFixture(t, func(context.Context, runtimecore.BotPermit) error { return nil })
			if err := os.Symlink("README.md", filepath.Join(b.dir, "link.md")); err != nil {
				t.Fatal(err)
			}
			b.r.Arguments = json.RawMessage(strings.Replace(string(b.r.Arguments), "reports/R17.md", name, 1))
			b.p.RequestSHA256, _ = runtimecore.BotRequestDigest(b.r)
			b.start(t)
			b.wait(t, contract.OperationFailed)
			raw, err := os.ReadFile(filepath.Join(b.dir, "README.md"))
			if err != nil || string(raw) != "source" {
				t.Fatal("existing file changed")
			}
		})
	}
}

func TestBotReportAdmissionInterrupted(t *testing.T) {
	for _, cause := range []string{"cancel", "lease"} {
		t.Run(cause, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			b := newBotFixture(t, func(ctx context.Context, _ runtimecore.BotPermit) error {
				close(started)
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
			b.start(t)
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("admission missing")
			}
			if cause == "cancel" {
				_, err := b.m.CancelOperation(t.Context(), contract.ProtocolVersion, b.r.OperationID, contract.CancelOperationRequest{HostFence: b.r.HostFence})
				if err != nil {
					t.Fatal(err)
				}
				b.wait(t, contract.OperationCancelled)
			} else {
				_, err := b.m.SetTaskLease(b.r.TaskID, contract.SetTaskLeaseRequest{ProtocolVersion: contract.ProtocolVersion, HostFence: b.r.HostFence, LeaseVersion: 2, WorkspaceTask: true, ExpiresAt: time.Now().UTC().Add(20 * time.Second)})
				if err != nil {
					t.Fatal(err)
				}
				close(release)
				b.wait(t, contract.OperationFailed)
			}
			if files, err := os.ReadDir(b.dir); err != nil || len(files) != 1 {
				t.Fatalf("unexpected files %v err=%v", files, err)
			}
		})
	}
}
