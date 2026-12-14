package postgres

import (
	"context"
	"errors"
	"testing"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type conversationForkFixture struct {
	*openMausBotServiceRuntimeFixture
	calls   int
	failure error
}

func (r *conversationForkFixture) ForkOpenMausBotConversation(ctx context.Context, ownerID, botID, source string) (app.OpenMausBotRuntimeConversation, error) {
	r.calls++
	if r.failure != nil {
		return app.OpenMausBotRuntimeConversation{}, r.failure
	}
	return r.CreateOpenMausBotConversation(ctx, ownerID, botID, "fork", "fork-"+source)
}

func TestOpenMausBotConversationActions(t *testing.T) {
	store, _ := newTemporaryStore(t)
	ctx := context.Background()
	runtime := &conversationForkFixture{openMausBotServiceRuntimeFixture: newOpenMausBotServiceRuntimeFixture()}
	service, err := app.NewOpenMausBotService(store, runtime)
	if err != nil {
		t.Fatal(err)
	}
	newOwner := func() identity.Principal {
		user := createPreRetirementTestUser(t, store, 2, 2000, 4096)
		return identity.Principal{UserID: user.ID, Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	}
	owner, other := newOwner(), newOwner()
	create := func(user identity.Principal, name string) string {
		bot, _, createErr := service.Create(ctx, user, app.CreateOpenMausBotCommand{Name: name, IdempotencyKey: "create-conversation-bot-" + name})
		if createErr != nil {
			t.Fatal(createErr)
		}
		return bot.ID
	}
	main, helper, foreign := create(owner, "main"), create(owner, "helper"), create(other, "other")
	source, _, err := service.CreateConversation(ctx, owner, app.CreateOpenMausBotConversationCommand{BotID: main, Title: "source", IdempotencyKey: "create-conversation-source"})
	if err != nil {
		t.Fatal(err)
	}
	patch := app.PatchOpenMausBotPreferencesCommand{BotID: main, ConversationID: source.ID, ParticipantBotIDs: []string{foreign}}
	if _, err := service.PatchConversationPreferences(ctx, owner, patch); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("foreign collaborator: %v", err)
	}
	patch.ParticipantBotIDs = []string{helper}
	if _, err := service.PatchConversationPreferences(ctx, owner, patch); err != nil {
		t.Fatal(err)
	}
	reserve := func(clientID string) (bool, error) {
		const content = "synthetic text"
		key := "key." + clientID
		requestHash := openMausBotMessageRequestHash(clientID, key, content)
		id := openMausBotMessageSendID(owner.UserID, main, source.ID, clientID)
		_, replay, err := store.ReserveOpenMausBotMessage(ctx, owner.UserID, main, source.ID, clientID, key, id, content, requestHash[:])
		return replay, err
	}
	if _, err := reserve("client-message-0001"); err != nil {
		t.Fatal(err)
	}
	mark := app.OpenMausBotConversationArchived
	patch.ParticipantBotIDs = nil
	patch.Mark = &mark
	if _, err := service.PatchConversationPreferences(ctx, other, patch); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("foreign write: %v", err)
	}
	if _, err := service.PatchConversationPreferences(ctx, owner, patch); err != nil {
		t.Fatal(err)
	}
	if replay, err := reserve("client-message-0001"); err != nil || !replay {
		t.Fatalf("archive blocked replay: %v", err)
	}
	if _, err := reserve("client-message-0002"); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("archive accepted new message: %v", err)
	}
	second, err := app.NewOpenMausBotService(store, runtime)
	if err != nil {
		t.Fatal(err)
	}
	prefs, err := second.ListConversationPreferences(ctx, owner, main)
	if err != nil || len(prefs) != 1 || prefs[0].Mark != mark || len(prefs[0].ParticipantBotIDs) != 1 || prefs[0].ParticipantBotIDs[0] != helper {
		t.Fatalf("lost preferences: %v", err)
	}
	mark = app.OpenMausBotConversationPinned
	patch.ParticipantBotIDs = []string{}
	if value, err := second.PatchConversationPreferences(ctx, owner, patch); err != nil || value.Mark != mark || len(value.ParticipantBotIDs) != 0 {
		t.Fatalf("failed to clear preferences: %v", err)
	}
	delegation := app.SendOpenMausBotMessageCommand{BotID: main, ConversationID: source.ID, ClientMessageID: "client-message-0003", IdempotencyKey: "key.client-message-0003", Text: "synthetic text", DelegatedBotIDs: []string{helper}}
	sendID := openMausBotMessageSendID(owner.UserID, main, source.ID, delegation.ClientMessageID)
	hash := openMausBotMessageRequestHash(delegation.ClientMessageID, delegation.IdempotencyKey, delegation.Text)
	submit := func() (app.OpenMausBotMessageDelivery, bool, error) {
		return store.ReserveOpenMausBotDelegatedMessage(ctx, owner.UserID, delegation, sendID, hash[:])
	}
	if _, _, err := submit(); domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("unsaved collaborator: %v", err)
	}
	patch.ParticipantBotIDs = []string{helper}
	if _, err := service.PatchConversationPreferences(ctx, owner, patch); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		submitted, replayed, err := submit()
		if err != nil || replayed != (i == 1) || !submitted.DelegationRequested {
			t.Fatalf("message-scoped consent: replay=%t err=%v", replayed, err)
		}
	}
	if _, err := reserve(delegation.ClientMessageID); domain.CodeOf(err) != domain.CodeIdempotencyConflict {
		t.Fatalf("replayed without consent: %v", err)
	}
	if _, err := reserve("client-message-0004"); err != nil {
		t.Fatal(err)
	}
	values, err := store.ListOpenMausBotMessageDeliveries(ctx, owner.UserID, main, source.ID)
	if err != nil || len(values) != 3 {
		t.Fatalf("deliveries: %v", err)
	}
	for _, value := range values {
		if value.DelegationRequested != (value.SendID == sendID) {
			t.Fatal("consent crossed messages")
		}
	}
	for _, roster := range [][]string{{}, {helper}} {
		patch.ParticipantBotIDs = roster
		if _, err := service.PatchConversationPreferences(ctx, owner, patch); err != nil {
			t.Fatal(err)
		}
	}
	if message, replay, err := submit(); err != nil || !replay || message.DelegationRequested {
		t.Fatalf("old consent after recipient restored: replay=%t err=%v", replay, err)
	}
	delegation.ClientMessageID, delegation.IdempotencyKey = "client-message-0005", "key.client-message-0005"
	sendID = openMausBotMessageSendID(owner.UserID, main, source.ID, delegation.ClientMessageID)
	hash = openMausBotMessageRequestHash(delegation.ClientMessageID, delegation.IdempotencyKey, delegation.Text)
	if message, replay, err := submit(); err != nil || replay || !message.DelegationRequested {
		t.Fatalf("new explicit consent after restoration: replay=%t err=%v", replay, err)
	}
	patch.ParticipantBotIDs = nil
	for _, state := range []app.OpenMausBotConversationMark{app.OpenMausBotConversationArchived, app.OpenMausBotConversationUnmarked} {
		patch.Mark = &state
		if _, err := service.PatchConversationPreferences(ctx, owner, patch); err != nil {
			t.Fatal(err)
		}
	}
	if message, replay, err := submit(); err != nil || !replay || message.DelegationRequested {
		t.Fatalf("old consent after unarchive: replay=%t err=%v", replay, err)
	}
	cmd := app.ForkOpenMausBotConversationCommand{BotID: main, ConversationID: source.ID, IdempotencyKey: "conversation-fork-key-0001"}
	if _, _, err := service.ForkConversation(ctx, other, cmd); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("foreign fork: %v", err)
	}
	branch, replay, err := service.ForkConversation(ctx, owner, cmd)
	if err != nil || replay || branch.RuntimeID == source.RuntimeID || branch.ForkSourceID != source.ID {
		t.Fatalf("fork: %v", err)
	}
	if again, replay, err := second.ForkConversation(ctx, owner, cmd); err != nil || !replay || again.ID != branch.ID || runtime.calls != 1 {
		t.Fatalf("fork replay: %v", err)
	}
	cmd.ConversationID = branch.ID
	if _, _, err := service.ForkConversation(ctx, owner, cmd); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("changed source: %v", err)
	}
	cmd.IdempotencyKey = "conversation-fork-key-0002"
	runtime.failure = errors.New("lost receipt")
	for range 2 {
		if _, _, err := service.ForkConversation(ctx, owner, cmd); domain.CodeOf(err) != domain.CodeHostNotReady {
			t.Fatalf("unknown fork: %v", err)
		}
	}
	if values, err := second.ListConversations(ctx, owner, main); err != nil || len(values) != 2 || runtime.calls != 2 {
		t.Fatalf("unexpected fork recovery: count=%d calls=%d error=%v", len(values), runtime.calls, err)
	}
}
