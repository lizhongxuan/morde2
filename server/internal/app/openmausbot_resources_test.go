package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

const (
	openMausBotResourceTestOwnerID             = "u1234567"
	openMausBotResourceTestOtherOwnerID        = "u7654321"
	openMausBotResourceTestBotID               = "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	openMausBotResourceTestOtherBotID          = "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	openMausBotResourceTestHostID              = "h1234567"
	openMausBotResourceTestOtherHostID         = "h7654321"
	openMausBotResourceTestWorkspaceID         = "w1234567"
	openMausBotResourceTestOtherWSID           = "w7654321"
	openMausBotResourceTestConversationID      = "c1234567"
	openMausBotResourceTestOtherConversationID = "c7654321"
)

type openMausBotResourceBotStoreStub struct {
	bots map[string]OpenMausBot
}

func (s *openMausBotResourceBotStoreStub) GetOpenMausBot(_ context.Context, ownerID, botID string) (OpenMausBot, error) {
	value, ok := s.bots[ownerID+"\x00"+botID]
	if !ok {
		return OpenMausBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	return value, nil
}

type openMausBotResourceConversationStoreStub struct {
	conversations map[string]OpenMausBotConversation
}

func (s *openMausBotResourceConversationStoreStub) GetOpenMausBotConversation(_ context.Context, ownerID, botID, conversationID string) (OpenMausBotConversation, error) {
	value, ok := s.conversations[openMausBotResourceStoreKey(ownerID, botID, conversationID, "")]
	if !ok {
		return OpenMausBotConversation{}, domain.NewError(domain.CodeNotFound, "conversation not found")
	}
	return value, nil
}

type openMausBotResourceGrantStoreStub struct {
	grants    map[string]OpenMausBotResourceGrant
	putCalls  int
	listCalls int
	denials   []OpenMausBotResourceOperationDenial
	denialErr error
}

func newOpenMausBotResourceGrantStoreStub() *openMausBotResourceGrantStoreStub {
	return &openMausBotResourceGrantStoreStub{grants: make(map[string]OpenMausBotResourceGrant)}
}

func (s *openMausBotResourceGrantStoreStub) ListOpenMausBotResourceGrants(_ context.Context, ownerID, botID string) ([]OpenMausBotResourceGrant, error) {
	s.listCalls++
	values := make([]OpenMausBotResourceGrant, 0)
	for _, value := range s.grants {
		if value.OwnerID == ownerID && value.BotID == botID {
			values = append(values, cloneOpenMausBotResourceGrant(value))
		}
	}
	return values, nil
}

func (s *openMausBotResourceGrantStoreStub) GetOpenMausBotResourceGrant(_ context.Context, ownerID, botID, hostID, workspaceID string) (OpenMausBotResourceGrant, error) {
	value, ok := s.grants[openMausBotResourceStoreKey(ownerID, botID, hostID, workspaceID)]
	if !ok {
		return OpenMausBotResourceGrant{}, domain.NewError(domain.CodeNotFound, "resource grant not found")
	}
	return cloneOpenMausBotResourceGrant(value), nil
}

func (s *openMausBotResourceGrantStoreStub) RecordOpenMausBotResourceOperationDenial(_ context.Context, denial OpenMausBotResourceOperationDenial) error {
	s.denials = append(s.denials, denial)
	return s.denialErr
}

func (s *openMausBotResourceGrantStoreStub) PutOpenMausBotResourceGrant(_ context.Context, input OpenMausBotResourceGrant, expectedVersion int64) (OpenMausBotResourceGrant, error) {
	s.putCalls++
	key := openMausBotResourceStoreKey(input.OwnerID, input.BotID, input.HostID, input.WorkspaceID)
	current, found := s.grants[key]
	if (!found && expectedVersion != 0) || (found && current.Version != expectedVersion) {
		return OpenMausBotResourceGrant{}, domain.NewError(domain.CodeConflict, "resource grant version changed")
	}
	if found {
		input.CreatedAt = current.CreatedAt
	} else {
		input.CreatedAt = time.Now().UTC()
	}
	input.Version = expectedVersion + 1
	input.UpdatedAt = time.Now().UTC()
	input.RevokedAt = nil
	s.grants[key] = cloneOpenMausBotResourceGrant(input)
	return cloneOpenMausBotResourceGrant(input), nil
}

func (s *openMausBotResourceGrantStoreStub) RevokeOpenMausBotResourceGrant(_ context.Context, ownerID, botID, hostID, workspaceID string, expectedVersion int64) (OpenMausBotResourceGrant, error) {
	key := openMausBotResourceStoreKey(ownerID, botID, hostID, workspaceID)
	current, found := s.grants[key]
	if !found || current.Version != expectedVersion || current.RevokedAt != nil {
		return OpenMausBotResourceGrant{}, domain.NewError(domain.CodeConflict, "resource grant version changed")
	}
	now := time.Now().UTC()
	current.Version++
	current.UpdatedAt = now
	current.RevokedAt = &now
	s.grants[key] = cloneOpenMausBotResourceGrant(current)
	return cloneOpenMausBotResourceGrant(current), nil
}

type openMausBotResourceDelegationAuthorizerStub struct {
	denied map[OpenMausBotResourcePermission]bool
	calls  []openMausBotResourceDelegationCall
}

type openMausBotResourceDelegationCall struct {
	OwnerID     string
	BotID       string
	HostID      string
	WorkspaceID string
	Permission  OpenMausBotResourcePermission
}

func (a *openMausBotResourceDelegationAuthorizerStub) AuthorizeOpenMausBotResourceDelegation(_ context.Context, ownerID, botID, hostID, workspaceID string, permission OpenMausBotResourcePermission) error {
	a.calls = append(a.calls, openMausBotResourceDelegationCall{
		OwnerID: ownerID, BotID: botID, HostID: hostID, WorkspaceID: workspaceID, Permission: permission,
	})
	if a.denied[permission] {
		return domain.NewError(domain.CodeForbidden, "delegation denied")
	}
	return nil
}

func newOpenMausBotResourceServiceForTest(t *testing.T) (*OpenMausBotResourceService, *openMausBotResourceGrantStoreStub, *openMausBotResourceDelegationAuthorizerStub) {
	t.Helper()
	bots := &openMausBotResourceBotStoreStub{bots: map[string]OpenMausBot{
		openMausBotResourceTestOwnerID + "\x00" + openMausBotResourceTestBotID: {
			ID: openMausBotResourceTestBotID, OwnerID: openMausBotResourceTestOwnerID, State: OpenMausBotActive,
		},
		openMausBotResourceTestOwnerID + "\x00" + openMausBotResourceTestOtherBotID: {
			ID: openMausBotResourceTestOtherBotID, OwnerID: openMausBotResourceTestOwnerID, State: OpenMausBotActive,
		},
	}}
	conversations := &openMausBotResourceConversationStoreStub{conversations: map[string]OpenMausBotConversation{
		openMausBotResourceStoreKey(openMausBotResourceTestOwnerID, openMausBotResourceTestBotID, openMausBotResourceTestConversationID, ""): {
			ID: openMausBotResourceTestConversationID, OwnerID: openMausBotResourceTestOwnerID,
			BotID: openMausBotResourceTestBotID, State: OpenMausBotConversationActive,
		},
		openMausBotResourceStoreKey(openMausBotResourceTestOwnerID, openMausBotResourceTestBotID, openMausBotResourceTestOtherConversationID, ""): {
			ID: openMausBotResourceTestOtherConversationID, OwnerID: openMausBotResourceTestOwnerID,
			BotID: openMausBotResourceTestBotID, State: OpenMausBotConversationActive,
		},
	}}
	store := newOpenMausBotResourceGrantStoreStub()
	authorizer := &openMausBotResourceDelegationAuthorizerStub{denied: make(map[OpenMausBotResourcePermission]bool)}
	capabilities, err := NewOpenMausBotResourceCapabilityService(&resourceCapabilityStoreStub{})
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewOpenMausBotResourceService(bots, conversations, store, authorizer, capabilities)
	if err != nil {
		t.Fatal(err)
	}
	return service, store, authorizer
}

func openMausBotResourceStoreKey(ownerID, botID, hostID, workspaceID string) string {
	return fmt.Sprintf("%s\x00%s\x00%s\x00%s", ownerID, botID, hostID, workspaceID)
}

func cloneOpenMausBotResourceGrant(value OpenMausBotResourceGrant) OpenMausBotResourceGrant {
	value.Permissions = append([]OpenMausBotResourcePermission(nil), value.Permissions...)
	if value.RevokedAt != nil {
		revokedAt := *value.RevokedAt
		value.RevokedAt = &revokedAt
	}
	return value
}

func openMausBotResourcePrincipal() identity.Principal {
	return openMausBotTestPrincipal(openMausBotResourceTestOwnerID)
}

func openMausBotResourcePutCommand(botID, hostID, workspaceID string, permissions ...OpenMausBotResourcePermission) PutOpenMausBotResourceGrantCommand {
	return PutOpenMausBotResourceGrantCommand{
		BotID: botID, HostID: hostID, WorkspaceID: workspaceID, Permissions: permissions,
	}
}

type openMausBotResourceTestOperation struct {
	ownerID     string
	botID       string
	hostID      string
	workspaceID string
	action      OpenMausBotResourcePermission
}

func openMausBotResourceOperation(ownerID, botID, hostID, workspaceID string, action OpenMausBotResourcePermission, _ int64) openMausBotResourceTestOperation {
	return openMausBotResourceTestOperation{ownerID: ownerID, botID: botID, hostID: hostID, workspaceID: workspaceID, action: action}
}

func authorizeOpenMausBotResourceTestOperation(t *testing.T, ctx context.Context, service *OpenMausBotResourceService,
	operation openMausBotResourceTestOperation) (OpenMausBotResourceGrant, error) {
	t.Helper()
	delivery := OpenMausBotMessageDelivery{OwnerID: operation.ownerID, BotID: operation.botID,
		ConversationID: openMausBotResourceTestConversationID, ClientMessageID: "resource-operation-test",
		State: OpenMausBotMessageSending, DispatchState: OpenMausBotMessageDispatchDirect}
	delivery.SendID = openMausBotMessageSendID(delivery.OwnerID, delivery.BotID, delivery.ConversationID, delivery.ClientMessageID)
	modelToken := OpenMausBotModelCapabilityPrefix + strings.Repeat("a", 43)
	token, err := service.capabilities.IssueForSend(ctx, delivery, modelToken, openMausBotResourceTestOtherBotID, "thread-resource-test")
	if err != nil {
		t.Fatal(err)
	}
	return service.AuthorizeOperation(ctx, token, OpenMausBotResourceOperation{
		HostID: operation.hostID, WorkspaceID: operation.workspaceID, Action: operation.action,
	})
}

func TestOpenMausBotResourceAuthorizationDefaultsToDenyWithoutGrant(t *testing.T) {
	service, store, authorizer := newOpenMausBotResourceServiceForTest(t)
	_, err := authorizeOpenMausBotResourceTestOperation(t, context.Background(), service, openMausBotResourceOperation(openMausBotResourceTestOwnerID,
		openMausBotResourceTestBotID, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID, OpenMausBotResourceRead, 1))
	if domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("missing grant error = %v, want forbidden", err)
	}
	if len(authorizer.calls) != 0 || len(store.grants) != 0 || len(store.denials) != 1 {
		t.Fatalf("missing grant reached delegated authorizer or missed its denial audit: calls=%d grants=%d denials=%d", len(authorizer.calls), len(store.grants), len(store.denials))
	}
	denial := store.denials[0]
	if denial.OwnerID != openMausBotResourceTestOwnerID || denial.BotID != openMausBotResourceTestBotID ||
		denial.HostID != openMausBotResourceTestHostID || denial.WorkspaceID != openMausBotResourceTestWorkspaceID ||
		denial.Permission != OpenMausBotResourceRead || denial.Reason != OpenMausBotResourceDenialGrantMissing {
		t.Fatalf("missing grant denial audit = %+v", denial)
	}
}

