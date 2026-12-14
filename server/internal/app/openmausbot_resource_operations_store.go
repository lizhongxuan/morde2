package app

import (
	"context"
	"encoding/json"
	"time"

	"morde/server/internal/domain/task"
)

const (
	OpenMausBotResourceOperationRecordParametersMaxBytes = 16 * 1024
	OpenMausBotResourceOperationRecordResultMaxBytes     = 4 * 1024
)

// OpenMausBotResourceOperationKey scopes idempotency to one resource
// capability generation and one upstream tool-call ID.
type OpenMausBotResourceOperationKey struct {
	OwnerID      string
	CapabilityID string
	ToolCallID   string
}

type OpenMausBotResourceOperationRecord struct {
	Key                               OpenMausBotResourceOperationKey
	ExecutionSessionID                string
	OperationID                       string // PostgreSQL ledger UUID, never sent to a Host.
	RuntimeOperationID                string // Operation ID used by the Host runtime. Empty on pre-migration rows.
	RuntimeTaskID                     string
	BotID                             string
	ConversationID                    string
	SendID                            string
	HostID                            string
	WorkspaceID                       string
	GrantVersion                      int64
	Action                            OpenMausBotResourcePermission
	Operation                         string
	ParameterDigest                   []byte
	ParameterBytes                    int64
	Fence                             AgentHostFence
	WorkspaceBindingVersion           int64
	InputRevision                     int64
	WorkspaceCheckpointRevision       int64
	ManifestSHA256                    []byte
	WorkspaceCheckpointManifestSHA256 []byte
	LeaseVersion                      int64
	LeaseExpiresAt                    time.Time
	Status                            task.OperationStatus
	ResultDigest                      []byte
	ResultBytes                       int64
	ResultAvailable                   bool
	CancellationClaimOwner            string
	CancellationAttempts              int
	CreatedAt                         time.Time
	UpdatedAt                         time.Time
}

type BeginOpenMausBotResourceOperation struct {
	Key                               OpenMausBotResourceOperationKey
	NewOperationID                    string
	NewRuntimeTaskID                  string
	BotID                             string
	ConversationID                    string
	SendID                            string
	HostID                            string
	WorkspaceID                       string
	ExpectedGrantVersion              int64
	Action                            OpenMausBotResourcePermission
	Operation                         string
	Parameters                        json.RawMessage
	Fence                             AgentHostFence
	WorkspaceBindingVersion           int64
	InputRevision                     int64
	WorkspaceCheckpointRevision       int64
	ManifestSHA256                    []byte
	WorkspaceCheckpointManifestSHA256 []byte
	LeaseDuration                     time.Duration
}

// OpenMausBotResourceOperationStore is independent of Agent task and MCP
// protocol session rows. The tool call ID is idempotent only within a single
// resource-capability generation.
type OpenMausBotResourceOperationStore interface {
	BeginOpenMausBotResourceOperation(context.Context, BeginOpenMausBotResourceOperation) (OpenMausBotResourceOperationRecord, bool, error)
	MarkOpenMausBotResourceOperationDispatched(context.Context, OpenMausBotResourceOperationKey, int64, AgentHostFence) (OpenMausBotResourceOperationRecord, error)
	RenewOpenMausBotResourceOperationLease(context.Context, OpenMausBotResourceOperationKey, int64, int64, AgentHostFence, time.Duration) (OpenMausBotResourceOperationRecord, error)
	SettleOpenMausBotResourceOperation(context.Context, OpenMausBotResourceOperationKey, int64, task.OperationStatus, json.RawMessage) (OpenMausBotResourceOperationRecord, error)
	GetOpenMausBotResourceOperation(context.Context, OpenMausBotResourceOperationKey) (OpenMausBotResourceOperationRecord, error)
	ListActiveOpenMausBotResourceOperations(context.Context, string, string, AgentHostFence) ([]OpenMausBotResourceOperationRecord, error)
	AdvanceOpenMausBotResourceWorkspaceCheckpoint(context.Context, OpenMausBotResourceOperationKey, string, string, int64, int64, AgentHostFence, int64, int64, []byte) (OpenMausBotResourceOperationRecord, error)
}

// OpenMausBotResourceCancellationStore persists an at-least-once cancellation
// queue for operations whose capability, grant, or execution-session lease is
// no longer current. Claims are short leases so another server can recover a
// crashed reconciler without dispatching a replacement operation.
type OpenMausBotResourceCancellationStore interface {
	ClaimOpenMausBotResourceOperationsForCancellation(context.Context, string, time.Duration, int) ([]OpenMausBotResourceOperationRecord, error)
	ReleaseOpenMausBotResourceCancellationClaim(context.Context, OpenMausBotResourceOperationKey, string, time.Duration) error
	SettleRevokedOpenMausBotResourceOperation(context.Context, OpenMausBotResourceOperationKey, string, int64, task.OperationStatus, json.RawMessage) (OpenMausBotResourceOperationRecord, error)
}
