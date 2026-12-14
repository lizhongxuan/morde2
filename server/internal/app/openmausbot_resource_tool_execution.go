package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"morde/server/internal/domain"
	"morde/server/internal/domain/task"
	"morde/server/internal/domain/workspace"
)

const (
	openMausBotResourceToolExecutionLease = 45 * time.Second
	openMausBotResourceToolOutputMaxBytes = 48 << 10
	openMausBotResourceFileReadMaxBytes   = 40 << 10
	openMausBotResourceDirectoryMaxItems  = 200
)

// OpenMausBotResourceWorkspaceSnapshot is one immutable, Host-bound view of a
// Workspace. The digest covers the complete manifest, not just returned paths.
type OpenMausBotResourceWorkspaceSnapshot struct {
	BindingVersion int64
	Revision       int64
	ManifestSHA256 []byte
	Files          []workspace.File
	EmptyDirs      []string
	Directories    []workspace.Directory
}

// OpenMausBotResourceWorkspaceReader returns only the current applied
// revision for the selected Host/Workspace pair.
type OpenMausBotResourceWorkspaceReader interface {
	ReadOpenMausBotResourceWorkspaceSnapshot(context.Context, string, string, string) (OpenMausBotResourceWorkspaceSnapshot, error)
	ReadOpenMausBotResourceWorkspaceHead(context.Context, string, string, string) (int64, int64, error)
	ReadOpenMausBotResourceWorkspaceFile(context.Context, string, string, string, int64, string, int64) (workspace.File, []byte, error)
}

type OpenMausBotBoundResourceStore interface {
	OpenMausBotResourceOperationStore
	ReadOpenMausBotResourceMessage(context.Context, OpenMausBotResourceCapability) (string, error)
}

type OpenMausBotResourceToolExecutionService struct {
	resources  *OpenMausBotResourceService
	fences     AgentHostFenceReader
	workspaces OpenMausBotResourceWorkspaceReader
	operations OpenMausBotBoundResourceStore
}

func NewOpenMausBotResourceToolExecutionService(resources *OpenMausBotResourceService, fences AgentHostFenceReader,
	workspaces OpenMausBotResourceWorkspaceReader, operations OpenMausBotBoundResourceStore) (*OpenMausBotResourceToolExecutionService, error) {
	if resources == nil || resources.capabilities == nil || fences == nil || workspaces == nil || operations == nil {
		return nil, domain.NewError(domain.CodeInvalidArgument, "OpenMausBot resource execution dependencies are required")
	}
	return &OpenMausBotResourceToolExecutionService{resources: resources, fences: fences, workspaces: workspaces,
		operations: operations}, nil
}

