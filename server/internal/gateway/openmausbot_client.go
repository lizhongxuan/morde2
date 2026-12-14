package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

const openMausBotResponseLimit = 4 << 20
const openMausBotSSEEventLimit = 4 << 20

const openMausBotModelCapabilityHeader = "X-Morde-Model-Capability"
const openMausBotResourceCapabilityHeader = "X-Morde-Resource-Capability"

type openMausBotWireEnvelope struct {
	Bot struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Busy        bool   `json:"busy"`
		Tasks       []struct {
			ThreadID  string `json:"threadId"`
			Title     string `json:"title"`
			CreatedAt int64  `json:"createdAt"`
			UpdatedAt int64  `json:"updatedAt"`
			Busy      bool   `json:"busy"`
		} `json:"tasks"`
	} `json:"bot"`
}

func (m *OpenMausBotManager) EnsureOpenMausBot(ctx context.Context, ownerID, botID, name, description string) (app.OpenMausBotRuntimeBot, error) {
	if !domain.ValidBotProfileID(botID) {
		return app.OpenMausBotRuntimeBot{}, errors.New("OpenMausBot Bot id is invalid")
	}
	body, err := json.Marshal(map[string]string{"id": botID, "name": name, "description": description})
	if err != nil {
		return app.OpenMausBotRuntimeBot{}, fmt.Errorf("encode OpenMausBot create request: %w", err)
	}
	response, status, err := m.doForUser(ctx, ownerID, http.MethodPost, "/api/bots", body)
	if err != nil {
		return app.OpenMausBotRuntimeBot{}, err
	}
	if status == http.StatusConflict {
		bot, err := m.GetOpenMausBot(ctx, ownerID, botID)
		if err != nil {
			return app.OpenMausBotRuntimeBot{}, domain.NewError(domain.CodeConflict, "OpenMausBot Bot identity conflicts with the reserved creation")
		}
		if bot.Name != name || bot.Description != description {
			return app.OpenMausBotRuntimeBot{}, domain.NewError(domain.CodeConflict, "OpenMausBot Bot identity conflicts with the reserved creation")
		}
		return bot, nil
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return app.OpenMausBotRuntimeBot{}, fmt.Errorf("OpenMausBot create returned status %d", status)
	}
	value, err := decodeOpenMausBot(response)
	if err != nil {
		return app.OpenMausBotRuntimeBot{}, err
	}
	return value, nil
}

func (m *OpenMausBotManager) GetOpenMausBot(ctx context.Context, ownerID, botID string) (app.OpenMausBotRuntimeBot, error) {
	if !domain.ValidBotProfileID(botID) {
		return app.OpenMausBotRuntimeBot{}, errors.New("OpenMausBot Bot id is invalid")
	}
	response, status, err := m.doForUser(ctx, ownerID, http.MethodGet, "/api/bots/"+botID+"?messages=0", nil)
	if err != nil {
		return app.OpenMausBotRuntimeBot{}, err
	}
	if status == http.StatusNotFound {
		return app.OpenMausBotRuntimeBot{}, openMausBotGetNotFoundError()
	}
	if status != http.StatusOK {
		return app.OpenMausBotRuntimeBot{}, fmt.Errorf("OpenMausBot read returned status %d", status)
	}
	return decodeOpenMausBot(response)
}

func (m *OpenMausBotManager) UpdateOpenMausBot(ctx context.Context, ownerID, botID, name, description string) (app.OpenMausBotRuntimeBot, error) {
	if !domain.ValidBotProfileID(botID) {
		return app.OpenMausBotRuntimeBot{}, errors.New("OpenMausBot Bot id is invalid")
	}
	body, err := json.Marshal(map[string]string{"name": name, "description": description})
	if err != nil {
		return app.OpenMausBotRuntimeBot{}, fmt.Errorf("encode OpenMausBot profile request: %w", err)
	}
	response, status, err := m.doForUser(ctx, ownerID, http.MethodPatch, "/api/bots/"+botID+"/profile", body)
	if err != nil {
		return app.OpenMausBotRuntimeBot{}, err
	}
	if status == http.StatusNotFound {
		return app.OpenMausBotRuntimeBot{}, errOpenMausBotNotFound
	}
	if status != http.StatusOK {
		if status == http.StatusNotFound {
			return app.OpenMausBotRuntimeBot{}, errOpenMausBotNotFound
		}
		if status == http.StatusConflict {
			return app.OpenMausBotRuntimeBot{}, domain.NewError(domain.CodeConflict, "OpenMausBot could not update this Bot")
		}
		return app.OpenMausBotRuntimeBot{}, fmt.Errorf("OpenMausBot update returned status %d", status)
	}
	return decodeOpenMausBot(response)
}

func (m *OpenMausBotManager) DeleteOpenMausBot(ctx context.Context, ownerID, botID string) error {
	if !domain.ValidBotProfileID(botID) {
		return errors.New("OpenMausBot Bot id is invalid")
	}
	_, status, err := m.doForUser(ctx, ownerID, http.MethodDelete, "/api/bots/"+botID, nil)
	if err != nil {
		return err
	}
	if status == http.StatusNotFound || status == http.StatusOK || status == http.StatusNoContent {
		return nil
	}
	if status == http.StatusConflict {
		return domain.NewError(domain.CodeConflict, "stop running work before deleting this Bot")
	}
	return fmt.Errorf("OpenMausBot delete returned status %d", status)
}

