package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"morde/server/internal/domain"
)

func openMausBotResourceToolTestToken(t *testing.T, service *OpenMausBotResourceService, botID string) string {
	t.Helper()
	delivery := OpenMausBotMessageDelivery{
		OwnerID: openMausBotResourceTestOwnerID, BotID: botID, ConversationID: openMausBotResourceTestConversationID,
		ClientMessageID: "resource-tool-list", State: OpenMausBotMessageSending, DispatchState: OpenMausBotMessageDispatchDirect,
	}
	delivery.SendID = openMausBotMessageSendID(delivery.OwnerID, delivery.BotID, delivery.ConversationID, delivery.ClientMessageID)
	modelToken := OpenMausBotModelCapabilityPrefix + strings.Repeat("a", 43)
	token, err := service.capabilities.IssueForSend(context.Background(), delivery, modelToken,
		openMausBotResourceTestOtherBotID, "thread-resource-test")
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestOpenMausBotResourceToolCatalogMatchesIndependentPermissions(t *testing.T) {
	cases := []struct {
		permission OpenMausBotResourcePermission
		wantTools  []string
	}{
		{OpenMausBotResourceRead, []string{runtimeToolFileFind, runtimeToolFileList, runtimeToolFileRead}},
		{OpenMausBotResourceWrite, nil},
		{OpenMausBotResourceTerminal, nil},
		{OpenMausBotResourceUI, nil},
	}
	for _, test := range cases {
		t.Run(string(test.permission), func(t *testing.T) {
			service, store, _ := newOpenMausBotResourceServiceForTest(t)
			_, err := service.Put(context.Background(), openMausBotResourcePrincipal(), openMausBotResourcePutCommand(
				openMausBotResourceTestBotID, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID, test.permission))
			if err != nil {
				t.Fatal(err)
			}
			tools, err := service.ListToolsForCapability(context.Background(), openMausBotResourceToolTestToken(t, service, openMausBotResourceTestBotID))
			if err != nil {
				t.Fatal(err)
			}
			if len(tools) != len(test.wantTools) {
				t.Fatalf("tools = %#v, want %d definitions", tools, len(test.wantTools))
			}
			got := make(map[string]bool, len(tools))
			for _, tool := range tools {
				mapping, hostID, workspaceID, ok := parseOpenMausBotResourceToolName(tool.Name)
				if !ok || hostID != openMausBotResourceTestHostID || workspaceID != openMausBotResourceTestWorkspaceID {
					t.Fatalf("tool is not bound to the granted Host/Workspace: %+v", tool)
				}
				if tool.Description == "" || !json.Valid(tool.Parameters) {
					t.Fatalf("invalid tool definition: %+v", tool)
				}
				if strings.Contains(string(tool.Parameters), "workspace_id") || strings.Contains(string(tool.Parameters), "host_id") {
					t.Fatalf("model can select the tool target: %s", tool.Parameters)
				}
				got[mapping.name] = true
			}
			for _, want := range test.wantTools {
				if !got[want] {
					t.Fatalf("missing %s tool in %#v", want, got)
				}
			}
			if test.permission != OpenMausBotResourceRead && len(tools) != 0 {
				t.Fatalf("unsupported side-effecting permission %q exposed tools: %#v", test.permission, tools)
			}
			if store.listCalls != 1 {
				t.Fatalf("grant list read %d times, want 1", store.listCalls)
			}
		})
	}
}

func TestOpenMausBotResourceSideEffectToolsStayClosedEvenWhenEveryPermissionIsGranted(t *testing.T) {
	executor, _, operations, resources, token := newOpenMausBotResourceToolExecutionFixture(t, "sensitive-placeholder")
	grant, err := resources.Put(context.Background(), openMausBotResourcePrincipal(), PutOpenMausBotResourceGrantCommand{
		BotID: openMausBotResourceTestBotID, HostID: openMausBotResourceTestHostID,
		WorkspaceID:     openMausBotResourceTestWorkspaceID,
		ExpectedVersion: 1,
		Permissions: []OpenMausBotResourcePermission{
			OpenMausBotResourceRead, OpenMausBotResourceWrite,
			OpenMausBotResourceTerminal, OpenMausBotResourceUI,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if grant.Version < 1 {
		t.Fatalf("all-permission grant version = %d", grant.Version)
	}

	definitions, err := resources.ListToolsForCapability(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	for _, definition := range definitions {
		mapping, _, _, ok := parseOpenMausBotResourceToolName(definition.Name)
		if !ok || !openMausBotResourceReadTool(mapping.name) {
			t.Fatalf("side-effect tool exposed despite all-permission grant: %+v", definition)
		}
	}

	var checked int
	for _, mapping := range runtimeToolMappings {
		permission, allowed := openMausBotPermissionForTool(mapping.name)
		if !allowed || permission == OpenMausBotResourceRead || mapping.internal {
			continue
		}
		checked++
		name := openMausBotResourceToolName(mapping.name, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID)
		callID := fmt.Sprintf("call_%08d", checked)
		if _, err := executor.Execute(context.Background(), token, callID, name, json.RawMessage(`{}`)); domain.CodeOf(err) != domain.CodeForbidden {
			t.Errorf("side-effect tool %q error = %v, want forbidden", mapping.name, err)
		}
	}
	if checked == 0 {
		t.Fatal("no side-effect tool mappings were checked")
	}
	if operations.begin != 0 || operations.settle != 0 {
		t.Fatalf("side-effect calls reached the resource ledger: begins=%d settles=%d", operations.begin, operations.settle)
	}
}

func TestOpenMausBotResourceToolCatalogFailsClosedForMissingRevokedOrDeniedGrant(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		service, _, _ := newOpenMausBotResourceServiceForTest(t)
		tools, err := service.ListToolsForCapability(context.Background(), openMausBotResourceToolTestToken(t, service, openMausBotResourceTestBotID))
		if err != nil || tools == nil || len(tools) != 0 {
			t.Fatalf("missing-grant tools=%#v err=%v", tools, err)
		}
	})
	t.Run("revoked", func(t *testing.T) {
		service, _, _ := newOpenMausBotResourceServiceForTest(t)
		grant, err := service.Put(context.Background(), openMausBotResourcePrincipal(), openMausBotResourcePutCommand(
			openMausBotResourceTestBotID, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID, OpenMausBotResourceRead))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.Revoke(context.Background(), openMausBotResourcePrincipal(), RevokeOpenMausBotResourceGrantCommand{
			BotID: openMausBotResourceTestBotID, HostID: grant.HostID, WorkspaceID: grant.WorkspaceID, ExpectedVersion: grant.Version,
		}); err != nil {
			t.Fatal(err)
		}
		tools, err := service.ListToolsForCapability(context.Background(), openMausBotResourceToolTestToken(t, service, openMausBotResourceTestBotID))
		if err != nil || len(tools) != 0 {
			t.Fatalf("revoked-grant tools=%#v err=%v", tools, err)
		}
	})
	t.Run("delegation denied", func(t *testing.T) {
		service, _, authorizer := newOpenMausBotResourceServiceForTest(t)
		if _, err := service.Put(context.Background(), openMausBotResourcePrincipal(), openMausBotResourcePutCommand(
			openMausBotResourceTestBotID, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID, OpenMausBotResourceRead)); err != nil {
			t.Fatal(err)
		}
		authorizer.denied[OpenMausBotResourceRead] = true
		tools, err := service.ListToolsForCapability(context.Background(), openMausBotResourceToolTestToken(t, service, openMausBotResourceTestBotID))
		if err != nil || len(tools) != 0 {
			t.Fatalf("denied-delegation tools=%#v err=%v", tools, err)
		}
	})
}

func TestOpenMausBotResourceToolCatalogRejectsUnboundedOrInvalidGrantData(t *testing.T) {
	service, store, _ := newOpenMausBotResourceServiceForTest(t)
	store.grants[openMausBotResourceStoreKey(openMausBotResourceTestOwnerID, openMausBotResourceTestBotID,
		openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID)] = OpenMausBotResourceGrant{
		OwnerID: openMausBotResourceTestOwnerID, BotID: openMausBotResourceTestBotID,
		HostID: openMausBotResourceTestHostID, WorkspaceID: openMausBotResourceTestWorkspaceID,
		Permissions: []OpenMausBotResourcePermission{OpenMausBotResourceRead, OpenMausBotResourceRead}, Version: 1,
		CreatedAt: time.Now().Add(-time.Minute), UpdatedAt: time.Now(),
	}
	_, err := service.ListToolsForCapability(context.Background(), openMausBotResourceToolTestToken(t, service, openMausBotResourceTestBotID))
	if domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("malformed grant catalog error=%v, want conflict", err)
	}

	for _, mapping := range openMausBotResourceToolMappings() {
		name := openMausBotResourceToolName(mapping.name, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID)
		parsed, hostID, workspaceID, ok := parseOpenMausBotResourceToolName(name)
		if !ok || parsed.name != mapping.name || hostID != openMausBotResourceTestHostID || workspaceID != openMausBotResourceTestWorkspaceID {
			t.Fatalf("resource tool roundtrip failed for %s: %q %q %q %t", mapping.name, name, hostID, workspaceID, ok)
		}
	}
	if _, _, _, ok := parseOpenMausBotResourceToolName(fmt.Sprintf("%sunknown__%s__%s", openMausBotResourceToolPrefix,
		openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID)); ok {
		t.Fatal("unknown tool name parsed successfully")
	}
}