// Execute runs one read-only file tool against the exact Host, Workspace,
// grant version, Host fence, binding version, and immutable revision named by
// the current per-send capability. Raw file contents are never written to the
// operation ledger.
func (s *OpenMausBotResourceToolExecutionService) Execute(ctx context.Context, token, toolCallID, name string,
	arguments json.RawMessage) (string, error) {
	if s == nil || ctx == nil || s.resources == nil || s.resources.capabilities == nil ||
		!validOpenMausBotResourceToolCallID(toolCallID) || len(arguments) == 0 || len(arguments) > OpenMausBotResourceOperationRecordParametersMaxBytes {
		return "", domain.NewError(domain.CodeForbidden, "OpenMausBot resource action is not authorized")
	}
	mapping, hostID, workspaceID, ok := parseOpenMausBotResourceToolName(name)
	if !ok || !openMausBotResourceReadTool(mapping.name) {
		return "", domain.NewError(domain.CodeForbidden, "OpenMausBot resource action is not authorized")
	}
	capability, err := s.resources.capabilities.Verify(ctx, token)
	if err != nil || capability.Scope != OpenMausBotResourceCapabilityScope {
		return "", domain.NewError(domain.CodeForbidden, "OpenMausBot resource action is not authorized")
	}
	operation := OpenMausBotResourceOperation{HostID: hostID, WorkspaceID: workspaceID, Action: OpenMausBotResourceRead}
	grant, err := s.resources.AuthorizeOperation(ctx, token, operation)
	if err != nil || grant.Version <= 0 || grant.OwnerID != capability.OwnerID || grant.BotID != capability.BotID ||
		grant.HostID != hostID || grant.WorkspaceID != workspaceID || grant.RevokedAt != nil ||
		!hasOpenMausBotResourcePermission(grant.Permissions, OpenMausBotResourceRead) {
		return "", domain.NewError(domain.CodeForbidden, "OpenMausBot resource action is not authorized")
	}
	normalizedArguments, parsed, err := normalizeOpenMausBotResourceToolArguments(mapping, workspaceID, arguments)
	if err != nil {
		if domain.CodeOf(err) == domain.CodeForbidden {
			return "", s.resources.denyOperation(ctx, capability, operation, OpenMausBotResourceDenialRequestRejected)
		}
		return "", err
	}
	fence, err := s.fences.ReadTaskFence(ctx, capability.OwnerID, hostID)
	if err != nil || !validOpenMausBotResourceFence(fence) {
		if err := s.resources.recordOperationDenial(ctx, capability, operation, OpenMausBotResourceDenialTargetUnavailable); err != nil {
			return "", err
		}
		return "", domain.NewError(domain.CodeHostNotReady, "OpenMausBot resource Host is unavailable")
	}
	snapshot, err := s.workspaces.ReadOpenMausBotResourceWorkspaceSnapshot(ctx, capability.OwnerID, hostID, workspaceID)
	if err != nil || !validOpenMausBotResourceSnapshot(snapshot) {
		if err := s.resources.recordOperationDenial(ctx, capability, operation, OpenMausBotResourceDenialTargetUnavailable); err != nil {
			return "", err
		}
		return "", domain.NewError(domain.CodeWorkspaceUnavailable, "OpenMausBot resource Workspace is unavailable")
	}

	// Bind attachment reads to the exact selected file even if the workspace
	// changed after the send was accepted. A different tool or path must not
	// silently substitute for that file.
	source, err := s.operations.ReadOpenMausBotResourceMessage(ctx, capability)
	if err != nil || source == "" {
		return "", s.resources.denyOperation(ctx, capability, operation, OpenMausBotResourceDenialTargetUnavailable)
	}
	if _, ref := decodeOpenMausBotFile(source); ref != nil {
		item, found := resourceWorkspaceFile(snapshot.Files, ref.Path)
		if !found || mapping.name != runtimeToolFileRead || rawStringArgument(parsed, "path") != ref.Path ||
			hostID != ref.HostID || workspaceID != ref.WorkspaceID || snapshot.Revision != ref.Revision ||
			item.SHA256 != ref.SHA256 || item.SizeBytes != ref.SizeBytes {
			return "", s.resources.denyOperation(ctx, capability, operation, OpenMausBotResourceDenialRequestRejected)
		}
	}
	operationID, err := domain.NewOperationID()
	if err != nil {
		return "", domain.NewError(domain.CodeInternal, "OpenMausBot resource operation could not be prepared")
	}
	runtimeTaskID, err := domain.NewTaskID()
	if err != nil {
		return "", domain.NewError(domain.CodeInternal, "OpenMausBot resource operation could not be prepared")
	}
	key := OpenMausBotResourceOperationKey{OwnerID: capability.OwnerID, CapabilityID: capability.ID, ToolCallID: toolCallID}
	record, _, err := s.operations.BeginOpenMausBotResourceOperation(ctx, BeginOpenMausBotResourceOperation{
		Key: key, NewOperationID: operationID, NewRuntimeTaskID: runtimeTaskID,
		BotID: capability.BotID, ConversationID: capability.ConversationID, SendID: capability.SendID,
		HostID: hostID, WorkspaceID: workspaceID, ExpectedGrantVersion: grant.Version,
		Action: OpenMausBotResourceRead, Operation: mapping.name, Parameters: normalizedArguments,
		Fence: fence, WorkspaceBindingVersion: snapshot.BindingVersion,
		InputRevision: snapshot.Revision, WorkspaceCheckpointRevision: snapshot.Revision,
		ManifestSHA256: snapshot.ManifestSHA256, WorkspaceCheckpointManifestSHA256: snapshot.ManifestSHA256,
		LeaseDuration: openMausBotResourceToolExecutionLease,
	})
	validRecord := func(value OpenMausBotResourceOperationRecord) bool {
		return validOpenMausBotResourceOperationRecord(value, key, capability, grant, hostID, workspaceID, mapping, normalizedArguments, fence, snapshot) &&
			value.OperationID == record.OperationID && value.RuntimeOperationID == record.RuntimeOperationID && value.RuntimeTaskID == record.RuntimeTaskID &&
			value.ExecutionSessionID == record.ExecutionSessionID && value.LeaseVersion == record.LeaseVersion
	}
	if err != nil || !validRecord(record) {
		return "", domain.NewError(domain.CodeConflict, "OpenMausBot resource operation could not be admitted")
	}
	if record.Status == task.OperationPrepared {
		dispatched, err := s.operations.MarkOpenMausBotResourceOperationDispatched(ctx, key, record.LeaseVersion, fence)
		if err != nil || dispatched.Status != task.OperationDispatched || !validRecord(dispatched) {
			return "", domain.NewError(domain.CodeConflict, "OpenMausBot resource operation could not be admitted")
		}
		record = dispatched
	}
	if record.Status != task.OperationDispatched && record.Status != task.OperationSucceeded {
		return "", domain.NewError(domain.CodeConflict, "OpenMausBot resource operation requires reconciliation")
	}
	wasDispatched := record.Status == task.OperationDispatched
	content, resultBytes, readErr := s.readToolResult(ctx, mapping, capability.OwnerID, hostID, workspaceID, snapshot, parsed)
	if readErr != nil {
		if wasDispatched {
			s.settleResourceRead(ctx, record, task.OperationFailed, []byte(`{"result":"unavailable"}`))
		}
		return "", domain.NewError(domain.CodeWorkspaceUnavailable, "OpenMausBot resource tool failed")
	}
	if err := s.revalidateReadAuthority(ctx, token, capability, grant, hostID, workspaceID, fence, snapshot); err != nil {
		if wasDispatched {
			s.settleResourceRead(ctx, record, task.OperationFailed, []byte(`{"result":"unavailable"}`))
		}
		return "", domain.NewError(domain.CodeForbidden, "OpenMausBot resource action is not authorized")
	}
	if wasDispatched {
		metadata, _ := json.Marshal(struct {
			Kind  string `json:"kind"`
			Bytes int    `json:"bytes"`
		}{Kind: mapping.name, Bytes: resultBytes})
		settled, err := s.operations.SettleOpenMausBotResourceOperation(ctx, key, record.LeaseVersion, task.OperationSucceeded, metadata)
		if err != nil || settled.Status != task.OperationSucceeded || !validRecord(settled) {
			return "", domain.NewError(domain.CodeConflict, "OpenMausBot resource result could not be recorded")
		}
		// The ledger locks the grant and turn, but not Host membership. A
		// completed read does not entitle a revoked member to its contents.
		if err := s.requireCurrentReadGrant(ctx, token, capability, grant); err != nil {
			return "", err
		}
	}
	return content, nil
}

