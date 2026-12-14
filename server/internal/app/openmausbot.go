package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type OpenMausBotState string

const (
	OpenMausBotCreating OpenMausBotState = "creating"
	OpenMausBotActive   OpenMausBotState = "active"
	OpenMausBotDeleting OpenMausBotState = "deleting"
	OpenMausBotDeleted  OpenMausBotState = "deleted"
)

type OpenMausBot struct {
	ID             string
	OwnerID        string
	RuntimeID      string
	Name           string
	Description    string
	State          OpenMausBotState
	ProfileVersion int64
}

const (
	OpenMausBotDefaultPageSize int32 = 100
	OpenMausBotMaxPageSize     int32 = 100
	openMausBotMaxCursorBytes        = 2048
)

type OpenMausBotPage struct {
	Items      []OpenMausBot
	NextCursor string
}

type OpenMausBotProfileSyncOperation struct {
	OwnerID             string
	BotID               string
	BaseVersion         int64
	TargetVersion       int64
	PreviousName        string
	PreviousDescription string
	TargetName          string
	TargetDescription   string
}

type OpenMausBotRuntimeBot struct {
	ID            string
	Name          string
	Description   string
	Busy          bool
	Conversations []OpenMausBotRuntimeConversation
}

type OpenMausBotRuntimeConversation struct {
	ID        string
	Title     string
	CreatedAt time.Time
	UpdatedAt time.Time
	Busy      bool
}

type CreateOpenMausBotCommand struct {
	Name           string
	Description    string
	IdempotencyKey string
}

type PatchOpenMausBotCommand struct {
	ID          string
	Name        *string
	Description *string
}

type OpenMausBotStore interface {
	ReserveOpenMausBot(context.Context, string, string, string, []byte, string, string) (OpenMausBot, bool, error)
	GetOpenMausBot(context.Context, string, string) (OpenMausBot, error)
	ListOpenMausBots(context.Context, string) ([]OpenMausBot, error)
	ListOpenMausBotPage(context.Context, string, PageRequest) (OpenMausBotPage, error)
	SetOpenMausBotState(context.Context, string, string, OpenMausBotState) (OpenMausBot, error)
	TransitionOpenMausBotState(context.Context, string, string, OpenMausBotState, OpenMausBotState) (OpenMausBot, error)
	GetOpenMausBotProfileSync(context.Context, string, string) (OpenMausBotProfileSyncOperation, bool, error)
	BeginOpenMausBotProfileSync(context.Context, string, string, int64, string, string) (OpenMausBotProfileSyncOperation, bool, error)
	CompleteOpenMausBotProfileSync(context.Context, OpenMausBotProfileSyncOperation) (OpenMausBot, error)
}

type OpenMausBotRuntime interface {
	EnsureOpenMausBot(context.Context, string, string, string, string) (OpenMausBotRuntimeBot, error)
	GetOpenMausBot(context.Context, string, string) (OpenMausBotRuntimeBot, error)
	UpdateOpenMausBot(context.Context, string, string, string, string) (OpenMausBotRuntimeBot, error)
	DeleteOpenMausBot(context.Context, string, string) error
	CreateOpenMausBotConversation(context.Context, string, string, string, string) (OpenMausBotRuntimeConversation, error)
	ListOpenMausBotConversations(context.Context, string, string) ([]OpenMausBotRuntimeConversation, error)
	UpdateOpenMausBotConversation(context.Context, string, string, string, string) (OpenMausBotRuntimeConversation, error)
	DeleteOpenMausBotConversation(context.Context, string, string, string) error
}

type OpenMausBotConversationStore interface {
	ReserveOpenMausBotConversation(context.Context, string, string, string, string, []byte, string) (OpenMausBotConversation, bool, error)
	GetOpenMausBotConversation(context.Context, string, string, string) (OpenMausBotConversation, error)
	ListOpenMausBotConversations(context.Context, string, string) ([]OpenMausBotConversation, error)
	ActivateOpenMausBotConversation(context.Context, string, string, string, string, string) (OpenMausBotConversation, error)
	UpdateOpenMausBotConversationTitle(context.Context, string, string, string, string) (OpenMausBotConversation, error)
	SetOpenMausBotConversationState(context.Context, string, string, string, OpenMausBotConversationState) error
}