func TestOpenMausBotResourceDenialAuditFailureStillBlocksOperation(t *testing.T) {
	service, store, authorizer := newOpenMausBotResourceServiceForTest(t)
	store.denialErr = errors.New("audit unavailable")
	_, err := authorizeOpenMausBotResourceTestOperation(t, context.Background(), service, openMausBotResourceOperation(
		openMausBotResourceTestOwnerID, openMausBotResourceTestBotID, openMausBotResourceTestHostID,
		openMausBotResourceTestWorkspaceID, OpenMausBotResourceRead, 1))
	if domain.CodeOf(err) != domain.CodeInternal {
		t.Fatalf("authorization with failed denial audit = %v, want internal fail-closed error", err)
	}
	if len(authorizer.calls) != 0 || len(store.denials) != 1 {
		t.Fatalf("audit failure did not stop denied authorization: delegated calls=%d denial records=%d", len(authorizer.calls), len(store.denials))
	}
}

func TestOpenMausBotResourcePermissionsMatchOnlyTheirOwnAction(t *testing.T) {
	permissions := []OpenMausBotResourcePermission{
		OpenMausBotResourceRead, OpenMausBotResourceWrite, OpenMausBotResourceTerminal, OpenMausBotResourceUI,
	}
	for _, granted := range permissions {
		t.Run(string(granted), func(t *testing.T) {
			service, _, _ := newOpenMausBotResourceServiceForTest(t)
			grant, err := service.Put(context.Background(), openMausBotResourcePrincipal(),
				openMausBotResourcePutCommand(openMausBotResourceTestBotID, openMausBotResourceTestHostID,
					openMausBotResourceTestWorkspaceID, granted))
			if err != nil {
				t.Fatal(err)
			}
			for _, action := range permissions {
				_, err := authorizeOpenMausBotResourceTestOperation(t, context.Background(), service, openMausBotResourceOperation(openMausBotResourceTestOwnerID,
					openMausBotResourceTestBotID, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID, action, grant.Version))
				if action == granted && err != nil {
					t.Fatalf("matching action %q denied: %v", action, err)
				}
				if action != granted && domain.CodeOf(err) != domain.CodeForbidden {
					t.Fatalf("action %q with only %q granted returned %v, want forbidden", action, granted, err)
				}
			}
		})
	}
}

