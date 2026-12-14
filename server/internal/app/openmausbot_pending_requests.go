package app

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

const (
	OpenMausBotPendingRequestDefaultLimit = 20
	OpenMausBotPendingRequestMaxLimit     = 50
	OpenMausBotPendingRequestMaxCursor    = 2048
	openMausBotPendingRequestMaxOptions   = 8
)

// OpenMausBotRuntimePendingRequest is the bounded, typed projection returned
// by the managed OpenMausBot inbox. It intentionally contains no raw card or
// tool arguments.
type OpenMausBotRuntimePendingRequest struct {
	BotID     string
	ThreadID  string
	RequestID string
	MessageID string
	Kind      OpenMausBotRequestKind
	Title     string
	Summary   string
	Tool      string
	Options   []string
	CreatedAt time.Time
}

type OpenMausBotRuntimePendingRequestPage struct {
	Items        []OpenMausBotRuntimePendingRequest
	PendingCount int
	NextCursor   string
	HasMore      bool
	AsOf         time.Time
}

type OpenMausBotPendingRequestRuntime interface {
	ListOpenMausBotPendingRequests(context.Context, string, []string, int, string) (OpenMausBotRuntimePendingRequestPage, error)
}

// OpenMausBotPendingRequest is the Morde-owned identity projection exposed to
// clients. Runtime Bot and thread identifiers are deliberately replaced by
// Morde's owner-scoped Bot and conversation identifiers.
type OpenMausBotPendingRequest struct {
	BotID          string
	BotName        string
	ConversationID string
	RequestID      string
	MessageID      string
	Kind           OpenMausBotRequestKind
	Title          string
	Summary        string
	Tool           string
	Options        []string
	At             time.Time
}

type OpenMausBotPendingRequestPage struct {
	Items        []OpenMausBotPendingRequest
	PendingCount int
	NextCursor   string
	HasMore      bool
	AsOf         time.Time
}

// ListPendingRequests returns only requests whose runtime Bot and thread map
// to active, owner-scoped Morde records. Any contradictory or unmapped runtime
// identity fails the whole read so a mapping defect cannot look like an empty
// inbox or disclose another identity.
func (s *OpenMausBotService) ListPendingRequests(ctx context.Context, principal identity.Principal,
	limit int, cursor string) (OpenMausBotPendingRequestPage, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskRead); err != nil {
		return OpenMausBotPendingRequestPage{}, err
	}
	if limit < 1 || limit > OpenMausBotPendingRequestMaxLimit {
		return OpenMausBotPendingRequestPage{}, domain.InvalidArgument("limit", "pending request limit is invalid")
	}
	if !validOpenMausBotPendingCursor(cursor) {
		return OpenMausBotPendingRequestPage{}, domain.InvalidArgument("cursor", "pending request cursor is invalid")
	}

	bots, err := s.store.ListOpenMausBots(ctx, principal.UserID)
	if err != nil {
		return OpenMausBotPendingRequestPage{}, err
	}
	activeBots := make(map[string]OpenMausBot)
	seenMordeBotIDs := make(map[string]struct{})
	botIDs := make([]string, 0, len(bots))
	for _, bot := range bots {
		if bot.OwnerID != principal.UserID {
			return OpenMausBotPendingRequestPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot ownership mapping is invalid")
		}
		if bot.State != OpenMausBotActive {
			continue
		}
		if !validOpenMausBotID(bot.ID) || !validOpenMausBotID(bot.RuntimeID) || !validOpenMausBotPendingText(bot.Name, 80, false) {
			return OpenMausBotPendingRequestPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot identity mapping is invalid")
		}
		if _, duplicate := seenMordeBotIDs[bot.ID]; duplicate {
			return OpenMausBotPendingRequestPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot Bot mapping is ambiguous")
		}
		seenMordeBotIDs[bot.ID] = struct{}{}
		if _, duplicate := activeBots[bot.RuntimeID]; duplicate {
			return OpenMausBotPendingRequestPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot runtime identity is ambiguous")
		}
		activeBots[bot.RuntimeID] = bot
		botIDs = append(botIDs, bot.RuntimeID)
	}
	if len(botIDs) == 0 {
		if cursor != "" {
			return OpenMausBotPendingRequestPage{}, domain.InvalidArgument("cursor", "pending request cursor no longer matches the active Bot set")
		}
		return OpenMausBotPendingRequestPage{Items: []OpenMausBotPendingRequest{}, AsOf: time.Now().UTC()}, nil
	}

	runtime, ok := s.runtime.(OpenMausBotPendingRequestRuntime)
	if !ok {
		return OpenMausBotPendingRequestPage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot pending request reads are unavailable")
	}
	conversationsByBot := make(map[string]map[string]string, len(activeBots))
	for runtimeBotID, bot := range activeBots {
		conversations, listErr := s.conversationStore.ListOpenMausBotConversations(ctx, principal.UserID, bot.ID)
		if listErr != nil {
			return OpenMausBotPendingRequestPage{}, listErr
		}
		mapped := make(map[string]string)
		seenConversationIDs := make(map[string]struct{})
		for _, conversation := range conversations {
			if conversation.OwnerID != principal.UserID || conversation.BotID != bot.ID {
				return OpenMausBotPendingRequestPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot conversation ownership mapping is invalid")
			}
			if conversation.State != OpenMausBotConversationActive {
				continue
			}
			if !domain.ValidConversationID(conversation.ID) || !validOpenMausBotThreadID(conversation.RuntimeID) {
				return OpenMausBotPendingRequestPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot conversation identity mapping is invalid")
			}
			if _, duplicate := mapped[conversation.RuntimeID]; duplicate {
				return OpenMausBotPendingRequestPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot conversation mapping is ambiguous")
			}
			if _, duplicate := seenConversationIDs[conversation.ID]; duplicate {
				return OpenMausBotPendingRequestPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot conversation mapping is ambiguous")
			}
			seenConversationIDs[conversation.ID] = struct{}{}
			mapped[conversation.RuntimeID] = conversation.ID
		}
		conversationsByBot[runtimeBotID] = mapped
	}

	page, err := runtime.ListOpenMausBotPendingRequests(ctx, principal.UserID, botIDs, limit, cursor)
	if err != nil {
		return OpenMausBotPendingRequestPage{}, openMausBotUnavailable(err)
	}
	if err := validateOpenMausBotRuntimePendingRequestPage(page, limit); err != nil {
		return OpenMausBotPendingRequestPage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid pending request page")
	}

	result := OpenMausBotPendingRequestPage{Items: make([]OpenMausBotPendingRequest, 0, len(page.Items)), PendingCount: page.PendingCount,
		NextCursor: page.NextCursor, HasMore: page.HasMore, AsOf: page.AsOf}
	seen := make(map[string]struct{}, len(page.Items))
	for _, item := range page.Items {
		bot, allowed := activeBots[item.BotID]
		if !allowed {
			return OpenMausBotPendingRequestPage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an unmapped pending request Bot")
		}
		conversationID, mapped := conversationsByBot[item.BotID][item.ThreadID]
		if !mapped {
			return OpenMausBotPendingRequestPage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an unmapped pending request conversation")
		}
		if err := validateOpenMausBotRuntimePendingRequest(item); err != nil {
			return OpenMausBotPendingRequestPage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid pending request")
		}
		key := bot.ID + "\x00" + conversationID + "\x00" + item.RequestID
		if _, duplicate := seen[key]; duplicate {
			return OpenMausBotPendingRequestPage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned a duplicate pending request")
		}
		seen[key] = struct{}{}
		result.Items = append(result.Items, OpenMausBotPendingRequest{BotID: bot.ID, BotName: bot.Name, ConversationID: conversationID,
			RequestID: item.RequestID, MessageID: item.MessageID, Kind: item.Kind, Title: item.Title, Summary: item.Summary,
			Tool: item.Tool, Options: append([]string{}, item.Options...), At: item.CreatedAt})
	}
	return result, nil
}