type OpenMausBotService struct {
	delegationWriteEnabled bool
	attachmentReader       *OpenMausBotResourceToolExecutionService
	store                  OpenMausBotStore
	conversationStore      OpenMausBotConversationStore
	runtime                OpenMausBotRuntime
	modelCapabilities      *OpenMausBotModelCapabilityService
	resourceCapabilities   *OpenMausBotResourceCapabilityService
}

func NewOpenMausBotService(store OpenMausBotStore, runtime OpenMausBotRuntime) (*OpenMausBotService, error) {
	if store == nil || runtime == nil {
		return nil, domain.NewError(domain.CodeInvalidArgument, "OpenMausBot dependencies are required")
	}
	conversationStore, ok := store.(OpenMausBotConversationStore)
	if !ok {
		return nil, domain.NewError(domain.CodeInvalidArgument, "OpenMausBot conversation store is required")
	}
	return &OpenMausBotService{store: store, conversationStore: conversationStore, runtime: runtime}, nil
}

func NewOpenMausBotServiceWithModelCapabilities(store OpenMausBotStore, runtime OpenMausBotRuntime,
	capabilities *OpenMausBotModelCapabilityService) (*OpenMausBotService, error) {
	return NewOpenMausBotServiceWithCapabilities(store, runtime, capabilities, nil)
}

func NewOpenMausBotServiceWithCapabilities(store OpenMausBotStore, runtime OpenMausBotRuntime,
	modelCapabilities *OpenMausBotModelCapabilityService, resourceCapabilities *OpenMausBotResourceCapabilityService) (*OpenMausBotService, error) {
	service, err := NewOpenMausBotService(store, runtime)
	if err != nil {
		return nil, err
	}
	if modelCapabilities == nil {
		return nil, domain.NewError(domain.CodeInvalidArgument, "OpenMausBot model capability service is required")
	}
	service.modelCapabilities = modelCapabilities
	service.resourceCapabilities = resourceCapabilities
	return service, nil
}

func (s *OpenMausBotService) List(ctx context.Context, principal identity.Principal) ([]OpenMausBot, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskRead); err != nil {
		return nil, err
	}
	values, err := s.store.ListOpenMausBots(ctx, principal.UserID)
	if err != nil {
		return nil, err
	}
	return s.reconcileListedBots(ctx, values)
}

func (s *OpenMausBotService) ListPage(ctx context.Context, principal identity.Principal, request PageRequest) (OpenMausBotPage, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskRead); err != nil {
		return OpenMausBotPage{}, err
	}
	request, err := normalizeOpenMausBotPageRequest(request)
	if err != nil {
		return OpenMausBotPage{}, err
	}
	page, err := s.store.ListOpenMausBotPage(ctx, principal.UserID, request)
	if err != nil {
		return OpenMausBotPage{}, err
	}
	page.Items, err = s.reconcileListedBots(ctx, page.Items)
	if err != nil {
		return OpenMausBotPage{}, err
	}
	return page, nil
}

func normalizeOpenMausBotPageRequest(request PageRequest) (PageRequest, error) {
	if request.Limit == 0 {
		request.Limit = OpenMausBotDefaultPageSize
	}
	if request.Limit < 1 || request.Limit > OpenMausBotMaxPageSize {
		return PageRequest{}, domain.InvalidArgument("limit", "Bot page size is out of range")
	}
	if len(request.Cursor) > openMausBotMaxCursorBytes {
		return PageRequest{}, domain.InvalidArgument("cursor", "Bot page cursor is invalid")
	}
	return request, nil
}

func (s *OpenMausBotService) reconcileListedBots(ctx context.Context, values []OpenMausBot) ([]OpenMausBot, error) {
	result := make([]OpenMausBot, 0, len(values))
	for _, value := range values {
		if value.State == OpenMausBotDeleted || value.State == OpenMausBotDeleting {
			continue
		}
		if value.State == OpenMausBotCreating {
			reconciled, err := s.ensureCreated(ctx, value)
			if err != nil {
				return nil, err
			}
			value = reconciled
		}
		if value.State == OpenMausBotActive {
			reconciled, err := s.reconcileOpenMausBotProfile(ctx, value)
			if err != nil {
				return nil, err
			}
			value = reconciled
		}
		result = append(result, value)
	}
	return result, nil
}

type openMausBotCreationCatalog interface {
	HasOpenMausBotCreationModel(ownerID string) (bool, error)
}

