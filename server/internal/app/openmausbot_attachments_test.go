package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"morde/server/internal/domain"
)

func TestOpenMausBotAttachmentReadGuards(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, content string
		want          domain.ErrorCode
	}{
		{"success", "synthetic\n", ""}, {"other", "synthetic", domain.CodeNotFound},
		{"revision", "synthetic", domain.CodeConflict}, {"binding", "synthetic", domain.CodeConflict},
		{"traversal", "synthetic", domain.CodeInvalidArgument}, {"secret", "synthetic", domain.CodeInvalidArgument},
		{"binary", "a\x00b", domain.CodeInvalidArgument}, {"oversized", strings.Repeat("x", openMausBotResourceFileReadMaxBytes+1), domain.CodeRequestTooLarge},
		{"revoked", "synthetic", domain.CodeForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader, workspace, _, resources, _ := newOpenMausBotResourceToolExecutionFixture(t, tc.content)
			service := &OpenMausBotService{}
			service.SetAttachmentReader(reader)
			principal := openMausBotResourcePrincipal()
			q := OpenMausBotWorkspaceFilesQuery{BotID: openMausBotResourceTestBotID, ConversationID: openMausBotResourceTestConversationID, HostID: openMausBotResourceTestHostID, WorkspaceID: openMausBotResourceTestWorkspaceID}
			page, err := service.ReadConversationWorkspaceFiles(ctx, principal, q)
			if err != nil || len(page.Items) != 1 || page.Preview != nil || workspace.readPath != "" {
				t.Fatalf("list: %v", err)
			}
			q.File = &page.Items[0]
			switch tc.name {
			case "other":
				principal.UserID = openMausBotResourceTestOtherOwnerID
			case "revision":
				q.File.Revision++
			case "traversal":
				q.File.Path = "../notes.md"
			case "secret":
				q.File.Path = ".env"
			case "binding":
				workspace.onRead = func() { workspace.snapshot.BindingVersion++ }
			case "revoked":
				workspace.onRead = func() {
					if _, err := resources.Revoke(ctx, principal, RevokeOpenMausBotResourceGrantCommand{BotID: q.BotID, HostID: q.HostID, WorkspaceID: q.WorkspaceID, ExpectedVersion: 1}); err != nil {
						t.Fatal(err)
					}
				}
			}
			result, err := service.ReadConversationWorkspaceFiles(ctx, principal, q)
			if tc.want == "" {
				if err != nil || result.Preview == nil || *result.Preview != tc.content {
					t.Fatalf("preview: %v", err)
				}
			} else if err == nil || domain.CodeOf(err) != tc.want || result.Preview != nil || len(result.Items) != 0 {
				t.Fatalf("expected %s, got %v", tc.want, err)
			}
		})
	}
}

