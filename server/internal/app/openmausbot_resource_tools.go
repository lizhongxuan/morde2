package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"morde/server/internal/domain"
)

const (
	openMausBotResourceToolPrefix      = "morde__"
	openMausBotResourceToolNameMax     = 64
	openMausBotResourceToolListMaxSize = 64
)

type OpenMausBotResourceToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

func (s *OpenMausBotResourceService) ListToolsForCapability(ctx context.Context, token string) ([]OpenMausBotResourceToolDefinition, error) {
	if s == nil || s.capabilities == nil || ctx == nil {
		return nil, domain.NewError(domain.CodeHostNotReady, "OpenMausBot resource tools are unavailable")
	}
	capability, err := s.capabilities.Verify(ctx, token)
	if err != nil || capability.Scope != OpenMausBotResourceCapabilityScope {
		return nil, domain.NewError(domain.CodeForbidden, "OpenMausBot resource action is not authorized")
	}
	if err := s.requireActiveBot(ctx, capability.OwnerID, capability.BotID); err != nil {
		return nil, err
	}
	conversation, err := s.conversations.GetOpenMausBotConversation(ctx, capability.OwnerID, capability.BotID, capability.ConversationID)
	if err != nil {
		return nil, err
	}
	if conversation.OwnerID != capability.OwnerID || conversation.BotID != capability.BotID ||
		conversation.ID != capability.ConversationID || conversation.State != OpenMausBotConversationActive {
		return nil, domain.NewError(domain.CodeForbidden, "OpenMausBot resource action is not authorized")
	}
	grants, err := s.store.ListOpenMausBotResourceGrants(ctx, capability.OwnerID, capability.BotID)
	if err != nil {
		return nil, err
	}
	definitions := make([]OpenMausBotResourceToolDefinition, 0)
	seen := make(map[string]struct{})
	for _, grant := range grants {
		if !validOpenMausBotResourceGrant(grant) || grant.OwnerID != capability.OwnerID || grant.BotID != capability.BotID {
			return nil, domain.NewError(domain.CodeConflict, "OpenMausBot resource grant store returned an invalid grant")
		}
		if grant.RevokedAt != nil {
			continue
		}
		for _, mapping := range openMausBotResourceToolMappings() {
			permission, allowed := openMausBotPermissionForTool(mapping.name)
			if !allowed || !hasOpenMausBotResourcePermission(grant.Permissions, permission) {
				continue
			}
			if err := s.authorizer.AuthorizeOpenMausBotResourceDelegation(ctx, capability.OwnerID, capability.BotID,
				grant.HostID, grant.WorkspaceID, permission); err != nil {
				if domain.CodeOf(err) == domain.CodeForbidden || domain.CodeOf(err) == domain.CodeNotFound {
					continue
				}
				return nil, err
			}
			name := openMausBotResourceToolName(mapping.name, grant.HostID, grant.WorkspaceID)
			if !validOpenMausBotResourceToolName(name) {
				return nil, domain.NewError(domain.CodeConflict, "OpenMausBot resource tool identity is invalid")
			}
			if _, exists := seen[name]; exists {
				return nil, domain.NewError(domain.CodeConflict, "OpenMausBot resource tool catalog contains duplicates")
			}
			seen[name] = struct{}{}
			parameters, err := openMausBotResourceToolParameters(mapping)
			if err != nil {
				return nil, err
			}
			definitions = append(definitions, OpenMausBotResourceToolDefinition{
				Name: name, Description: fmt.Sprintf("%s (authorized Host %s, Workspace %s)", mapping.description, grant.HostID, grant.WorkspaceID),
				Parameters: parameters,
			})
			if len(definitions) > openMausBotResourceToolListMaxSize {
				return nil, domain.NewError(domain.CodeConflict, "too many OpenMausBot resource tools are selected for one turn")
			}
		}
	}
	sort.Slice(definitions, func(i, j int) bool { return definitions[i].Name < definitions[j].Name })
	return definitions, nil
}

