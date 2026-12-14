package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"morde/server/internal/domain"
	"morde/server/internal/domain/task"
	"morde/server/internal/domain/workspace"
)

type openMausBotResourceToolFenceStub struct{ fence AgentHostFence }

func (s openMausBotResourceToolFenceStub) ReadTaskFence(context.Context, string, string) (AgentHostFence, error) {
	return s.fence, nil
}

type openMausBotResourceWorkspaceReaderStub struct {
	snapshot OpenMausBotResourceWorkspaceSnapshot
	files    map[string][]byte
	ownerID  string
	readPath string
	onRead   func()
}

func (s *openMausBotResourceWorkspaceReaderStub) ReadOpenMausBotResourceWorkspaceSnapshot(context.Context, string, string, string) (OpenMausBotResourceWorkspaceSnapshot, error) {
	return s.snapshot, nil
}

func (s *openMausBotResourceWorkspaceReaderStub) ReadOpenMausBotResourceWorkspaceHead(context.Context, string, string, string) (int64, int64, error) {
	return s.snapshot.BindingVersion, s.snapshot.Revision, nil
}

func (s *openMausBotResourceWorkspaceReaderStub) ReadOpenMausBotResourceWorkspaceFile(_ context.Context, ownerID, _, _ string,
	_ int64, filePath string, maxBytes int64) (workspace.File, []byte, error) {
	s.ownerID, s.readPath = ownerID, filePath
	if s.onRead != nil {
		s.onRead()
	}
	file, ok := resourceWorkspaceFile(s.snapshot.Files, filePath)
	content, contentOK := s.files[filePath]
	if !ok || !contentOK || int64(len(content)) > maxBytes {
		return workspace.File{}, nil, domain.NewError(domain.CodeNotFound, "file not found")
	}
	return file, append([]byte(nil), content...), nil
}

type openMausBotResourceOperationStoreStub struct {
	record   OpenMausBotResourceOperationRecord
	metadata json.RawMessage
	begin    int
	settle   int
}

func (s *openMausBotResourceOperationStoreStub) BeginOpenMausBotResourceOperation(_ context.Context, value BeginOpenMausBotResourceOperation) (OpenMausBotResourceOperationRecord, bool, error) {
	s.begin++
	if s.record.Key.ToolCallID != "" {
		if s.record.Key != value.Key {
			return OpenMausBotResourceOperationRecord{}, false, domain.NewError(domain.CodeConflict, "different key")
		}
		return s.record, false, nil
	}
	s.record = OpenMausBotResourceOperationRecord{
		Key: value.Key, ExecutionSessionID: "123e4567-e89b-12d3-a456-426614174000",
		OperationID: "123e4567-e89b-12d3-a456-426614174001", RuntimeOperationID: value.NewOperationID, RuntimeTaskID: value.NewRuntimeTaskID,
		BotID: value.BotID, ConversationID: value.ConversationID, SendID: value.SendID,
		HostID: value.HostID, WorkspaceID: value.WorkspaceID, GrantVersion: value.ExpectedGrantVersion,
		Action: value.Action, Operation: value.Operation, Fence: value.Fence,
		WorkspaceBindingVersion: value.WorkspaceBindingVersion, InputRevision: value.InputRevision,
		WorkspaceCheckpointRevision:       value.WorkspaceCheckpointRevision,
		ManifestSHA256:                    append([]byte(nil), value.ManifestSHA256...),
		WorkspaceCheckpointManifestSHA256: append([]byte(nil), value.WorkspaceCheckpointManifestSHA256...),
		LeaseVersion:                      1, LeaseExpiresAt: time.Now().Add(value.LeaseDuration), Status: task.OperationPrepared,
	}
	return s.record, true, nil
}

func (s *openMausBotResourceOperationStoreStub) MarkOpenMausBotResourceOperationDispatched(_ context.Context, key OpenMausBotResourceOperationKey, _ int64, fence AgentHostFence) (OpenMausBotResourceOperationRecord, error) {
	if s.record.Key != key || s.record.Fence != fence || s.record.Status != task.OperationPrepared {
		return OpenMausBotResourceOperationRecord{}, domain.NewError(domain.CodeConflict, "operation changed")
	}
	s.record.Status = task.OperationDispatched
	return s.record, nil
}

func (s *openMausBotResourceOperationStoreStub) RenewOpenMausBotResourceOperationLease(context.Context, OpenMausBotResourceOperationKey, int64, int64, AgentHostFence, time.Duration) (OpenMausBotResourceOperationRecord, error) {
	return OpenMausBotResourceOperationRecord{}, domain.NewError(domain.CodeConflict, "not used")
}