func TestOpenMausBotAttachmentMessageRoundTrip(t *testing.T) {
	ctx := context.Background()
	store := newOpenMausBotMessageStoreStub()
	runtime := newOpenMausBotMessageRuntimeStub()
	caps, err := NewOpenMausBotResourceCapabilityService(newOpenMausBotResourceCapabilityStoreStub())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := NewOpenMausBotServiceWithCapabilities(store, runtime, newOpenMausBotCapabilityServiceForTest(t), caps)
	if err != nil {
		t.Fatal(err)
	}
	principal := openMausBotResourcePrincipal()
	bot, _, err := svc.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Reader", IdempotencyKey: "attachment-bot-1"})
	if err != nil {
		t.Fatal(err)
	}
	chat, _, err := svc.CreateConversation(ctx, principal, CreateOpenMausBotConversationCommand{BotID: bot.ID, Title: "Notes", IdempotencyKey: "attachment-conversation-1"})
	if err != nil {
		t.Fatal(err)
	}
	const content = "synthetic-preview-private"
	reader, _, _, resources, _ := newOpenMausBotResourceToolExecutionFixture(t, content)
	resources.bots = store
	resources.conversations = store
	svc.SetAttachmentReader(reader)
	q := OpenMausBotWorkspaceFilesQuery{BotID: bot.ID, ConversationID: chat.ID, HostID: openMausBotResourceTestHostID, WorkspaceID: openMausBotResourceTestWorkspaceID}
	if _, err := resources.Put(ctx, principal, openMausBotResourcePutCommand(bot.ID, q.HostID, q.WorkspaceID, OpenMausBotResourceRead)); err != nil {
		t.Fatal(err)
	}
	list, err := svc.ReadConversationWorkspaceFiles(ctx, principal, q)
	if err != nil || len(list.Items) != 1 {
		t.Fatalf("list: %v", err)
	}
	cmd := SendOpenMausBotMessageCommand{BotID: bot.ID, ConversationID: chat.ID, Text: "check this", ClientMessageID: "file-msg-0001", IdempotencyKey: "file-send-0001", WorkspaceFile: &list.Items[0]}
	for i := range 2 {
		result, replay, err := svc.SendConversationMessage(ctx, principal, cmd)
		if err != nil || replay != (i == 1) || result.State != OpenMausBotMessageAccepted {
			t.Fatalf("send: %v", err)
		}
	}
	if runtime.sendCalls != 1 || len(runtime.messages) != 1 || strings.Contains(string(runtime.messages[0].Payload), content) || !strings.Contains(string(runtime.messages[0].Payload), "docs/notes.md") {
		t.Fatal("incorrect upstream reference")
	}
	page, err := svc.ListConversationMessages(ctx, principal, bot.ID, chat.ID, "", 100)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("messages: %v", err)
	}
	var item struct {
		Text string                            `json:"text"`
		File OpenMausBotWorkspaceFileReference `json:"workspace_file"`
	}
	if json.Unmarshal(page.Items[0], &item) != nil || item.Text != cmd.Text || item.File != *cmd.WorkspaceFile {
		t.Fatal("file did not round trip")
	}
}

func (s *openMausBotResourceOperationStoreStub) ReadOpenMausBotResourceMessage(context.Context, OpenMausBotResourceCapability) (string, error) {
	return "synthetic text message", nil
}

type pinnedFileOperationStore struct {
	*openMausBotResourceOperationStoreStub
	message string
}

func (s *pinnedFileOperationStore) ReadOpenMausBotResourceMessage(context.Context, OpenMausBotResourceCapability) (string, error) {
	return s.message, nil
}

func TestOpenMausBotAttachmentBoundToToolRead(t *testing.T) {
	ctx := context.Background()
	const content = "synthetic exact file"
	for _, scenario := range []string{"unchanged", "new revision", "different digest", "another path", "different tool", "missing delivery"} {
		t.Run(scenario, func(t *testing.T) {
			executor, reader, operations, _, token := newOpenMausBotResourceToolExecutionFixture(t, content)
			q := OpenMausBotWorkspaceFilesQuery{BotID: openMausBotResourceTestBotID, ConversationID: openMausBotResourceTestConversationID, HostID: openMausBotResourceTestHostID, WorkspaceID: openMausBotResourceTestWorkspaceID}
			page, err := executor.readConversationFiles(ctx, openMausBotResourceTestOwnerID, q)
			if err != nil || len(page.Items) != 1 {
				t.Fatalf("file list: %v", err)
			}
			selected := page.Items[0]
			if scenario == "different digest" {
				selected.SHA256 = strings.Repeat("1", 64)
			}
			message, err := encodeOpenMausBotFile("read this file", selected)
			if err != nil {
				t.Fatal(err)
			}
			tool := runtimeToolFileRead
			args := `{"path":"docs/notes.md"}`
			switch scenario {
			case "new revision":
				reader.snapshot.Revision++
			case "another path":
				args = `{"path":"docs/other.md"}`
			case "different tool":
				tool = runtimeToolFileList
				args = `{"path":"."}`
			case "missing delivery":
				message = ""
			}
			executor.operations = &pinnedFileOperationStore{openMausBotResourceOperationStoreStub: operations, message: message}
			data, err := executor.Execute(ctx, token, "call_12345678", openMausBotResourceToolName(tool, q.HostID, q.WorkspaceID), json.RawMessage(args))
			if scenario == "unchanged" {
				if err != nil || data != content {
					t.Fatalf("read failed: %v", err)
				}
			} else if err == nil || data != "" || reader.readPath != "" || operations.begin != 0 {
				t.Fatalf("unexpected file read: %v", err)
			}
		})
	}
}