func (s *OpenMausBotService) Create(ctx context.Context, principal identity.Principal, command CreateOpenMausBotCommand) (OpenMausBot, bool, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskSubmit); err != nil {
		return OpenMausBot{}, false, err
	}
	command.Name = strings.TrimSpace(command.Name)
	command.Description = strings.TrimSpace(command.Description)
	if !utf8.ValidString(command.Name) || utf8.RuneCountInString(command.Name) < 1 || utf8.RuneCountInString(command.Name) > 80 ||
		!utf8.ValidString(command.Description) || utf8.RuneCountInString(command.Description) > 4000 {
		return OpenMausBot{}, false, domain.InvalidArgument("bot", "Bot name or description is invalid")
	}
	if err := validateIdempotencyKey(command.IdempotencyKey); err != nil {
		return OpenMausBot{}, false, err
	}
	requestHash, err := json.Marshal(struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}{command.Name, command.Description})
	if err != nil {
		return OpenMausBot{}, false, err
	}
	digest := sha256.Sum256(requestHash)
	id := openMausBotID(principal.UserID, command.IdempotencyKey)
	// An empty catalog would otherwise leave a new mapping stuck in creating.
	// A replay must still go through the store's original key and payload checks.
	if catalog, ok := s.runtime.(openMausBotCreationCatalog); ok {
		ready, catalogErr := catalog.HasOpenMausBotCreationModel(principal.UserID)
		if !ready || catalogErr != nil {
			if _, readErr := s.store.GetOpenMausBot(ctx, principal.UserID, id); readErr != nil {
				if domain.CodeOf(readErr) != domain.CodeNotFound {
					return OpenMausBot{}, false, readErr
				}
				if catalogErr != nil {
					return OpenMausBot{}, false, openMausBotUnavailable(catalogErr)
				}
				missing := domain.NewError(domain.CodeConflict, "A verified text model is required to create a Bot")
				missing.Details["reason"] = "bot_text_model_required"
				return OpenMausBot{}, false, missing
			}
		}
	}
	value, replayed, err := s.store.ReserveOpenMausBot(ctx, principal.UserID, id, command.IdempotencyKey, digest[:], command.Name, command.Description)
	if err != nil {
		return OpenMausBot{}, false, err
	}
	if replayed && value.State == OpenMausBotActive {
		return value, true, nil
	}
	if value.State == OpenMausBotDeleted || value.State == OpenMausBotDeleting {
		return OpenMausBot{}, false, domain.NewError(domain.CodeConflict, "Bot deletion is already in progress")
	}
	value, err = s.ensureCreated(ctx, value)
	if err != nil {
		return OpenMausBot{}, false, err
	}
	return value, replayed, nil
}

func (s *OpenMausBotService) Get(ctx context.Context, principal identity.Principal, id string) (OpenMausBot, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskRead); err != nil {
		return OpenMausBot{}, err
	}
	if !validOpenMausBotID(id) {
		return OpenMausBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	value, err := s.store.GetOpenMausBot(ctx, principal.UserID, id)
	if err != nil {
		return OpenMausBot{}, err
	}
	if value.State == OpenMausBotDeleted || value.State == OpenMausBotDeleting {
		return OpenMausBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	if value.State == OpenMausBotCreating {
		return s.ensureCreated(ctx, value)
	}
	return s.reconcileOpenMausBotProfile(ctx, value)
}

func (s *OpenMausBotService) Patch(ctx context.Context, principal identity.Principal, command PatchOpenMausBotCommand) (OpenMausBot, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskSubmit); err != nil {
		return OpenMausBot{}, err
	}
	if !validOpenMausBotID(command.ID) || (command.Name == nil && command.Description == nil) {
		return OpenMausBot{}, domain.InvalidArgument("bot", "Bot update is invalid")
	}
	value, err := s.store.GetOpenMausBot(ctx, principal.UserID, command.ID)
	if err != nil {
		return OpenMausBot{}, err
	}
	if value.State != OpenMausBotActive {
		return OpenMausBot{}, domain.NewError(domain.CodeConflict, "Bot is not active")
	}
	value, err = s.reconcileOpenMausBotProfile(ctx, value)
	if err != nil {
		return OpenMausBot{}, err
	}
	name, description := value.Name, value.Description
	if command.Name != nil {
		name = strings.TrimSpace(*command.Name)
	}
	if command.Description != nil {
		description = strings.TrimSpace(*command.Description)
	}
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 80 ||
		!utf8.ValidString(description) || utf8.RuneCountInString(description) > 4000 {
		return OpenMausBot{}, domain.InvalidArgument("bot", "Bot name or description is invalid")
	}
	if name == value.Name && description == value.Description {
		return value, nil
	}
	operation, _, err := s.store.BeginOpenMausBotProfileSync(ctx, principal.UserID, command.ID, value.ProfileVersion, name, description)
	if err != nil {
		return OpenMausBot{}, err
	}
	if operation.TargetName != name || operation.TargetDescription != description {
		if _, reconcileErr := s.reconcileOpenMausBotProfileOperation(ctx, value, operation); reconcileErr != nil {
			return OpenMausBot{}, reconcileErr
		}
		return OpenMausBot{}, domain.NewError(domain.CodeConflict, "Bot profile changed; retry the update")
	}
	return s.reconcileOpenMausBotProfileOperation(ctx, value, operation)
}