func (s *openMausBotResourceOperationStoreStub) SettleOpenMausBotResourceOperation(_ context.Context, key OpenMausBotResourceOperationKey, _ int64, status task.OperationStatus, metadata json.RawMessage) (OpenMausBotResourceOperationRecord, error) {
	if s.record.Key != key || s.record.Status != task.OperationDispatched {
		return OpenMausBotResourceOperationRecord{}, domain.NewError(domain.CodeConflict, "operation changed")
	}
	s.record.Status = status
	s.metadata = append(json.RawMessage(nil), metadata...)
	s.settle++
	return s.record, nil
}

func (s *openMausBotResourceOperationStoreStub) GetOpenMausBotResourceOperation(context.Context, OpenMausBotResourceOperationKey) (OpenMausBotResourceOperationRecord, error) {
	return s.record, nil
}

func (s *openMausBotResourceOperationStoreStub) ListActiveOpenMausBotResourceOperations(context.Context, string, string, AgentHostFence) ([]OpenMausBotResourceOperationRecord, error) {
	return nil, nil
}

func (s *openMausBotResourceOperationStoreStub) AdvanceOpenMausBotResourceWorkspaceCheckpoint(context.Context, OpenMausBotResourceOperationKey, string, string, int64, int64, AgentHostFence, int64, int64, []byte) (OpenMausBotResourceOperationRecord, error) {
	return OpenMausBotResourceOperationRecord{}, domain.NewError(domain.CodeConflict, "not used")
}

func newOpenMausBotResourceToolExecutionFixture(t *testing.T, content string) (*OpenMausBotResourceToolExecutionService,
	*openMausBotResourceWorkspaceReaderStub, *openMausBotResourceOperationStoreStub, *OpenMausBotResourceService, string) {
	t.Helper()
	resources, _, _ := newOpenMausBotResourceServiceForTest(t)
	if _, err := resources.Put(context.Background(), openMausBotResourcePrincipal(), openMausBotResourcePutCommand(
		openMausBotResourceTestBotID, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID, OpenMausBotResourceRead)); err != nil {
		t.Fatal(err)
	}
	token := openMausBotResourceToolTestToken(t, resources, openMausBotResourceTestBotID)
	contentDigest := sha256.Sum256([]byte(content))
	file := workspace.File{Kind: workspace.FileKindRegular, Path: "docs/notes.md", SizeBytes: int64(len(content)),
		SHA256: hex.EncodeToString(contentDigest[:]), Mode: 0644, Chunks: []workspace.Chunk{}}
	if len(content) > 0 {
		chunkDigest := contentDigest
		file.Chunks = []workspace.Chunk{{SHA256: hex.EncodeToString(chunkDigest[:]), SizeBytes: int64(len(content))}}
	}
	snapshot := OpenMausBotResourceWorkspaceSnapshot{BindingVersion: 3, Revision: 12,
		ManifestSHA256: resourceTestBytesFilled(0xab, 32), Files: []workspace.File{file},
		Directories: []workspace.Directory{{Path: "docs"}},
	}
	workspaceReader := &openMausBotResourceWorkspaceReaderStub{snapshot: snapshot, files: map[string][]byte{"docs/notes.md": []byte(content)}}
	fence := AgentHostFence{RuntimeGeneration: 2, RuntimeInstanceID: "123e4567-e89b-12d3-a456-426614174000", ControlVersion: 4, AIAllowed: true}
	operations := &openMausBotResourceOperationStoreStub{}
	service, err := NewOpenMausBotResourceToolExecutionService(resources, openMausBotResourceToolFenceStub{fence}, workspaceReader, operations)
	if err != nil {
		t.Fatal(err)
	}
	return service, workspaceReader, operations, resources, token
}

func resourceTestBytesFilled(value byte, count int) []byte {
	result := make([]byte, count)
	for index := range result {
		result[index] = value
	}
	return result
}

