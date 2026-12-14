package app

import (
	"context"
	"sort"
	"time"

	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

// OpenMausBotResourcePermission is one independent permission category. No
// permission implies another; in particular, write does not imply read.
type OpenMausBotResourcePermission string

const (
	OpenMausBotResourceRead     OpenMausBotResourcePermission = "read"
	OpenMausBotResourceWrite    OpenMausBotResourcePermission = "write"
	OpenMausBotResourceTerminal OpenMausBotResourcePermission = "terminal"
	OpenMausBotResourceUI       OpenMausBotResourcePermission = "ui"
)

func (permission OpenMausBotResourcePermission) Valid() bool {
	switch permission {
	case OpenMausBotResourceRead, OpenMausBotResourceWrite, OpenMausBotResourceTerminal, OpenMausBotResourceUI:
		return true
	default:
		return false
	}
}

// OpenMausBotResourceGrant binds a Bot to one explicitly selected Host and
// Workspace. An absent or revoked grant authorizes no operation.
type OpenMausBotResourceGrant struct {
	OwnerID     string                          `json:"owner_id"`
	BotID       string                          `json:"bot_id"`
	HostID      string                          `json:"host_id"`
	WorkspaceID string                          `json:"workspace_id"`
	Permissions []OpenMausBotResourcePermission `json:"permissions"`
	Version     int64                           `json:"version"`
	CreatedAt   time.Time                       `json:"created_at"`
	UpdatedAt   time.Time                       `json:"updated_at"`
	RevokedAt   *time.Time                      `json:"revoked_at,omitempty"`
}

// OpenMausBotResourceBotReader must return a Bot only when ownerID owns it.
type OpenMausBotResourceBotReader interface {
	GetOpenMausBot(context.Context, string, string) (OpenMausBot, error)
}

// OpenMausBotResourceConversationReader must scope reads by owner and Bot.
type OpenMausBotResourceConversationReader interface {
	GetOpenMausBotConversation(context.Context, string, string, string) (OpenMausBotConversation, error)
}

// OpenMausBotResourceStore must scope every operation by owner, Bot, Host and
// Workspace. Put and Revoke must atomically compare expectedVersion; zero is
// the create-only version for Put.
type OpenMausBotResourceStore interface {
	ListOpenMausBotResourceGrants(context.Context, string, string) ([]OpenMausBotResourceGrant, error)
	GetOpenMausBotResourceGrant(context.Context, string, string, string, string) (OpenMausBotResourceGrant, error)
	PutOpenMausBotResourceGrant(context.Context, OpenMausBotResourceGrant, int64) (OpenMausBotResourceGrant, error)
	RevokeOpenMausBotResourceGrant(context.Context, string, string, string, string, int64) (OpenMausBotResourceGrant, error)
	RecordOpenMausBotResourceOperationDenial(context.Context, OpenMausBotResourceOperationDenial) error
}

type OpenMausBotResourceOperationDenialReason string

const (
	OpenMausBotResourceDenialTargetUnavailable OpenMausBotResourceOperationDenialReason = "target_unavailable"
	OpenMausBotResourceDenialRequestRejected   OpenMausBotResourceOperationDenialReason = "request_rejected"
	OpenMausBotResourceDenialGrantMissing      OpenMausBotResourceOperationDenialReason = "grant_missing"
	OpenMausBotResourceDenialGrantRejected     OpenMausBotResourceOperationDenialReason = "grant_rejected"
	OpenMausBotResourceDenialDelegationDenied  OpenMausBotResourceOperationDenialReason = "delegation_denied"
)

func (reason OpenMausBotResourceOperationDenialReason) Valid() bool {
	switch reason {
	case OpenMausBotResourceDenialTargetUnavailable, OpenMausBotResourceDenialGrantMissing,
		OpenMausBotResourceDenialGrantRejected, OpenMausBotResourceDenialDelegationDenied, OpenMausBotResourceDenialRequestRejected:
		return true
	default:
		return false
	}
}

type OpenMausBotResourceOperationDenial struct {
	OwnerID     string
	BotID       string
	HostID      string
	WorkspaceID string
	Permission  OpenMausBotResourcePermission
	Reason      OpenMausBotResourceOperationDenialReason
}

// OpenMausBotResourceDelegationAuthorizer verifies that the Bot owner can
// currently delegate the exact Host/Workspace action. Implementations must
// recheck current Host membership and Workspace binding, not trust old grants.
type OpenMausBotResourceDelegationAuthorizer interface {
	AuthorizeOpenMausBotResourceDelegation(context.Context, string, string, string, string, OpenMausBotResourcePermission) error
}

type OpenMausBotResourceService struct {
	bots          OpenMausBotResourceBotReader
	conversations OpenMausBotResourceConversationReader
	store         OpenMausBotResourceStore
	authorizer    OpenMausBotResourceDelegationAuthorizer
	capabilities  *OpenMausBotResourceCapabilityService
}

type PutOpenMausBotResourceGrantCommand struct {
	BotID           string
	HostID          string
	WorkspaceID     string
	Permissions     []OpenMausBotResourcePermission
	ExpectedVersion int64
}

type RevokeOpenMausBotResourceGrantCommand struct {
	BotID           string
	HostID          string
	WorkspaceID     string
	ExpectedVersion int64
}

// OpenMausBotResourceOperation contains only caller-selected target and action.
// Owner, Bot and conversation identity are derived from a verified capability.
type OpenMausBotResourceOperation struct {
	HostID      string
	WorkspaceID string
	Action      OpenMausBotResourcePermission
}

func NewOpenMausBotResourceService(bots OpenMausBotResourceBotReader, conversations OpenMausBotResourceConversationReader,
	store OpenMausBotResourceStore, authorizer OpenMausBotResourceDelegationAuthorizer,
	capabilities *OpenMausBotResourceCapabilityService) (*OpenMausBotResourceService, error) {
	if bots == nil || conversations == nil || store == nil || authorizer == nil || capabilities == nil {
		return nil, domain.NewError(domain.CodeInvalidArgument, "OpenMausBot resource dependencies are required")
	}
	return &OpenMausBotResourceService{bots: bots, conversations: conversations, store: store, authorizer: authorizer,
		capabilities: capabilities}, nil
}

func (s *OpenMausBotResourceService) List(ctx context.Context, principal identity.Principal, botID string) ([]OpenMausBotResourceGrant, error) {
	if err := s.validatePrincipal(principal); err != nil {
		return nil, err
	}
	if err := s.requireActiveBot(ctx, principal.UserID, botID); err != nil {
		return nil, err
	}
	values, err := s.store.ListOpenMausBotResourceGrants(ctx, principal.UserID, botID)
	if err != nil {
		return nil, err
	}
	result := make([]OpenMausBotResourceGrant, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if !validOpenMausBotResourceGrant(value) || value.OwnerID != principal.UserID || value.BotID != botID {
			return nil, domain.NewError(domain.CodeConflict, "OpenMausBot resource grant store returned an invalid grant")
		}
		key := openMausBotResourceGrantKey(value.HostID, value.WorkspaceID)
		if _, ok := seen[key]; ok {
			return nil, domain.NewError(domain.CodeConflict, "OpenMausBot resource grant store returned duplicate grants")
		}
		seen[key] = struct{}{}
		value.Permissions = append([]OpenMausBotResourcePermission(nil), value.Permissions...)
		result = append(result, value)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].HostID != result[j].HostID {
			return result[i].HostID < result[j].HostID
		}
		return result[i].WorkspaceID < result[j].WorkspaceID
	})
	return result, nil
}