func (s *OpenMausBotResourceToolExecutionService) readToolResult(ctx context.Context, mapping runtimeToolMapping, ownerID, hostID, workspaceID string,
	snapshot OpenMausBotResourceWorkspaceSnapshot, arguments map[string]json.RawMessage) (string, int, error) {
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	switch mapping.name {
	case runtimeToolFileRead:
		filePath := rawStringArgument(arguments, "path")
		file, exists := resourceWorkspaceFile(snapshot.Files, filePath)
		if !exists || file.Kind == workspace.FileKindSymlink || file.SizeBytes > openMausBotResourceFileReadMaxBytes ||
			WorkspaceFileOperationPathIsSensitive(filePath) {
			return "", 0, domain.NewError(domain.CodeForbidden, "workspace file is unavailable")
		}
		actual, content, err := s.workspaces.ReadOpenMausBotResourceWorkspaceFile(ctx, ownerID, hostID, workspaceID,
			snapshot.Revision, filePath, openMausBotResourceFileReadMaxBytes)
		// Pin the complete file to the authorized manifest before selecting lines.
		if err != nil || actual.Path != file.Path || workspace.CanonicalFileKind(actual.Kind) != workspace.FileKindRegular ||
			actual.SHA256 != file.SHA256 || actual.SizeBytes != file.SizeBytes || int64(len(content)) != file.SizeBytes || !utf8.Valid(content) {
			return "", 0, domain.NewError(domain.CodeWorkspaceUnavailable, "workspace file is unavailable")
		}
		digest := sha256.Sum256(content)
		if hex.EncodeToString(digest[:]) != file.SHA256 {
			return "", 0, domain.NewError(domain.CodeWorkspaceUnavailable, "workspace file is unavailable")
		}
		content = selectResourceFileLines(content, rawIntArgument(arguments, "start_line"), rawIntArgument(arguments, "end_line"))
		if len(content) > openMausBotResourceToolOutputMaxBytes {
			return "", 0, domain.NewError(domain.CodeRequestTooLarge, "workspace file read result is too large")
		}
		return string(content), len(content), nil
	case runtimeToolFileList:
		directory := resourceDirectoryArgument(arguments, "path")
		if !validResourceDirectoryPath(directory) || WorkspaceFileOperationPathIsSensitive(directory) {
			return "", 0, domain.NewError(domain.CodeForbidden, "workspace directory is unavailable")
		}
		if directory != "." && !resourceWorkspaceDirectoryExists(snapshot, directory) {
			return "", 0, domain.NewError(domain.CodeNotFound, "workspace directory not found")
		}
		entries, truncated := resourceWorkspaceDirectoryEntries(snapshot, directory)
		return marshalResourceToolResult(struct {
			Path      string                     `json:"path"`
			Entries   []openMausBotResourceEntry `json:"entries"`
			Truncated bool                       `json:"truncated"`
		}{Path: directory, Entries: entries, Truncated: truncated})
	case runtimeToolFileFind:
		directory := resourceDirectoryArgument(arguments, "path")
		query := strings.TrimSpace(rawStringArgument(arguments, "query"))
		if !validResourceDirectoryPath(directory) || WorkspaceFileOperationPathIsSensitive(directory) || query == "" || len(query) > 256 {
			return "", 0, domain.NewError(domain.CodeInvalidArgument, "workspace search is invalid")
		}
		if directory != "." && !resourceWorkspaceDirectoryExists(snapshot, directory) {
			return "", 0, domain.NewError(domain.CodeNotFound, "workspace directory not found")
		}
		matches, truncated := resourceWorkspaceFind(snapshot, directory, query)
		return marshalResourceToolResult(struct {
			Path      string                     `json:"path"`
			Query     string                     `json:"query"`
			Matches   []openMausBotResourceMatch `json:"matches"`
			Truncated bool                       `json:"truncated"`
		}{Path: directory, Query: query, Matches: matches, Truncated: truncated})
	default:
		return "", 0, domain.NewError(domain.CodeForbidden, "OpenMausBot resource tool is unavailable")
	}
}