func TestOpenMausBotResourceToolExecutionReadsBoundedWorkspaceContentAndStoresOnlyMetadata(t *testing.T) {
	service, workspaceReader, operations, _, token := newOpenMausBotResourceToolExecutionFixture(t, "one\ntwo\nthree\n")
	content, err := service.Execute(context.Background(), token, "call_12345678",
		openMausBotResourceToolName(runtimeToolFileRead, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID),
		json.RawMessage(`{"path":"docs/notes.md","start_line":2,"end_line":2}`))
	if err != nil || content != "two\n" {
		t.Fatalf("read content=%q err=%v", content, err)
	}
	if workspaceReader.ownerID != openMausBotResourceTestOwnerID || workspaceReader.readPath != "docs/notes.md" ||
		operations.begin != 1 || operations.settle != 1 || operations.record.Status != task.OperationSucceeded ||
		operations.record.InputRevision != 12 || operations.record.WorkspaceCheckpointRevision != 12 ||
		len(operations.record.ManifestSHA256) != 32 || strings.Contains(string(operations.metadata), "two") {
		t.Fatalf("unexpected execution record=%+v metadata=%s workspace=%+v", operations.record, operations.metadata, workspaceReader)
	}
	var stored struct {
		Kind  string `json:"kind"`
		Bytes int    `json:"bytes"`
	}
	if err := json.Unmarshal(operations.metadata, &stored); err != nil || stored.Kind != runtimeToolFileRead || stored.Bytes != len(content) {
		t.Fatalf("stored result metadata=%s decoded=%+v err=%v", operations.metadata, stored, err)
	}
}

func TestOpenMausBotResourceToolExecutionWithholdsReadWhenGrantIsRevokedMidOperation(t *testing.T) {
	service, workspaceReader, operations, resources, token := newOpenMausBotResourceToolExecutionFixture(t, "must not reach the model")
	var revokeErr error
	workspaceReader.onRead = func() {
		revoked, err := resources.Revoke(context.Background(), openMausBotResourcePrincipal(), RevokeOpenMausBotResourceGrantCommand{
			BotID: openMausBotResourceTestBotID, HostID: openMausBotResourceTestHostID,
			WorkspaceID: openMausBotResourceTestWorkspaceID, ExpectedVersion: 1,
		})
		if err == nil && (revoked.RevokedAt == nil || revoked.Version != 2) {
			err = domain.NewError(domain.CodeConflict, "resource grant revocation returned an invalid version")
		}
		revokeErr = err
	}

	content, err := service.Execute(context.Background(), token, "call_revoke_123",
		openMausBotResourceToolName(runtimeToolFileRead, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID),
		json.RawMessage(`{"path":"docs/notes.md"}`))
	if revokeErr != nil {
		t.Fatalf("revoke resource grant during read: %v", revokeErr)
	}
	if content != "" || domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("revoked read returned content=%q err=%v", content, err)
	}
	if operations.begin != 1 || operations.settle != 1 || operations.record.Status != task.OperationFailed {
		t.Fatalf("revoked read was not settled as failed: begins=%d settles=%d operation=%+v", operations.begin, operations.settle, operations.record)
	}
}

func TestOpenMausBotResourceToolExecutionRejectsCallerSelectedTargetsAndSensitivePaths(t *testing.T) {
	service, _, operations, _, token := newOpenMausBotResourceToolExecutionFixture(t, "secret")
	name := openMausBotResourceToolName(runtimeToolFileRead, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID)
	for _, arguments := range []string{
		`{"path":"docs/notes.md","project_id":"j7654321"}`,
		`{"path":"docs/notes.md","workspace_id":"w7654321"}`,
		`{"path":"docs/notes.md","host_id":"h7654321"}`,
		`{"path":".env"}`,
		`{"path":".ssh/id_ed25519"}`,
	} {
		if _, err := service.Execute(context.Background(), token, "call_12345678", name, json.RawMessage(arguments)); err == nil {
			t.Errorf("accepted unsafe arguments %s", arguments)
		}
	}
	writeName := openMausBotResourceToolName(runtimeToolFileWrite, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID)
	if _, err := service.Execute(context.Background(), token, "call_12345679", writeName, json.RawMessage(`{"path":"new.txt","content":"x"}`)); err == nil {
		t.Fatal("side-effecting file_write tool was executable")
	}
	if operations.begin != 0 || operations.settle != 0 {
		t.Fatalf("unsafe call reached operation ledger: begins=%d settles=%d", operations.begin, operations.settle)
	}
}

func TestOpenMausBotResourceToolDirectoryListingOmitsSensitivePathsAndBoundsResults(t *testing.T) {
	snapshot := OpenMausBotResourceWorkspaceSnapshot{
		Files: []workspace.File{
			{Path: ".env", SizeBytes: 8},
			{Path: ".ssh/id_ed25519", SizeBytes: 4},
			{Path: "readme.md", SizeBytes: 10},
			{Path: "src/main.go", SizeBytes: 20},
		},
		Directories: []workspace.Directory{{Path: "src"}, {Path: ".ssh"}},
	}
	entries, truncated := resourceWorkspaceDirectoryEntries(snapshot, ".")
	if truncated || len(entries) != 2 || entries[0].Name != "readme.md" || entries[1].Name != "src" {
		t.Fatalf("directory entries=%+v truncated=%t", entries, truncated)
	}
	entries, _ = resourceWorkspaceDirectoryEntries(snapshot, "src")
	if len(entries) != 1 || entries[0].Name != "main.go" {
		t.Fatalf("nested directory entries=%+v", entries)
	}
	for i := 0; i < openMausBotResourceDirectoryMaxItems+1; i++ {
		snapshot.Files = append(snapshot.Files, workspace.File{Path: "file" + strings.Repeat("a", i+1), SizeBytes: 0})
	}
	entries, truncated = resourceWorkspaceDirectoryEntries(snapshot, ".")
	if len(entries) != openMausBotResourceDirectoryMaxItems || !truncated {
		t.Fatalf("unbounded listing returned %d entries, truncated=%t", len(entries), truncated)
	}
}