func (s *OpenMausBotResourceService) Put(ctx context.Context, principal identity.Principal, command PutOpenMausBotResourceGrantCommand) (OpenMausBotResourceGrant, error) {
	if err := s.validatePrincipal(principal); err != nil {
		return OpenMausBotResourceGrant{}, err
	}
	if !validOpenMausBotResourceTarget(command.BotID, command.HostID, command.WorkspaceID) || command.ExpectedVersion < 0 {
		return OpenMausBotResourceGrant{}, domain.InvalidArgument("grant", "Bot, Host, Workspace, or expected version is invalid")
	}
	permissions, err := normalizeOpenMausBotResourcePermissions(command.Permissions)
	if err != nil {
		return OpenMausBotResourceGrant{}, err
	}
	if err := s.requireActiveBot(ctx, principal.UserID, command.BotID); err != nil {
		return OpenMausBotResourceGrant{}, err
	}
	for _, permission := range permissions {
		if err := s.authorizer.AuthorizeOpenMausBotResourceDelegation(ctx, principal.UserID, command.BotID,
			command.HostID, command.WorkspaceID, permission); err != nil {
			return OpenMausBotResourceGrant{}, hideOpenMausBotResourceDelegationError(err)
		}
	}

	value, err := s.store.PutOpenMausBotResourceGrant(ctx, OpenMausBotResourceGrant{
		OwnerID: principal.UserID, BotID: command.BotID, HostID: command.HostID, WorkspaceID: command.WorkspaceID,
		Permissions: permissions,
	}, command.ExpectedVersion)
	if err != nil {
		return OpenMausBotResourceGrant{}, err
	}
	if !validOpenMausBotResourceGrant(value) || value.OwnerID != principal.UserID || value.BotID != command.BotID ||
		value.HostID != command.HostID || value.WorkspaceID != command.WorkspaceID || value.RevokedAt != nil ||
		value.Version <= command.ExpectedVersion || !sameOpenMausBotResourcePermissions(value.Permissions, permissions) {
		return OpenMausBotResourceGrant{}, domain.NewError(domain.CodeConflict, "OpenMausBot resource grant store returned an unexpected grant")
	}
	value.Permissions = append([]OpenMausBotResourcePermission(nil), value.Permissions...)
	return value, nil
}

