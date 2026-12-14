package app

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type openMausBotStoreStub struct {
	mu                 sync.Mutex
	values             map[string]OpenMausBot
	keys               map[string]string
	hashes             map[string][]byte
	profileSync        map[string]OpenMausBotProfileSyncOperation
	listPageRequest    PageRequest
	listPageNextCursor string
	listPageCalls      int
	completeErr        error
	conversations      map[string]OpenMausBotConversation
	conversationKeys   map[string]string
	conversationHashes map[string][]byte
}

func newOpenMausBotStoreStub() *openMausBotStoreStub {
	return &openMausBotStoreStub{values: map[string]OpenMausBot{}, keys: map[string]string{}, hashes: map[string][]byte{}, profileSync: map[string]OpenMausBotProfileSyncOperation{},
		conversations: map[string]OpenMausBotConversation{}, conversationKeys: map[string]string{}, conversationHashes: map[string][]byte{}}
}

func (s *openMausBotStoreStub) ReserveOpenMausBot(_ context.Context, ownerID, id, key string, hash []byte, name, description string) (OpenMausBot, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	keyID := ownerID + "/" + key
	if existingID := s.keys[keyID]; existingID != "" {
		value := s.values[ownerID+"/"+existingID]
		if !bytes.Equal(s.hashes[keyID], hash) {
			return OpenMausBot{}, false, domain.NewError(domain.CodeConflict, "idempotency key was used for a different Bot")
		}
		return value, true, nil
	}
	value := OpenMausBot{ID: id, OwnerID: ownerID, RuntimeID: id, Name: name, Description: description, State: OpenMausBotCreating, ProfileVersion: 1}
	s.values[ownerID+"/"+id] = value
	s.keys[keyID] = id
	s.hashes[keyID] = append([]byte(nil), hash...)
	return value, false, nil
}