func TestOpenMausBotResourceReadChecksDigestBeforeLineSelection(t *testing.T) {
	service, reader, operations, _, token := newOpenMausBotResourceToolExecutionFixture(t, "safe\nline-two")
	reader.files["docs/notes.md"] = []byte("safe\nreplaced")
	name := openMausBotResourceToolName(runtimeToolFileRead, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID)
	content, err := service.Execute(context.Background(), token, "call_digest", name,
		json.RawMessage(`{"path":"docs/notes.md","start_line":1,"end_line":1}`))
	if domain.CodeOf(err) != domain.CodeWorkspaceUnavailable || content != "" || operations.record.Status != task.OperationFailed {
		t.Fatalf("unverified read returned %d bytes, err=%v, status=%s", len(content), err, operations.record.Status)
	}
}

type mismatchedResourceReceipt struct {
	*openMausBotResourceOperationStoreStub
	changeDispatch bool
}

func (s mismatchedResourceReceipt) MarkOpenMausBotResourceOperationDispatched(ctx context.Context, key OpenMausBotResourceOperationKey, lease int64, fence AgentHostFence) (OpenMausBotResourceOperationRecord, error) {
	record, err := s.openMausBotResourceOperationStoreStub.MarkOpenMausBotResourceOperationDispatched(ctx, key, lease, fence)
	if s.changeDispatch {
		record.LeaseVersion++
	}
	return record, err
}

func (s mismatchedResourceReceipt) SettleOpenMausBotResourceOperation(ctx context.Context, key OpenMausBotResourceOperationKey, lease int64, status task.OperationStatus, metadata json.RawMessage) (OpenMausBotResourceOperationRecord, error) {
	record, err := s.openMausBotResourceOperationStoreStub.SettleOpenMausBotResourceOperation(ctx, key, lease, status, metadata)
	record.OperationID = "123e4567-e89b-12d3-a456-426614174002"
	return record, err
}

func TestOpenMausBotResourceReadChecksDispatchAndSettlementReceipts(t *testing.T) {
	for _, changeDispatch := range []bool{true, false} {
		service, reader, operations, _, token := newOpenMausBotResourceToolExecutionFixture(t, "synthetic")
		service.operations = mismatchedResourceReceipt{operations, changeDispatch}
		name := openMausBotResourceToolName(runtimeToolFileRead, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID)
		content, err := service.Execute(context.Background(), token, "call_receipt", name, json.RawMessage(`{"path":"docs/notes.md"}`))
		if domain.CodeOf(err) != domain.CodeConflict || content != "" || (reader.readPath == "") != changeDispatch {
			t.Fatalf("changeDispatch=%v returned %d bytes, err=%v, read=%v", changeDispatch, len(content), err, reader.readPath != "")
		}
	}
}

func TestOpenMausBotResourceReadRejectsHardlinksToSensitiveFiles(t *testing.T) {
	for _, protected := range []string{".env", "private/.env"} {
		service, reader, operations, _, token := newOpenMausBotResourceToolExecutionFixture(t, "synthetic")
		alias := reader.snapshot.Files[0]
		alias.Path = protected
		if protected < reader.snapshot.Files[0].Path {
			reader.snapshot.Files[0].HardlinkTo = protected
		} else {
			alias.HardlinkTo = reader.snapshot.Files[0].Path
		}
		reader.snapshot.Files = append(reader.snapshot.Files, alias)
		name := openMausBotResourceToolName(runtimeToolFileRead, openMausBotResourceTestHostID, openMausBotResourceTestWorkspaceID)
		content, err := service.Execute(context.Background(), token, "call_hardlink", name, json.RawMessage(`{"path":"docs/notes.md"}`))
		if err == nil || content != "" || reader.readPath != "" || operations.record.Status != task.OperationFailed {
			t.Fatalf("sensitive hardlink alias was read or not rejected: err=%v", err)
		}
	}
}
