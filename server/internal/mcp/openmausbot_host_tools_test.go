package mcp

import (
	"context"
	"testing"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

func TestOpenMausBotWorkspaceToolsFailClosedWithoutTaskContext(t *testing.T) {
	for _, capability := range []string{"file.read", "file.write", "file.list", "file.find", "shell.exec"} {
		t.Run(capability, func(t *testing.T) {
			executor := &runtimeComputerToolsStub{}
			service := &service{deps: Deps{RuntimeTools: executor}}
			spec := toolSpec{
				name:    capability,
				runtime: &app.RuntimeComputerToolDefinition{Capability: capability},
			}
			_, _, err := service.hostTool(context.Background(), identity.Principal{UserID: "u1234567"}, "mcp-session-123", spec, map[string]any{
				"host_id": "h1234567", "idempotency_key": "call-00000001",
			})
			if domain.CodeOf(err) != domain.CodeUnsupported {
				t.Fatalf("workspace-scoped tool error = %v, want unsupported", err)
			}
			if executor.tool != "" {
				t.Fatalf("workspace-scoped tool reached runtime executor: %q", executor.tool)
			}
		})
	}
}