func (s *openMausBotStoreStub) GetOpenMausBot(_ context.Context, ownerID, id string) (OpenMausBot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, found := s.values[ownerID+"/"+id]
	if !found {
		return OpenMausBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	return value, nil
}

func (s *openMausBotStoreStub) ListOpenMausBots(_ context.Context, ownerID string) ([]OpenMausBot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	values := make([]OpenMausBot, 0)
	for _, value := range s.values {
		if value.OwnerID == ownerID {
			values = append(values, value)
		}
	}
	return values, nil
}

func (s *openMausBotStoreStub) ListOpenMausBotPage(_ context.Context, ownerID string, request PageRequest) (OpenMausBotPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listPageRequest = request
	s.listPageCalls++
	values := make([]OpenMausBot, 0)
	for _, value := range s.values {
		if value.OwnerID == ownerID && (value.State == OpenMausBotCreating || value.State == OpenMausBotActive) {
			values = append(values, value)
		}
	}
	return OpenMausBotPage{Items: values, NextCursor: s.listPageNextCursor}, nil
}

func (s *openMausBotStoreStub) SetOpenMausBotState(_ context.Context, ownerID, id string, state OpenMausBotState) (OpenMausBot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := ownerID + "/" + id
	value, found := s.values[key]
	if !found {
		return OpenMausBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	expected := OpenMausBotState("")
	switch state {
	case OpenMausBotActive:
		expected = OpenMausBotCreating
	case OpenMausBotDeleting:
		expected = OpenMausBotActive
	case OpenMausBotDeleted:
		expected = OpenMausBotDeleting
	default:
		return OpenMausBot{}, domain.NewError(domain.CodeInvalidArgument, "invalid Bot state transition")
	}
	if value.State != expected {
		return OpenMausBot{}, domain.NewError(domain.CodeConflict, "Bot state changed")
	}
	value.State = state
	s.values[key] = value
	return value, nil
}

func (s *openMausBotStoreStub) TransitionOpenMausBotState(_ context.Context, ownerID, id string, expected, state OpenMausBotState) (OpenMausBot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := ownerID + "/" + id
	value, found := s.values[key]
	if !found {
		return OpenMausBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	if value.State != expected {
		return OpenMausBot{}, domain.NewError(domain.CodeConflict, "Bot state changed")
	}
	valid := (expected == OpenMausBotCreating && state == OpenMausBotActive) ||
		(expected == OpenMausBotActive && state == OpenMausBotDeleting) ||
		(expected == OpenMausBotDeleting && state == OpenMausBotDeleted)
	if !valid {
		return OpenMausBot{}, domain.NewError(domain.CodeInvalidArgument, "invalid Bot state transition")
	}
	value.State = state
	s.values[key] = value
	return value, nil
}

func (s *openMausBotStoreStub) GetOpenMausBotProfileSync(_ context.Context, ownerID, id string) (OpenMausBotProfileSyncOperation, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, found := s.profileSync[ownerID+"/"+id]
	return value, found, nil
}

func (s *openMausBotStoreStub) BeginOpenMausBotProfileSync(_ context.Context, ownerID, id string, version int64,
	name, description string) (OpenMausBotProfileSyncOperation, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := ownerID + "/" + id
	value, found := s.values[key]
	if !found {
		return OpenMausBotProfileSyncOperation{}, false, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	if value.State != OpenMausBotActive {
		return OpenMausBotProfileSyncOperation{}, false, domain.NewError(domain.CodeConflict, "Bot is not active")
	}
	if operation, found := s.profileSync[key]; found {
		return operation, false, nil
	}
	if version != value.ProfileVersion {
		return OpenMausBotProfileSyncOperation{}, false, domain.NewError(domain.CodeConflict, "Bot profile version changed")
	}
	operation := OpenMausBotProfileSyncOperation{OwnerID: ownerID, BotID: id, BaseVersion: version, TargetVersion: version + 1,
		PreviousName: value.Name, PreviousDescription: value.Description, TargetName: name, TargetDescription: description}
	s.profileSync[key] = operation
	return operation, true, nil
}

func (s *openMausBotStoreStub) CompleteOpenMausBotProfileSync(_ context.Context, operation OpenMausBotProfileSyncOperation) (OpenMausBot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.completeErr != nil {
		err := s.completeErr
		s.completeErr = nil
		return OpenMausBot{}, err
	}
	key := operation.OwnerID + "/" + operation.BotID
	value, found := s.values[key]
	if !found {
		return OpenMausBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	if saved, exists := s.profileSync[key]; !exists {
		if value.ProfileVersion == operation.TargetVersion && value.Name == operation.TargetName && value.Description == operation.TargetDescription {
			return value, nil
		}
		return OpenMausBot{}, domain.NewError(domain.CodeConflict, "profile sync operation changed")
	} else if saved != operation || value.ProfileVersion != operation.BaseVersion ||
		value.Name != operation.PreviousName || value.Description != operation.PreviousDescription {
		return OpenMausBot{}, domain.NewError(domain.CodeConflict, "profile version changed")
	}
	if value.State != OpenMausBotActive {
		return OpenMausBot{}, domain.NewError(domain.CodeConflict, "Bot is not active")
	}
	value.Name, value.Description, value.ProfileVersion = operation.TargetName, operation.TargetDescription, operation.TargetVersion
	s.values[key] = value
	delete(s.profileSync, key)
	return value, nil
}

func (s *openMausBotStoreStub) ReserveOpenMausBotConversation(_ context.Context, ownerID, botID, id, key string, hash []byte, title string) (OpenMausBotConversation, bool, error) {
	keyID := ownerID + "/" + botID + "/" + key
	if existingID := s.conversationKeys[keyID]; existingID != "" {
		value := s.conversations[ownerID+"/"+botID+"/"+existingID]
		if !bytes.Equal(s.conversationHashes[keyID], hash) {
			return OpenMausBotConversation{}, false, domain.NewError(domain.CodeConflict, "idempotency key was used for a different conversation")
		}
		return value, true, nil
	}
	value := OpenMausBotConversation{ID: id, OwnerID: ownerID, BotID: botID, CreateRequestKey: key, Title: title,
		State: OpenMausBotConversationCreating, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	s.conversations[ownerID+"/"+botID+"/"+id] = value
	s.conversationKeys[keyID] = id
	s.conversationHashes[keyID] = append([]byte(nil), hash...)
	return value, false, nil
}

func (s *openMausBotStoreStub) GetOpenMausBotConversation(_ context.Context, ownerID, botID, id string) (OpenMausBotConversation, error) {
	value, found := s.conversations[ownerID+"/"+botID+"/"+id]
	if !found {
		return OpenMausBotConversation{}, domain.NewError(domain.CodeNotFound, "conversation not found")
	}
	return value, nil
}

func (s *openMausBotStoreStub) ListOpenMausBotConversations(_ context.Context, ownerID, botID string) ([]OpenMausBotConversation, error) {
	values := make([]OpenMausBotConversation, 0)
	for _, value := range s.conversations {
		if value.OwnerID == ownerID && value.BotID == botID && (value.State == OpenMausBotConversationCreating || value.State == OpenMausBotConversationActive) {
			values = append(values, value)
		}
	}
	return values, nil
}

func (s *openMausBotStoreStub) ActivateOpenMausBotConversation(_ context.Context, ownerID, botID, id, runtimeID, title string) (OpenMausBotConversation, error) {
	key := ownerID + "/" + botID + "/" + id
	value, found := s.conversations[key]
	if !found {
		return OpenMausBotConversation{}, domain.NewError(domain.CodeNotFound, "conversation not found")
	}
	value.RuntimeID, value.Title, value.State, value.UpdatedAt = runtimeID, title, OpenMausBotConversationActive, time.Now()
	s.conversations[key] = value
	return value, nil
}

func (s *openMausBotStoreStub) UpdateOpenMausBotConversationTitle(_ context.Context, ownerID, botID, id, title string) (OpenMausBotConversation, error) {
	key := ownerID + "/" + botID + "/" + id
	value, found := s.conversations[key]
	if !found {
		return OpenMausBotConversation{}, domain.NewError(domain.CodeNotFound, "conversation not found")
	}
	value.Title, value.UpdatedAt = title, time.Now()
	s.conversations[key] = value
	return value, nil
}

func (s *openMausBotStoreStub) SetOpenMausBotConversationState(_ context.Context, ownerID, botID, id string, state OpenMausBotConversationState) error {
	key := ownerID + "/" + botID + "/" + id
	value, found := s.conversations[key]
	if !found {
		return domain.NewError(domain.CodeNotFound, "conversation not found")
	}
	value.State, value.UpdatedAt = state, time.Now()
	s.conversations[key] = value
	return nil
}

type openMausBotRuntimeStub struct {
	mu                       sync.Mutex
	bots                     map[string]OpenMausBotRuntimeBot
	sendIDs                  map[string]OpenMausBotRuntimeConversation
	createCalls              int
	deleteCalls              int
	updateCalls              int
	getErr                   error
	getBarrierRemaining      int
	getStarted               chan struct{}
	getRelease               <-chan struct{}
	updateErr                error
	updateAppliesBeforeError bool
	deleteErrOnce            error
	ensureStarted            chan struct{}
	ensureRelease            <-chan struct{}
}

func newOpenMausBotRuntimeStub() *openMausBotRuntimeStub {
	return &openMausBotRuntimeStub{bots: map[string]OpenMausBotRuntimeBot{}, sendIDs: map[string]OpenMausBotRuntimeConversation{}}
}

func (r *openMausBotRuntimeStub) EnsureOpenMausBot(_ context.Context, ownerID, id, name, description string) (OpenMausBotRuntimeBot, error) {
	if r.ensureStarted != nil {
		r.ensureStarted <- struct{}{}
		<-r.ensureRelease
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := ownerID + "/" + id
	if bot, found := r.bots[key]; found {
		return bot, nil
	}
	bot := OpenMausBotRuntimeBot{ID: id, Name: name, Description: description}
	r.bots[key] = bot
	r.createCalls++
	return bot, nil
}

func (r *openMausBotRuntimeStub) GetOpenMausBot(_ context.Context, ownerID, id string) (OpenMausBotRuntimeBot, error) {
	r.mu.Lock()
	if r.getErr != nil {
		r.mu.Unlock()
		return OpenMausBotRuntimeBot{}, r.getErr
	}
	block := r.getBarrierRemaining > 0
	if block {
		r.getBarrierRemaining--
	}
	r.mu.Unlock()
	if block {
		r.getStarted <- struct{}{}
		<-r.getRelease
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	bot, found := r.bots[ownerID+"/"+id]
	if !found {
		return OpenMausBotRuntimeBot{}, errors.New("not found")
	}
	return bot, nil
}

func (r *openMausBotRuntimeStub) UpdateOpenMausBot(_ context.Context, ownerID, id, name, description string) (OpenMausBotRuntimeBot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := ownerID + "/" + id
	bot, found := r.bots[key]
	if !found {
		return OpenMausBotRuntimeBot{}, errors.New("not found")
	}
	r.updateCalls++
	if r.updateErr == nil || r.updateAppliesBeforeError {
		bot.Name, bot.Description = name, description
		r.bots[key] = bot
	}
	if r.updateErr != nil {
		return OpenMausBotRuntimeBot{}, r.updateErr
	}
	return bot, nil
}

func (r *openMausBotRuntimeStub) DeleteOpenMausBot(_ context.Context, ownerID, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deleteCalls++
	if r.deleteErrOnce != nil {
		err := r.deleteErrOnce
		r.deleteErrOnce = nil
		return err
	}
	key := ownerID + "/" + id
	if _, found := r.bots[key]; !found {
		return nil
	}
	delete(r.bots, key)
	return nil
}

func (r *openMausBotRuntimeStub) CreateOpenMausBotConversation(_ context.Context, ownerID, botID, title, sendID string) (OpenMausBotRuntimeConversation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := ownerID + "/" + botID + "/" + sendID
	if value, found := r.sendIDs[key]; found {
		return value, nil
	}
	value := OpenMausBotRuntimeConversation{ID: "thread_" + sendID[:16], Title: title, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	r.sendIDs[key] = value
	bot := r.bots[ownerID+"/"+botID]
	bot.Conversations = append(bot.Conversations, value)
	r.bots[ownerID+"/"+botID] = bot
	return value, nil
}

func (r *openMausBotRuntimeStub) ListOpenMausBotConversations(_ context.Context, ownerID, botID string) ([]OpenMausBotRuntimeConversation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	bot, found := r.bots[ownerID+"/"+botID]
	if !found {
		return nil, errors.New("not found")
	}
	return append([]OpenMausBotRuntimeConversation(nil), bot.Conversations...), nil
}

func (r *openMausBotRuntimeStub) UpdateOpenMausBotConversation(_ context.Context, ownerID, botID, threadID, title string) (OpenMausBotRuntimeConversation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := ownerID + "/" + botID
	bot, found := r.bots[key]
	if !found {
		return OpenMausBotRuntimeConversation{}, errors.New("not found")
	}
	for i, value := range bot.Conversations {
		if value.ID == threadID {
			value.Title, value.UpdatedAt = title, time.Now()
			bot.Conversations[i] = value
			r.bots[key] = bot
			return value, nil
		}
	}
	return OpenMausBotRuntimeConversation{}, errors.New("not found")
}

func (r *openMausBotRuntimeStub) DeleteOpenMausBotConversation(_ context.Context, ownerID, botID, threadID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := ownerID + "/" + botID
	bot, found := r.bots[key]
	if !found {
		return errors.New("not found")
	}
	for i, value := range bot.Conversations {
		if value.ID == threadID {
			bot.Conversations = append(bot.Conversations[:i], bot.Conversations[i+1:]...)
			r.bots[key] = bot
			return nil
		}
	}
	return nil
}

func openMausBotTestPrincipal(userID string) identity.Principal {
	return identity.Principal{UserID: userID, Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
}

func TestOpenMausBotListPageValidatesBoundsAndPreservesCursor(t *testing.T) {
	store := newOpenMausBotStoreStub()
	runtime := newOpenMausBotRuntimeStub()
	service, err := NewOpenMausBotService(store, runtime)
	if err != nil {
		t.Fatal(err)
	}
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(context.Background(), principal, CreateOpenMausBotCommand{
		Name: "Page Bot", IdempotencyKey: "bot-list-page-test-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	store.listPageNextCursor = "opaque-next-page"
	page, err := service.ListPage(context.Background(), principal, PageRequest{Cursor: "opaque-current-page"})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != bot.ID || page.NextCursor != store.listPageNextCursor {
		t.Fatalf("Bot list page = %+v err=%v", page, err)
	}
	if store.listPageRequest.Limit != OpenMausBotDefaultPageSize || store.listPageRequest.Cursor != "opaque-current-page" {
		t.Fatalf("normalized page request = %+v", store.listPageRequest)
	}
	if _, err := service.ListPage(context.Background(), principal, PageRequest{Limit: OpenMausBotMaxPageSize + 1}); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("oversized page limit error = %v", err)
	}
	if store.listPageCalls != 1 {
		t.Fatalf("invalid page request reached store: calls=%d", store.listPageCalls)
	}
	if _, err := service.ListPage(context.Background(), principal, PageRequest{Cursor: strings.Repeat("x", openMausBotMaxCursorBytes+1)}); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("oversized cursor error = %v", err)
	}
}

func TestOpenMausBotCreateIsIdempotentAndUserScoped(t *testing.T) {
	store := newOpenMausBotStoreStub()
	runtime := newOpenMausBotRuntimeStub()
	service, err := NewOpenMausBotService(store, runtime)
	if err != nil {
		t.Fatal(err)
	}
	command := CreateOpenMausBotCommand{Name: "Build helper", Description: "Synthetic test", IdempotencyKey: "bot-create-test-1"}
	first, replayed, err := service.Create(context.Background(), openMausBotTestPrincipal("u1234567"), command)
	if err != nil || replayed || first.State != OpenMausBotActive {
		t.Fatalf("first create = %+v replayed=%t err=%v", first, replayed, err)
	}
	replay, replayed, err := service.Create(context.Background(), openMausBotTestPrincipal("u1234567"), command)
	if err != nil || !replayed || replay.ID != first.ID || runtime.createCalls != 1 {
		t.Fatalf("idempotent replay = %+v replayed=%t create calls=%d err=%v", replay, replayed, runtime.createCalls, err)
	}
	other, replayed, err := service.Create(context.Background(), openMausBotTestPrincipal("u7654321"), command)
	if err != nil || replayed || other.ID == first.ID || runtime.createCalls != 2 {
		t.Fatalf("second owner create = %+v replayed=%t create calls=%d err=%v", other, replayed, runtime.createCalls, err)
	}
	if _, err := service.Get(context.Background(), openMausBotTestPrincipal("u7654321"), first.ID); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("cross-owner Bot lookup error = %v", err)
	}
}

func TestOpenMausBotPatchAndDeleteRequireSafeState(t *testing.T) {
	store := newOpenMausBotStoreStub()
	runtime := newOpenMausBotRuntimeStub()
	service, err := NewOpenMausBotService(store, runtime)
	if err != nil {
		t.Fatal(err)
	}
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(context.Background(), principal, CreateOpenMausBotCommand{
		Name: "First name", IdempotencyKey: "bot-create-test-2",
	})
	if err != nil {
		t.Fatal(err)
	}
	newName := "Updated name"
	updated, err := service.Patch(context.Background(), principal, PatchOpenMausBotCommand{ID: bot.ID, Name: &newName})
	if err != nil || updated.Name != newName || runtime.updateCalls != 1 {
		t.Fatalf("update = %+v calls=%d err=%v", updated, runtime.updateCalls, err)
	}
	runtimeBot := runtime.bots[principal.UserID+"/"+bot.ID]
	runtimeBot.Busy = true
	runtime.bots[principal.UserID+"/"+bot.ID] = runtimeBot
	if err := service.Delete(context.Background(), principal, bot.ID, bot.ID); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("delete while running error = %v", err)
	}
	if err := service.Delete(context.Background(), principal, bot.ID, "wrong-confirmation"); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("wrong deletion confirmation error = %v", err)
	}
	runtimeBot.Busy = false
	runtime.bots[principal.UserID+"/"+bot.ID] = runtimeBot
	if err := service.Delete(context.Background(), principal, bot.ID, bot.ID); err != nil {
		t.Fatalf("confirmed idle deletion: %v", err)
	}
	if runtime.deleteCalls != 1 {
		t.Fatalf("delete calls = %d", runtime.deleteCalls)
	}
	if err := service.Delete(context.Background(), principal, bot.ID, bot.ID); err != nil {
		t.Fatalf("repeat deleted request: %v", err)
	}
}

func TestOpenMausBotDeleteKeepsUnknownResultsRetryable(t *testing.T) {
	store := newOpenMausBotStoreStub()
	runtime := newOpenMausBotRuntimeStub()
	service, err := NewOpenMausBotService(store, runtime)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Delete retry", IdempotencyKey: "bot-delete-retry-001"})
	if err != nil {
		t.Fatal(err)
	}
	runtime.getErr = errors.New("synthetic runtime read failure")
	if err := service.Delete(ctx, principal, bot.ID, bot.ID); domain.CodeOf(err) != domain.CodeHostNotReady {
		t.Fatalf("delete after unknown GET error = %v", err)
	}
	value, err := store.GetOpenMausBot(ctx, principal.UserID, bot.ID)
	if err != nil || value.State != OpenMausBotActive {
		t.Fatalf("unknown GET changed mapping: value=%+v err=%v", value, err)
	}
	runtime.getErr = nil
	runtime.deleteErrOnce = errors.New("synthetic ambiguous upstream delete")
	if err := service.Delete(ctx, principal, bot.ID, bot.ID); domain.CodeOf(err) != domain.CodeHostNotReady {
		t.Fatalf("first upstream delete error = %v", err)
	}
	value, err = store.GetOpenMausBot(ctx, principal.UserID, bot.ID)
	if err != nil || value.State != OpenMausBotDeleting {
		t.Fatalf("ambiguous delete did not stay fenced: value=%+v err=%v", value, err)
	}
	// A retry from deleting does not need a successful GET. A nil idempotent
	// upstream DELETE is the confirmation that allows the tombstone to finish.
	runtime.getErr = errors.New("synthetic runtime read failure during delete retry")
	if err := service.Delete(ctx, principal, bot.ID, bot.ID); err != nil {
		t.Fatalf("retry deleting Bot: %v", err)
	}
	value, err = store.GetOpenMausBot(ctx, principal.UserID, bot.ID)
	if err != nil || value.State != OpenMausBotDeleted {
		t.Fatalf("retry did not complete deletion: value=%+v err=%v", value, err)
	}
}

func TestOpenMausBotDeleteConvergesActiveMappingOnTypedRuntimeNotFound(t *testing.T) {
	store := newOpenMausBotStoreStub()
	runtime := newOpenMausBotRuntimeStub()
	service, err := NewOpenMausBotService(store, runtime)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Missing upstream", IdempotencyKey: "bot-delete-not-found-001"})
	if err != nil {
		t.Fatal(err)
	}
	runtime.mu.Lock()
	delete(runtime.bots, principal.UserID+"/"+bot.ID)
	runtime.getErr = domain.NewError(domain.CodeNotFound, "Bot not found")
	runtime.mu.Unlock()
	if err := service.Delete(ctx, principal, bot.ID, bot.ID); err != nil {
		t.Fatalf("delete with authoritative upstream not-found: %v", err)
	}
	value, err := store.GetOpenMausBot(ctx, principal.UserID, bot.ID)
	if err != nil || value.State != OpenMausBotDeleted || runtime.deleteCalls != 1 {
		t.Fatalf("mapping after confirmed absence: value=%+v delete_calls=%d err=%v", value, runtime.deleteCalls, err)
	}
}

func TestOpenMausBotDeleteWaitsForCreateToFinish(t *testing.T) {
	store := newOpenMausBotStoreStub()
	runtime := newOpenMausBotRuntimeStub()
	runtime.ensureStarted = make(chan struct{}, 1)
	releaseEnsure := make(chan struct{})
	runtime.ensureRelease = releaseEnsure
	service, err := NewOpenMausBotService(store, runtime)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	created := make(chan OpenMausBot, 1)
	createErr := make(chan error, 1)
	go func() {
		value, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Create race", IdempotencyKey: "bot-create-delete-race-001"})
		created <- value
		createErr <- err
	}()
	<-runtime.ensureStarted
	// The deterministic id is derived from the key, so fetch the reserved mapping.
	var reserved OpenMausBot
	store.mu.Lock()
	for _, value := range store.values {
		reserved = value
	}
	store.mu.Unlock()
	if reserved.ID == "" {
		t.Fatal("expected a reserved Bot ID")
	}
	if err := service.Delete(ctx, principal, reserved.ID, reserved.ID); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("delete during creation = %v", err)
	}
	close(releaseEnsure)
	value := <-created
	if err := <-createErr; err != nil || value.State != OpenMausBotActive {
		t.Fatalf("finish creation: value=%+v err=%v", value, err)
	}
	if err := service.Delete(ctx, principal, value.ID, value.ID); err != nil {
		t.Fatalf("delete after creation: %v", err)
	}
	value, err = store.GetOpenMausBot(ctx, principal.UserID, value.ID)
	if err != nil || value.State != OpenMausBotDeleted {
		t.Fatalf("final state = %+v err=%v", value, err)
	}
}

func TestOpenMausBotPatchReconcilesPersistedProfileSync(t *testing.T) {
	store := newOpenMausBotStoreStub()
	runtime := newOpenMausBotRuntimeStub()
	service, err := NewOpenMausBotService(store, runtime)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Before", IdempotencyKey: "bot-profile-reconcile-001"})
	if err != nil {
		t.Fatal(err)
	}
	newName := "After"
	runtime.updateErr = errors.New("synthetic runtime update failed before apply")
	if _, err := service.Patch(ctx, principal, PatchOpenMausBotCommand{ID: bot.ID, Name: &newName}); domain.CodeOf(err) != domain.CodeHostNotReady {
		t.Fatalf("patch with failed upstream update = %v", err)
	}
	operation, found, err := store.GetOpenMausBotProfileSync(ctx, principal.UserID, bot.ID)
	if err != nil || !found || operation.TargetName != newName || operation.PreviousName != "Before" {
		t.Fatalf("pending sync = %+v found=%t err=%v", operation, found, err)
	}
	runtime.updateErr = nil
	updated, err := service.Get(ctx, principal, bot.ID)
	if err != nil || updated.Name != newName || updated.ProfileVersion != 2 {
		t.Fatalf("Get did not reconcile pending profile: value=%+v err=%v", updated, err)
	}
	if _, found, err := store.GetOpenMausBotProfileSync(ctx, principal.UserID, bot.ID); err != nil || found {
		t.Fatalf("completed profile operation remains pending: found=%t err=%v", found, err)
	}
	runtime.mu.Lock()
	runtimeBot := runtime.bots[principal.UserID+"/"+bot.ID]
	runtime.mu.Unlock()
	if runtimeBot.Name != updated.Name || runtimeBot.Description != updated.Description {
		t.Fatalf("runtime and database profile differ: runtime=%+v db=%+v", runtimeBot, updated)
	}
}

func TestOpenMausBotPatchConfirmsAppliedUpdateAfterUnknownResponse(t *testing.T) {
	store := newOpenMausBotStoreStub()
	runtime := newOpenMausBotRuntimeStub()
	service, err := NewOpenMausBotService(store, runtime)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Before", IdempotencyKey: "bot-profile-unknown-response-001"})
	if err != nil {
		t.Fatal(err)
	}
	newName := "Applied"
	runtime.updateErr = errors.New("synthetic lost upstream response")
	runtime.updateAppliesBeforeError = true
	updated, err := service.Patch(ctx, principal, PatchOpenMausBotCommand{ID: bot.ID, Name: &newName})
	if err != nil || updated.Name != newName || updated.ProfileVersion != 2 {
		t.Fatalf("patch after unknown response was not reconciled: value=%+v err=%v", updated, err)
	}
	if _, found, err := store.GetOpenMausBotProfileSync(ctx, principal.UserID, bot.ID); err != nil || found {
		t.Fatalf("confirmed profile operation remains pending: found=%t err=%v", found, err)
	}
}

func TestOpenMausBotPatchDoesNotClaimSuccessWhenDatabaseCommitFails(t *testing.T) {
	store := newOpenMausBotStoreStub()
	runtime := newOpenMausBotRuntimeStub()
	service, err := NewOpenMausBotService(store, runtime)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Before", IdempotencyKey: "bot-profile-db-failure-001"})
	if err != nil {
		t.Fatal(err)
	}
	newName := "Runtime applied"
	store.completeErr = errors.New("synthetic database commit failure")
	if _, err := service.Patch(ctx, principal, PatchOpenMausBotCommand{ID: bot.ID, Name: &newName}); err == nil {
		t.Fatal("patch reported success after profile commit failure")
	}
	stored, err := store.GetOpenMausBot(ctx, principal.UserID, bot.ID)
	if err != nil || stored.Name != "Before" || stored.ProfileVersion != 1 {
		t.Fatalf("database profile advanced despite injected failure: value=%+v err=%v", stored, err)
	}
	if _, found, err := store.GetOpenMausBotProfileSync(ctx, principal.UserID, bot.ID); err != nil || !found {
		t.Fatalf("recoverable profile operation was not retained: found=%t err=%v", found, err)
	}
	updated, err := service.Get(ctx, principal, bot.ID)
	if err != nil || updated.Name != newName || updated.ProfileVersion != 2 {
		t.Fatalf("Get did not finish profile after database recovery: value=%+v err=%v", updated, err)
	}
}

func TestOpenMausBotProfileReconciliationFailsClosedOnThirdRuntimeState(t *testing.T) {
	store := newOpenMausBotStoreStub()
	runtime := newOpenMausBotRuntimeStub()
	service, err := NewOpenMausBotService(store, runtime)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Before", IdempotencyKey: "bot-profile-third-state-001"})
	if err != nil {
		t.Fatal(err)
	}
	newName := "Target"
	runtime.updateErr = errors.New("synthetic update unavailable")
	if _, err := service.Patch(ctx, principal, PatchOpenMausBotCommand{ID: bot.ID, Name: &newName}); domain.CodeOf(err) != domain.CodeHostNotReady {
		t.Fatalf("initial patch error = %v", err)
	}
	runtime.updateErr = nil
	runtime.mu.Lock()
	runtimeBot := runtime.bots[principal.UserID+"/"+bot.ID]
	runtimeBot.Name = "External change"
	runtime.bots[principal.UserID+"/"+bot.ID] = runtimeBot
	runtime.mu.Unlock()
	if _, err := service.Get(ctx, principal, bot.ID); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("reconcile third runtime profile state error = %v", err)
	}
	if _, found, err := store.GetOpenMausBotProfileSync(ctx, principal.UserID, bot.ID); err != nil || !found {
		t.Fatalf("ambiguous profile operation was not retained: found=%t err=%v", found, err)
	}
}

func TestOpenMausBotConcurrentPatchesRejectStaleProfileSnapshot(t *testing.T) {
	store := newOpenMausBotStoreStub()
	runtime := newOpenMausBotRuntimeStub()
	service, err := NewOpenMausBotService(store, runtime)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Before", Description: "Base", IdempotencyKey: "bot-profile-race-001"})
	if err != nil {
		t.Fatal(err)
	}
	runtime.getBarrierRemaining = 2
	runtime.getStarted = make(chan struct{}, 2)
	releaseGets := make(chan struct{})
	runtime.getRelease = releaseGets
	newName, newDescription := "Concurrent name", "Concurrent description"
	type result struct {
		value OpenMausBot
		err   error
	}
	results := make(chan result, 2)
	go func() {
		value, err := service.Patch(ctx, principal, PatchOpenMausBotCommand{ID: bot.ID, Name: &newName})
		results <- result{value: value, err: err}
	}()
	go func() {
		value, err := service.Patch(ctx, principal, PatchOpenMausBotCommand{ID: bot.ID, Description: &newDescription})
		results <- result{value: value, err: err}
	}()
	<-runtime.getStarted
	<-runtime.getStarted
	close(releaseGets)
	one, two := <-results, <-results
	successes, conflicts := 0, 0
	for _, item := range []result{one, two} {
		if item.err == nil {
			successes++
		} else if domain.CodeOf(item.err) == domain.CodeConflict {
			conflicts++
		} else {
			t.Fatalf("concurrent patch error = %v", item.err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent patch outcomes: success=%d conflict=%d results=%+v / %+v", successes, conflicts, one, two)
	}
	final, err := store.GetOpenMausBot(ctx, principal.UserID, bot.ID)
	if err != nil || final.ProfileVersion != 2 {
		t.Fatalf("final profile = %+v err=%v", final, err)
	}
	runtime.mu.Lock()
	runtimeBot := runtime.bots[principal.UserID+"/"+bot.ID]
	runtime.mu.Unlock()
	if runtimeBot.Name != final.Name || runtimeBot.Description != final.Description {
		t.Fatalf("concurrent patch left split profile: runtime=%+v db=%+v", runtimeBot, final)
	}
}

func TestOpenMausBotConversationsAreIdempotentAndBoundToBotAndOwner(t *testing.T) {
	store := newOpenMausBotStoreStub()
	runtime := newOpenMausBotRuntimeStub()
	service, err := NewOpenMausBotService(store, runtime)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	botA, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Bot A", IdempotencyKey: "bot-create-a-001"})
	if err != nil {
		t.Fatal(err)
	}
	botB, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Bot B", IdempotencyKey: "bot-create-b-001"})
	if err != nil {
		t.Fatal(err)
	}
	createConversation := func(botID, key, title string) OpenMausBotConversation {
		t.Helper()
		value, replayed, err := service.CreateConversation(ctx, principal, CreateOpenMausBotConversationCommand{BotID: botID, Title: title, IdempotencyKey: key})
		if err != nil || replayed || value.State != OpenMausBotConversationActive || !strings.HasPrefix(value.RuntimeID, "thread_") {
			t.Fatalf("create conversation %q: value=%+v replayed=%t err=%v", title, value, replayed, err)
		}
		return value
	}
	a1 := createConversation(botA.ID, "conversation-create-a-001", "A thread one")
	a2 := createConversation(botA.ID, "conversation-create-a-002", "A thread two")
	b1 := createConversation(botB.ID, "conversation-create-b-001", "B thread one")
	b2 := createConversation(botB.ID, "conversation-create-b-002", "B thread two")
	if replay, replayed, err := service.CreateConversation(ctx, principal, CreateOpenMausBotConversationCommand{
		BotID: botA.ID, Title: "A thread one", IdempotencyKey: "conversation-create-a-001",
	}); err != nil || !replayed || replay.ID != a1.ID {
		t.Fatalf("conversation idempotent retry: value=%+v replayed=%t err=%v", replay, replayed, err)
	}
	for _, test := range []struct {
		botID string
		want  []string
	}{{botID: botA.ID, want: []string{a1.ID, a2.ID}}, {botID: botB.ID, want: []string{b1.ID, b2.ID}}} {
		values, err := service.ListConversations(ctx, principal, test.botID)
		if err != nil || len(values) != 2 {
			t.Fatalf("list conversations for %s: values=%+v err=%v", test.botID, values, err)
		}
		for _, id := range test.want {
			found := false
			for _, value := range values {
				found = found || value.ID == id
			}
			if !found {
				t.Errorf("conversation %s missing from Bot %s list: %+v", id, test.botID, values)
			}
		}
	}
	if _, err := service.GetConversation(ctx, principal, botB.ID, a1.ID); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("wrong Bot/conversation combination error = %v", err)
	}
	if _, err := service.ListConversations(ctx, openMausBotTestPrincipal("u7654321"), botA.ID); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("cross-owner conversation list error = %v", err)
	}
	updated, err := service.PatchConversation(ctx, principal, PatchOpenMausBotConversationCommand{BotID: botA.ID, ConversationID: a1.ID, Title: "A renamed"})
	if err != nil || updated.Title != "A renamed" {
		t.Fatalf("rename conversation: value=%+v err=%v", updated, err)
	}
	runtimeBot := runtime.bots[principal.UserID+"/"+botA.ID]
	for index := range runtimeBot.Conversations {
		if runtimeBot.Conversations[index].ID == store.conversations[principal.UserID+"/"+botA.ID+"/"+a2.ID].RuntimeID {
			runtimeBot.Conversations[index].Busy = true
		}
	}
	runtime.bots[principal.UserID+"/"+botA.ID] = runtimeBot
	if err := service.DeleteConversation(ctx, principal, botA.ID, a2.ID, a2.ID); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("delete busy conversation error = %v", err)
	}
	runtimeBot = runtime.bots[principal.UserID+"/"+botA.ID]
	for index := range runtimeBot.Conversations {
		runtimeBot.Conversations[index].Busy = false
	}
	runtime.bots[principal.UserID+"/"+botA.ID] = runtimeBot
	if err := service.DeleteConversation(ctx, principal, botA.ID, a2.ID, a2.ID); err != nil {
		t.Fatalf("delete idle Bot A conversation: %v", err)
	}
	aValues, err := service.ListConversations(ctx, principal, botA.ID)
	if err != nil || len(aValues) != 1 || aValues[0].ID != a1.ID || aValues[0].Title != "A renamed" {
		t.Fatalf("Bot A conversations after targeted update/delete: values=%+v err=%v", aValues, err)
	}
	bValues, err := service.ListConversations(ctx, principal, botB.ID)
	if err != nil || len(bValues) != 2 || bValues[0].ID == a1.ID || bValues[1].ID == a1.ID {
		t.Fatalf("Bot B conversations changed by Bot A operation: values=%+v err=%v", bValues, err)
	}
}

type botCreationCatalogStub struct {
	*openMausBotRuntimeStub
	ready bool
}

func (r *botCreationCatalogStub) HasOpenMausBotCreationModel(string) (bool, error) {
	return r.ready, nil
}

func TestOpenMausBotMissingModelPreventsReservationButNotReplay(t *testing.T) {
	store := newOpenMausBotStoreStub()
	runtime := &botCreationCatalogStub{openMausBotRuntimeStub: newOpenMausBotRuntimeStub()}
	service, err := NewOpenMausBotService(store, runtime)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owner := openMausBotTestPrincipal("u1234567")
	command := CreateOpenMausBotCommand{Name: "Synthetic", IdempotencyKey: "bot-create-model-1"}
	_, _, err = service.Create(ctx, owner, command)
	if domain.CodeOf(err) != domain.CodeConflict || len(store.values) != 0 || len(store.keys) != 0 || runtime.createCalls != 0 {
		t.Fatalf("empty model catalog reserved a Bot: %v", err)
	}
	runtime.ready = true
	first, replayed, err := service.Create(ctx, owner, command)
	if err != nil || replayed {
		t.Fatalf("create after setup: %v", err)
	}
	runtime.ready = false
	second, replayed, err := service.Create(ctx, owner, command)
	if err != nil || !replayed || second.ID != first.ID || runtime.createCalls != 1 {
		t.Fatalf("existing receipt lost after catalog change: %v", err)
	}
	command.Name = "Changed"
	if _, _, err := service.Create(ctx, owner, command); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("conflicting replay: %v", err)
	}
}