func openMausBotResourceToolMappings() []runtimeToolMapping {
	result := make([]runtimeToolMapping, 0, len(runtimeToolMappings))
	for _, mapping := range runtimeToolMappings {
		// The resource broker currently supports immutable Workspace reads only.
		// Keep side-effecting and Host-interactive tools out of the model catalog
		// until their Host admission and revoke/drain protocols are implemented.
		if openMausBotResourceReadTool(mapping.name) && !mapping.internal {
			result = append(result, mapping)
		}
	}
	return result
}

func openMausBotResourceReadTool(name string) bool {
	return name == runtimeToolFileRead || name == runtimeToolFileList || name == runtimeToolFileFind
}

func openMausBotPermissionForTool(name string) (OpenMausBotResourcePermission, bool) {
	switch name {
	case runtimeToolFileRead, runtimeToolFileList, runtimeToolFileFind:
		return OpenMausBotResourceRead, true
	case runtimeToolFileWrite:
		return OpenMausBotResourceWrite, true
	case runtimeToolShellExec:
		return OpenMausBotResourceTerminal, true
	case runtimeToolDesktopScreenshot, runtimeToolWindowList, runtimeToolWindowActivate,
		runtimeToolDesktopClick, runtimeToolDesktopType, runtimeToolDesktopPressKey:
		return OpenMausBotResourceUI, true
	default:
		return "", false
	}
}

func openMausBotResourceToolName(toolName, hostID, workspaceID string) string {
	name := strings.NewReplacer(".", "_").Replace(toolName)
	return openMausBotResourceToolPrefix + name + "__" + hostID + "__" + workspaceID
}

func parseOpenMausBotResourceToolName(value string) (runtimeToolMapping, string, string, bool) {
	if !validOpenMausBotResourceToolName(value) {
		return runtimeToolMapping{}, "", "", false
	}
	for _, mapping := range openMausBotResourceToolMappings() {
		prefix := openMausBotResourceToolPrefix + strings.NewReplacer(".", "_").Replace(mapping.name) + "__"
		if !strings.HasPrefix(value, prefix) {
			continue
		}
		target := strings.Split(strings.TrimPrefix(value, prefix), "__")
		if len(target) != 2 || !domain.ValidHostID(target[0]) || !domain.ValidWorkspaceID(target[1]) {
			return runtimeToolMapping{}, "", "", false
		}
		return mapping, target[0], target[1], true
	}
	return runtimeToolMapping{}, "", "", false
}

func validOpenMausBotResourceToolName(value string) bool {
	if len(value) == 0 || len(value) > openMausBotResourceToolNameMax || !strings.HasPrefix(value, openMausBotResourceToolPrefix) {
		return false
	}
	for _, char := range value {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') || char == '_' || char == '-' {
			continue
		}
		return false
	}
	return true
}

func openMausBotResourceToolParameters(mapping runtimeToolMapping) (json.RawMessage, error) {
	var schema map[string]json.RawMessage
	if err := json.Unmarshal(mapping.parameters, &schema); err != nil {
		return nil, fmt.Errorf("decode Host runtime tool schema: %w", err)
	}
	var properties map[string]json.RawMessage
	if err := json.Unmarshal(schema["properties"], &properties); err != nil {
		return nil, fmt.Errorf("decode Host runtime tool properties: %w", err)
	}
	delete(properties, "workspace_id")
	encodedProperties, err := json.Marshal(properties)
	if err != nil {
		return nil, fmt.Errorf("encode OpenMausBot resource tool properties: %w", err)
	}
	schema["properties"] = encodedProperties
	if rawRequired, ok := schema["required"]; ok {
		var required []string
		if err := json.Unmarshal(rawRequired, &required); err != nil {
			return nil, fmt.Errorf("decode Host runtime tool required fields: %w", err)
		}
		filtered := required[:0]
		for _, field := range required {
			if field != "workspace_id" {
				filtered = append(filtered, field)
			}
		}
		if len(filtered) == 0 {
			delete(schema, "required")
		} else {
			encodedRequired, err := json.Marshal(filtered)
			if err != nil {
				return nil, fmt.Errorf("encode OpenMausBot resource tool required fields: %w", err)
			}
			schema["required"] = encodedRequired
		}
	}
	result, err := json.Marshal(schema)
	if err != nil {
		return nil, fmt.Errorf("encode OpenMausBot resource tool schema: %w", err)
	}
	return result, nil
}
