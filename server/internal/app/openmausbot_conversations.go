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

type OpenMausBotConversationState string

const (
	OpenMausBotConversationCreating OpenMausBotConversationState = "creating"
	OpenMausBotConversationActive   OpenMausBotConversationState = "active"
	OpenMausBotConversationDeleting OpenMausBotConversationState = "deleting"
	OpenMausBotConversationDeleted  OpenMausBotConversationState = "deleted"
)

type OpenMausBotConversation struct {
	ID                string
	OwnerID           string
	BotID             string
	RuntimeID         string
	CreateRequestKey  string
	ForkSourceID      string
	Mark              OpenMausBotConversationMark
	ParticipantBotIDs []string
	Title             string
	State             OpenMausBotConversationState
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

type CreateOpenMausBotConversationCommand struct {
	BotID          string
	Title          string
	IdempotencyKey string
}

type PatchOpenMausBotConversationCommand struct {
	BotID          string
	ConversationID string
	Title          string
}

func (s *OpenMausBotService) CreateConversation(ctx context.Context, principal identity.Principal, command CreateOpenMausBotConversationCommand) (OpenMausBotConversation, bool, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskSubmit); err != nil {
		return OpenMausBotConversation{}, false, err
	}
	if !validOpenMausBotID(command.BotID) {
		return OpenMausBotConversation{}, false, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	command.Title = strings.TrimSpace(command.Title)
	if !utf8.ValidString(command.Title) || utf8.RuneCountInString(command.Title) < 1 || utf8.RuneCountInString(command.Title) > 80 {
		return OpenMausBotConversation{}, false, domain.InvalidArgument("title", "conversation title is invalid")
	}
	if err := validateIdempotencyKey(command.IdempotencyKey); err != nil {
		return OpenMausBotConversation{}, false, err
	}
	bot, err := s.activeBot(ctx, principal.UserID, command.BotID)
	if err != nil {
		return OpenMausBotConversation{}, false, err
	}
	payload, err := json.Marshal(struct {
		BotID string `json:"bot_id"`
		Title string `json:"title"`
	}{command.BotID, command.Title})
	if err != nil {
		return OpenMausBotConversation{}, false, err
	}
	requestHash := sha256.Sum256(payload)
	id, err := domain.NewConversationID()
	if err != nil {
		return OpenMausBotConversation{}, false, err
	}
	value, replayed, err := s.conversationStore.ReserveOpenMausBotConversation(ctx, principal.UserID, command.BotID,
		id, command.IdempotencyKey, requestHash[:], command.Title)
	if err != nil {
		return OpenMausBotConversation{}, false, err
	}
	if value.State == OpenMausBotConversationDeleted || value.State == OpenMausBotConversationDeleting {
		return OpenMausBotConversation{}, false, domain.NewError(domain.CodeConflict, "conversation deletion is already in progress")
	}
	if value.State == OpenMausBotConversationActive {
		return value, replayed, nil
	}
	value, err = s.ensureConversation(ctx, bot, value)
	if err != nil {
		return OpenMausBotConversation{}, false, err
	}
	return value, replayed, nil
}

func (s *OpenMausBotService) ListConversations(ctx context.Context, principal identity.Principal, botID string) ([]OpenMausBotConversation, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskRead); err != nil {
		return nil, err
	}
	bot, err := s.activeBot(ctx, principal.UserID, botID)
	if err != nil {
		return nil, err
	}
	values, err := s.conversationStore.ListOpenMausBotConversations(ctx, principal.UserID, botID)
	if err != nil {
		return nil, err
	}
	for index := range values {
		if values[index].State != OpenMausBotConversationCreating {
			continue
		}
		values[index], err = s.ensureConversation(ctx, bot, values[index])
		if err != nil {
			return nil, err
		}
	}
	runtimeValues, err := s.runtime.ListOpenMausBotConversations(ctx, principal.UserID, bot.RuntimeID)
	if err != nil {
		return nil, openMausBotUnavailable(err)
	}
	runtimeByID := make(map[string]OpenMausBotRuntimeConversation, len(runtimeValues))
	for _, value := range runtimeValues {
		if validOpenMausBotThreadID(value.ID) {
			runtimeByID[value.ID] = value
		}
	}
	result := make([]OpenMausBotConversation, 0, len(values))
	for _, value := range values {
		runtimeValue, found := runtimeByID[value.RuntimeID]
		if !found {
			if err := s.conversationStore.SetOpenMausBotConversationState(ctx, principal.UserID, botID, value.ID, OpenMausBotConversationDeleted); err != nil {
				return nil, err
			}
			continue
		}
		if runtimeValue.Title != "" && runtimeValue.Title != value.Title {
			if value, err = s.conversationStore.UpdateOpenMausBotConversationTitle(ctx, principal.UserID, botID, value.ID, runtimeValue.Title); err != nil {
				return nil, err
			}
		}
		value = projectRuntimeConversation(value, runtimeValue)
		result = append(result, value)
	}
	return result, nil
}