func (s *OpenMausBotResourceToolExecutionService) revalidateReadAuthority(ctx context.Context, token string,
	capability OpenMausBotResourceCapability, grant OpenMausBotResourceGrant, hostID, workspaceID string, fence AgentHostFence,
	snapshot OpenMausBotResourceWorkspaceSnapshot) error {
	currentFence, err := s.fences.ReadTaskFence(ctx, capability.OwnerID, hostID)
	if err != nil || currentFence != fence || !validOpenMausBotResourceFence(currentFence) {
		return domain.NewError(domain.CodeConflict, "OpenMausBot resource Host fence changed")
	}
	bindingVersion, revision, err := s.workspaces.ReadOpenMausBotResourceWorkspaceHead(ctx, capability.OwnerID, hostID, workspaceID)
	if err != nil || bindingVersion != snapshot.BindingVersion || revision != snapshot.Revision {
		return domain.NewError(domain.CodeConflict, "OpenMausBot resource Workspace binding changed")
	}
	// A Host membership or grant can change while the fence and Workspace
	// head are being fetched. Recheck after both calls, including on replay.
	return s.requireCurrentReadGrant(ctx, token, capability, grant)
}

func (s *OpenMausBotResourceToolExecutionService) requireCurrentReadGrant(ctx context.Context, token string,
	capability OpenMausBotResourceCapability, grant OpenMausBotResourceGrant) error {
	operation := OpenMausBotResourceOperation{HostID: grant.HostID, WorkspaceID: grant.WorkspaceID, Action: OpenMausBotResourceRead}
	current, err := s.resources.AuthorizeOperation(ctx, token, operation)
	if err != nil {
		return domain.NewError(domain.CodeForbidden, "OpenMausBot resource action is not authorized")
	}
	if current.Version != grant.Version || current.OwnerID != capability.OwnerID || current.BotID != capability.BotID {
		return s.resources.denyOperation(ctx, capability, operation, OpenMausBotResourceDenialGrantRejected)
	}
	return nil
}