func (m *OpenMausBotManager) CreateOpenMausBotConversation(ctx context.Context, ownerID, botID, title, sendID string) (app.OpenMausBotRuntimeConversation, error) {
	if !domain.ValidBotProfileID(botID) || len(sendID) < 16 || len(sendID) > 80 {
		return app.OpenMausBotRuntimeConversation{}, errors.New("OpenMausBot conversation create request is invalid")
	}
	body, err := json.Marshal(map[string]string{"title": title, "sendId": sendID})
	if err != nil {
		return app.OpenMausBotRuntimeConversation{}, fmt.Errorf("encode OpenMausBot conversation create request: %w", err)
	}
	response, status, err := m.doForUser(ctx, ownerID, http.MethodPost, "/api/bots/"+botID+"/tasks", body)
	if err != nil {
		return app.OpenMausBotRuntimeConversation{}, err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		if status == http.StatusNotFound {
			return app.OpenMausBotRuntimeConversation{}, domain.NewError(domain.CodeNotFound, "Bot not found")
		}
		if status == http.StatusConflict {
			return app.OpenMausBotRuntimeConversation{}, domain.NewError(domain.CodeConflict, "OpenMausBot could not create this conversation")
		}
		return app.OpenMausBotRuntimeConversation{}, fmt.Errorf("OpenMausBot conversation create returned status %d", status)
	}
	var envelope struct {
		Task struct {
			ThreadID  string `json:"threadId"`
			Title     string `json:"title"`
			CreatedAt int64  `json:"createdAt"`
			UpdatedAt int64  `json:"updatedAt"`
			Busy      bool   `json:"busy"`
		} `json:"task"`
	}
	if err := json.Unmarshal(response, &envelope); err != nil || !validOpenMausBotThreadID(envelope.Task.ThreadID) {
		return app.OpenMausBotRuntimeConversation{}, errors.New("OpenMausBot returned an invalid conversation identity")
	}
	return wireOpenMausBotConversation(envelope.Task.ThreadID, envelope.Task.Title, envelope.Task.CreatedAt, envelope.Task.UpdatedAt, envelope.Task.Busy), nil
}

func (m *OpenMausBotManager) ListOpenMausBotConversations(ctx context.Context, ownerID, botID string) ([]app.OpenMausBotRuntimeConversation, error) {
	if !domain.ValidBotProfileID(botID) {
		return nil, errors.New("OpenMausBot Bot id is invalid")
	}
	bot, err := m.GetOpenMausBot(ctx, ownerID, botID)
	if err != nil {
		return nil, err
	}
	return bot.Conversations, nil
}

func (m *OpenMausBotManager) UpdateOpenMausBotConversation(ctx context.Context, ownerID, botID, threadID, title string) (app.OpenMausBotRuntimeConversation, error) {
	if !domain.ValidBotProfileID(botID) || !validOpenMausBotThreadID(threadID) {
		return app.OpenMausBotRuntimeConversation{}, errors.New("OpenMausBot conversation identity is invalid")
	}
	body, err := json.Marshal(map[string]string{"title": title})
	if err != nil {
		return app.OpenMausBotRuntimeConversation{}, fmt.Errorf("encode OpenMausBot conversation title: %w", err)
	}
	response, status, err := m.doForUser(ctx, ownerID, http.MethodPatch, "/api/bots/"+botID+"/tasks/"+threadID, body)
	if err != nil {
		return app.OpenMausBotRuntimeConversation{}, err
	}
	if status == http.StatusNotFound {
		return app.OpenMausBotRuntimeConversation{}, domain.NewError(domain.CodeNotFound, "conversation not found")
	}
	if status == http.StatusConflict {
		return app.OpenMausBotRuntimeConversation{}, domain.NewError(domain.CodeConflict, "OpenMausBot could not update this conversation")
	}
	if status != http.StatusOK {
		return app.OpenMausBotRuntimeConversation{}, fmt.Errorf("OpenMausBot conversation update returned status %d", status)
	}
	var envelope struct {
		Task struct {
			ThreadID  string `json:"threadId"`
			Title     string `json:"title"`
			CreatedAt int64  `json:"createdAt"`
			UpdatedAt int64  `json:"updatedAt"`
			Busy      bool   `json:"busy"`
		} `json:"task"`
	}
	if err := json.Unmarshal(response, &envelope); err != nil || !validOpenMausBotThreadID(envelope.Task.ThreadID) {
		return app.OpenMausBotRuntimeConversation{}, errors.New("OpenMausBot returned an invalid conversation identity")
	}
	return wireOpenMausBotConversation(envelope.Task.ThreadID, envelope.Task.Title, envelope.Task.CreatedAt, envelope.Task.UpdatedAt, envelope.Task.Busy), nil
}

func (m *OpenMausBotManager) DeleteOpenMausBotConversation(ctx context.Context, ownerID, botID, threadID string) error {
	if !domain.ValidBotProfileID(botID) || !validOpenMausBotThreadID(threadID) {
		return errors.New("OpenMausBot conversation identity is invalid")
	}
	_, status, err := m.doForUser(ctx, ownerID, http.MethodDelete, "/api/bots/"+botID+"/tasks/"+threadID, nil)
	if err != nil {
		return err
	}
	if status == http.StatusNotFound || status == http.StatusOK || status == http.StatusNoContent {
		return nil
	}
	if status == http.StatusConflict {
		return domain.NewError(domain.CodeConflict, "stop running work before deleting this conversation")
	}
	return fmt.Errorf("OpenMausBot conversation delete returned status %d", status)
}