func (s *OpenMausBotService) GetConversation(ctx context.Context, principal identity.Principal, botID, conversationID string) (OpenMausBotConversation, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskRead); err != nil {
		return OpenMausBotConversation{}, err
	}
	bot, err := s.activeBot(ctx, principal.UserID, botID)
	if err != nil {
		return OpenMausBotConversation{}, err
	}
	value, err := s.conversationStore.GetOpenMausBotConversation(ctx, principal.UserID, botID, conversationID)
	if err != nil {
		return OpenMausBotConversation{}, err
	}
	if value.State == OpenMausBotConversationDeleted || value.State == OpenMausBotConversationDeleting {
		return OpenMausBotConversation{}, domain.NewError(domain.CodeNotFound, "conversation not found")
	}
	if value.State == OpenMausBotConversationCreating {
		return s.ensureConversation(ctx, bot, value)
	}
	runtimeValues, err := s.runtime.ListOpenMausBotConversations(ctx, principal.UserID, bot.RuntimeID)
	if err != nil {
		return OpenMausBotConversation{}, openMausBotUnavailable(err)
	}
	for _, runtimeValue := range runtimeValues {
		if runtimeValue.ID != value.RuntimeID {
			continue
		}
		value = projectRuntimeConversation(value, runtimeValue)
		return value, nil
	}
	if err := s.conversationStore.SetOpenMausBotConversationState(ctx, principal.UserID, botID, conversationID, OpenMausBotConversationDeleted); err != nil {
		return OpenMausBotConversation{}, err
	}
	return OpenMausBotConversation{}, domain.NewError(domain.CodeNotFound, "conversation not found")
}

func (s *OpenMausBotService) PatchConversation(ctx context.Context, principal identity.Principal, command PatchOpenMausBotConversationCommand) (OpenMausBotConversation, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskSubmit); err != nil {
		return OpenMausBotConversation{}, err
	}
	if !validOpenMausBotID(command.BotID) || !domain.ValidConversationID(command.ConversationID) {
		return OpenMausBotConversation{}, domain.NewError(domain.CodeNotFound, "conversation not found")
	}
	command.Title = strings.TrimSpace(command.Title)
	if !utf8.ValidString(command.Title) || utf8.RuneCountInString(command.Title) < 1 || utf8.RuneCountInString(command.Title) > 80 {
		return OpenMausBotConversation{}, domain.InvalidArgument("title", "conversation title is invalid")
	}
	bot, err := s.activeBot(ctx, principal.UserID, command.BotID)
	if err != nil {
		return OpenMausBotConversation{}, err
	}
	value, err := s.conversationStore.GetOpenMausBotConversation(ctx, principal.UserID, command.BotID, command.ConversationID)
	if err != nil {
		return OpenMausBotConversation{}, err
	}
	if value.State != OpenMausBotConversationActive {
		return OpenMausBotConversation{}, domain.NewError(domain.CodeConflict, "conversation is not active")
	}
	runtimeValue, err := s.runtime.UpdateOpenMausBotConversation(ctx, principal.UserID, bot.RuntimeID, value.RuntimeID, command.Title)
	if err != nil {
		return OpenMausBotConversation{}, openMausBotUnavailable(err)
	}
	if runtimeValue.ID != value.RuntimeID {
		return OpenMausBotConversation{}, domain.NewError(domain.CodeConflict, "OpenMausBot returned a different conversation identity")
	}
	value, err = s.conversationStore.UpdateOpenMausBotConversationTitle(ctx, principal.UserID, command.BotID, command.ConversationID, command.Title)
	if err != nil {
		return OpenMausBotConversation{}, err
	}
	return projectRuntimeConversation(value, runtimeValue), nil
}

