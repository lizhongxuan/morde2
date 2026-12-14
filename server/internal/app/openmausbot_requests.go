package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

const (
	openMausBotRequestMessagePageSize    = 200
	openMausBotRequestLookupMaxPageCount = 25
)

type OpenMausBotRequestKind string

const (
	OpenMausBotRequestPermission OpenMausBotRequestKind = "permission"
	OpenMausBotRequestQuestion   OpenMausBotRequestKind = "question"
	OpenMausBotRequestUnknown    OpenMausBotRequestKind = "unknown"
)

type OpenMausBotRequestState string

const (
	OpenMausBotRequestPending  OpenMausBotRequestState = "pending"
	OpenMausBotRequestSettled  OpenMausBotRequestState = "settled"
	OpenMausBotRequestReadOnly OpenMausBotRequestState = "read_only"
)

// OpenMausBotConversationRequest is a bounded projection of one upstream
// request card. It never exposes an unfiltered upstream event or message.
type OpenMausBotConversationRequest struct {
	BotID          string
	ConversationID string
	RequestID      string
	MessageID      string
	Kind           OpenMausBotRequestKind
	State          OpenMausBotRequestState
	Title          string
	Summary        string
	Options        []string
	Tool           string
	Answered       string
	AnsweredText   string
	ReadOnlyReason string
}

