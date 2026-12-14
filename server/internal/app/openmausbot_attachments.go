package app

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
	"morde/server/internal/domain/workspace"
)

// Only metadata is carried with a message. A reference cannot confer access to bytes.
type OpenMausBotWorkspaceFileReference struct {
	HostID      string `json:"host_id"`
	WorkspaceID string `json:"workspace_id"`
	Revision    int64  `json:"revision"`
	Path        string `json:"path"`
	SizeBytes   int64  `json:"size_bytes"`
	SHA256      string `json:"sha256"`
}

type OpenMausBotWorkspaceFilesQuery struct {
	BotID, ConversationID, HostID, WorkspaceID, After string
	Revision                                          *int64
	File                                              *OpenMausBotWorkspaceFileReference
}

type OpenMausBotWorkspaceFilePage struct {
	Items     []OpenMausBotWorkspaceFileReference
	Revision  int64
	NextAfter string
	Preview   *string
}

// SetAttachmentReader is called once during service construction.
func (s *OpenMausBotService) SetAttachmentReader(reader *OpenMausBotResourceToolExecutionService) {
	s.attachmentReader = reader
}

func (s *OpenMausBotService) ReadConversationWorkspaceFiles(ctx context.Context, principal identity.Principal, q OpenMausBotWorkspaceFilesQuery) (OpenMausBotWorkspaceFilePage, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskRead); err != nil {
		return OpenMausBotWorkspaceFilePage{}, err
	}
	if err := validateConversationPrincipal(principal, identity.ScopeTaskSubmit); err != nil {
		return OpenMausBotWorkspaceFilePage{}, err
	}
	if (principal.Kind != identity.KindSession && principal.Kind != identity.KindClient) || !principal.CanAccessHost(q.HostID, identity.ScopeHostRead) {
		return OpenMausBotWorkspaceFilePage{}, domain.NewError(domain.CodeForbidden, "workspace preview not authorized")
	}
	return s.attachmentReader.readConversationFiles(ctx, principal.UserID, q)
}

func (s *OpenMausBotResourceToolExecutionService) attachmentAuthority(ctx context.Context, ownerID string, q OpenMausBotWorkspaceFilesQuery) (int64, AgentHostFence, error) {
	denied := domain.NewError(domain.CodeForbidden, "workspace read not authorized")
	if err := s.resources.requireActiveBot(ctx, ownerID, q.BotID); err != nil {
		return 0, AgentHostFence{}, err
	}
	conversation, err := s.resources.conversations.GetOpenMausBotConversation(ctx, ownerID, q.BotID, q.ConversationID)
	if err != nil || conversation.ID != q.ConversationID || conversation.OwnerID != ownerID || conversation.BotID != q.BotID || conversation.State != OpenMausBotConversationActive {
		return 0, AgentHostFence{}, denied
	}
	grant, err := s.resources.store.GetOpenMausBotResourceGrant(ctx, ownerID, q.BotID, q.HostID, q.WorkspaceID)
	if err != nil || !validOpenMausBotResourceGrant(grant) || grant.OwnerID != ownerID || grant.BotID != q.BotID || grant.HostID != q.HostID ||
		grant.WorkspaceID != q.WorkspaceID || grant.RevokedAt != nil || !hasOpenMausBotResourcePermission(grant.Permissions, OpenMausBotResourceRead) {
		return 0, AgentHostFence{}, denied
	}
	if err := s.resources.authorizer.AuthorizeOpenMausBotResourceDelegation(ctx, ownerID, q.BotID, q.HostID, q.WorkspaceID, OpenMausBotResourceRead); err != nil {
		return 0, AgentHostFence{}, denied
	}
	fence, err := s.fences.ReadTaskFence(ctx, ownerID, q.HostID)
	if err != nil || !validOpenMausBotResourceFence(fence) {
		return 0, AgentHostFence{}, domain.NewError(domain.CodeHostNotReady, "workspace host unavailable")
	}
	return grant.Version, fence, nil
}