func (m *OpenMausBotManager) ListOpenMausBotMessages(ctx context.Context, ownerID, botID, threadID, before string, limit int) (app.OpenMausBotRuntimeMessagePage, error) {
	if !domain.ValidBotProfileID(botID) || !validOpenMausBotThreadID(threadID) || limit < 1 || limit > 200 ||
		(before != "" && !validOpenMausBotThreadID(before)) {
		return app.OpenMausBotRuntimeMessagePage{}, domain.InvalidArgument("pagination", "OpenMausBot message page request is invalid")
	}
	if err := m.requireOpenMausBotThread(ctx, ownerID, botID, threadID); err != nil {
		return app.OpenMausBotRuntimeMessagePage{}, err
	}
	query := url.Values{}
	query.Set("limit", fmt.Sprintf("%d", limit))
	if before != "" {
		query.Set("before", before)
	}
	path := "/api/threads/" + threadID + "/messages?" + query.Encode()
	response, status, err := m.doForUser(ctx, ownerID, http.MethodGet, path, nil)
	if err != nil {
		return app.OpenMausBotRuntimeMessagePage{}, err
	}
	if status != http.StatusOK {
		return app.OpenMausBotRuntimeMessagePage{}, openMausBotMessageStatusError("read messages", status)
	}
	var wire struct {
		Messages     []json.RawMessage `json:"messages"`
		HasMore      bool              `json:"hasMore"`
		ActiveLeafID *string           `json:"activeLeafId"`
		ActiveSendID *string           `json:"activeSendId"`
	}
	if err := decodeOpenMausBotJSON(response, &wire); err != nil {
		return app.OpenMausBotRuntimeMessagePage{}, fmt.Errorf("decode OpenMausBot message page: %w", err)
	}
	if len(wire.Messages) > limit {
		return app.OpenMausBotRuntimeMessagePage{}, errors.New("OpenMausBot returned more messages than requested")
	}
	page := app.OpenMausBotRuntimeMessagePage{Items: make([]app.OpenMausBotRuntimeMessage, 0, len(wire.Messages)), HasMore: wire.HasMore, ActiveLeafID: wire.ActiveLeafID}
	if wire.ActiveLeafID != nil && *wire.ActiveLeafID != "" && !validOpenMausBotThreadID(*wire.ActiveLeafID) {
		return app.OpenMausBotRuntimeMessagePage{}, errors.New("OpenMausBot returned an invalid active leaf id")
	}
	if wire.ActiveSendID != nil && *wire.ActiveSendID != "" {
		if !validOpenMausBotSendID(*wire.ActiveSendID) {
			return app.OpenMausBotRuntimeMessagePage{}, errors.New("OpenMausBot returned an invalid active send id")
		}
		page.ActiveSendID = wire.ActiveSendID
	}
	for _, raw := range wire.Messages {
		raw = bytes.TrimSpace(raw)
		var message struct {
			ID     string `json:"id"`
			SendID string `json:"sendId"`
		}
		if err := json.Unmarshal(raw, &message); err != nil || len(raw) == 0 || raw[0] != '{' || !validOpenMausBotWireID(message.ID) {
			return app.OpenMausBotRuntimeMessagePage{}, errors.New("OpenMausBot returned an invalid message")
		}
		if message.SendID != "" && !validOpenMausBotSendID(message.SendID) {
			return app.OpenMausBotRuntimeMessagePage{}, errors.New("OpenMausBot returned an invalid message send id")
		}
		page.Items = append(page.Items, app.OpenMausBotRuntimeMessage{SendID: message.SendID, Payload: append(json.RawMessage(nil), raw...)})
	}
	return page, nil
}

func (m *OpenMausBotManager) SendOpenMausBotMessage(ctx context.Context, ownerID, botID, threadID, sendID, text string) (app.OpenMausBotRuntimeSendReceipt, error) {
	return m.sendOpenMausBotMessage(ctx, ownerID, botID, threadID, sendID, text, "")
}

func (m *OpenMausBotManager) SendOpenMausBotMessageWithModelCapability(ctx context.Context, ownerID, botID, threadID, sendID, text,
	modelCapability string) (app.OpenMausBotRuntimeSendReceipt, error) {
	if !validOpenMausBotModelCapability(modelCapability) {
		return app.OpenMausBotRuntimeSendReceipt{}, domain.InvalidArgument("model_capability", "OpenMausBot model capability is invalid")
	}
	return m.sendOpenMausBotMessage(ctx, ownerID, botID, threadID, sendID, text, modelCapability)
}

func (m *OpenMausBotManager) SendOpenMausBotMessageWithCapabilities(ctx context.Context, ownerID, botID, threadID, sendID, text,
	modelCapability, resourceCapability string) (app.OpenMausBotRuntimeSendReceipt, error) {
	if !validOpenMausBotModelCapability(modelCapability) || !validOpenMausBotResourceCapability(resourceCapability) {
		return app.OpenMausBotRuntimeSendReceipt{}, domain.InvalidArgument("capability", "OpenMausBot message capability is invalid")
	}
	return m.sendOpenMausBotMessageWithCapabilities(ctx, ownerID, botID, threadID, sendID, text, modelCapability, resourceCapability)
}

func (m *OpenMausBotManager) sendOpenMausBotMessage(ctx context.Context, ownerID, botID, threadID, sendID, text,
	modelCapability string) (app.OpenMausBotRuntimeSendReceipt, error) {
	return m.sendOpenMausBotMessageWithCapabilities(ctx, ownerID, botID, threadID, sendID, text, modelCapability, "")
}

func (m *OpenMausBotManager) sendOpenMausBotMessageWithCapabilities(ctx context.Context, ownerID, botID, threadID, sendID, text,
	modelCapability, resourceCapability string) (app.OpenMausBotRuntimeSendReceipt, error) {
	if !domain.ValidBotProfileID(botID) || !validOpenMausBotThreadID(threadID) || !validOpenMausBotSendID(sendID) ||
		strings.TrimSpace(text) == "" || len(text) > 100_000 {
		return app.OpenMausBotRuntimeSendReceipt{}, domain.InvalidArgument("message", "OpenMausBot message request is invalid")
	}
	if (modelCapability != "" && !validOpenMausBotModelCapability(modelCapability)) ||
		(resourceCapability != "" && (!validOpenMausBotResourceCapability(resourceCapability) || modelCapability == "")) {
		return app.OpenMausBotRuntimeSendReceipt{}, domain.InvalidArgument("capability", "OpenMausBot message capability is invalid")
	}
	body, err := json.Marshal(struct {
		ThreadID string `json:"threadId"`
		SendID   string `json:"sendId"`
		Text     string `json:"text"`
	}{ThreadID: threadID, SendID: sendID, Text: text})
	if err != nil {
		return app.OpenMausBotRuntimeSendReceipt{}, fmt.Errorf("encode OpenMausBot message request: %w", err)
	}
	response, status, err := m.doForUserWithCapabilities(ctx, ownerID, http.MethodPost, "/api/bots/"+botID+"/messages", body, modelCapability, resourceCapability)
	if err != nil {
		// Network errors and timeouts are ambiguous. The app layer records these as unknown;
		// this adapter deliberately does not retry a potentially accepted send.
		return app.OpenMausBotRuntimeSendReceipt{}, err
	}
	if status != http.StatusAccepted {
		if status == http.StatusConflict && openMausBotRuntimeBusyResponse(response) {
			return app.OpenMausBotRuntimeSendReceipt{}, app.ErrOpenMausBotRuntimeBusy
		}
		return app.OpenMausBotRuntimeSendReceipt{}, openMausBotMessageStatusError("send message", status)
	}
	var wire struct {
		OK       bool            `json:"ok"`
		ThreadID string          `json:"threadId"`
		Queued   bool            `json:"queued"`
		QueueID  string          `json:"queueId"`
		Message  json.RawMessage `json:"message"`
	}
	if err := decodeOpenMausBotJSON(response, &wire); err != nil {
		return app.OpenMausBotRuntimeSendReceipt{}, fmt.Errorf("decode OpenMausBot send receipt: %w", err)
	}
	if !wire.OK || wire.ThreadID != threadID {
		return app.OpenMausBotRuntimeSendReceipt{}, errors.New("OpenMausBot returned an invalid send receipt")
	}
	if wire.Queued {
		if !validOpenMausBotWireID(wire.QueueID) || len(wire.Message) != 0 {
			return app.OpenMausBotRuntimeSendReceipt{}, errors.New("OpenMausBot returned an invalid queued receipt")
		}
		return app.OpenMausBotRuntimeSendReceipt{Queued: true, QueueID: wire.QueueID}, nil
	}
	messageBytes := bytes.TrimSpace(wire.Message)
	if len(messageBytes) == 0 || messageBytes[0] != '{' {
		return app.OpenMausBotRuntimeSendReceipt{}, errors.New("OpenMausBot returned an invalid message receipt")
	}
	var message struct {
		ID     string `json:"id"`
		SendID string `json:"sendId"`
	}
	if err := json.Unmarshal(messageBytes, &message); err != nil || !validOpenMausBotWireID(message.ID) || message.SendID != sendID {
		return app.OpenMausBotRuntimeSendReceipt{}, errors.New("OpenMausBot returned an invalid message receipt")
	}
	return app.OpenMausBotRuntimeSendReceipt{RuntimeMessageID: message.ID}, nil
}

