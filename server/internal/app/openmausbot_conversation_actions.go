package app

import (
	"context"
	"crypto/sha256"
	"strings"
	"time"
	"unicode/utf8"

	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type OpenMausBotConversationMark string

const (
	OpenMausBotConversationUnmarked OpenMausBotConversationMark = "none"
	OpenMausBotConversationPinned   OpenMausBotConversationMark = "pinned"
	OpenMausBotConversationArchived OpenMausBotConversationMark = "archived"
)

type PatchOpenMausBotPreferencesCommand struct {
	BotID, ConversationID string
	Mark                  *OpenMausBotConversationMark
	ParticipantBotIDs     []string // nil preserves the saved set; an empty list clears it.
}

type ForkOpenMausBotConversationCommand struct {
	BotID, ConversationID, IdempotencyKey string
}

type openMausBotPreferencesStore interface {
	PatchOpenMausBotPreferences(context.Context, string, PatchOpenMausBotPreferencesCommand) (OpenMausBotConversation, error)
}

type openMausBotForkStore interface {
	ReserveOpenMausBotFork(context.Context, string, string, string, string, []byte, string, string) (OpenMausBotConversation, bool, error)
}

type openMausBotForkRuntime interface {
	ForkOpenMausBotConversation(context.Context, string, string, string) (OpenMausBotRuntimeConversation, error)
}

func (s *OpenMausBotService) ListConversationPreferences(ctx context.Context, principal identity.Principal, botID string) ([]OpenMausBotConversation, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskRead); err != nil {
		return nil, err
	}
	if _, err := s.activeBot(ctx, principal.UserID, botID); err != nil {
		return nil, err
	}
	return s.conversationStore.ListOpenMausBotConversations(ctx, principal.UserID, botID)
}

func (s *OpenMausBotService) PatchConversationPreferences(ctx context.Context, principal identity.Principal, cmd PatchOpenMausBotPreferencesCommand) (OpenMausBotConversation, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskSubmit); err != nil {
		return OpenMausBotConversation{}, err
	}
	if !domain.ValidConversationID(cmd.ConversationID) || !validOpenMausBotID(cmd.BotID) {
		return OpenMausBotConversation{}, domain.NewError(domain.CodeNotFound, "conversation not found")
	}
	if cmd.Mark == nil && cmd.ParticipantBotIDs == nil {
		return OpenMausBotConversation{}, domain.InvalidArgument("preferences", "empty conversation preference update")
	}
	if cmd.Mark != nil {
		switch *cmd.Mark {
		case OpenMausBotConversationUnmarked, OpenMausBotConversationArchived, OpenMausBotConversationPinned:
		default:
			return OpenMausBotConversation{}, domain.InvalidArgument("mark", "invalid conversation mark")
		}
	}
	if len(cmd.ParticipantBotIDs) > 16 {
		return OpenMausBotConversation{}, domain.InvalidArgument("participant_bot_ids", "too many participants")
	}
	seen := map[string]bool{cmd.BotID: true}
	for _, id := range cmd.ParticipantBotIDs {
		if !validOpenMausBotID(id) || seen[id] {
			return OpenMausBotConversation{}, domain.InvalidArgument("participant_bot_ids", "invalid participant")
		}
		seen[id] = true
	}
	store, ok := s.conversationStore.(openMausBotPreferencesStore)
	if !ok {
		return OpenMausBotConversation{}, domain.NewError(domain.CodeHostNotReady, "conversation preferences unavailable")
	}
	return store.PatchOpenMausBotPreferences(ctx, principal.UserID, cmd)
}

func (s *OpenMausBotService) ForkConversation(ctx context.Context, principal identity.Principal, cmd ForkOpenMausBotConversationCommand) (OpenMausBotConversation, bool, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskSubmit); err != nil {
		return OpenMausBotConversation{}, false, err
	}
	if err := validateConversationPrincipal(principal, identity.ScopeTaskRead); err != nil {
		return OpenMausBotConversation{}, false, err
	}
	if !domain.ValidConversationID(cmd.ConversationID) {
		return OpenMausBotConversation{}, false, domain.NewError(domain.CodeNotFound, "conversation not found")
	}
	if err := validateIdempotencyKey(cmd.IdempotencyKey); err != nil {
		return OpenMausBotConversation{}, false, err
	}
	store, hasStore := s.conversationStore.(openMausBotForkStore)
	runtime, hasRuntime := s.runtime.(openMausBotForkRuntime)
	if !hasStore || !hasRuntime {
		return OpenMausBotConversation{}, false, domain.NewError(domain.CodeHostNotReady, "fork unavailable")
	}
	owner := principal.UserID
	bot, err := s.activeBot(ctx, owner, cmd.BotID)
	if err != nil {
		return OpenMausBotConversation{}, false, err
	}
	source, err := s.conversationStore.GetOpenMausBotConversation(ctx, owner, cmd.BotID, cmd.ConversationID)
	if err != nil {
		return OpenMausBotConversation{}, false, err
	}
	if source.State != OpenMausBotConversationActive || !validOpenMausBotThreadID(source.RuntimeID) {
		return OpenMausBotConversation{}, false, domain.NewError(domain.CodeNotFound, "conversation not found")
	}
	id, err := domain.NewConversationID()
	if err != nil {
		return OpenMausBotConversation{}, false, err
	}
	digest := sha256.Sum256([]byte("fork\x00" + cmd.ConversationID))
	title := []rune(source.Title)
	if len(title) > 75 {
		title = title[:75]
	}
	value, replay, err := store.ReserveOpenMausBotFork(ctx, owner, cmd.BotID, id, cmd.IdempotencyKey, digest[:], string(title)+" · 分支", cmd.ConversationID)
	if err != nil {
		return OpenMausBotConversation{}, false, err
	}
	// The upstream fork endpoint has no idempotency key. A lost receipt must never
	// reissue the fork, nor enter ordinary blank-thread recovery during a list read.
	if replay {
		switch value.State {
		case OpenMausBotConversationActive:
			return value, true, nil
		case OpenMausBotConversationCreating:
			return OpenMausBotConversation{}, true, domain.NewError(domain.CodeHostNotReady, "conversation fork result is unconfirmed")
		default:
			return OpenMausBotConversation{}, true, domain.NewError(domain.CodeConflict, "conversation fork unavailable")
		}
	}
	result, err := runtime.ForkOpenMausBotConversation(ctx, owner, bot.RuntimeID, source.RuntimeID)
	commitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err != nil {
		if code := domain.CodeOf(err); code == domain.CodeConflict || code == domain.CodeForbidden {
			if finishErr := s.conversationStore.SetOpenMausBotConversationState(commitCtx, owner, cmd.BotID, id, OpenMausBotConversationDeleted); finishErr != nil {
				return OpenMausBotConversation{}, false, finishErr
			}
		}
		return OpenMausBotConversation{}, false, openMausBotUnavailable(err)
	}
	if result.ID == source.RuntimeID || !validOpenMausBotThreadID(result.ID) {
		return OpenMausBotConversation{}, false, domain.NewError(domain.CodeHostNotReady, "unconfirmed fork identity")
	}
	if name := strings.TrimSpace(result.Title); name != "" && utf8.RuneCountInString(name) <= 80 {
		value.Title = name
	}
	value, err = s.conversationStore.ActivateOpenMausBotConversation(commitCtx, owner, cmd.BotID, id, result.ID, value.Title)
	return value, false, err
}
