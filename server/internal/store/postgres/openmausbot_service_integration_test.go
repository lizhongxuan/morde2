package postgres

import (
	"context"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type openMausBotServiceRuntimeFixture struct {
	bots map[string]app.OpenMausBotRuntimeBot
}

func newOpenMausBotServiceRuntimeFixture() *openMausBotServiceRuntimeFixture {
	return &openMausBotServiceRuntimeFixture{bots: make(map[string]app.OpenMausBotRuntimeBot)}
}

func (r *openMausBotServiceRuntimeFixture) EnsureOpenMausBot(_ context.Context, ownerID, id, name, description string) (app.OpenMausBotRuntimeBot, error) {
	key := ownerID + "/" + id
	if value, found := r.bots[key]; found {
		return value, nil
	}
	value := app.OpenMausBotRuntimeBot{ID: id, Name: name, Description: description}
	r.bots[key] = value
	return value, nil
}

func (r *openMausBotServiceRuntimeFixture) GetOpenMausBot(_ context.Context, ownerID, id string) (app.OpenMausBotRuntimeBot, error) {
	value, found := r.bots[ownerID+"/"+id]
	if !found {
		return app.OpenMausBotRuntimeBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	return value, nil
}

func (r *openMausBotServiceRuntimeFixture) UpdateOpenMausBot(_ context.Context, ownerID, id, name, description string) (app.OpenMausBotRuntimeBot, error) {
	key := ownerID + "/" + id
	value, found := r.bots[key]
	if !found {
		return app.OpenMausBotRuntimeBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	value.Name, value.Description = name, description
	r.bots[key] = value
	return value, nil
}

func (r *openMausBotServiceRuntimeFixture) DeleteOpenMausBot(_ context.Context, ownerID, id string) error {
	delete(r.bots, ownerID+"/"+id)
	return nil
}

func (r *openMausBotServiceRuntimeFixture) CreateOpenMausBotConversation(_ context.Context, ownerID, botID, title, sendID string) (app.OpenMausBotRuntimeConversation, error) {
	key := ownerID + "/" + botID
	value, found := r.bots[key]
	if !found {
		return app.OpenMausBotRuntimeConversation{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	threadID := "thread_" + sendID[:16]
	for _, item := range value.Conversations {
		if item.ID == threadID {
			return item, nil
		}
	}
	now := time.Now().UTC()
	thread := app.OpenMausBotRuntimeConversation{ID: threadID, Title: title, CreatedAt: now, UpdatedAt: now}
	value.Conversations = append(value.Conversations, thread)
	r.bots[key] = value
	return thread, nil
}

func (r *openMausBotServiceRuntimeFixture) ListOpenMausBotConversations(_ context.Context, ownerID, botID string) ([]app.OpenMausBotRuntimeConversation, error) {
	value, found := r.bots[ownerID+"/"+botID]
	if !found {
		return nil, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	return append([]app.OpenMausBotRuntimeConversation(nil), value.Conversations...), nil
}

func (r *openMausBotServiceRuntimeFixture) UpdateOpenMausBotConversation(_ context.Context, ownerID, botID, threadID, title string) (app.OpenMausBotRuntimeConversation, error) {
	key := ownerID + "/" + botID
	value, found := r.bots[key]
	if !found {
		return app.OpenMausBotRuntimeConversation{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	for index := range value.Conversations {
		if value.Conversations[index].ID == threadID {
			value.Conversations[index].Title = title
			value.Conversations[index].UpdatedAt = time.Now().UTC()
			r.bots[key] = value
			return value.Conversations[index], nil
		}
	}
	return app.OpenMausBotRuntimeConversation{}, domain.NewError(domain.CodeNotFound, "conversation not found")
}

func (r *openMausBotServiceRuntimeFixture) DeleteOpenMausBotConversation(_ context.Context, ownerID, botID, threadID string) error {
	key := ownerID + "/" + botID
	value, found := r.bots[key]
	if !found {
		return domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	for index := range value.Conversations {
		if value.Conversations[index].ID == threadID {
			value.Conversations = append(value.Conversations[:index], value.Conversations[index+1:]...)
			r.bots[key] = value
			return nil
		}
	}
	return domain.NewError(domain.CodeNotFound, "conversation not found")
}

func TestOpenMausBotServiceCreatesAndManagesTwoBotsWithScopedConversations(t *testing.T) {
	store, _ := newTemporaryStore(t)
	owner := createPreRetirementTestUser(t, store, 2, 2000, 4096)
	other := createPreRetirementTestUser(t, store, 2, 2000, 4096)
	service, err := app.NewOpenMausBotService(store, newOpenMausBotServiceRuntimeFixture())
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{UserID: owner.ID, Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	otherPrincipal := identity.Principal{UserID: other.ID, Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t7654321"}
	ctx := context.Background()
	botA, _, err := service.Create(ctx, principal, app.CreateOpenMausBotCommand{Name: "Bot A", IdempotencyKey: "service-create-bot-a"})
	if err != nil {
		t.Fatal(err)
	}
	botB, _, err := service.Create(ctx, principal, app.CreateOpenMausBotCommand{Name: "Bot B", IdempotencyKey: "service-create-bot-b"})
	if err != nil || botA.ID == botB.ID {
		t.Fatalf("create two Bots: A=%+v B=%+v err=%v", botA, botB, err)
	}
	createThread := func(botID, title, key string) app.OpenMausBotConversation {
		t.Helper()
		value, replayed, err := service.CreateConversation(ctx, principal, app.CreateOpenMausBotConversationCommand{BotID: botID, Title: title, IdempotencyKey: key})
		if err != nil || replayed || value.State != app.OpenMausBotConversationActive {
			t.Fatalf("create %s: value=%+v replayed=%t err=%v", title, value, replayed, err)
		}
		return value
	}
	a1 := createThread(botA.ID, "A one", "service-create-thread-a-01")
	createThread(botA.ID, "A two", "service-create-thread-a-02")
	createThread(botB.ID, "B one", "service-create-thread-b-01")
	createThread(botB.ID, "B two", "service-create-thread-b-02")
	for _, test := range []struct {
		botID string
		want  int
	}{{botA.ID, 2}, {botB.ID, 2}} {
		values, err := service.ListConversations(ctx, principal, test.botID)
		if err != nil || len(values) != test.want {
			t.Fatalf("list Bot %s conversations: got %d values=%+v err=%v", test.botID, len(values), values, err)
		}
	}
	if _, err := service.GetConversation(ctx, principal, botB.ID, a1.ID); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("wrong Bot/conversation combination error = %v", err)
	}
	if _, err := service.GetConversation(ctx, otherPrincipal, botA.ID, a1.ID); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("cross-owner conversation lookup error = %v", err)
	}
	updated, err := service.PatchConversation(ctx, principal, app.PatchOpenMausBotConversationCommand{BotID: botA.ID, ConversationID: a1.ID, Title: "A renamed"})
	if err != nil || updated.Title != "A renamed" {
		t.Fatalf("rename A thread: value=%+v err=%v", updated, err)
	}
	if err := service.DeleteConversation(ctx, principal, botA.ID, a1.ID, "wrong"); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("wrong delete confirmation error = %v", err)
	}
	if err := service.DeleteConversation(ctx, principal, botA.ID, a1.ID, a1.ID); err != nil {
		t.Fatalf("delete A thread: %v", err)
	}
	aValues, err := service.ListConversations(ctx, principal, botA.ID)
	if err != nil || len(aValues) != 1 {
		t.Fatalf("Bot A after deletion: values=%+v err=%v", aValues, err)
	}
	bValues, err := service.ListConversations(ctx, principal, botB.ID)
	if err != nil || len(bValues) != 2 {
		t.Fatalf("Bot B changed after Bot A deletion: values=%+v err=%v", bValues, err)
	}
	if _, err := service.ListConversations(ctx, otherPrincipal, botA.ID); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("cross-owner Bot list error = %v", err)
	}
	if listedBots, err := service.List(ctx, principal); err != nil || len(listedBots) != 2 {
		t.Fatalf("list user Bots: values=%+v err=%v", listedBots, err)
	}
}