func (s *OpenMausBotResourceToolExecutionService) readConversationFiles(ctx context.Context, ownerID string, q OpenMausBotWorkspaceFilesQuery) (OpenMausBotWorkspaceFilePage, error) {
	var empty OpenMausBotWorkspaceFilePage
	if s == nil {
		return empty, domain.NewError(domain.CodeHostNotReady, "workspace preview unavailable")
	}
	if !validOpenMausBotResourceTarget(q.BotID, q.HostID, q.WorkspaceID) || !domain.ValidConversationID(q.ConversationID) ||
		(q.After != "" && (workspace.ValidateRelativePath(q.After) != nil || q.Revision == nil)) ||
		(q.File != nil && (q.After != "" || q.File.HostID != q.HostID || q.File.WorkspaceID != q.WorkspaceID || workspace.ValidateRelativePath(q.File.Path) != nil || WorkspaceFileOperationPathIsSensitive(q.File.Path))) {
		return empty, domain.InvalidArgument("workspace_file", "invalid workspace file selection")
	}
	version, fence, err := s.attachmentAuthority(ctx, ownerID, q)
	if err != nil {
		return empty, err
	}
	snapshot, err := s.workspaces.ReadOpenMausBotResourceWorkspaceSnapshot(ctx, ownerID, q.HostID, q.WorkspaceID)
	if err != nil || !validOpenMausBotResourceSnapshot(snapshot) {
		return empty, domain.NewError(domain.CodeHostNotReady, "workspace snapshot unavailable")
	}
	changed := domain.NewError(domain.CodeConflict, "workspace file changed or unavailable")
	if q.Revision != nil && *q.Revision != snapshot.Revision {
		return empty, changed
	}
	page := OpenMausBotWorkspaceFilePage{Revision: snapshot.Revision, Items: make([]OpenMausBotWorkspaceFileReference, 0)}
	for _, file := range snapshot.Files {
		if file.Path <= q.After || workspace.CanonicalFileKind(file.Kind) != workspace.FileKindRegular || WorkspaceFileOperationPathIsSensitive(file.Path) {
			continue
		}
		ref := OpenMausBotWorkspaceFileReference{HostID: q.HostID, WorkspaceID: q.WorkspaceID, Path: file.Path, Revision: snapshot.Revision, SizeBytes: file.SizeBytes, SHA256: file.SHA256}
		if q.File == nil || *q.File == ref {
			page.Items = append(page.Items, ref)
		}
	}
	if q.File != nil {
		if len(page.Items) != 1 {
			return empty, changed
		}
		if q.File.SizeBytes > openMausBotResourceFileReadMaxBytes {
			return empty, domain.NewError(domain.CodeRequestTooLarge, "file exceeds preview limit")
		}
		pathJSON, err := json.Marshal(q.File.Path)
		if err != nil {
			return empty, err
		}
		content, _, err := s.readToolResult(ctx, runtimeToolMapping{name: runtimeToolFileRead}, ownerID, q.HostID, q.WorkspaceID, snapshot, map[string]json.RawMessage{"path": pathJSON})
		if err != nil || strings.ContainsRune(content, 0) {
			return empty, domain.InvalidArgument("workspace_file", "file cannot be previewed as UTF-8")
		}
		page.Preview = &content
	} else {
		sort.Slice(page.Items, func(i, j int) bool { return page.Items[i].Path < page.Items[j].Path })
		if len(page.Items) > 100 {
			page.Items = page.Items[:100]
			page.NextAfter = page.Items[99].Path
		}
	}
	binding, revision, err := s.workspaces.ReadOpenMausBotResourceWorkspaceHead(ctx, ownerID, q.HostID, q.WorkspaceID)
	if err != nil || binding != snapshot.BindingVersion || revision != snapshot.Revision {
		return empty, changed
	}
	current, currentFence, err := s.attachmentAuthority(ctx, ownerID, q)
	if err != nil {
		return empty, err
	}
	if current != version || currentFence != fence {
		return empty, changed
	}
	return page, nil
}

// Upstream text messages carry the authorized read tool and reference, never the file
// body. The same canonical bytes are used by the queue, replay and reconciliation.
const openMausBotFileMarker = "\n\n[Morde 工作区文件引用] "

func encodeOpenMausBotFile(text string, file OpenMausBotWorkspaceFileReference) (string, error) {
	raw, err := json.Marshal(file)
	if err != nil {
		return "", err
	}
	return text + openMausBotFileMarker + openMausBotResourceToolName(runtimeToolFileRead, file.HostID, file.WorkspaceID) + " " + string(raw), nil
}

func decodeOpenMausBotFile(text string) (string, *OpenMausBotWorkspaceFileReference) {
	idx := strings.LastIndex(text, openMausBotFileMarker)
	if idx <= 0 {
		return text, nil
	}
	_, raw, ok := strings.Cut(text[idx+len(openMausBotFileMarker):], " ")
	var file OpenMausBotWorkspaceFileReference
	if !ok || json.Unmarshal([]byte(raw), &file) != nil || !domain.ValidHostID(file.HostID) || !domain.ValidWorkspaceID(file.WorkspaceID) ||
		workspace.ValidateRelativePath(file.Path) != nil || WorkspaceFileOperationPathIsSensitive(file.Path) || file.SizeBytes < 0 || file.SizeBytes > openMausBotResourceFileReadMaxBytes ||
		file.Revision < 0 || len(file.SHA256) != 64 {
		return text, nil
	}
	encoded, err := encodeOpenMausBotFile(text[:idx], file)
	if err != nil || encoded != text {
		return text, nil
	}
	return text[:idx], &file
}

func conversationFileQuery(botID, conversationID string, file *OpenMausBotWorkspaceFileReference) OpenMausBotWorkspaceFilesQuery {
	return OpenMausBotWorkspaceFilesQuery{BotID: botID, ConversationID: conversationID, HostID: file.HostID, WorkspaceID: file.WorkspaceID, File: file}
}