func (s *OpenMausBotService) DeleteConversation(ctx context.Context, principal identity.Principal, botID, conversationID, confirmation string) error {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskSubmit); err != nil {
		return err
	}
	if !validOpenMausBotID(botID) || !domain.ValidConversationID(conversationID) || confirmation != conversationID {
		return domain.InvalidArgument("confirmation", "conversation deletion confirmation must match the conversation ID")
	}
	bot, err := s.activeBot(ctx, principal.UserID, botID)
	if err != nil {
		return err
	}
	value, err := s.conversationStore.GetOpenMausBotConversation(ctx, principal.UserID, botID, conversationID)
	if err != nil {
		return err
	}
	if value.State == OpenMausBotConversationDeleted {
		return nil
	}
	runtimeValues, err := s.runtime.ListOpenMausBotConversations(ctx, principal.UserID, bot.RuntimeID)
	if err != nil {
		return openMausBotUnavailable(err)
	}
	found := false
	for _, runtimeValue := range runtimeValues {
		if runtimeValue.ID == value.RuntimeID {
			found = true
			if runtimeValue.Busy {
				return domain.NewError(domain.CodeConflict, "stop running work before deleting this conversation")
			}
			break
		}
	}
	if !found {
		return s.conversationStore.SetOpenMausBotConversationState(ctx, principal.UserID, botID, conversationID, OpenMausBotConversationDeleted)
	}
	if err := s.conversationStore.SetOpenMausBotConversationState(ctx, principal.UserID, botID, conversationID, OpenMausBotConversationDeleting); err != nil {
		return err
	}
	if err := s.runtime.DeleteOpenMausBotConversation(ctx, principal.UserID, bot.RuntimeID, value.RuntimeID); err != nil {
		return openMausBotUnavailable(err)
	}
	return s.conversationStore.SetOpenMausBotConversationState(ctx, principal.UserID, botID, conversationID, OpenMausBotConversationDeleted)
}

func (s *OpenMausBotService) activeBot(ctx context.Context, ownerID, botID string) (OpenMausBot, error) {
	if !validOpenMausBotID(botID) {
		return OpenMausBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	value, err := s.store.GetOpenMausBot(ctx, ownerID, botID)
	if err != nil {
		return OpenMausBot{}, err
	}
	if value.State == OpenMausBotCreating {
		value, err = s.ensureCreated(ctx, value)
		if err != nil {
			return OpenMausBot{}, err
		}
	}
	if value.State != OpenMausBotActive {
		return OpenMausBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	return value, nil
}

func (s *OpenMausBotService) ensureConversation(ctx context.Context, bot OpenMausBot, value OpenMausBotConversation) (OpenMausBotConversation, error) {
	if value.ForkSourceID != "" {
		return OpenMausBotConversation{}, domain.NewError(domain.CodeHostNotReady, "conversation fork result is unconfirmed")
	}
	runtimeValue, err := s.runtime.CreateOpenMausBotConversation(ctx, value.OwnerID, bot.RuntimeID, value.Title,
		openMausBotConversationSendID(value.OwnerID, value.BotID, value.CreateRequestKey))
	if err != nil {
		return OpenMausBotConversation{}, openMausBotUnavailable(err)
	}
	if !validOpenMausBotThreadID(runtimeValue.ID) {
		return OpenMausBotConversation{}, domain.NewError(domain.CodeConflict, "OpenMausBot returned an invalid conversation identity")
	}
	value, err = s.conversationStore.ActivateOpenMausBotConversation(ctx, value.OwnerID, value.BotID, value.ID, runtimeValue.ID, value.Title)
	if err != nil {
		return OpenMausBotConversation{}, err
	}
	return projectRuntimeConversation(value, runtimeValue), nil
}

func projectRuntimeConversation(value OpenMausBotConversation, runtimeValue OpenMausBotRuntimeConversation) OpenMausBotConversation {
	if runtimeValue.Title != "" {
		value.Title = runtimeValue.Title
	}
	if !runtimeValue.CreatedAt.IsZero() {
		value.CreatedAt = runtimeValue.CreatedAt
	}
	if !runtimeValue.UpdatedAt.IsZero() {
		value.UpdatedAt = runtimeValue.UpdatedAt
	}
	return value
}

func openMausBotConversationSendID(ownerID, botID, requestKey string) string {
	digest := sha256.Sum256([]byte(ownerID + "\x00" + botID + "\x00" + requestKey))
	return hex.EncodeToString(digest[:])
}

func validOpenMausBotThreadID(value string) bool {
	if len(value) < 8 || len(value) > 128 {
		return false
	}
	for i := 0; i < len(value); i++ {
		char := value[i]
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') && char != '_' && char != '-' {
			return false
		}
	}
	return true
}