func (s *OpenMausBotResourceService) Revoke(ctx context.Context, principal identity.Principal, command RevokeOpenMausBotResourceGrantCommand) (OpenMausBotResourceGrant, error) {
	if err := s.validatePrincipal(principal); err != nil {
		return OpenMausBotResourceGrant{}, err
	}
	if !validOpenMausBotResourceTarget(command.BotID, command.HostID, command.WorkspaceID) || command.ExpectedVersion < 1 {
		return OpenMausBotResourceGrant{}, domain.InvalidArgument("grant", "Bot, Host, Workspace, and positive expected version are required")
	}
	if err := s.requireActiveBot(ctx, principal.UserID, command.BotID); err != nil {
		return OpenMausBotResourceGrant{}, err
	}
	// Revocation remains available after the owner loses delegated Host access.
	value, err := s.store.RevokeOpenMausBotResourceGrant(ctx, principal.UserID, command.BotID,
		command.HostID, command.WorkspaceID, command.ExpectedVersion)
	if err != nil {
		return OpenMausBotResourceGrant{}, err
	}
	if !validOpenMausBotResourceGrant(value) || value.OwnerID != principal.UserID || value.BotID != command.BotID ||
		value.HostID != command.HostID || value.WorkspaceID != command.WorkspaceID || value.RevokedAt == nil ||
		value.Version <= command.ExpectedVersion {
		return OpenMausBotResourceGrant{}, domain.NewError(domain.CodeConflict, "OpenMausBot resource grant store returned an unexpected revocation")
	}
	value.Permissions = append([]OpenMausBotResourcePermission(nil), value.Permissions...)
	return value, nil
}