func (s *OpenMausBotResourceToolExecutionService) settleResourceRead(ctx context.Context, record OpenMausBotResourceOperationRecord,
	status task.OperationStatus, metadata json.RawMessage) {
	_, _ = s.operations.SettleOpenMausBotResourceOperation(ctx, record.Key, record.LeaseVersion, status, metadata)
}

func (s *WorkspaceSyncService) ReadOpenMausBotResourceWorkspaceSnapshot(ctx context.Context, ownerID, hostID, workspaceID string) (OpenMausBotResourceWorkspaceSnapshot, error) {
	binding, revision, err := s.hostWorkspaceReadBinding(ctx, ownerID, hostID, workspaceID)
	if err != nil {
		return OpenMausBotResourceWorkspaceSnapshot{}, err
	}
	id, err := domain.NewTaskID()
	if err != nil {
		return OpenMausBotResourceWorkspaceSnapshot{}, domain.NewError(domain.CodeInternal, "workspace snapshot could not be read")
	}
	current := task.Task{ID: id, OwnerID: ownerID, InitiatorID: ownerID, WorkspaceID: workspaceID, WorkspaceOwnerID: ownerID}
	snapshot, err := s.ReadTaskWorkspaceRevision(ctx, current, revision)
	if err != nil {
		return OpenMausBotResourceWorkspaceSnapshot{}, err
	}
	currentBinding, currentRevision, err := s.hostWorkspaceReadBinding(ctx, ownerID, hostID, workspaceID)
	if err != nil || !sameHostWorkspaceReadBinding(binding, currentBinding) || revision != currentRevision {
		return OpenMausBotResourceWorkspaceSnapshot{}, domain.NewError(domain.CodeWorkspaceConflict, "workspace binding changed while reading the snapshot")
	}
	digest, err := hex.DecodeString(snapshot.ManifestSHA256)
	if err != nil || len(digest) != 32 {
		return OpenMausBotResourceWorkspaceSnapshot{}, domain.NewError(domain.CodeWorkspaceConflict, "workspace manifest digest is invalid")
	}
	return OpenMausBotResourceWorkspaceSnapshot{
		BindingVersion: binding.BindingVersion, Revision: revision, ManifestSHA256: digest,
		Files: snapshot.Files, EmptyDirs: snapshot.EmptyDirectories, Directories: snapshot.Directories,
	}, nil
}

func (s *WorkspaceSyncService) ReadOpenMausBotResourceWorkspaceHead(ctx context.Context, ownerID, hostID, workspaceID string) (int64, int64, error) {
	binding, revision, err := s.hostWorkspaceReadBinding(ctx, ownerID, hostID, workspaceID)
	if err != nil {
		return 0, 0, err
	}
	return binding.BindingVersion, revision, nil
}