func TestOpenMausBotResourceRejectsCrossBotAndResourceOperations(t *testing.T) {
	service, _, authorizer := newOpenMausBotResourceServiceForTest(t)
	grant, err := service.Put(context.Background(), openMausBotResourcePrincipal(),
		openMausBotResourcePutCommand(openMausBotResourceTestBotID, openMausBotResourceTestHostID,
			openMausBotResourceTestWorkspaceID, OpenMausBotResourceRead))
	if err != nil {
		t.Fatal(err)
	}
	operations := []openMausBotResourceTestOperation{
		openMausBotResourceOperation(openMausBotResourceTestOwnerID, openMausBotResourceTestOtherBotID,
			openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID, OpenMausBotResourceRead, grant.Version),
		openMausBotResourceOperation(openMausBotResourceTestOwnerID, openMausBotResourceTestBotID,
			openMausBotResourceTestOtherHostID, openMausBotResourceTestOtherWSID, OpenMausBotResourceRead, grant.Version),
		openMausBotResourceOperation(openMausBotResourceTestOtherOwnerID, openMausBotResourceTestBotID,
			openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID, OpenMausBotResourceRead, grant.Version),
	}
	for _, operation := range operations {
		if _, err := authorizeOpenMausBotResourceTestOperation(t, context.Background(), service, operation); err == nil {
			t.Fatalf("cross-scope operation was authorized: %+v", operation)
		}
	}
	if got := len(authorizer.calls); got != 1 {
		t.Fatalf("cross-scope operations reached delegated authorizer; calls=%d, want only initial grant call", got)
	}
}