func openMausBotRuntimeBusyResponse(response []byte) bool {
	var wire struct {
		Code string `json:"code"`
	}
	return json.Unmarshal(response, &wire) == nil && wire.Code == "morde_busy"
}

func (m *OpenMausBotManager) StreamOpenMausBotEvents(ctx context.Context, ownerID, botID, threadID, cursor string, emit func(app.OpenMausBotRuntimeEvent) error) error {
	if emit == nil || !domain.ValidBotProfileID(botID) || !validOpenMausBotThreadID(threadID) || !validOpenMausBotCursor(cursor) {
		return domain.InvalidArgument("events", "OpenMausBot event stream request is invalid")
	}
	if err := m.requireOpenMausBotThread(ctx, ownerID, botID, threadID); err != nil {
		return err
	}
	if _, err := m.HandlerForUser(ownerID); err != nil {
		return fmt.Errorf("get isolated OpenMausBot runtime: %w", err)
	}
	state, done, err := m.stateForUser(ownerID)
	if err != nil {
		return err
	}
	key := openMausBotUserKey(ownerID)
	ctx, cancel := m.watchInstance(ctx, key, state, done)
	defer cancel()
	deliver := emit
	emit = func(event app.OpenMausBotRuntimeEvent) error {
		if err := m.verifyResponse(ctx, key, state, done); err != nil {
			return err
		}
		return deliver(event)
	}
	query := url.Values{}
	query.Set("frames", "thread")
	query.Set("screens", "off")
	query.Set("since", cursor)
	path := "/api/events?" + query.Encode()
	address := openMausBotAddress(state.Port)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address+path, nil)
	if err != nil {
		return fmt.Errorf("build OpenMausBot event request: %w", err)
	}
	request.Header.Set(OpenMausBotCapabilityHeader, state.Capability)
	request.Header.Set("Origin", address)
	request.Header.Set("Accept", "text/event-stream")
	transport := &http.Transport{Proxy: nil, ResponseHeaderTimeout: 10 * time.Second, IdleConnTimeout: 30 * time.Second}
	client := &http.Client{Transport: transport, CheckRedirect: rejectOpenMausBotRedirects}
	if m.launcher != "" {
		client.Transport = openMausBotPeerTransport{headerTimeout: 10 * time.Second}
	}
	defer transport.CloseIdleConnections()
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return emitOpenMausBotResync(emit, cursor)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		if response.StatusCode >= http.StatusInternalServerError {
			return emitOpenMausBotResync(emit, cursor)
		}
		return openMausBotMessageStatusError("open event stream", response.StatusCode)
	}
	mediaType, _, typeErr := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if typeErr != nil || mediaType != "text/event-stream" {
		return emitOpenMausBotResync(emit, cursor)
	}
	return consumeOpenMausBotSSE(ctx, response.Body, botID, threadID, cursor, emit)
}

func (m *OpenMausBotManager) requireOpenMausBotThread(ctx context.Context, ownerID, botID, threadID string) error {
	bot, err := m.GetOpenMausBot(ctx, ownerID, botID)
	if err != nil {
		if errors.Is(err, errOpenMausBotNotFound) {
			return domain.NewError(domain.CodeNotFound, "Bot not found")
		}
		return err
	}
	if bot.ID != botID {
		return domain.NewError(domain.CodeConflict, "OpenMausBot returned a different Bot identity")
	}
	for _, conversation := range bot.Conversations {
		if conversation.ID == threadID {
			return nil
		}
	}
	return domain.NewError(domain.CodeNotFound, "conversation not found for this Bot")
}

func (m *OpenMausBotManager) stateForUser(ownerID string) (openMausBotInstanceState, <-chan struct{}, error) {
	if m == nil || !domain.ValidUserID(ownerID) {
		return openMausBotInstanceState{}, nil, errors.New("OpenMausBot runtime state is unavailable")
	}
	key := openMausBotUserKey(ownerID)
	m.mu.Lock()
	instance := m.instances[key]
	m.mu.Unlock()
	if instance == nil {
		return openMausBotInstanceState{}, nil, errors.New("OpenMausBot runtime state is unavailable")
	}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if instance.handler == nil {
		return openMausBotInstanceState{}, nil, errors.New("OpenMausBot runtime is detached")
	}
	select {
	case <-instance.done:
		return openMausBotInstanceState{}, nil, errors.New("OpenMausBot runtime stopped")
	default:
	}
	if err := m.refreshBridgeBinding(key, instance); err != nil {
		return openMausBotInstanceState{}, nil, err
	}
	return instance.state, instance.done, nil
}

