package runtimecore

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"morde-runtime/contract"
)

// BotAuthority is supplied by the trusted supervisor, never the request body.
// It must check the current actor, membership, grant and approved request
// digest. It may block for I/O but must honor cancellation and deadlines.
type BotAuthority func(context.Context, BotPermit) error

type BotPermit struct {
	InputRevision                                               int64
	ManifestSHA256                                              string
	SpaceID, ActorID, BotID, TurnID, OperationID, RequestSHA256 string
	GrantVersion                                                int64
	ExpiresAt                                                   time.Time
}

func (m *Manager) allowsAction(capability, action string) bool {
	if m.botAuthority == nil {
		return capability != "file.create"
	}
	return capability == "file.create" && action == "create"
}

// BindBotPermit is a supervisor-only operation. An approval is bound to one
// canonical request (including all fences and arguments) in one runtime.
// No permission survives a restart. A completed operation can only replay.
func (m *Manager) BindBotPermit(r contract.ExecuteRequest, permit BotPermit) error {
	if m.botAuthority == nil || !m.allowsAction(r.Capability, r.Action) || !validIdentifier(r.OperationID, 'o') || permit.GrantVersion <= 0 ||
		permit.OperationID != r.OperationID || r.OutputCapture != nil {
		return ErrInvalidRequest
	}
	for _, v := range []string{permit.SpaceID, permit.ActorID, permit.BotID, permit.TurnID} {
		if v == "" || len(v) > 128 || strings.TrimSpace(v) != v {
			return ErrInvalidRequest
		}
	}
	digest, err := BotRequestDigest(r)
	if err != nil || digest != permit.RequestSHA256 {
		return ErrFenceRejected
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.readyLocked(); err != nil {
		return err
	}
	if !m.validBotTargetLocked(r, permit) || !m.now().Before(permit.ExpiresAt) || permit.ExpiresAt.After(m.state.Leases[r.TaskID].ExpiresAt) {
		return ErrFenceRejected
	}
	for id, old := range m.botPermits {
		if !old.ExpiresAt.After(m.now()) {
			delete(m.botPermits, id)
		}
	}
	if _, used := m.ops[r.OperationID]; used || m.botPermits[r.OperationID] != nil {
		return ErrOperationConflict
	}
	m.botPermits[r.OperationID] = &permit
	return nil
}

// BotRequestDigest is shared by the trusted approval producer and the host.
func BotRequestDigest(r contract.ExecuteRequest) (string, error) {
	if !validReportArguments(r.Arguments) {
		return "", ErrInvalidRequest
	}
	_, digest, err := normalizedRequest(r)
	return digest, err
}

// RevokeBotPermit serializes local revocation with publication. Never wait for
// the authority while holding the manager lock.
func (m *Manager) RevokeBotPermit(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.botPermits, id)
}

func (m *Manager) validBotTargetLocked(r contract.ExecuteRequest, p BotPermit) bool {
	v, ok := m.taskWorkspaceViews[r.TaskID]
	b, bound := m.workspaceBindings[r.WorkspaceID]
	_, blocked := m.blockedWorkspaceBindings[r.WorkspaceID]
	return ok && bound && !blocked && m.state.Leases[r.TaskID].WorkspaceTask && v.inputRevision == p.InputRevision && v.manifestSHA256 == p.ManifestSHA256 && !m.workspaceBindingsUpdating && !m.taskWorkspaceAdvancing[r.TaskID] &&
		!m.taskWorkspaceBaselinePinning[r.TaskID] && m.taskWorkspacePublishing[r.TaskID].viewID == "" &&
		m.taskWorkspaceDeleting[r.TaskID] == "" && m.taskWorkspaceDeleted[r.TaskID] == "" &&
		b.BindingVersion == r.BindingVersion && v.bindingVersion == r.BindingVersion && v.workspaceID == r.WorkspaceID &&
		v.viewID == r.WorkspaceViewID && v.checkpointRevision == r.WorkspaceCheckpointRevision &&
		m.matchesCurrentFenceLocked(r.HostFence) && m.state.Mode == contract.ModeAI &&
		m.validateLeaseLocked(r.TaskID, r.LeaseVersion, r.HostFence) == nil
}

type botExecution struct {
	manager *Manager
	permit  *BotPermit
}
type botContextKey struct{}

func (m *Manager) currentBotOperationLocked(ctx context.Context, r contract.ExecuteRequest) bool {
	execution, ok := ctx.Value(botContextKey{}).(botExecution)
	p := execution.permit
	op := m.ops[r.OperationID]
	return ok && execution.manager == m && p != nil && ctx.Err() == nil && m.readyLocked() == nil &&
		p == m.botPermits[r.OperationID] && m.now().Before(p.ExpiresAt) && p.RequestSHA256 == op.RequestHash &&
		op.Operation.Status == contract.OperationRunning && m.validBotTargetLocked(r, *p)
}

func (m *Manager) verifyBotAuthority(ctx context.Context, r contract.ExecuteRequest) bool {
	m.mu.Lock()
	valid := m.currentBotOperationLocked(ctx, r)
	p := m.botPermits[r.OperationID]
	m.mu.Unlock()
	if !valid {
		return false
	}
	deadline, cancel := context.WithDeadline(ctx, p.ExpiresAt)
	defer cancel()
	return m.botAuthority(deadline, *p) == nil && deadline.Err() == nil
}

func (m *Manager) denyBotOperationLocked(id string) {
	delete(m.active, id)
	if m.readyLocked() == nil && m.ops[id].Operation.Status == contract.OperationRunning {
		if err := m.setOperationLocked(id, contract.OperationFailed, errorResult(ErrFenceRejected.Code)); err != nil {
			m.poison = err
		}
	}
}

func (m *Manager) admitBotOperation(ctx context.Context, r contract.ExecuteRequest) (context.Context, bool) {
	m.mu.Lock()
	ctx = context.WithValue(ctx, botContextKey{}, botExecution{m, m.botPermits[r.OperationID]})
	m.mu.Unlock()
	if !m.verifyBotAuthority(ctx, r) {
		m.mu.Lock()
		m.denyBotOperationLocked(r.OperationID)
		m.mu.Unlock()
		return ctx, false
	}
	return ctx, true
}

// WithBotPublication holds the local fence only across a bounded filesystem
// operation. The callback must never call back into the manager.
func WithBotPublication(ctx context.Context, r contract.ExecuteRequest, publish func() error) error {
	e, ok := ctx.Value(botContextKey{}).(botExecution)
	if !ok || e.permit == nil || r.WorkspaceDirectory != r.TaskID+"/"+r.WorkspaceViewID {
		return ErrFenceRejected
	}
	digest, err := BotRequestDigest(r)
	if err != nil || digest != e.permit.RequestSHA256 || !e.manager.verifyBotAuthority(ctx, r) {
		return ErrFenceRejected
	}
	e.manager.mu.Lock()
	defer e.manager.mu.Unlock()
	if !e.manager.currentBotOperationLocked(ctx, r) {
		return ErrFenceRejected
	}
	return publish()
}

// Reject duplicate or case-folded keys before generic JSON normalization.
// Approval, accounting and the file handler must see the same two strings.
func validReportArguments(raw json.RawMessage) bool {
	if len(raw) > MaxRequestBytes || !utf8.Valid(raw) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		key, err := d.Token()
		if err != nil || (key != "path" && key != "content") {
			return false
		}
		name := key.(string)
		var value string
		if seen[name] || d.Decode(&value) != nil || value == "" {
			return false
		}
		seen[name] = true
	}
	return len(seen) == 2
}