func TestOpenMausBotResourceRejectsInvalidCapabilityBeforeResourceLookup(t *testing.T) {
	service, _, authorizer := newOpenMausBotResourceServiceForTest(t)
	_, err := service.AuthorizeOperation(context.Background(), "invalid", OpenMausBotResourceOperation{
		HostID: openMausBotResourceTestHostID, WorkspaceID: openMausBotResourceTestWorkspaceID, Action: OpenMausBotResourceRead,
	})
	if domain.CodeOf(err) != domain.CodeForbidden || len(authorizer.calls) != 0 {
		t.Fatalf("invalid capability authorization err=%v authorizer calls=%d", err, len(authorizer.calls))
	}
}

func TestOpenMausBotResourceUsesVersionCASAndRevocationDeniesImmediately(t *testing.T) {
	service, store, authorizer := newOpenMausBotResourceServiceForTest(t)
	principal := openMausBotResourcePrincipal()
	command := openMausBotResourcePutCommand(openMausBotResourceTestBotID, openMausBotResourceTestHostID,
		openMausBotResourceTestWorkspaceID, OpenMausBotResourceRead)
	grant, err := service.Put(context.Background(), principal, command)
	if err != nil || grant.Version != 1 {
		t.Fatalf("initial grant = %+v, err=%v", grant, err)
	}
	command.ExpectedVersion = 0
	command.Permissions = []OpenMausBotResourcePermission{OpenMausBotResourceWrite}
	if _, err := service.Put(context.Background(), principal, command); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("stale update error = %v, want conflict", err)
	}
	command.ExpectedVersion = grant.Version
	grant, err = service.Put(context.Background(), principal, command)
	if err != nil || grant.Version != 2 {
		t.Fatalf("versioned update = %+v, err=%v", grant, err)
	}
	if _, err := authorizeOpenMausBotResourceTestOperation(t, context.Background(), service, openMausBotResourceOperation(openMausBotResourceTestOwnerID,
		openMausBotResourceTestBotID, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID, OpenMausBotResourceRead, grant.Version)); domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("removed permission error = %v, want forbidden", err)
	}
	if _, err := authorizeOpenMausBotResourceTestOperation(t, context.Background(), service, openMausBotResourceOperation(openMausBotResourceTestOwnerID,
		openMausBotResourceTestBotID, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID, OpenMausBotResourceWrite, grant.Version)); err != nil {
		t.Fatalf("current write operation denied: %v", err)
	}
	authorizer.denied[OpenMausBotResourceWrite] = true // Losing delegated access must not prevent revocation.
	revoked, err := service.Revoke(context.Background(), principal, RevokeOpenMausBotResourceGrantCommand{
		BotID: openMausBotResourceTestBotID, HostID: openMausBotResourceTestHostID,
		WorkspaceID: openMausBotResourceTestWorkspaceID, ExpectedVersion: grant.Version - 1,
	})
	if domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("stale revocation error = %v, want conflict", err)
	}
	revoked, err = service.Revoke(context.Background(), principal, RevokeOpenMausBotResourceGrantCommand{
		BotID: openMausBotResourceTestBotID, HostID: openMausBotResourceTestHostID,
		WorkspaceID: openMausBotResourceTestWorkspaceID, ExpectedVersion: grant.Version,
	})
	if err != nil || revoked.Version != grant.Version+1 || revoked.RevokedAt == nil {
		t.Fatalf("revocation = %+v, err=%v", revoked, err)
	}
	if _, err := authorizeOpenMausBotResourceTestOperation(t, context.Background(), service, openMausBotResourceOperation(openMausBotResourceTestOwnerID,
		openMausBotResourceTestBotID, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID, OpenMausBotResourceWrite, revoked.Version)); domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("operation after revocation error = %v, want forbidden", err)
	}
	listed, err := service.List(context.Background(), principal, openMausBotResourceTestBotID)
	if err != nil || len(listed) != 1 || listed[0].RevokedAt == nil || listed[0].Version != revoked.Version {
		t.Fatalf("grant list after revocation = %+v, err=%v", listed, err)
	}
	renewed, err := service.Put(context.Background(), principal, PutOpenMausBotResourceGrantCommand{
		BotID: openMausBotResourceTestBotID, HostID: openMausBotResourceTestHostID,
		WorkspaceID: openMausBotResourceTestWorkspaceID, Permissions: []OpenMausBotResourcePermission{OpenMausBotResourceRead},
		ExpectedVersion: revoked.Version,
	})
	if err != nil || renewed.Version != revoked.Version+1 || renewed.RevokedAt != nil {
		t.Fatalf("regrant after revocation = %+v, err=%v", renewed, err)
	}
	if _, err := authorizeOpenMausBotResourceTestOperation(t, context.Background(), service, openMausBotResourceOperation(openMausBotResourceTestOwnerID,
		openMausBotResourceTestBotID, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID, OpenMausBotResourceRead, renewed.Version)); err != nil {
		t.Fatalf("read operation after regrant denied: %v", err)
	}
	if store.putCalls != 4 || store.listCalls != 1 {
		t.Fatalf("grant store calls = put %d, list %d", store.putCalls, store.listCalls)
	}
}