func openMausBotMessageStatusError(action string, status int) error {
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return domain.InvalidArgument("message", "OpenMausBot rejected the message request")
	case http.StatusUnauthorized:
		return domain.NewError(domain.CodeUnauthenticated, "OpenMausBot bridge authentication failed")
	case http.StatusForbidden:
		return domain.NewError(domain.CodeForbidden, "OpenMausBot refused the message request")
	case http.StatusNotFound:
		return domain.NewError(domain.CodeNotFound, "OpenMausBot resource not found")
	case http.StatusConflict:
		return domain.NewError(domain.CodeConflict, "OpenMausBot message request conflicts with current state")
	case http.StatusTooManyRequests:
		return domain.NewError(domain.CodeRateLimited, "OpenMausBot is rate limited")
	default:
		return fmt.Errorf("OpenMausBot %s returned status %d", action, status)
	}
}

func validOpenMausBotSendID(value string) bool {
	if len(value) < 16 || len(value) > 80 {
		return false
	}
	for i := range value {
		char := value[i]
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') && char != '_' && char != '-' {
			return false
		}
	}
	return true
}

func validOpenMausBotWireID(value string) bool {
	if len(value) < 8 || len(value) > 128 {
		return false
	}
	for i := range value {
		char := value[i]
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') && char != '_' && char != '-' {
			return false
		}
	}
	return true
}

func validOpenMausBotCursor(value string) bool {
	return len(value) <= 256 && !strings.ContainsAny(value, "\x00\r\n")
}

func validOpenMausBotEventCursor(value string) bool {
	if !validOpenMausBotCursor(value) {
		return false
	}
	stream, sequence, found := strings.Cut(value, ":")
	if !found || len(stream) != 8 || sequence == "" {
		return false
	}
	for i := range stream {
		char := stream[i]
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	for i := range sequence {
		if sequence[i] < '0' || sequence[i] > '9' {
			return false
		}
	}
	return true
}

func rejectOpenMausBotRedirects(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

func decodeOpenMausBotJSON(value []byte, target any) error {
	value = bytes.TrimSpace(value)
	if len(value) == 0 || value[0] != '{' {
		return errors.New("OpenMausBot response must be a JSON object")
	}
	decoder := json.NewDecoder(bytes.NewReader(value))
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return errors.New("OpenMausBot response contains trailing JSON")
		}
		return err
	}
	return nil
}

type openMausBotSSEFrame struct {
	Event string
	ID    string
	Data  []string
}