// AuthorizeOperation derives owner, Bot and conversation identity exclusively
// from the verified per-send capability. This is an authorization decision
// only; execution still requires a durable operation lease and a final grant
// and Host-fence check at the runtime side-effect boundary.
func (s *OpenMausBotResourceService) AuthorizeOperation(ctx context.Context, token string,
	operation OpenMausBotResourceOperation) (OpenMausBotResourceGrant, error) {
	if s == nil || s.capabilities == nil || ctx == nil || !domain.ValidHostID(operation.HostID) ||
		!domain.ValidWorkspaceID(operation.WorkspaceID) || !operation.Action.Valid() {
		return OpenMausBotResourceGrant{}, domain.NewError(domain.CodeForbidden, "openmausbot resource action is not authorized")
	}
	capability, err := s.capabilities.Verify(ctx, token)
	if err != nil || capability.Scope != OpenMausBotResourceCapabilityScope ||
		!domain.ValidUserID(capability.OwnerID) || !validOpenMausBotID(capability.BotID) ||
		!domain.ValidConversationID(capability.ConversationID) || !validOpenMausBotThreadID(capability.RuntimeConversationID) {
		return OpenMausBotResourceGrant{}, domain.NewError(domain.CodeForbidden, "openmausbot resource action is not authorized")
	}
	if err := s.requireActiveBot(ctx, capability.OwnerID, capability.BotID); err != nil {
		if code := domain.CodeOf(err); code == domain.CodeNotFound || code == domain.CodeConflict || code == domain.CodeForbidden {
			return OpenMausBotResourceGrant{}, s.denyOperation(ctx, capability, operation, OpenMausBotResourceDenialTargetUnavailable)
		}
		return OpenMausBotResourceGrant{}, err
	}
	conversation, err := s.conversations.GetOpenMausBotConversation(ctx, capability.OwnerID, capability.BotID, capability.ConversationID)
	if err != nil {
		if domain.CodeOf(err) == domain.CodeNotFound {
			return OpenMausBotResourceGrant{}, s.denyOperation(ctx, capability, operation, OpenMausBotResourceDenialTargetUnavailable)
		}
		return OpenMausBotResourceGrant{}, err
	}
	if conversation.ID != capability.ConversationID || conversation.OwnerID != capability.OwnerID ||
		conversation.BotID != capability.BotID || conversation.State != OpenMausBotConversationActive {
		return OpenMausBotResourceGrant{}, s.denyOperation(ctx, capability, operation, OpenMausBotResourceDenialTargetUnavailable)
	}
	value, err := s.store.GetOpenMausBotResourceGrant(ctx, capability.OwnerID, capability.BotID,
		operation.HostID, operation.WorkspaceID)
	if err != nil {
		if domain.CodeOf(err) == domain.CodeNotFound {
			return OpenMausBotResourceGrant{}, s.denyOperation(ctx, capability, operation, OpenMausBotResourceDenialGrantMissing)
		}
		return OpenMausBotResourceGrant{}, err
	}
	if !validOpenMausBotResourceGrant(value) || value.OwnerID != capability.OwnerID || value.BotID != capability.BotID ||
		value.HostID != operation.HostID || value.WorkspaceID != operation.WorkspaceID || value.RevokedAt != nil ||
		!hasOpenMausBotResourcePermission(value.Permissions, operation.Action) {
		return OpenMausBotResourceGrant{}, s.denyOperation(ctx, capability, operation, OpenMausBotResourceDenialGrantRejected)
	}
	if err := s.authorizer.AuthorizeOpenMausBotResourceDelegation(ctx, capability.OwnerID, capability.BotID,
		operation.HostID, operation.WorkspaceID, operation.Action); err != nil {
		hidden := hideOpenMausBotResourceDelegationError(err)
		if domain.CodeOf(hidden) == domain.CodeForbidden {
			return OpenMausBotResourceGrant{}, s.denyOperation(ctx, capability, operation, OpenMausBotResourceDenialDelegationDenied)
		}
		return OpenMausBotResourceGrant{}, hidden
	}
	value.Permissions = append([]OpenMausBotResourcePermission(nil), value.Permissions...)
	return value, nil
}

func (s *OpenMausBotResourceService) denyOperation(ctx context.Context, capability OpenMausBotResourceCapability,
	operation OpenMausBotResourceOperation, reason OpenMausBotResourceOperationDenialReason) error {
	if err := s.recordOperationDenial(ctx, capability, operation, reason); err != nil {
		return err
	}
	return domain.NewError(domain.CodeForbidden, "openmausbot resource action is not authorized")
}