func TestOpenMausBotResourceRequiresDelegatedPermissionAndActiveBot(t *testing.T) {
	service, store, authorizer := newOpenMausBotResourceServiceForTest(t)
	principal := openMausBotResourcePrincipal()
	command := openMausBotResourcePutCommand(openMausBotResourceTestBotID, openMausBotResourceTestHostID,
		openMausBotResourceTestWorkspaceID, OpenMausBotResourceRead)
	authorizer.denied[OpenMausBotResourceRead] = true
	if _, err := service.Put(context.Background(), principal, command); domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("delegation denial = %v, want forbidden", err)
	}
	if store.putCalls != 0 {
		t.Fatalf("denied delegation persisted a grant: put calls=%d", store.putCalls)
	}
	if _, err := service.Put(context.Background(), openMausBotTestPrincipal(openMausBotResourceTestOtherOwnerID), command); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("foreign owner grant error = %v, want not found", err)
	}
	service.bots.(*openMausBotResourceBotStoreStub).bots[openMausBotResourceTestOwnerID+"\x00"+
		openMausBotResourceTestBotID] = OpenMausBot{ID: openMausBotResourceTestBotID,
		OwnerID: openMausBotResourceTestOwnerID, State: OpenMausBotDeleting}
	if _, err := service.Put(context.Background(), principal, command); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("inactive Bot grant error = %v, want conflict", err)
	}
}