func consumeOpenMausBotSSE(ctx context.Context, body io.Reader, botID, threadID, requestedCursor string, emit func(app.OpenMausBotRuntimeEvent) error) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), openMausBotSSEEventLimit)
	frame := openMausBotSSEFrame{}
	frameSize := 0
	cursor := requestedCursor
	ready := false
	resync := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return emit(app.OpenMausBotRuntimeEvent{Kind: "ready", Cursor: cursor, Resumed: false, Resync: true})
	}
	// Consumer errors (including revocation) are terminal. Only malformed
	// upstream frames should trigger an additional resync callback.
	var deliveryErr error
	deliver := func(event app.OpenMausBotRuntimeEvent) error {
		deliveryErr = emit(event)
		return deliveryErr
	}
	consume := func() error {
		current := frame
		frame = openMausBotSSEFrame{}
		frameSize = 0
		if len(current.Data) == 0 {
			return nil
		}
		data := strings.Join(current.Data, "\n")
		var value struct {
			Kind     string `json:"kind"`
			Cursor   string `json:"cursor"`
			Resumed  bool   `json:"resumed"`
			ThreadID string `json:"threadId"`
			BotID    string `json:"botId"`
			Bot      struct {
				ID    string `json:"id"`
				Tasks []struct {
					ThreadID string `json:"threadId"`
				} `json:"tasks"`
			} `json:"bot"`
			RuntimeEvent struct {
				ThreadID string `json:"threadId"`
			} `json:"event"`
		}
		if err := json.Unmarshal([]byte(data), &value); err != nil {
			return fmt.Errorf("decode OpenMausBot event: %w", err)
		}
		if current.Event != "" && current.Event != value.Kind {
			return errors.New("OpenMausBot SSE event name does not match its frame")
		}
		if current.ID != "" {
			if !validOpenMausBotEventCursor(current.ID) {
				return errors.New("OpenMausBot returned an invalid event cursor")
			}
			cursor = current.ID
		}
		if value.Kind == "hello" {
			ready = true
			validCursor := validOpenMausBotEventCursor(value.Cursor)
			if validCursor {
				cursor = value.Cursor
			}
			resumed := value.Resumed && validCursor
			return deliver(app.OpenMausBotRuntimeEvent{Kind: "ready", Cursor: cursor, Resumed: resumed, Resync: !validCursor || requestedCursor != "" && !resumed})
		}
		if !ready {
			return errors.New("OpenMausBot event stream omitted its hello frame")
		}
		if value.Kind == "ping" {
			return deliver(app.OpenMausBotRuntimeEvent{Kind: "ping", Cursor: cursor})
		}
		if !openMausBotFrameMatches(value.Kind, value.ThreadID, value.BotID, value.Bot.ID, value.Bot.Tasks, value.RuntimeEvent.ThreadID, botID, threadID) {
			return nil
		}
		return deliver(app.OpenMausBotRuntimeEvent{Kind: "changed", Cursor: cursor})
	}
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if line == "" {
			if err := consume(); err != nil {
				if deliveryErr != nil {
					return deliveryErr
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if emitErr := resync(); emitErr != nil {
					return emitErr
				}
				return err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, found := strings.Cut(line, ":")
		if found && strings.HasPrefix(value, " ") {
			value = value[1:]
		}
		frameSize += len(line)
		if frameSize > openMausBotSSEEventLimit {
			if err := resync(); err != nil {
				return err
			}
			return errors.New("OpenMausBot SSE event exceeded the size limit")
		}
		switch field {
		case "event":
			frame.Event = value
		case "id":
			if validOpenMausBotCursor(value) {
				frame.ID = value
			}
		case "data":
			frame.Data = append(frame.Data, value)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := scanner.Err(); err != nil {
		if emitErr := resync(); emitErr != nil {
			return emitErr
		}
		if strings.Contains(err.Error(), "token too long") {
			return errors.New("OpenMausBot SSE event exceeded the size limit")
		}
		return fmt.Errorf("read OpenMausBot SSE stream: %w", err)
	}
	// EOF (or an unterminated final frame) means the upstream stream stopped. Ask
	// Morde to reconcile from thread history; never infer that a send completed.
	return resync()
}

func openMausBotFrameMatches(kind, threadID, botID, frameBotID string, tasks []struct {
	ThreadID string `json:"threadId"`
}, runtimeThreadID, expectedBotID, expectedThreadID string) bool {
	if botID != "" && botID != expectedBotID {
		return false
	}
	switch kind {
	case "message", "message.patch", "thread":
		return threadID == expectedThreadID
	case "runtime":
		return runtimeThreadID == expectedThreadID
	case "bot":
		if frameBotID != expectedBotID {
			return false
		}
		for _, task := range tasks {
			if task.ThreadID == expectedThreadID {
				return true
			}
		}
	}
	return false
}

func emitOpenMausBotResync(emit func(app.OpenMausBotRuntimeEvent) error, cursor string) error {
	return emit(app.OpenMausBotRuntimeEvent{Kind: "ready", Cursor: cursor, Resumed: false, Resync: true})
}

var errOpenMausBotNotFound = errors.New("OpenMausBot Bot not found")

func openMausBotGetNotFoundError() error {
	// Preserve errors.Is compatibility for internal callers while exposing the
	// stable domain code needed for fail-closed lifecycle reconciliation.
	err := domain.NewError(domain.CodeNotFound, "Bot not found")
	err.Err = errOpenMausBotNotFound
	return err
}

func (m *OpenMausBotManager) doForUser(ctx context.Context, ownerID, method, path string, body []byte) ([]byte, int, error) {
	return m.doForUserWithModelCapability(ctx, ownerID, method, path, body, "")
}

func (m *OpenMausBotManager) doForUserWithModelCapability(ctx context.Context, ownerID, method, path string, body []byte,
	modelCapability string) ([]byte, int, error) {
	return m.doForUserWithCapabilities(ctx, ownerID, method, path, body, modelCapability, "")
}

func (m *OpenMausBotManager) doForUserWithCapabilities(ctx context.Context, ownerID, method, path string, body []byte,
	modelCapability, resourceCapability string) ([]byte, int, error) {
	if m == nil || !validOpenMausBotClientPath(path) || !validOpenMausBotClientMethod(method, path) {
		return nil, 0, errors.New("OpenMausBot request is invalid")
	}
	if modelCapability != "" && (!validOpenMausBotModelCapability(modelCapability) || method != http.MethodPost ||
		!strings.HasPrefix(path, "/api/bots/") || !strings.HasSuffix(path, "/messages")) {
		return nil, 0, errors.New("OpenMausBot model capability target is invalid")
	}
	if resourceCapability != "" && (!validOpenMausBotResourceCapability(resourceCapability) || modelCapability == "" ||
		!validOpenMausBotModelCapability(modelCapability) || method != http.MethodPost ||
		!strings.HasPrefix(path, "/api/bots/") || !strings.HasSuffix(path, "/messages")) {
		return nil, 0, errors.New("OpenMausBot resource capability target is invalid")
	}
	if _, err := m.HandlerForUser(ownerID); err != nil {
		return nil, 0, fmt.Errorf("get isolated OpenMausBot runtime: %w", err)
	}
	return m.doOpenMausBotState(ctx, ownerID, method, path, body, modelCapability, resourceCapability)
}

func (m *OpenMausBotManager) doForRunningUser(ctx context.Context, ownerID, method, path string) ([]byte, int, bool, error) {
	if m == nil || !domain.ValidUserID(ownerID) || !validOpenMausBotClientPath(path) || !validOpenMausBotClientMethod(method, path) {
		return nil, 0, false, errors.New("OpenMausBot request is invalid")
	}
	_, running, err := m.runningStateForUser(ownerID)
	if err != nil || !running {
		return nil, 0, running, err
	}
	content, status, err := m.doOpenMausBotState(ctx, ownerID, method, path, nil, "", "")
	return content, status, true, err
}

func (m *OpenMausBotManager) doOpenMausBotState(ctx context.Context, ownerID string,
	method, path string, body []byte, modelCapability, resourceCapability string) ([]byte, int, error) {
	state, done, err := m.stateForUser(ownerID)
	if err != nil {
		return nil, 0, err
	}
	key := openMausBotUserKey(ownerID)
	ctx, cancel := m.watchInstance(ctx, key, state, done)
	defer cancel()
	address := openMausBotAddress(state.Port)
	request, err := http.NewRequestWithContext(ctx, method, address+path, bytes.NewReader(body))
	if err != nil {
		return nil, 0, fmt.Errorf("build OpenMausBot request: %w", err)
	}
	request.Header.Set(OpenMausBotCapabilityHeader, state.Capability)
	if modelCapability != "" {
		request.Header.Set(openMausBotModelCapabilityHeader, modelCapability)
		if app.OpenMausBotDelegationRequested(ctx) && method == http.MethodPost && strings.HasSuffix(path, "/messages") {
			request.Header.Set("X-Morde-Delegation-Requested", "1")
		}
	}
	if resourceCapability != "" {
		request.Header.Set(openMausBotResourceCapabilityHeader, resourceCapability)
	}
	request.Header.Set("Origin", address)
	request.Header.Set("Accept", "application/json")
	if len(body) != 0 {
		request.Header.Set("Content-Type", "application/json")
	}
	transport := m.runtimeHTTPTransport
	if transport == nil {
		defaultTransport := &http.Transport{Proxy: nil, ResponseHeaderTimeout: 10 * time.Second, IdleConnTimeout: 30 * time.Second}
		transport = defaultTransport
		defer defaultTransport.CloseIdleConnections()
	}
	client := &http.Client{Timeout: 20 * time.Second, Transport: transport, CheckRedirect: rejectOpenMausBotRedirects}
	response, err := client.Do(request)
	if err != nil {
		return nil, 0, fmt.Errorf("call OpenMausBot runtime: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	content, err := io.ReadAll(io.LimitReader(response.Body, openMausBotResponseLimit+1))
	if err != nil {
		return nil, 0, fmt.Errorf("read OpenMausBot response: %w", err)
	}
	if len(content) > openMausBotResponseLimit {
		return nil, 0, errors.New("OpenMausBot response exceeded the size limit")
	}
	if err := m.verifyResponse(ctx, key, state, done); err != nil {
		return nil, 0, err
	}
	return content, response.StatusCode, nil
}

func validOpenMausBotModelCapability(value string) bool {
	const prefix = app.OpenMausBotModelCapabilityPrefix
	if len(value) != len(prefix)+43 || !strings.HasPrefix(value, prefix) {
		return false
	}
	for _, char := range value[len(prefix):] {
		switch {
		case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z', char >= '0' && char <= '9', char == '-', char == '_':
		default:
			return false
		}
	}
	return true
}

func validOpenMausBotResourceCapability(value string) bool {
	const prefix = app.OpenMausBotResourceCapabilityPrefix
	if len(value) != len(prefix)+43 || !strings.HasPrefix(value, prefix) {
		return false
	}
	for _, char := range value[len(prefix):] {
		switch {
		case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z', char >= '0' && char <= '9', char == '-', char == '_':
		default:
			return false
		}
	}
	return true
}

func decodeOpenMausBot(value []byte) (app.OpenMausBotRuntimeBot, error) {
	var envelope openMausBotWireEnvelope
	decoder := json.NewDecoder(strings.NewReader(string(value)))
	if err := decoder.Decode(&envelope); err != nil {
		return app.OpenMausBotRuntimeBot{}, fmt.Errorf("decode OpenMausBot Bot response: %w", err)
	}
	if envelope.Bot.ID == "" || envelope.Bot.Name == "" {
		return app.OpenMausBotRuntimeBot{}, errors.New("OpenMausBot returned an incomplete Bot identity")
	}
	bot := app.OpenMausBotRuntimeBot{ID: envelope.Bot.ID, Name: envelope.Bot.Name, Description: envelope.Bot.Description, Busy: envelope.Bot.Busy}
	for _, task := range envelope.Bot.Tasks {
		bot.Busy = bot.Busy || task.Busy
		if validOpenMausBotThreadID(task.ThreadID) {
			bot.Conversations = append(bot.Conversations, wireOpenMausBotConversation(task.ThreadID, task.Title, task.CreatedAt, task.UpdatedAt, task.Busy))
		}
	}
	return bot, nil
}

func wireOpenMausBotConversation(id, title string, createdAt, updatedAt int64, busy bool) app.OpenMausBotRuntimeConversation {
	value := app.OpenMausBotRuntimeConversation{ID: id, Title: title, Busy: busy}
	if createdAt > 0 {
		value.CreatedAt = time.UnixMilli(createdAt).UTC()
	}
	if updatedAt > 0 {
		value.UpdatedAt = time.UnixMilli(updatedAt).UTC()
	}
	return value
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

func validOpenMausBotClientPath(path string) bool {
	if strings.ContainsAny(path, "\\\x00\r\n#") {
		return false
	}
	parsed, err := url.ParseRequestURI(path)
	if err != nil || parsed.IsAbs() || parsed.Host != "" || parsed.Fragment != "" || strings.Contains(parsed.Path, "..") || strings.Contains(parsed.Path, "//") {
		return false
	}
	pathOnly, _, _ := strings.Cut(path, "?")
	if strings.Contains(pathOnly, "%") {
		return false
	}
	if parsed.Path == "/api/bots" {
		return len(parsed.Query()) == 0
	}
	if strings.HasPrefix(parsed.Path, "/api/bots/") {
		parts := strings.Split(strings.TrimPrefix(parsed.Path, "/api/bots/"), "/")
		if len(parts) == 0 || !domain.ValidBotProfileID(parts[0]) {
			return false
		}
		query := parsed.Query()
		switch len(parts) {
		case 1:
			return len(query) == 0 || (len(query) == 1 && len(query["messages"]) == 1 && query.Get("messages") == "0")
		case 2:
			if parts[1] == "memory-mode" {
				return parsed.RawQuery == "" && !parsed.ForceQuery
			}
			return len(query) == 0 && (parts[1] == "profile" || parts[1] == "model" || parts[1] == "messages" || parts[1] == "tasks" || parts[1] == "skills")
		case 3:
			if parts[1] == "private-skills" {
				return validOpenMausBotSettingsSkillName(parts[2]) && parsed.RawQuery == "" && !parsed.ForceQuery
			}
			if parts[1] == "tasks" {
				return len(query) == 0 && validOpenMausBotThreadID(parts[2])
			}
			if parts[1] == "memory" {
				return len(query) == 0 && parts[2] == "capacity"
			}
			if parts[1] == "requests" && validOpenMausBotSendID(parts[2]) {
				return len(query) == 1 && len(query["threadId"]) == 1 && validOpenMausBotThreadID(query.Get("threadId"))
			}
			return false
		case 4:
			if parts[1] == "tasks" && validOpenMausBotThreadID(parts[2]) && parts[3] == "active-delegation" {
				return parsed.RawQuery == "" && !parsed.ForceQuery
			}
			if parts[1] == "tasks" && validOpenMausBotThreadID(parts[2]) && parts[3] == "forks" {
				return parsed.RawQuery == "" && !parsed.ForceQuery
			}
			if parts[1] != "requests" || !validOpenMausBotSendID(parts[2]) {
				return false
			}
			return parts[3] == "interrupt" && len(query) == 0
		default:
			return false
		}
	}
	if strings.HasPrefix(parsed.Path, coordinationExecutionPath) {
		return parsed.RawQuery == "" && !parsed.ForceQuery && validRoutinePathID(strings.TrimPrefix(parsed.Path, coordinationExecutionPath))
	}
	if strings.HasPrefix(parsed.Path, routineExecutionPath) {
		return parsed.RawQuery == "" && !parsed.ForceQuery && validRoutinePathID(strings.TrimPrefix(parsed.Path, routineExecutionPath))
	}
	if parsed.Path == "/api/routines" {
		if parsed.RawQuery == "" {
			return !parsed.ForceQuery
		}
		query := parsed.Query()
		if len(query) != 1 || len(query["since"]) != 1 {
			return false
		}
		since := query.Get("since")
		if len(since) < 1 || len(since) > 13 {
			return false
		}
		for i := range since {
			if since[i] < '0' || since[i] > '9' {
				return false
			}
		}
		return true
	}
	if parsed.Path == "/api/inbox" {
		query := parsed.Query()
		botIDs := query["bot_id"]
		expectedQueryKeys := 3
		if len(query["cursor"]) == 1 {
			expectedQueryKeys++
		}
		if len(botIDs) < 1 || len(botIDs) > openMausBotPendingRequestBotLimit ||
			len(query["projection"]) != 1 || query.Get("projection") != "pending-requests" ||
			len(query["limit"]) != 1 || len(query["cursor"]) > 1 ||
			len(query) != expectedQueryKeys {
			return false
		}
		limit, err := strconv.Atoi(query.Get("limit"))
		if err != nil || limit < 1 || limit > app.OpenMausBotPendingRequestMaxLimit {
			return false
		}
		if cursor := query.Get("cursor"); !validOpenMausBotPendingRequestCursor(cursor) {
			return false
		}
		seen := make(map[string]struct{}, len(botIDs))
		for _, botID := range botIDs {
			if !domain.ValidBotProfileID(botID) {
				return false
			}
			if _, duplicate := seen[botID]; duplicate {
				return false
			}
			seen[botID] = struct{}{}
		}
		return true
	}
	if strings.HasPrefix(parsed.Path, "/api/routines/") {
		id := strings.TrimSuffix(strings.TrimPrefix(parsed.Path, "/api/routines/"), "/run")
		return parsed.RawQuery == "" && !parsed.ForceQuery && validRoutinePathID(id)
	}
	if strings.HasPrefix(parsed.Path, "/api/threads/") {
		tail := strings.TrimPrefix(parsed.Path, "/api/threads/")
		threadID, action, found := strings.Cut(tail, "/")
		if !found || !validOpenMausBotThreadID(threadID) {
			return false
		}
		if action == "respond" {
			return len(parsed.Query()) == 0
		}
		if action != "messages" {
			return false
		}
		query := parsed.Query()
		for key, values := range query {
			if len(values) != 1 || (key != "limit" && key != "before") {
				return false
			}
		}
		limit := query.Get("limit")
		if limit == "" || !validOpenMausBotPageLimit(limit) {
			return false
		}
		before := query.Get("before")
		return before == "" || validOpenMausBotThreadID(before)
	}
	if parsed.Path == "/api/events" {
		query := parsed.Query()
		for key := range query {
			if key != "frames" && key != "screens" && key != "since" {
				return false
			}
		}
		return query.Get("frames") == "thread" && query.Get("screens") == "off" && validOpenMausBotCursor(query.Get("since"))
	}
	return false
}

func validOpenMausBotClientMethod(method, path string) bool {
	parsed, err := url.ParseRequestURI(path)
	if err != nil {
		return false
	}
	pathOnly := parsed.Path
	if pathOnly == "/api/bots" {
		return method == http.MethodGet || method == http.MethodPost
	}
	if strings.HasPrefix(pathOnly, "/api/bots/") {
		parts := strings.Split(strings.TrimPrefix(pathOnly, "/api/bots/"), "/")
		switch len(parts) {
		case 1:
			if method == http.MethodGet {
				return true
			}
			return method == http.MethodDelete && len(parsed.Query()) == 0
		case 2:
			switch parts[1] {
			case "profile", "model", "memory-mode":
				return method == http.MethodPatch && parsed.RawQuery == "" && !parsed.ForceQuery
			case "messages", "tasks":
				return method == http.MethodPost
			case "skills":
				return method == http.MethodGet
			}
		case 3:
			if parts[1] == "private-skills" {
				return method == http.MethodPatch && validOpenMausBotClientPath(path)
			}
			switch parts[1] {
			case "tasks":
				return method == http.MethodPatch || method == http.MethodDelete
			case "memory":
				return parts[2] == "capacity" && method == http.MethodGet
			case "requests":
				return method == http.MethodGet
			}
		case 4:
			if parts[1] == "tasks" && validOpenMausBotThreadID(parts[2]) && parts[3] == "active-delegation" {
				return (method == http.MethodGet || method == http.MethodPost) && parsed.RawQuery == "" && !parsed.ForceQuery
			}
			if parts[1] == "tasks" && validOpenMausBotThreadID(parts[2]) && parts[3] == "forks" {
				return method == http.MethodPost && parsed.RawQuery == "" && !parsed.ForceQuery
			}
			return parts[1] == "requests" && parts[3] == "interrupt" && method == http.MethodPost
		}
		return false
	}
	if strings.HasPrefix(pathOnly, routineExecutionPath) || strings.HasPrefix(pathOnly, coordinationExecutionPath) {
		return method == http.MethodGet && validOpenMausBotClientPath(path)
	}
	if pathOnly == "/api/routines" {
		return (method == http.MethodGet && parsed.RawQuery != "" || method == http.MethodPost && parsed.RawQuery == "") &&
			validOpenMausBotClientPath(path)
	}
	if pathOnly == "/api/inbox" {
		return method == http.MethodGet && validOpenMausBotClientPath(path)
	}
	if strings.HasPrefix(pathOnly, "/api/routines/") {
		run := strings.HasSuffix(pathOnly, "/run")
		return (run && method == http.MethodPost || !run && method == http.MethodPatch) && validOpenMausBotClientPath(path)
	}
	if strings.HasPrefix(pathOnly, "/api/threads/") {
		if strings.HasSuffix(pathOnly, "/respond") {
			return method == http.MethodPost
		}
		return strings.HasSuffix(pathOnly, "/messages") && method == http.MethodGet
	}
	if pathOnly == "/api/events" {
		return method == http.MethodGet
	}
	return false
}

func validOpenMausBotPageLimit(value string) bool {
	if value == "" || len(value) > 3 {
		return false
	}
	limit := 0
	for i := range value {
		char := value[i]
		if char < '0' || char > '9' {
			return false
		}
		limit = limit*10 + int(char-'0')
	}
	return limit >= 1 && limit <= 200
}