func (s *OpenMausBotResourceService) recordOperationDenial(ctx context.Context, capability OpenMausBotResourceCapability,
	operation OpenMausBotResourceOperation, reason OpenMausBotResourceOperationDenialReason) error {
	if err := s.store.RecordOpenMausBotResourceOperationDenial(ctx, OpenMausBotResourceOperationDenial{
		OwnerID: capability.OwnerID, BotID: capability.BotID, HostID: operation.HostID,
		WorkspaceID: operation.WorkspaceID, Permission: operation.Action, Reason: reason,
	}); err != nil {
		return domain.NewError(domain.CodeInternal, "resource authorization could not be recorded")
	}
	return nil
}

func (s *OpenMausBotResourceService) validatePrincipal(principal identity.Principal) error {
	return validateConversationPrincipal(principal, identity.ScopeTaskSubmit)
}

func (s *OpenMausBotResourceService) requireActiveBot(ctx context.Context, ownerID, botID string) error {
	if !domain.ValidUserID(ownerID) || !validOpenMausBotID(botID) {
		return domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	value, err := s.bots.GetOpenMausBot(ctx, ownerID, botID)
	if err != nil {
		return err
	}
	if value.ID != botID || value.OwnerID != ownerID {
		return domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	if value.State != OpenMausBotActive {
		return domain.NewError(domain.CodeConflict, "Bot is not active")
	}
	return nil
}

func validOpenMausBotResourceTarget(botID, hostID, workspaceID string) bool {
	return validOpenMausBotID(botID) && domain.ValidHostID(hostID) && domain.ValidWorkspaceID(workspaceID)
}

func normalizeOpenMausBotResourcePermissions(values []OpenMausBotResourcePermission) ([]OpenMausBotResourcePermission, error) {
	if len(values) == 0 || len(values) > 4 {
		return nil, domain.InvalidArgument("permissions", "one or more resource permissions are required")
	}
	result := append([]OpenMausBotResourcePermission(nil), values...)
	for index, permission := range result {
		if !permission.Valid() {
			return nil, domain.InvalidArgument("permissions", "resource permission is invalid")
		}
		for previous := 0; previous < index; previous++ {
			if result[previous] == permission {
				return nil, domain.InvalidArgument("permissions", "resource permissions must be unique")
			}
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	return result, nil
}

func validOpenMausBotResourceGrant(value OpenMausBotResourceGrant) bool {
	if !domain.ValidUserID(value.OwnerID) || !validOpenMausBotResourceTarget(value.BotID, value.HostID, value.WorkspaceID) ||
		value.Version < 1 || len(value.Permissions) == 0 || len(value.Permissions) > 4 ||
		value.CreatedAt.IsZero() || value.UpdatedAt.IsZero() || value.UpdatedAt.Before(value.CreatedAt) {
		return false
	}
	if value.RevokedAt != nil && (value.RevokedAt.Before(value.CreatedAt) || value.RevokedAt.After(value.UpdatedAt)) {
		return false
	}
	permissions, err := normalizeOpenMausBotResourcePermissions(value.Permissions)
	return err == nil && len(permissions) == len(value.Permissions)
}

func hasOpenMausBotResourcePermission(values []OpenMausBotResourcePermission, wanted OpenMausBotResourcePermission) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func sameOpenMausBotResourcePermissions(left, right []OpenMausBotResourcePermission) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func openMausBotResourceGrantKey(hostID, workspaceID string) string {
	return hostID + "\x00" + workspaceID
}

func hideOpenMausBotResourceDelegationError(err error) error {
	if domain.CodeOf(err) == domain.CodeForbidden || domain.CodeOf(err) == domain.CodeNotFound {
		return domain.NewError(domain.CodeForbidden, "openmausbot resource action is not authorized")
	}
	return err
}