func TestOpenMausBotResourceGrantRequiresExplicitUniquePermissions(t *testing.T) {
	service, store, _ := newOpenMausBotResourceServiceForTest(t)
	principal := openMausBotResourcePrincipal()
	for _, permissions := range [][]OpenMausBotResourcePermission{
		{}, {"unknown"}, {OpenMausBotResourceRead, OpenMausBotResourceRead},
	} {
		if _, err := service.Put(context.Background(), principal, openMausBotResourcePutCommand(openMausBotResourceTestBotID,
			openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID, permissions...)); domain.CodeOf(err) != domain.CodeInvalidArgument {
			t.Fatalf("invalid permissions %v error = %v", permissions, err)
		}
	}
	if store.putCalls != 0 {
		t.Fatalf("invalid permissions reached store: put calls=%d", store.putCalls)
	}
}

func TestOpenMausBotResourceRejectsUnexpectedGrantStoreScope(t *testing.T) {
	service, store, _ := newOpenMausBotResourceServiceForTest(t)
	store.grants[openMausBotResourceStoreKey(openMausBotResourceTestOwnerID, openMausBotResourceTestBotID,
		openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID)] = OpenMausBotResourceGrant{
		OwnerID: openMausBotResourceTestOtherOwnerID, BotID: openMausBotResourceTestBotID,
		HostID: openMausBotResourceTestHostID, WorkspaceID: openMausBotResourceTestWorkspaceID,
		Permissions: []OpenMausBotResourcePermission{OpenMausBotResourceRead}, Version: 1,
	}
	if _, err := authorizeOpenMausBotResourceTestOperation(t, context.Background(), service, openMausBotResourceOperation(openMausBotResourceTestOwnerID,
		openMausBotResourceTestBotID, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID, OpenMausBotResourceRead, 1)); domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("unexpected stored scope error = %v, want forbidden", err)
	}
}

func TestOpenMausBotResourceErrorsDoNotIncludeOperationContent(t *testing.T) {
	service, _, _ := newOpenMausBotResourceServiceForTest(t)
	_, err := authorizeOpenMausBotResourceTestOperation(t, context.Background(), service, openMausBotResourceOperation(openMausBotResourceTestOwnerID,
		openMausBotResourceTestBotID, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID, OpenMausBotResourceRead, 1))
	if err == nil {
		t.Fatal("missing grant should be denied")
	}
	if got := err.Error(); got != "openmausbot resource action is not authorized" {
		t.Fatalf("denial exposed unexpected details: %q", got)
	}
}

func TestOpenMausBotResourceListIsStableAndRejectsInvalidTimestamps(t *testing.T) {
	service, store, _ := newOpenMausBotResourceServiceForTest(t)
	principal := openMausBotResourcePrincipal()
	for _, hostID := range []string{openMausBotResourceTestOtherHostID, openMausBotResourceTestHostID} {
		if _, err := service.Put(context.Background(), principal, openMausBotResourcePutCommand(openMausBotResourceTestBotID,
			hostID, openMausBotResourceTestWorkspaceID, OpenMausBotResourceRead)); err != nil {
			t.Fatal(err)
		}
	}
	values, err := service.List(context.Background(), principal, openMausBotResourceTestBotID)
	if err != nil || len(values) != 2 || values[0].HostID >= values[1].HostID {
		t.Fatalf("grant list is not stable-sorted: values=%+v err=%v", values, err)
	}
	key := openMausBotResourceStoreKey(openMausBotResourceTestOwnerID, openMausBotResourceTestBotID,
		openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID)
	value := store.grants[key]
	value.UpdatedAt = time.Time{}
	store.grants[key] = value
	if _, err := service.List(context.Background(), principal, openMausBotResourceTestBotID); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("invalid grant timestamp error = %v, want conflict", err)
	}
}