func (s *WorkspaceSyncService) ReadOpenMausBotResourceWorkspaceFile(ctx context.Context, ownerID, hostID, workspaceID string,
	revision int64, filePath string, maxBytes int64) (workspace.File, []byte, error) {
	if maxBytes < 0 || maxBytes > openMausBotResourceToolOutputMaxBytes || workspace.ValidateRelativePath(filePath) != nil ||
		WorkspaceFileOperationPathIsSensitive(filePath) {
		return workspace.File{}, nil, domain.NewError(domain.CodeInvalidArgument, "workspace file read is invalid")
	}
	var data bytes.Buffer
	file, err := s.StreamHostWorkspaceFile(ctx, ownerID, hostID, workspaceID, revision, filePath, func(_ workspace.File, chunk []byte) error {
		if int64(data.Len()) > maxBytes-int64(len(chunk)) {
			return domain.NewError(domain.CodeRequestTooLarge, "workspace file read result is too large")
		}
		_, _ = data.Write(chunk)
		return nil
	})
	if err != nil {
		return workspace.File{}, nil, err
	}
	if file.Kind == workspace.FileKindSymlink || file.SizeBytes > maxBytes || int64(data.Len()) != file.SizeBytes {
		return workspace.File{}, nil, domain.NewError(domain.CodeWorkspaceConflict, "workspace file changed while reading")
	}
	return file, data.Bytes(), nil
}

func normalizeOpenMausBotResourceToolArguments(mapping runtimeToolMapping, workspaceID string,
	raw json.RawMessage) (json.RawMessage, map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, nil, domain.InvalidArgument("arguments", "resource tool arguments are invalid")
	}
	if _, exists := fields["workspace_id"]; exists {
		return nil, nil, domain.NewError(domain.CodeForbidden, "resource tool target cannot be selected by the caller")
	}
	if _, exists := fields["host_id"]; exists {
		return nil, nil, domain.NewError(domain.CodeForbidden, "resource tool target cannot be selected by the caller")
	}
	encodedWorkspace, _ := json.Marshal(workspaceID)
	fields["workspace_id"] = encodedWorkspace
	normalized, err := json.Marshal(fields)
	if err != nil || !validRuntimeToolArguments(mapping, normalized) {
		return nil, nil, domain.InvalidArgument("arguments", "resource tool arguments are invalid")
	}
	result := make(map[string]json.RawMessage, len(fields))
	for key, value := range fields {
		if key == "workspace_id" {
			continue
		}
		result[key] = append(json.RawMessage(nil), value...)
	}
	switch mapping.name {
	case runtimeToolFileRead:
		filePath := rawStringArgument(result, "path")
		if workspace.ValidateRelativePath(filePath) != nil || WorkspaceFileOperationPathIsSensitive(filePath) {
			return nil, nil, domain.NewError(domain.CodeForbidden, "workspace path is unavailable")
		}
	case runtimeToolFileList, runtimeToolFileFind:
		directory := resourceDirectoryArgument(result, "path")
		if !validResourceDirectoryPath(directory) || WorkspaceFileOperationPathIsSensitive(directory) {
			return nil, nil, domain.NewError(domain.CodeForbidden, "workspace path is unavailable")
		}
	}
	return normalized, result, nil
}

func validOpenMausBotResourceToolCallID(value string) bool {
	if len(value) < 8 || len(value) > 128 || strings.TrimSpace(value) != value {
		return false
	}
	for _, char := range value {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || strings.ContainsRune("._:-", char) {
			continue
		}
		return false
	}
	return true
}

func validOpenMausBotResourceFence(value AgentHostFence) bool {
	return value.RuntimeGeneration > 0 && domain.ValidHostRuntimeInstanceID(value.RuntimeInstanceID) && value.ControlVersion >= 0 && value.AIAllowed
}

func validOpenMausBotResourceSnapshot(value OpenMausBotResourceWorkspaceSnapshot) bool {
	if value.BindingVersion <= 0 || value.Revision < 0 || len(value.ManifestSHA256) != 32 ||
		len(value.Files)+len(value.EmptyDirs)+len(value.Directories) > workspace.MaxSyncFiles*3 {
		return false
	}
	seen := make(map[string]struct{}, len(value.Files))
	for _, file := range value.Files {
		if workspace.ValidateFile(file) != nil || file.SizeBytes < 0 || file.Mode > 0777 {
			return false
		}
		if _, exists := seen[file.Path]; exists {
			return false
		}
		seen[file.Path] = struct{}{}
	}
	for _, directory := range value.EmptyDirs {
		if workspace.ValidateRelativePath(directory) != nil {
			return false
		}
	}
	for _, directory := range value.Directories {
		if workspace.ValidateDirectory(directory, false) != nil {
			return false
		}
	}
	return true
}