func (s *OpenMausBotService) Delete(ctx context.Context, principal identity.Principal, id, confirmation string) error {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskSubmit); err != nil {
		return err
	}
	if !validOpenMausBotID(id) || confirmation != id {
		return domain.InvalidArgument("confirmation", "Bot deletion confirmation must match the Bot ID")
	}
	value, err := s.store.GetOpenMausBot(ctx, principal.UserID, id)
	if err != nil {
		return err
	}
	if value.State == OpenMausBotDeleted {
		return nil
	}
	switch value.State {
	case OpenMausBotCreating:
		return domain.NewError(domain.CodeConflict, "Wait for Bot creation before deleting it")
	case OpenMausBotActive:
		runtimeBot, err := s.runtime.GetOpenMausBot(ctx, principal.UserID, value.RuntimeID)
		if err != nil {
			if domain.CodeOf(err) != domain.CodeNotFound {
				return openMausBotUnavailable(err)
			}
			// A typed upstream 404 is authoritative. Fence the mapping first, then
			// let the idempotent upstream DELETE confirm absence before tombstoning.
		} else {
			if runtimeBot.ID != value.RuntimeID {
				return domain.NewError(domain.CodeConflict, "OpenMausBot returned a different Bot identity")
			}
			if runtimeBot.Busy {
				return domain.NewError(domain.CodeConflict, "Stop running work before deleting this Bot")
			}
		}
		if _, err := s.store.TransitionOpenMausBotState(ctx, principal.UserID, id, OpenMausBotActive, OpenMausBotDeleting); err != nil {
			return err
		}
	case OpenMausBotDeleting:
		// The upstream DELETE is idempotent; retrying it is the recovery path for an
		// interrupted or ambiguous earlier delete. Do not infer absence from a failed GET.
	default:
		return domain.NewError(domain.CodeConflict, "Bot cannot be deleted from its current state")
	}
	if err := s.runtime.DeleteOpenMausBot(ctx, principal.UserID, value.RuntimeID); err != nil {
		return openMausBotUnavailable(err)
	}
	if _, err := s.store.TransitionOpenMausBotState(ctx, principal.UserID, id, OpenMausBotDeleting, OpenMausBotDeleted); err != nil {
		current, readErr := s.store.GetOpenMausBot(ctx, principal.UserID, id)
		if readErr == nil && current.State == OpenMausBotDeleted {
			return nil
		}
		return err
	}
	return nil
}

func (s *OpenMausBotService) ensureCreated(ctx context.Context, value OpenMausBot) (OpenMausBot, error) {
	runtimeBot, err := s.runtime.EnsureOpenMausBot(ctx, value.OwnerID, value.RuntimeID, value.Name, value.Description)
	if err != nil {
		return OpenMausBot{}, openMausBotUnavailable(err)
	}
	if runtimeBot.ID != value.RuntimeID {
		return OpenMausBot{}, domain.NewError(domain.CodeConflict, "OpenMausBot returned a different Bot identity")
	}
	active, err := s.store.TransitionOpenMausBotState(ctx, value.OwnerID, value.ID, OpenMausBotCreating, OpenMausBotActive)
	if err == nil || domain.CodeOf(err) != domain.CodeConflict {
		return active, err
	}
	current, readErr := s.store.GetOpenMausBot(ctx, value.OwnerID, value.ID)
	if readErr == nil && current.State == OpenMausBotActive {
		return current, nil
	}
	return OpenMausBot{}, err
}