// Revision binds a decision to the signed-in account and the exact card shown.
// This is a precondition, never an authorization credential.
func (r OpenMausBotConversationRequest) Revision(ownerID string) string {
	raw, err := json.Marshal(struct {
		Owner string
		Card  OpenMausBotConversationRequest
	}{ownerID, r})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

type OpenMausBotRequestRuntime interface {
	RespondOpenMausBotRequest(context.Context, string, string, string, string, string, string) (OpenMausBotRequestRuntimeReceipt, bool, error)
	StopOpenMausBotTurn(context.Context, string, string, string, string) (OpenMausBotStopRuntimeReceipt, bool, error)
}

type OpenMausBotRequestRuntimeReceipt struct {
	AlreadySettled bool
}

type OpenMausBotStopRuntimeReceipt struct {
	Stopped        bool
	AlreadyStopped bool
}

// OpenMausBotUnknownActionOutcomeError means an upstream action may have been
// accepted but its response was lost. Callers must reconcile instead of
// automatically issuing another action.
type OpenMausBotUnknownActionOutcomeError struct{ Err error }

func (e *OpenMausBotUnknownActionOutcomeError) Error() string {
	return "OpenMausBot action outcome is unknown"
}

func (e *OpenMausBotUnknownActionOutcomeError) Unwrap() error { return e.Err }

type OpenMausBotRequestActionResult struct {
	RequestID       string
	ClientMessageID string
	State           string
}

func (s *OpenMausBotService) GetConversationRequest(ctx context.Context, principal identity.Principal,
	botID, conversationID, requestID string) (OpenMausBotConversationRequest, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskRead); err != nil {
		return OpenMausBotConversationRequest{}, err
	}
	if !validOpenMausBotRequestID(requestID) {
		return OpenMausBotConversationRequest{}, domain.NewError(domain.CodeNotFound, "request not found")
	}
	bot, conversation, runtime, err := s.openMausBotRequestScope(ctx, principal.UserID, botID, conversationID)
	if err != nil {
		return OpenMausBotConversationRequest{}, err
	}
	before := ""
	seenMessageIDs := make(map[string]struct{})
	for pageIndex := 0; pageIndex < openMausBotRequestLookupMaxPageCount; pageIndex++ {
		page, listErr := runtime.ListOpenMausBotMessages(ctx, principal.UserID, bot.RuntimeID, conversation.RuntimeID, before,
			openMausBotRequestMessagePageSize)
		if listErr != nil {
			return OpenMausBotConversationRequest{}, openMausBotUnavailable(listErr)
		}
		if len(page.Items) > openMausBotRequestMessagePageSize {
			return OpenMausBotConversationRequest{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid request history page")
		}
		for _, message := range page.Items {
			messageID, idErr := openMausBotRequestMessageID(message.Payload)
			if idErr != nil {
				return OpenMausBotConversationRequest{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid request history page")
			}
			if _, duplicate := seenMessageIDs[messageID]; duplicate {
				return OpenMausBotConversationRequest{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot request history pagination did not advance")
			}
			seenMessageIDs[messageID] = struct{}{}
			request, found, projectErr := projectOpenMausBotRequest(message.Payload, botID, conversationID)
			if projectErr != nil {
				return OpenMausBotConversationRequest{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid request card")
			}
			if found && request.RequestID == requestID {
				return request, nil
			}
		}
		if !page.HasMore {
			return OpenMausBotConversationRequest{}, domain.NewError(domain.CodeNotFound, "request not found")
		}
		if len(page.Items) == 0 {
			return OpenMausBotConversationRequest{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot request history lookup is incomplete")
		}
		before = pageCursorMessageID(page.Items)
		if !validOpenMausBotClientMessageID(before) {
			return OpenMausBotConversationRequest{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot request history pagination did not advance")
		}
	}
	return OpenMausBotConversationRequest{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot request history lookup is incomplete")
}

func pageCursorMessageID(items []OpenMausBotRuntimeMessage) string {
	if len(items) == 0 {
		return ""
	}
	var message struct {
		ID string `json:"id"`
	}
	// OpenMausBot returns each page oldest-to-newest. Its `before` cursor is
	// exclusive, so the first item is the oldest row and the correct boundary
	// for the next (earlier) page.
	if json.Unmarshal(items[0].Payload, &message) != nil {
		return ""
	}
	return message.ID
}

func openMausBotRequestMessageID(payload json.RawMessage) (string, error) {
	var message struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(payload, &message); err != nil || !validOpenMausBotClientMessageID(message.ID) {
		return "", errors.New("invalid OpenMausBot request history message identity")
	}
	return message.ID, nil
}

func (s *OpenMausBotService) RespondConversationRequest(ctx context.Context, principal identity.Principal,
	botID, conversationID, requestID, revision, behavior, message string) (OpenMausBotRequestActionResult, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskSubmit); err != nil {
		return OpenMausBotRequestActionResult{}, err
	}
	if !validOpenMausBotRequestID(requestID) {
		return OpenMausBotRequestActionResult{}, domain.InvalidArgument("request_id", "request identity is invalid")
	}
	request, err := s.GetConversationRequest(ctx, principal, botID, conversationID, requestID)
	if err != nil {
		return OpenMausBotRequestActionResult{}, err
	}
	if request.State == OpenMausBotRequestReadOnly {
		return OpenMausBotRequestActionResult{}, domain.NewError(domain.CodeConflict, "this request type is read-only in Morde")
	}
	if request.State != OpenMausBotRequestPending {
		return OpenMausBotRequestActionResult{}, domain.NewError(domain.CodeConflict, "this request has already settled")
	}
	if revision == "" || revision != request.Revision(principal.UserID) {
		return OpenMausBotRequestActionResult{}, domain.NewError(domain.CodeConflict, "request changed since review")
	}
	message = strings.TrimSpace(message)
	switch request.Kind {
	case OpenMausBotRequestPermission:
		if len(request.Options) != 2 || !slices.Contains(request.Options, "Allow") || !slices.Contains(request.Options, "Deny") {
			return OpenMausBotRequestActionResult{}, domain.NewError(domain.CodeConflict, "permission choices are not supported")
		}
		if (behavior != "allow" && behavior != "deny") || message != "" {
			return OpenMausBotRequestActionResult{}, domain.InvalidArgument("response", "permission requests require allow or deny without a message")
		}
	case OpenMausBotRequestQuestion:
		if behavior != "answer" || message == "" || !utf8.ValidString(message) || utf8.RuneCountInString(message) > 8_000 {
			return OpenMausBotRequestActionResult{}, domain.InvalidArgument("response", "question requests require a text answer of at most 8000 characters")
		}
	case OpenMausBotRequestUnknown:
		return OpenMausBotRequestActionResult{}, domain.NewError(domain.CodeConflict, "this request type is read-only in Morde")
	default:
		return OpenMausBotRequestActionResult{}, domain.NewError(domain.CodeConflict, "this request type is read-only in Morde")
	}
	bot, conversation, _, err := s.openMausBotRequestScope(ctx, principal.UserID, botID, conversationID)
	if err != nil {
		return OpenMausBotRequestActionResult{}, err
	}
	runtime, ok := s.runtime.(OpenMausBotRequestRuntime)
	if !ok {
		return OpenMausBotRequestActionResult{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot request responses are unavailable")
	}
	receipt, unknown, err := runtime.RespondOpenMausBotRequest(ctx, principal.UserID, bot.RuntimeID, conversation.RuntimeID, requestID, behavior, message)
	if unknown {
		return OpenMausBotRequestActionResult{RequestID: requestID, State: "unknown"}, nil
	}
	if err != nil {
		var unknownOutcome *OpenMausBotUnknownActionOutcomeError
		if errors.As(err, &unknownOutcome) {
			return OpenMausBotRequestActionResult{RequestID: requestID, State: "unknown"}, nil
		}
		return OpenMausBotRequestActionResult{}, openMausBotUnavailable(err)
	}
	state := "submitted"
	if receipt.AlreadySettled {
		state = "already_settled"
	}
	return OpenMausBotRequestActionResult{RequestID: requestID, State: state}, nil
}

func (s *OpenMausBotService) StopConversationMessage(ctx context.Context, principal identity.Principal,
	botID, conversationID, clientMessageID string) (OpenMausBotRequestActionResult, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskControl); err != nil {
		return OpenMausBotRequestActionResult{}, err
	}
	if !validOpenMausBotClientMessageID(clientMessageID) {
		return OpenMausBotRequestActionResult{}, domain.InvalidArgument("client_message_id", "message identity is invalid")
	}
	bot, conversation, _, err := s.openMausBotRequestScope(ctx, principal.UserID, botID, conversationID)
	if err != nil {
		return OpenMausBotRequestActionResult{}, err
	}
	store, ok := s.store.(OpenMausBotMessageStore)
	if !ok {
		return OpenMausBotRequestActionResult{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot message mapping is unavailable")
	}
	deliveries, err := store.ListOpenMausBotMessageDeliveries(ctx, principal.UserID, botID, conversationID)
	if err != nil {
		return OpenMausBotRequestActionResult{}, err
	}
	var sendID string
	for _, delivery := range deliveries {
		if delivery.ClientMessageID == clientMessageID {
			sendID = delivery.SendID
			break
		}
	}
	if sendID == "" {
		return OpenMausBotRequestActionResult{}, domain.NewError(domain.CodeNotFound, "message not found")
	}
	if s.modelCapabilities == nil {
		return OpenMausBotRequestActionResult{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot model capability revocation is unavailable")
	}
	revocationErr := s.modelCapabilities.RevokeSend(ctx, principal.UserID, botID, conversationID, sendID)
	if s.resourceCapabilities != nil {
		revocationErr = errors.Join(revocationErr, s.resourceCapabilities.RevokeSend(ctx, principal.UserID, botID, conversationID, sendID))
	}
	runtime, ok := s.runtime.(OpenMausBotRequestRuntime)
	if !ok {
		return OpenMausBotRequestActionResult{}, errors.Join(revocationErr, domain.NewError(domain.CodeHostNotReady, "OpenMausBot stop is unavailable"))
	}
	receipt, unknown, err := runtime.StopOpenMausBotTurn(ctx, principal.UserID, bot.RuntimeID, conversation.RuntimeID, sendID)
	if unknown {
		return OpenMausBotRequestActionResult{ClientMessageID: clientMessageID, State: "unknown"}, nil
	}
	if err != nil {
		var unknownOutcome *OpenMausBotUnknownActionOutcomeError
		if errors.As(err, &unknownOutcome) {
			return OpenMausBotRequestActionResult{ClientMessageID: clientMessageID, State: "unknown"}, nil
		}
		return OpenMausBotRequestActionResult{}, openMausBotUnavailable(err)
	}
	state := "stop_requested"
	if receipt.AlreadyStopped {
		state = "already_stopped"
	}
	if revocationErr != nil {
		return OpenMausBotRequestActionResult{ClientMessageID: clientMessageID, State: "unknown"}, nil
	}
	return OpenMausBotRequestActionResult{ClientMessageID: clientMessageID, State: state}, nil
}

func (s *OpenMausBotService) openMausBotRequestScope(ctx context.Context, ownerID, botID, conversationID string) (
	OpenMausBot, OpenMausBotConversation, OpenMausBotMessageRuntime, error) {
	bot, err := s.activeBot(ctx, ownerID, botID)
	if err != nil {
		return OpenMausBot{}, OpenMausBotConversation{}, nil, err
	}
	conversation, err := s.conversationStore.GetOpenMausBotConversation(ctx, ownerID, botID, conversationID)
	if err != nil {
		return OpenMausBot{}, OpenMausBotConversation{}, nil, err
	}
	if conversation.State != OpenMausBotConversationActive || conversation.RuntimeID == "" {
		return OpenMausBot{}, OpenMausBotConversation{}, nil, domain.NewError(domain.CodeConflict, "conversation is not active")
	}
	runtime, ok := s.runtime.(OpenMausBotMessageRuntime)
	if !ok {
		return OpenMausBot{}, OpenMausBotConversation{}, nil, domain.NewError(domain.CodeHostNotReady, "OpenMausBot conversation messages are unavailable")
	}
	return bot, conversation, runtime, nil
}

func projectOpenMausBotRequest(payload json.RawMessage, botID, conversationID string) (OpenMausBotConversationRequest, bool, error) {
	var message struct {
		ID   string                     `json:"id"`
		Role string                     `json:"role"`
		Kind string                     `json:"kind"`
		Card map[string]json.RawMessage `json:"card"`
	}
	if err := json.Unmarshal(payload, &message); err != nil {
		return OpenMausBotConversationRequest{}, false, err
	}
	if message.Role != "bot" || message.Kind != "options" || message.Card == nil {
		return OpenMausBotConversationRequest{}, false, nil
	}
	requestID := requestStringField(message.Card, "requestId")
	if requestID == "" {
		return OpenMausBotConversationRequest{}, false, nil
	}
	if !validOpenMausBotClientMessageID(message.ID) {
		return OpenMausBotConversationRequest{}, false, errors.New("OpenMausBot request card has an invalid message id")
	}
	request := OpenMausBotConversationRequest{BotID: botID, ConversationID: conversationID, RequestID: requestID,
		MessageID: message.ID, Kind: OpenMausBotRequestUnknown, State: OpenMausBotRequestReadOnly, ReadOnlyReason: "unknown request card type"}
	var displayValid bool
	request.Title, displayValid = boundedOpenMausBotRequestString(message.Card, "title", 1_000)
	if !displayValid {
		return openMausBotRequestReadOnly(request), true, nil
	}
	request.Summary, displayValid = boundedOpenMausBotRequestString(message.Card, "subtitle", 10_000)
	if !displayValid {
		return openMausBotRequestReadOnly(request), true, nil
	}
	request.Tool, displayValid = boundedOpenMausBotRequestString(message.Card, "tool", 256)
	if !displayValid {
		return openMausBotRequestReadOnly(request), true, nil
	}
	request.Answered, displayValid = boundedOpenMausBotRequestString(message.Card, "answered", 64)
	if !displayValid {
		return openMausBotRequestReadOnly(request), true, nil
	}
	request.AnsweredText, displayValid = boundedOpenMausBotRequestString(message.Card, "answeredText", 8_000)
	if !displayValid || (request.Title == "" && request.Summary == "") {
		return openMausBotRequestReadOnly(request), true, nil
	}
	if raw := message.Card["options"]; len(raw) != 0 {
		if err := json.Unmarshal(raw, &request.Options); err != nil {
			return openMausBotRequestReadOnly(request), true, nil
		}
		if len(request.Options) > 20 {
			return openMausBotRequestReadOnly(request), true, nil
		}
		for _, option := range request.Options {
			if !utf8.ValidString(option) || utf8.RuneCountInString(option) > 1_000 {
				return openMausBotRequestReadOnly(request), true, nil
			}
		}
	}
	cardState := openMausBotRequestCardState(message.Card)
	typeName := requestStringField(message.Card, "requestType")
	if cardState == OpenMausBotRequestReadOnly {
		return openMausBotRequestReadOnly(request), true, nil
	}
	if typeName == "permission" && request.Tool != "" && openMausBotRequestCardKeysAllowed(message.Card) {
		request.Kind = OpenMausBotRequestPermission
		request.State = cardState
		request.ReadOnlyReason = ""
	} else if typeName == "question" && openMausBotRequestCardKeysAllowed(message.Card) {
		if raw, found := message.Card["questionRequest"]; found && !projectSingleTextQuestion(raw, &request) {
			return openMausBotRequestReadOnly(request), true, nil
		}
		request.Kind = OpenMausBotRequestQuestion
		request.State = cardState
		request.ReadOnlyReason = ""
	}
	return request, true, nil
}

// Match upstream answerableInWords for a single tool question. Unsupported
// protocols (including fixed choices and multi-select) stay read-only.
func projectSingleTextQuestion(raw json.RawMessage, request *OpenMausBotConversationRequest) bool {
	var form struct {
		Version   int    `json:"version"`
		Origin    string `json:"origin"`
		Questions []struct {
			Question    string `json:"question"`
			Header      string `json:"header"`
			MultiSelect bool   `json:"multiSelect"`
			Options     []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
			} `json:"options"`
		} `json:"questions"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&form) != nil || form.Version != 1 || (form.Origin != "" && form.Origin != "tool") || len(form.Questions) != 1 {
		return false
	}
	q := form.Questions[0]
	if q.MultiSelect || strings.TrimSpace(q.Question) == "" || q.Options == nil || len(q.Options) > 8 {
		return false
	}
	summary := q.Question
	options := make([]string, 0, len(q.Options))
	for _, option := range q.Options {
		if strings.TrimSpace(option.Label) == "" || utf8.RuneCountInString(option.Label) > 256 {
			return false
		}
		options = append(options, option.Label)
		if option.Description != "" {
			summary += "\n" + option.Label + " · " + option.Description
		}
	}
	if utf8.RuneCountInString(summary) > 10000 {
		return false
	}
	request.Summary, request.Options = summary, options
	return true
}

func openMausBotRequestCardKeysAllowed(card map[string]json.RawMessage) bool {
	for key := range card {
		switch key {
		case "title", "subtitle", "summaryCode", "summaryParams", "options", "requestId", "requestType", "answered", "answeredText", "answeredBy", "dismissed", "expired", "stopped", "tool", "held", "heldCode":
		case "questionRequest":
			if requestStringField(card, "requestType") != "question" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func openMausBotRequestCardState(card map[string]json.RawMessage) OpenMausBotRequestState {
	var dismissed, expired, stopped, held bool
	if !openMausBotOptionalBool(card, "held", &held) || held || !openMausBotOptionalBool(card, "dismissed", &dismissed) || !openMausBotOptionalBool(card, "expired", &expired) ||
		!openMausBotOptionalBool(card, "stopped", &stopped) || !openMausBotOptionalString(card, "answered") ||
		!openMausBotOptionalString(card, "answeredText") {
		return OpenMausBotRequestReadOnly
	}
	if dismissed || expired || stopped || requestStringField(card, "answered") != "" {
		return OpenMausBotRequestSettled
	}
	return OpenMausBotRequestPending
}

func openMausBotOptionalBool(card map[string]json.RawMessage, key string, value *bool) bool {
	raw, found := card[key]
	if !found {
		return true
	}
	return (string(raw) == "true" || string(raw) == "false") && json.Unmarshal(raw, value) == nil
}

func openMausBotOptionalString(card map[string]json.RawMessage, key string) bool {
	raw, found := card[key]
	if !found {
		return true
	}
	var value string
	return string(raw) != "null" && json.Unmarshal(raw, &value) == nil
}

func boundedOpenMausBotRequestString(card map[string]json.RawMessage, key string, maxRunes int) (string, bool) {
	raw, found := card[key]
	if !found {
		return "", true
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil || !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxRunes {
		return "", false
	}
	return value, true
}

func openMausBotRequestReadOnly(request OpenMausBotConversationRequest) OpenMausBotConversationRequest {
	request.Kind = OpenMausBotRequestUnknown
	request.State = OpenMausBotRequestReadOnly
	request.Title = ""
	request.Summary = ""
	request.Options = []string{}
	request.Tool = ""
	request.Answered = ""
	request.AnsweredText = ""
	request.ReadOnlyReason = "request card details exceed safe display limits"
	return request
}

func requestStringField(fields map[string]json.RawMessage, key string) string {
	var value string
	_ = json.Unmarshal(fields[key], &value)
	return value
}

func validOpenMausBotRequestID(value string) bool {
	if len(value) < 1 || len(value) > 128 || !utf8.ValidString(value) {
		return false
	}
	for index := range value {
		char := value[index]
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') &&
			char != '_' && char != '-' && char != '.' && char != ':' {
			return false
		}
	}
	return true
}
