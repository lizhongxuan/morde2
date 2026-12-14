package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type openMausBotPendingRuntimeStub struct {
	*openMausBotRuntimeStub
	page      OpenMausBotRuntimePendingRequestPage
	err       error
	ownerID   string
	botIDs    []string
	limit     int
	cursor    string
	callCount int
}

func (r *openMausBotPendingRuntimeStub) ListOpenMausBotPendingRequests(_ context.Context, ownerID string, botIDs []string,
	limit int, cursor string) (OpenMausBotRuntimePendingRequestPage, error) {
	r.ownerID, r.botIDs, r.limit, r.cursor = ownerID, append([]string(nil), botIDs...), limit, cursor
	r.callCount++
	return r.page, r.err
}

func newOpenMausBotPendingRequestTestService(t *testing.T, page OpenMausBotRuntimePendingRequestPage) (*OpenMausBotService, *openMausBotPendingRuntimeStub, identity.Principal, OpenMausBot, OpenMausBotConversation) {
	t.Helper()
	const ownerID = "u1234567"
	principal := openMausBotTestPrincipal(ownerID)
	bot := OpenMausBot{ID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", OwnerID: ownerID,
		RuntimeID: "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Name: "Research", State: OpenMausBotActive}
	conversation := OpenMausBotConversation{ID: "c1234567", OwnerID: ownerID, BotID: bot.ID,
		RuntimeID: "thread_12345678", Title: "Inbox thread", State: OpenMausBotConversationActive}
	store := newOpenMausBotStoreStub()
	store.values[ownerID+"/"+bot.ID] = bot
	store.conversations[ownerID+"/"+bot.ID+"/"+conversation.ID] = conversation
	runtime := &openMausBotPendingRuntimeStub{openMausBotRuntimeStub: newOpenMausBotRuntimeStub(), page: page}
	service, err := NewOpenMausBotService(store, runtime)
	if err != nil {
		t.Fatal(err)
	}
	return service, runtime, principal, bot, conversation
}

func validOpenMausBotPendingRuntimePage(botID, threadID string) OpenMausBotRuntimePendingRequestPage {
	now := time.Date(2026, 12, 13, 1, 2, 3, 0, time.UTC)
	return OpenMausBotRuntimePendingRequestPage{Items: []OpenMausBotRuntimePendingRequest{{BotID: botID, ThreadID: threadID,
		RequestID: "request_1234", MessageID: "message_1234", Kind: OpenMausBotRequestPermission, Title: "Allow file read?",
		Summary: "Research needs read access", Tool: "read_file", Options: []string{"Allow", "Deny"}, CreatedAt: now}},
		PendingCount: 1, AsOf: now}
}

func TestListPendingRequestsMapsOnlyOwnerActiveIdentitiesAndPassesOpaqueCursor(t *testing.T) {
	page := validOpenMausBotPendingRuntimePage("bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "thread_12345678")
	service, runtime, principal, bot, conversation := newOpenMausBotPendingRequestTestService(t, page)
	result, err := service.ListPendingRequests(context.Background(), principal, 17, "signed.cursor-token")
	if err != nil {
		t.Fatal(err)
	}
	if runtime.callCount != 1 || runtime.ownerID != principal.UserID || len(runtime.botIDs) != 1 || runtime.botIDs[0] != bot.RuntimeID ||
		runtime.limit != 17 || runtime.cursor != "signed.cursor-token" {
		t.Fatalf("runtime scope = owner %q bots %v limit=%d cursor=%q calls=%d", runtime.ownerID, runtime.botIDs, runtime.limit, runtime.cursor, runtime.callCount)
	}
	if len(result.Items) != 1 {
		t.Fatalf("projected item count = %d", len(result.Items))
	}
	item := result.Items[0]
	if item.BotID != bot.ID || item.BotName != bot.Name || item.ConversationID != conversation.ID || item.RequestID != "request_1234" ||
		item.MessageID != "message_1234" || item.Kind != OpenMausBotRequestPermission || item.Title != "Allow file read?" ||
		item.Tool != "read_file" || len(item.Options) != 2 || item.Options[0] != "Allow" || !item.At.Equal(page.Items[0].CreatedAt) ||
		result.PendingCount != 1 || result.HasMore || result.NextCursor != "" || !result.AsOf.Equal(page.AsOf) {
		t.Fatalf("mapped projection = %+v page=%+v", item, result)
	}
}

func TestListPendingRequestsFailsClosedForUnmappedRuntimeIdentityAndRuntimeErrors(t *testing.T) {
	t.Run("unmapped bot", func(t *testing.T) {
		page := validOpenMausBotPendingRuntimePage("bot_cccccccccccccccccccccccccccccccc", "thread_12345678")
		service, _, principal, _, _ := newOpenMausBotPendingRequestTestService(t, page)
		if _, err := service.ListPendingRequests(context.Background(), principal, 20, ""); domain.CodeOf(err) != domain.CodeHostNotReady {
			t.Fatalf("unmapped runtime Bot error = %v", err)
		}
	})
	t.Run("unmapped conversation", func(t *testing.T) {
		page := validOpenMausBotPendingRuntimePage("bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "thread_missing_1")
		service, _, principal, _, _ := newOpenMausBotPendingRequestTestService(t, page)
		if _, err := service.ListPendingRequests(context.Background(), principal, 20, ""); domain.CodeOf(err) != domain.CodeHostNotReady {
			t.Fatalf("unmapped runtime conversation error = %v", err)
		}
	})
	t.Run("runtime error is not empty success", func(t *testing.T) {
		service, runtime, principal, _, _ := newOpenMausBotPendingRequestTestService(t, OpenMausBotRuntimePendingRequestPage{})
		runtime.err = errors.New("runtime unavailable")
		result, err := service.ListPendingRequests(context.Background(), principal, 20, "")
		if err == nil || len(result.Items) != 0 || domain.CodeOf(err) != domain.CodeHostNotReady {
			t.Fatalf("runtime failure was not returned: result=%+v err=%v", result, err)
		}
	})
}

func TestListPendingRequestsRequiresTaskReadAndValidRuntimePage(t *testing.T) {
	page := validOpenMausBotPendingRuntimePage("bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "thread_12345678")
	service, _, principal, _, _ := newOpenMausBotPendingRequestTestService(t, page)
	noRead := identity.Principal{UserID: principal.UserID, Role: identity.RoleUser, Kind: identity.KindAPIKey, TokenID: principal.TokenID}
	if _, err := service.ListPendingRequests(context.Background(), noRead, 20, ""); domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("missing TaskRead scope error = %v", err)
	}
	if _, err := service.ListPendingRequests(context.Background(), principal, 51, ""); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("oversized limit error = %v", err)
	}
	page.Items[0].Kind = OpenMausBotRequestUnknown
	service, _, principal, _, _ = newOpenMausBotPendingRequestTestService(t, page)
	if _, err := service.ListPendingRequests(context.Background(), principal, 20, ""); domain.CodeOf(err) != domain.CodeHostNotReady {
		t.Fatalf("unknown request kind error = %v", err)
	}
}

func TestListPendingRequestsWithNoActiveBotsReturnsEmptyPageWithoutRuntimeCall(t *testing.T) {
	store := newOpenMausBotStoreStub()
	runtime := &openMausBotPendingRuntimeStub{openMausBotRuntimeStub: newOpenMausBotRuntimeStub(), err: errors.New("must not call runtime")}
	service, err := NewOpenMausBotService(store, runtime)
	if err != nil {
		t.Fatal(err)
	}
	page, err := service.ListPendingRequests(context.Background(), openMausBotTestPrincipal("u1234567"), 20, "")
	if err != nil || len(page.Items) != 0 || page.Items == nil || page.PendingCount != 0 || page.AsOf.IsZero() || runtime.callCount != 0 {
		t.Fatalf("empty active Bot page = %+v calls=%d err=%v", page, runtime.callCount, err)
	}
}