func validOpenMausBotResourceOperationRecord(value OpenMausBotResourceOperationRecord, key OpenMausBotResourceOperationKey,
	capability OpenMausBotResourceCapability, grant OpenMausBotResourceGrant, hostID, workspaceID string, mapping runtimeToolMapping,
	arguments json.RawMessage, fence AgentHostFence, snapshot OpenMausBotResourceWorkspaceSnapshot) bool {
	return value.Key == key && domain.ValidServiceInstanceID(value.ExecutionSessionID) && domain.ValidServiceInstanceID(value.OperationID) &&
		domain.ValidOperationID(value.RuntimeOperationID) && domain.ValidTaskID(value.RuntimeTaskID) &&
		value.BotID == capability.BotID && value.ConversationID == capability.ConversationID && value.SendID == capability.SendID &&
		value.HostID == hostID && value.WorkspaceID == workspaceID && value.GrantVersion == grant.Version && value.Action == OpenMausBotResourceRead &&
		value.Operation == mapping.name && value.Fence == fence && value.WorkspaceBindingVersion == snapshot.BindingVersion &&
		value.InputRevision == snapshot.Revision && value.WorkspaceCheckpointRevision == snapshot.Revision &&
		bytes.Equal(value.ManifestSHA256, snapshot.ManifestSHA256) && bytes.Equal(value.WorkspaceCheckpointManifestSHA256, snapshot.ManifestSHA256) &&
		value.LeaseVersion > 0 && value.LeaseExpiresAt.After(time.Now()) && len(arguments) <= OpenMausBotResourceOperationRecordParametersMaxBytes &&
		(value.Status == task.OperationPrepared || value.Status == task.OperationDispatched || value.Status == task.OperationSucceeded)
}

func rawStringArgument(fields map[string]json.RawMessage, key string) string {
	var value string
	_ = json.Unmarshal(fields[key], &value)
	return value
}

func rawIntArgument(fields map[string]json.RawMessage, key string) int64 {
	var value int64
	_ = json.Unmarshal(fields[key], &value)
	return value
}

func resourceDirectoryArgument(fields map[string]json.RawMessage, key string) string {
	value := rawStringArgument(fields, key)
	if value == "" {
		return "."
	}
	return value
}

func validResourceDirectoryPath(value string) bool {
	return value == "." || workspace.ValidateRelativePath(value) == nil
}

func resourceWorkspaceFile(files []workspace.File, filePath string) (workspace.File, bool) {
	for _, file := range files {
		if file.Path != filePath || WorkspaceFileOperationPathIsSensitive(file.Path) {
			continue
		}
		// A harmless-looking name may share an inode with a protected path.
		// Check the whole link group, including aliases of the anchor itself.
		anchor := file.Path
		if file.HardlinkTo != "" {
			anchor = file.HardlinkTo
		}
		found := false
		for _, entry := range files {
			if entry.Path == anchor && entry.HardlinkTo == "" && entry.SHA256 == file.SHA256 {
				found = true
			}
			if (entry.Path == anchor || entry.HardlinkTo == anchor) && WorkspaceFileOperationPathIsSensitive(entry.Path) {
				return workspace.File{}, false
			}
		}
		return file, found
	}
	return workspace.File{}, false
}

func selectResourceFileLines(content []byte, startLine, endLine int64) []byte {
	if startLine <= 0 && endLine <= 0 {
		return content
	}
	lines := bytes.SplitAfter(content, []byte("\n"))
	start := startLine
	if start < 1 {
		start = 1
	}
	end := endLine
	if end < 1 || end > int64(len(lines)) {
		end = int64(len(lines))
	}
	if start > end {
		return []byte{}
	}
	var result []byte
	for index := start - 1; index < end; index++ {
		result = append(result, lines[index]...)
	}
	return result
}