func (s *OpenMausBotService) reconcileOpenMausBotProfile(ctx context.Context, value OpenMausBot) (OpenMausBot, error) {
	operation, found, err := s.store.GetOpenMausBotProfileSync(ctx, value.OwnerID, value.ID)
	if err != nil {
		return OpenMausBot{}, err
	}
	if found {
		return s.reconcileOpenMausBotProfileOperation(ctx, value, operation)
	}
	runtimeBot, err := s.runtime.GetOpenMausBot(ctx, value.OwnerID, value.RuntimeID)
	if err != nil {
		return OpenMausBot{}, openMausBotUnavailable(err)
	}
	if runtimeBot.ID != value.RuntimeID || runtimeBot.Name != value.Name || runtimeBot.Description != value.Description {
		return OpenMausBot{}, domain.NewError(domain.CodeConflict, "Bot profile differs from its saved profile without a pending update")
	}
	return value, nil
}

func (s *OpenMausBotService) reconcileOpenMausBotProfileOperation(ctx context.Context, value OpenMausBot,
	operation OpenMausBotProfileSyncOperation) (OpenMausBot, error) {
	runtimeBot, err := s.runtime.GetOpenMausBot(ctx, operation.OwnerID, operation.BotID)
	if err != nil {
		return OpenMausBot{}, openMausBotUnavailable(err)
	}
	if runtimeBot.ID != value.RuntimeID {
		return OpenMausBot{}, domain.NewError(domain.CodeConflict, "OpenMausBot returned a different Bot identity")
	}
	profileMatches := func(name, description string) bool {
		return runtimeBot.Name == name && runtimeBot.Description == description
	}
	if !profileMatches(operation.TargetName, operation.TargetDescription) {
		if !profileMatches(operation.PreviousName, operation.PreviousDescription) {
			return OpenMausBot{}, domain.NewError(domain.CodeConflict, "OpenMausBot profile changed outside the pending update")
		}
		updated, updateErr := s.runtime.UpdateOpenMausBot(ctx, operation.OwnerID, operation.BotID, operation.TargetName, operation.TargetDescription)
		if updateErr == nil && updated.ID == operation.BotID && updated.Name == operation.TargetName && updated.Description == operation.TargetDescription {
			runtimeBot = updated
		} else {
			observed, readErr := s.runtime.GetOpenMausBot(ctx, operation.OwnerID, operation.BotID)
			if readErr != nil {
				if updateErr != nil {
					return OpenMausBot{}, openMausBotUnavailable(updateErr)
				}
				return OpenMausBot{}, openMausBotUnavailable(readErr)
			}
			runtimeBot = observed
			if runtimeBot.ID != operation.BotID {
				return OpenMausBot{}, domain.NewError(domain.CodeConflict, "OpenMausBot returned a different Bot identity")
			}
			if !profileMatches(operation.TargetName, operation.TargetDescription) {
				if profileMatches(operation.PreviousName, operation.PreviousDescription) && updateErr != nil {
					return OpenMausBot{}, openMausBotUnavailable(updateErr)
				}
				return OpenMausBot{}, domain.NewError(domain.CodeConflict, "OpenMausBot profile could not be confirmed")
			}
		}
	}
	if _, err := s.store.CompleteOpenMausBotProfileSync(ctx, operation); err != nil {
		return OpenMausBot{}, err
	}
	return s.store.GetOpenMausBot(ctx, operation.OwnerID, operation.BotID)
}

func openMausBotUnavailable(err error) error {
	if code := domain.CodeOf(err); code == domain.CodeNotFound || code == domain.CodeConflict || code == domain.CodeInvalidArgument || code == domain.CodeForbidden {
		return err
	}
	return domain.NewError(domain.CodeHostNotReady, "OpenMausBot runtime is unavailable")
}

func openMausBotID(ownerID, requestKey string) string {
	digest := sha256.Sum256([]byte(ownerID + "\x00" + requestKey))
	return "bot_" + hex.EncodeToString(digest[:16])
}

func validOpenMausBotID(value string) bool {
	return domain.ValidBotProfileID(value)
}