func validOpenMausBotPendingCursor(value string) bool {
	if len(value) > OpenMausBotPendingRequestMaxCursor || !utf8.ValidString(value) || strings.ContainsAny(value, "\x00\r\n") {
		return false
	}
	return true
}

func validateOpenMausBotRuntimePendingRequestPage(page OpenMausBotRuntimePendingRequestPage, limit int) error {
	if page.Items == nil || len(page.Items) > limit || page.PendingCount < len(page.Items) || page.PendingCount < 0 ||
		!validOpenMausBotPendingCursor(page.NextCursor) || page.HasMore != (page.NextCursor != "") || page.AsOf.IsZero() ||
		page.AsOf.Year() < 2000 || page.AsOf.Year() > 9999 {
		return domain.NewError(domain.CodeHostNotReady, "invalid pending request page metadata")
	}
	return nil
}

func validateOpenMausBotRuntimePendingRequest(item OpenMausBotRuntimePendingRequest) error {
	if !validOpenMausBotID(item.BotID) || !validOpenMausBotThreadID(item.ThreadID) || !validOpenMausBotRequestID(item.RequestID) ||
		!validOpenMausBotClientMessageID(item.MessageID) || (item.Kind != OpenMausBotRequestPermission && item.Kind != OpenMausBotRequestQuestion) ||
		!validOpenMausBotPendingText(item.Title, 1000, false) || !validOpenMausBotPendingText(item.Summary, 10_000, true) ||
		!validOpenMausBotPendingText(item.Tool, 256, true) || len(item.Options) > openMausBotPendingRequestMaxOptions ||
		item.CreatedAt.IsZero() || item.CreatedAt.Year() < 2000 || item.CreatedAt.Year() > 9999 {
		return domain.NewError(domain.CodeHostNotReady, "invalid pending request item")
	}
	if item.Kind == OpenMausBotRequestPermission && item.Tool == "" {
		return domain.NewError(domain.CodeHostNotReady, "permission request is missing its tool")
	}
	if item.Options == nil {
		return domain.NewError(domain.CodeHostNotReady, "pending request options are missing")
	}
	if item.Kind == OpenMausBotRequestPermission && (len(item.Options) != 2 || item.Options[0] != "Allow" || item.Options[1] != "Deny") {
		return domain.NewError(domain.CodeHostNotReady, "permission request options are invalid")
	}
	for _, option := range item.Options {
		if !validOpenMausBotPendingText(option, 256, false) {
			return domain.NewError(domain.CodeHostNotReady, "invalid pending request option")
		}
	}
	return nil
}

func validOpenMausBotPendingText(value string, maxRunes int, emptyAllowed bool) bool {
	if !utf8.ValidString(value) || (!emptyAllowed && strings.TrimSpace(value) == "") || utf8.RuneCountInString(value) > maxRunes || strings.ContainsRune(value, '\x00') {
		return false
	}
	return true
}