type openMausBotResourceEntry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
}

type openMausBotResourceMatch struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

func resourceWorkspaceDirectoryExists(snapshot OpenMausBotResourceWorkspaceSnapshot, directory string) bool {
	if directory == "." {
		return true
	}
	for _, value := range snapshot.Directories {
		if value.Path == directory && !WorkspaceFileOperationPathIsSensitive(value.Path) {
			return true
		}
	}
	for _, value := range snapshot.EmptyDirs {
		if value == directory && !WorkspaceFileOperationPathIsSensitive(value) {
			return true
		}
	}
	for _, value := range snapshot.Files {
		if strings.HasPrefix(value.Path, directory+"/") && !WorkspaceFileOperationPathIsSensitive(value.Path) {
			return true
		}
	}
	return false
}

func resourceWorkspaceDirectoryEntries(snapshot OpenMausBotResourceWorkspaceSnapshot, directory string) ([]openMausBotResourceEntry, bool) {
	entries := make(map[string]openMausBotResourceEntry)
	addDirectory := func(value string) {
		if value == "" || value == "." || WorkspaceFileOperationPathIsSensitive(value) || path.Dir(value) != directory {
			return
		}
		entries[value] = openMausBotResourceEntry{Name: path.Base(value), Path: value, Kind: "directory"}
	}
	for _, value := range snapshot.Directories {
		addDirectory(value.Path)
	}
	for _, value := range snapshot.EmptyDirs {
		addDirectory(value)
	}
	for _, file := range snapshot.Files {
		if WorkspaceFileOperationPathIsSensitive(file.Path) || path.Dir(file.Path) != directory {
			continue
		}
		kind := "file"
		if file.Kind == workspace.FileKindSymlink {
			kind = "symlink"
		}
		entries[file.Path] = openMausBotResourceEntry{Name: path.Base(file.Path), Path: file.Path, Kind: kind, SizeBytes: file.SizeBytes}
	}
	ordered := make([]openMausBotResourceEntry, 0, len(entries))
	for _, value := range entries {
		ordered = append(ordered, value)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Name < ordered[j].Name })
	truncated := len(ordered) > openMausBotResourceDirectoryMaxItems
	if truncated {
		ordered = ordered[:openMausBotResourceDirectoryMaxItems]
	}
	return ordered, truncated
}

func resourceWorkspaceFind(snapshot OpenMausBotResourceWorkspaceSnapshot, directory, query string) ([]openMausBotResourceMatch, bool) {
	needle := strings.ToLower(query)
	matches := make(map[string]openMausBotResourceMatch)
	add := func(value, kind string) {
		if value == "" || WorkspaceFileOperationPathIsSensitive(value) || (directory != "." && value != directory && !strings.HasPrefix(value, directory+"/")) {
			return
		}
		if strings.Contains(strings.ToLower(path.Base(value)), needle) {
			matches[value] = openMausBotResourceMatch{Path: value, Kind: kind}
		}
	}
	for _, file := range snapshot.Files {
		kind := "file"
		if file.Kind == workspace.FileKindSymlink {
			kind = "symlink"
		}
		add(file.Path, kind)
	}
	for _, value := range snapshot.Directories {
		add(value.Path, "directory")
	}
	for _, value := range snapshot.EmptyDirs {
		add(value, "directory")
	}
	ordered := make([]openMausBotResourceMatch, 0, len(matches))
	for _, value := range matches {
		ordered = append(ordered, value)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Path < ordered[j].Path })
	truncated := len(ordered) > openMausBotResourceDirectoryMaxItems
	if truncated {
		ordered = ordered[:openMausBotResourceDirectoryMaxItems]
	}
	return ordered, truncated
}

func marshalResourceToolResult(value any) (string, int, error) {
	encoded, err := json.Marshal(value)
	if err != nil || len(encoded) > openMausBotResourceToolOutputMaxBytes || !utf8.Valid(encoded) {
		return "", 0, fmt.Errorf("resource tool result is invalid or too large")
	}
	return string(encoded), len(encoded), nil
}
