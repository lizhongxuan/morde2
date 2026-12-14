package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type OpenMausBotMessageState string

type OpenMausBotMessageDispatchState string

const (
	OpenMausBotMessageSending  OpenMausBotMessageState = "sending"
	OpenMausBotMessageAccepted OpenMausBotMessageState = "accepted"
	OpenMausBotMessageQueued   OpenMausBotMessageState = "queued"
	OpenMausBotMessageUnknown  OpenMausBotMessageState = "unknown"
	OpenMausBotMessageRejected OpenMausBotMessageState = "rejected"
)

const (
	OpenMausBotMessageDispatchNone        OpenMausBotMessageDispatchState = "none"
	OpenMausBotMessageDispatchDirect      OpenMausBotMessageDispatchState = "direct"
	OpenMausBotMessageDispatchPending     OpenMausBotMessageDispatchState = "pending"
	OpenMausBotMessageDispatchClaimed     OpenMausBotMessageDispatchState = "claimed"
	OpenMausBotMessageDispatchSending     OpenMausBotMessageDispatchState = "sending"
	OpenMausBotMessageDispatchUnknown     OpenMausBotMessageDispatchState = "unknown"
	OpenMausBotMessageDispatchReconciling OpenMausBotMessageDispatchState = "reconciling"
	OpenMausBotMessageDispatchDone        OpenMausBotMessageDispatchState = "done"
)

var ErrOpenMausBotRuntimeBusy = errors.New("OpenMausBot refused the message because the Bot is busy")

type OpenMausBotMessageDelivery struct {
	DelegationRequested    bool
	OwnerID                string
	BotID                  string
	ConversationID         string
	ClientMessageID        string
	IdempotencyKey         string
	SendID                 string
	Content                string
	State                  OpenMausBotMessageState
	Queued                 bool
	RuntimeMessageID       string
	QueueID                string
	DispatchState          OpenMausBotMessageDispatchState
	DispatchAttempts       int
	DispatchLeaseToken     string
	DispatchLeaseExpiresAt time.Time
	NextDispatchAt         time.Time
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

type OpenMausBotMessageDispatchClaim struct {
	Delivery      OpenMausBotMessageDelivery
	LeaseToken    string
	ReconcileOnly bool
}

type OpenMausBotMessageDispatchDisposition string

const (
	OpenMausBotMessageDispositionAccepted      OpenMausBotMessageDispatchDisposition = "accepted"
	OpenMausBotMessageDispositionRuntimeQueued OpenMausBotMessageDispatchDisposition = "runtime_queued"
	OpenMausBotMessageDispositionBusy          OpenMausBotMessageDispatchDisposition = "busy"
	OpenMausBotMessageDispositionUnknown       OpenMausBotMessageDispatchDisposition = "unknown"
	OpenMausBotMessageDispositionRejected      OpenMausBotMessageDispatchDisposition = "rejected"
	OpenMausBotMessageDispositionRetry         OpenMausBotMessageDispatchDisposition = "retry"
)

type OpenMausBotRuntimeMessage struct {
	SendID  string
	Payload json.RawMessage
}

type OpenMausBotRuntimeMessagePage struct {
	Items        []OpenMausBotRuntimeMessage
	HasMore      bool
	ActiveLeafID *string
	ActiveSendID *string
}

type OpenMausBotConversationMessagePage struct {
	Items                 []json.RawMessage
	Deliveries            []OpenMausBotMessageDelivery
	HasMore               bool
	ActiveLeafID          *string
	ActiveClientMessageID *string
}

type OpenMausBotRuntimeSendReceipt struct {
	Queued           bool
	QueueID          string
	RuntimeMessageID string
}

type OpenMausBotRuntimeEvent struct {
	Kind    string
	Cursor  string
	Resumed bool
	Resync  bool
}

type OpenMausBotMessageRuntime interface {
	ListOpenMausBotMessages(context.Context, string, string, string, string, int) (OpenMausBotRuntimeMessagePage, error)
	SendOpenMausBotMessage(context.Context, string, string, string, string, string) (OpenMausBotRuntimeSendReceipt, error)
	StreamOpenMausBotEvents(context.Context, string, string, string, string, func(OpenMausBotRuntimeEvent) error) error
}

type OpenMausBotModelCapabilityRuntime interface {
	SendOpenMausBotMessageWithModelCapability(context.Context, string, string, string, string, string, string) (OpenMausBotRuntimeSendReceipt, error)
}

type OpenMausBotResourceCapabilityRuntime interface {
	SendOpenMausBotMessageWithCapabilities(context.Context, string, string, string, string, string, string, string) (OpenMausBotRuntimeSendReceipt, error)
}

type OpenMausBotMessageStore interface {
	ReserveOpenMausBotMessage(context.Context, string, string, string, string, string, string, string, []byte) (OpenMausBotMessageDelivery, bool, error)
	SetOpenMausBotMessageState(context.Context, string, string, string, string, OpenMausBotMessageState, string, string) (OpenMausBotMessageDelivery, error)
	ClaimNextOpenMausBotMessage(context.Context, string, time.Duration) (OpenMausBotMessageDispatchClaim, bool, error)
	BeginOpenMausBotMessageDispatch(context.Context, OpenMausBotMessageDispatchClaim) (bool, error)
	CompleteOpenMausBotMessageDispatch(context.Context, OpenMausBotMessageDispatchClaim, OpenMausBotMessageDispatchDisposition, string, string, time.Time) (OpenMausBotMessageDelivery, bool, error)
	ReleaseOpenMausBotMessageDispatch(context.Context, OpenMausBotMessageDispatchClaim, time.Time) (bool, error)
	RequestOpenMausBotMessageReconciliation(context.Context, string, string, string, string, string) error
	ListOpenMausBotMessageDeliveries(context.Context, string, string, string) ([]OpenMausBotMessageDelivery, error)
	ListOpenMausBotMessageDeliveriesForPage(context.Context, string, string, string, []string) ([]OpenMausBotMessageDelivery, error)
	ReconcileOpenMausBotMessageAccepted(context.Context, string, string, string, string, string, string, string) (OpenMausBotMessageDelivery, error)
}

type openMausBotDelegationKey struct{}

// OpenMausBotDelegationRequested only controls advertising the tool. Execution
// must still validate the durable send, collaborator and current authorization.
func OpenMausBotDelegationRequested(ctx context.Context) bool {
	requested, _ := ctx.Value(openMausBotDelegationKey{}).(bool)
	return requested
}

func (s *OpenMausBotService) OpenMausBotDelegationWriteEnabled() bool {
	return s != nil && s.delegationWriteEnabled
}

// SetDelegationWriteEnabled is configured before the server accepts requests.
func (s *OpenMausBotService) SetDelegationWriteEnabled(enabled bool) {
	s.delegationWriteEnabled = enabled
}

type openMausBotDelegatedMessageStore interface {
	ReserveOpenMausBotDelegatedMessage(context.Context, string, SendOpenMausBotMessageCommand, string, []byte) (OpenMausBotMessageDelivery, bool, error)
}

type SendOpenMausBotMessageCommand struct {
	BotID           string
	ConversationID  string
	ClientMessageID string
	IdempotencyKey  string
	Text            string
	DelegatedBotIDs []string
	WorkspaceFile   *OpenMausBotWorkspaceFileReference
}

func (s *OpenMausBotService) ListConversationMessages(ctx context.Context, principal identity.Principal, botID, conversationID, before string, limit int) (OpenMausBotConversationMessagePage, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskRead); err != nil {
		return OpenMausBotConversationMessagePage{}, err
	}
	if limit < 1 || limit > 200 || (before != "" && !validOpenMausBotClientMessageID(before)) {
		return OpenMausBotConversationMessagePage{}, domain.InvalidArgument("pagination", "message page is invalid")
	}
	bot, err := s.activeBot(ctx, principal.UserID, botID)
	if err != nil {
		return OpenMausBotConversationMessagePage{}, err
	}
	conversation, err := s.conversationStore.GetOpenMausBotConversation(ctx, principal.UserID, botID, conversationID)
	if err != nil {
		return OpenMausBotConversationMessagePage{}, err
	}
	if conversation.State != OpenMausBotConversationActive || conversation.RuntimeID == "" {
		return OpenMausBotConversationMessagePage{}, domain.NewError(domain.CodeConflict, "conversation is not active")
	}
	runtime, ok := s.runtime.(OpenMausBotMessageRuntime)
	store, storeOK := s.store.(OpenMausBotMessageStore)
	if !ok || !storeOK {
		return OpenMausBotConversationMessagePage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot messaging is unavailable")
	}
	page, err := runtime.ListOpenMausBotMessages(ctx, principal.UserID, bot.RuntimeID, conversation.RuntimeID, before, limit)
	if err != nil {
		return OpenMausBotConversationMessagePage{}, openMausBotUnavailable(err)
	}
	if len(page.Items) > limit || len(page.Items) > 200 {
		return OpenMausBotConversationMessagePage{}, errors.New("OpenMausBot returned an invalid message page")
	}
	sendIDs := make([]string, 0, len(page.Items))
	seenSendIDs := make(map[string]struct{}, len(page.Items))
	for _, message := range page.Items {
		if message.SendID == "" || len(message.SendID) > 256 || !utf8.ValidString(message.SendID) || strings.ContainsRune(message.SendID, '\x00') {
			continue
		}
		if _, found := seenSendIDs[message.SendID]; found {
			continue
		}
		seenSendIDs[message.SendID] = struct{}{}
		sendIDs = append(sendIDs, message.SendID)
	}
	if page.ActiveSendID != nil && validOpenMausBotClientMessageID(*page.ActiveSendID) {
		if _, found := seenSendIDs[*page.ActiveSendID]; !found {
			seenSendIDs[*page.ActiveSendID] = struct{}{}
			sendIDs = append(sendIDs, *page.ActiveSendID)
		}
	}
	// Include the bounded active outbox even when the runtime transcript page is
	// empty. The PC client keeps message text locally and needs the server state
	// to recover queued or indeterminate sends after a reload.
	deliveries, err := store.ListOpenMausBotMessageDeliveriesForPage(ctx, principal.UserID, botID, conversationID, sendIDs)
	if err != nil {
		return OpenMausBotConversationMessagePage{}, err
	}
	bySendID := make(map[string]OpenMausBotMessageDelivery, len(deliveries))
	for _, delivery := range deliveries {
		bySendID[delivery.SendID] = delivery
	}
	items := make([]json.RawMessage, 0, len(page.Items))
	for _, message := range page.Items {
		payload, err := projectOpenMausBotMessage(message.Payload)
		if err != nil {
			return OpenMausBotConversationMessagePage{}, err
		}
		if delivery, found := bySendID[message.SendID]; found {
			runtimeMessageID, transcriptText, transcriptMatch := openMausBotTranscriptMessageMatch(message.Payload, delivery.SendID)
			staleSending := delivery.State == OpenMausBotMessageSending && !delivery.UpdatedAt.IsZero() && time.Since(delivery.UpdatedAt) >= 2*time.Minute
			if transcriptMatch && (delivery.State == OpenMausBotMessageUnknown || delivery.State == OpenMausBotMessageQueued || staleSending) {
				if runtimeMessageID != "" {
					reconciled, reconcileErr := store.ReconcileOpenMausBotMessageAccepted(ctx, principal.UserID, botID, conversationID,
						delivery.ClientMessageID, message.SendID, runtimeMessageID, transcriptText)
					if reconcileErr != nil {
						return OpenMausBotConversationMessagePage{}, reconcileErr
					}
					delivery = reconciled
					bySendID[message.SendID] = delivery
					for index := range deliveries {
						if deliveries[index].SendID == message.SendID {
							deliveries[index] = delivery
							break
						}
					}
				}
			}
			payload, err = attachOpenMausBotMessageDelivery(payload, delivery)
			if err != nil {
				return OpenMausBotConversationMessagePage{}, err
			}
		}
		items = append(items, payload)
	}
	for index := range deliveries {
		deliveries[index] = projectIndeterminateOpenMausBotDelivery(deliveries[index])
	}
	var activeClientMessageID *string
	if page.ActiveSendID != nil {
		if delivery, found := bySendID[*page.ActiveSendID]; found &&
			(delivery.State == OpenMausBotMessageSending || delivery.State == OpenMausBotMessageAccepted ||
				delivery.State == OpenMausBotMessageQueued || delivery.State == OpenMausBotMessageUnknown) {
			clientMessageID := delivery.ClientMessageID
			activeClientMessageID = &clientMessageID
		}
	}
	return OpenMausBotConversationMessagePage{Items: items, Deliveries: deliveries, HasMore: page.HasMore, ActiveLeafID: page.ActiveLeafID,
		ActiveClientMessageID: activeClientMessageID}, nil
}

func projectOpenMausBotMessage(payload json.RawMessage) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil || fields == nil {
		return nil, errors.New("OpenMausBot returned an invalid message")
	}
	id, idValid := boundedOpenMausBotRequestString(fields, "id", 128)
	role, roleValid := boundedOpenMausBotRequestString(fields, "role", 32)
	kind, kindValid := boundedOpenMausBotRequestString(fields, "kind", 32)
	if !idValid || !validOpenMausBotClientMessageID(id) || !roleValid || role == "" || !kindValid || kind == "" {
		return nil, errors.New("OpenMausBot returned an invalid message identity")
	}
	projected := map[string]any{"id": id, "role": role, "kind": kind}
	text, textValid := boundedOpenMausBotRequestString(fields, "text", 100_000)
	textTruncated := false
	if !textValid {
		var originalText string
		if rawText := fields["text"]; len(rawText) != 0 && json.Unmarshal(rawText, &originalText) == nil && utf8.ValidString(originalText) {
			textTruncated = utf8.RuneCountInString(originalText) > 100_000
		}
	}
	if raw := fields["at"]; len(raw) != 0 {
		var at json.Number
		if json.Unmarshal(raw, &at) == nil {
			value, err := strconv.ParseFloat(at.String(), 64)
			if err == nil && !math.IsInf(value, 0) && !math.IsNaN(value) {
				projected["at"] = at
			}
		}
	}
	readOnly := false
	if kind == "options" {
		card, cardReadOnly := projectOpenMausBotOptionCard(fields["card"])
		projected["card"] = card
		readOnly = cardReadOnly
	}
	if textValid && text != "" && !readOnly {
		projected["text"] = text
	} else if textTruncated && !readOnly {
		projected["text_truncated"] = true
	}
	result, err := json.Marshal(projected)
	if err != nil {
		return nil, errors.New("OpenMausBot message could not be projected")
	}
	return result, nil
}

func projectOpenMausBotOptionCard(raw json.RawMessage) (map[string]any, bool) {
	card := make(map[string]json.RawMessage)
	if len(raw) == 0 || json.Unmarshal(raw, &card) != nil || card == nil {
		return map[string]any{"morde_read_only": true}, true
	}
	projected := make(map[string]any)
	validDetails := true
	copyString := func(key string, limit int) string {
		value, valid := boundedOpenMausBotRequestString(card, key, limit)
		if valid {
			if _, exists := card[key]; exists {
				projected[key] = value
			}
			return value
		}
		validDetails = false
		return ""
	}
	title := copyString("title", 1_000)
	subtitle := copyString("subtitle", 10_000)
	requestID := copyString("requestId", 128)
	requestType := copyString("requestType", 32)
	tool := copyString("tool", 256)
	copyString("answered", 64)
	_ = copyString("answeredText", 8_000)
	_ = copyString("held", 1_000)
	if validDetails && openMausBotRequestCardState(card) == OpenMausBotRequestReadOnly {
		validDetails = false
	}
	if rawOptions, exists := card["options"]; exists {
		var options []string
		if json.Unmarshal(rawOptions, &options) != nil || len(options) > 20 {
			projected["options"] = []string{}
			validDetails = false
		} else {
			optionsValid := true
			for _, option := range options {
				if !utf8.ValidString(option) || utf8.RuneCountInString(option) > 1_000 {
					optionsValid = false
					break
				}
			}
			if optionsValid {
				if options == nil {
					options = []string{}
				}
				projected["options"] = options
			} else {
				projected["options"] = []string{}
				validDetails = false
			}
		}
	}
	for _, key := range []string{"dismissed", "expired", "stopped"} {
		if rawValue, exists := card[key]; exists {
			var value bool
			if json.Unmarshal(rawValue, &value) == nil {
				projected[key] = value
			}
		}
	}

	requestIDValid := validOpenMausBotRequestID(requestID)
	requestTypeSupported := requestType == string(OpenMausBotRequestPermission) || requestType == string(OpenMausBotRequestQuestion)
	ordinaryCard := requestIDValid && requestTypeSupported && openMausBotRequestCardKeysAllowed(card) &&
		openMausBotRequestCardState(card) != OpenMausBotRequestReadOnly && validDetails && (title != "" || subtitle != "") &&
		(requestType != string(OpenMausBotRequestPermission) || tool != "")
	if !ordinaryCard {
		projected["morde_read_only"] = true
	}
	if !validDetails {
		delete(projected, "requestType")
	}
	if !requestIDValid {
		delete(projected, "requestId")
	}
	if requestType == string(OpenMausBotRequestPermission) && tool == "" {
		delete(projected, "requestType")
	}
	return projected, !ordinaryCard
}

func (s *OpenMausBotService) SendConversationMessage(ctx context.Context, principal identity.Principal, command SendOpenMausBotMessageCommand) (OpenMausBotMessageDelivery, bool, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskSubmit); err != nil {
		return OpenMausBotMessageDelivery{}, false, err
	}
	if !validOpenMausBotClientMessageID(command.ClientMessageID) || !domain.ValidConversationID(command.ConversationID) ||
		!validOpenMausBotID(command.BotID) {
		return OpenMausBotMessageDelivery{}, false, domain.InvalidArgument("message", "message identity is invalid")
	}
	command.IdempotencyKey = strings.TrimSpace(command.IdempotencyKey)
	if command.IdempotencyKey == "" {
		command.IdempotencyKey = command.ClientMessageID
	}
	if !validOpenMausBotIdempotencyKey(command.IdempotencyKey) {
		return OpenMausBotMessageDelivery{}, false, domain.InvalidArgument("idempotency_key", "message idempotency key is invalid")
	}
	if !utf8.ValidString(command.Text) || strings.TrimSpace(command.Text) == "" || len(command.Text) > 100_000 {
		return OpenMausBotMessageDelivery{}, false, domain.InvalidArgument("text", "message text is invalid")
	}
	bot, err := s.activeBot(ctx, principal.UserID, command.BotID)
	if err != nil {
		return OpenMausBotMessageDelivery{}, false, err
	}
	conversation, err := s.conversationStore.GetOpenMausBotConversation(ctx, principal.UserID, command.BotID, command.ConversationID)
	if err != nil {
		return OpenMausBotMessageDelivery{}, false, err
	}
	if conversation.State != OpenMausBotConversationActive || conversation.RuntimeID == "" {
		return OpenMausBotMessageDelivery{}, false, domain.NewError(domain.CodeConflict, "conversation is not active")
	}
	_, ok := s.runtime.(OpenMausBotMessageRuntime)
	store, storeOK := s.store.(OpenMausBotMessageStore)
	modelRuntime, modelRuntimeOK := s.runtime.(OpenMausBotModelCapabilityRuntime)
	if !ok || !storeOK || !modelRuntimeOK || s.modelCapabilities == nil {
		return OpenMausBotMessageDelivery{}, false, domain.NewError(domain.CodeHostNotReady, "OpenMausBot messaging is unavailable")
	}
	if command.WorkspaceFile != nil {
		if _, supported := s.runtime.(OpenMausBotResourceCapabilityRuntime); !supported || s.resourceCapabilities == nil {
			return OpenMausBotMessageDelivery{}, false, domain.NewError(domain.CodeHostNotReady, "workspace file access unavailable")
		}
		if _, err := s.ReadConversationWorkspaceFiles(ctx, principal, conversationFileQuery(command.BotID, command.ConversationID, command.WorkspaceFile)); err != nil {
			return OpenMausBotMessageDelivery{}, false, err
		}
		command.Text, err = encodeOpenMausBotFile(command.Text, *command.WorkspaceFile)
		if err != nil {
			return OpenMausBotMessageDelivery{}, false, err
		}
		if len(command.Text) > 100_000 {
			return OpenMausBotMessageDelivery{}, false, domain.NewError(domain.CodeRequestTooLarge, "message with file exceeds limit")
		}
	} else if _, ref := decodeOpenMausBotFile(command.Text); ref != nil {
		return OpenMausBotMessageDelivery{}, false, domain.InvalidArgument("workspace_file", "select an authorized workspace file")
	}
	payload, err := json.Marshal(struct {
		ClientMessageID string `json:"client_message_id"`
		IdempotencyKey  string `json:"idempotency_key"`
		Text            string `json:"text"`
	}{command.ClientMessageID, command.IdempotencyKey, command.Text})
	if err != nil {
		return OpenMausBotMessageDelivery{}, false, err
	}
	hash := sha256.Sum256(payload)
	sendID := openMausBotMessageSendID(principal.UserID, command.BotID, command.ConversationID, command.ClientMessageID)
	var delivery OpenMausBotMessageDelivery
	var replayed bool
	if command.DelegatedBotIDs != nil {
		if !s.OpenMausBotDelegationWriteEnabled() {
			return OpenMausBotMessageDelivery{}, false, domain.NewError(domain.CodeForbidden, "message delegation is disabled")
		}
		if err := validateConversationPrincipal(principal, identity.ScopeTaskRead); err != nil {
			return OpenMausBotMessageDelivery{}, false, err
		}
		if len(command.DelegatedBotIDs) < 1 || len(command.DelegatedBotIDs) > 4 || command.WorkspaceFile != nil {
			return OpenMausBotMessageDelivery{}, false, domain.InvalidArgument("delegated_bot_ids", "select one to four collaborators for a text message")
		}
		seen := map[string]bool{command.BotID: true}
		for _, id := range command.DelegatedBotIDs {
			if !validOpenMausBotID(id) || seen[id] {
				return OpenMausBotMessageDelivery{}, false, domain.InvalidArgument("delegated_bot_ids", "invalid collaborator")
			}
			seen[id] = true
		}
		delegateStore, ok := store.(openMausBotDelegatedMessageStore)
		if !ok {
			return OpenMausBotMessageDelivery{}, false, domain.NewError(domain.CodeHostNotReady, "delegation unavailable")
		}
		delivery, replayed, err = delegateStore.ReserveOpenMausBotDelegatedMessage(ctx, principal.UserID, command, sendID, hash[:])
	} else {
		delivery, replayed, err = store.ReserveOpenMausBotMessage(ctx, principal.UserID, command.BotID, command.ConversationID,
			command.ClientMessageID, command.IdempotencyKey, sendID, command.Text, hash[:])
	}
	if err != nil {
		return OpenMausBotMessageDelivery{}, false, err
	}
	if delivery.State == OpenMausBotMessageAccepted || delivery.State == OpenMausBotMessageQueued {
		return delivery, true, nil
	}
	if delivery.State == OpenMausBotMessageRejected {
		return delivery, true, domain.NewError(domain.CodeConflict, "this message was rejected; send a new message with a new ID")
	}
	if replayed {
		// An unknown or stale send is reconciled by transcript evidence only. A
		// replay can wake that read-only reconciliation, but never resends it.
		if delivery.State == OpenMausBotMessageUnknown ||
			(delivery.State == OpenMausBotMessageSending && !delivery.UpdatedAt.IsZero() && time.Since(delivery.UpdatedAt) >= 2*time.Minute) {
			if err := store.RequestOpenMausBotMessageReconciliation(ctx, principal.UserID, command.BotID, command.ConversationID,
				command.ClientMessageID, delivery.SendID); err != nil {
				return OpenMausBotMessageDelivery{}, true, err
			}
		}
		return projectOpenMausBotReplayDelivery(delivery), true, nil
	}
	if delivery.State == OpenMausBotMessageQueued {
		// An earlier message owns this conversation's queue head. Preserve order;
		// the dispatcher will issue a fresh capability when this row reaches it.
		return delivery, false, nil
	}
	modelCapability, err := s.modelCapabilities.Issue(ctx, principal.UserID, bot.ID, bot.RuntimeID, conversation.ID, conversation.RuntimeID, delivery.SendID)
	if err != nil {
		failed := rejectUndispatchedOpenMausBotMessage(ctx, store, s.modelCapabilities, s.resourceCapabilities, delivery)
		return failed, replayed, domain.NewError(domain.CodeHostNotReady, "OpenMausBot model capability is unavailable")
	}
	reservedDelivery := delivery
	delivery, err = store.SetOpenMausBotMessageState(ctx, principal.UserID, command.BotID, command.ConversationID,
		command.ClientMessageID, OpenMausBotMessageSending, "", "")
	if err != nil {
		_ = rejectUndispatchedOpenMausBotMessage(ctx, store, s.modelCapabilities, s.resourceCapabilities, reservedDelivery)
		return OpenMausBotMessageDelivery{}, replayed, err
	}
	resourceCapability, issueErr := s.issueOpenMausBotResourceCapability(ctx, delivery, modelCapability, bot.RuntimeID, conversation.RuntimeID, nil)
	if issueErr != nil {
		failed := rejectUndispatchedOpenMausBotMessage(ctx, store, s.modelCapabilities, s.resourceCapabilities, delivery)
		return failed, replayed, domain.NewError(domain.CodeHostNotReady, "OpenMausBot resource capability is unavailable")
	}
	sendCtx := context.WithValue(ctx, openMausBotDelegationKey{}, delivery.DelegationRequested)
	receipt, err := s.sendOpenMausBotMessageWithCapabilities(sendCtx, modelRuntime, principal.UserID, bot.RuntimeID,
		conversation.RuntimeID, delivery.SendID, command.Text, modelCapability, resourceCapability)
	sendErr := err
	if sendErr != nil {
		if errors.Is(sendErr, ErrOpenMausBotRuntimeBusy) {
			resourceErr := revokeOpenMausBotResourceCapability(ctx, s.resourceCapabilities, delivery)
			queued, busyErr := s.modelCapabilities.ConfirmBusy(ctx, modelCapability, delivery, "", time.Now().Add(openMausBotMessageRetryDelay(delivery.DispatchAttempts)))
			return queued, replayed, errors.Join(resourceErr, busyErr)
		}
		state := OpenMausBotMessageUnknown
		code := domain.CodeOf(sendErr)
		switch code {
		case domain.CodeInvalidArgument, domain.CodeNotFound, domain.CodeForbidden, domain.CodeConflict:
			state = OpenMausBotMessageRejected
		}
		delivery, err = store.SetOpenMausBotMessageState(ctx, principal.UserID, command.BotID, command.ConversationID,
			command.ClientMessageID, state, "", "")
		if err != nil {
			return OpenMausBotMessageDelivery{}, replayed, err
		}
		if state == OpenMausBotMessageRejected && delivery.State == OpenMausBotMessageRejected {
			resourceErr := revokeOpenMausBotResourceCapability(ctx, s.resourceCapabilities, delivery)
			modelErr := revokeOpenMausBotModelCapability(ctx, s.modelCapabilities, modelCapability)
			if errors.Join(resourceErr, modelErr) != nil {
				return OpenMausBotMessageDelivery{}, replayed, domain.NewError(domain.CodeHostNotReady, "OpenMausBot capability revocation is unavailable")
			}
			return delivery, replayed, sendErr
		}
		return delivery, replayed, nil
	}
	state := OpenMausBotMessageAccepted
	if receipt.Queued {
		state = OpenMausBotMessageQueued
	}
	delivery, err = store.SetOpenMausBotMessageState(ctx, principal.UserID, command.BotID, command.ConversationID,
		command.ClientMessageID, state, receipt.RuntimeMessageID, receipt.QueueID)
	if err != nil {
		return OpenMausBotMessageDelivery{}, replayed, err
	}
	return delivery, replayed, nil
}

// DispatchNextConversationMessage handles at most one queue head. The lease is
// committed before any runtime call, so a restarted process can distinguish a
// not-yet-started claim from a send whose outcome requires transcript review.
func (s *OpenMausBotService) DispatchNextConversationMessage(ctx context.Context) (bool, error) {
	store, ok := s.store.(OpenMausBotMessageStore)
	runtime, runtimeOK := s.runtime.(OpenMausBotMessageRuntime)
	modelRuntime, modelRuntimeOK := s.runtime.(OpenMausBotModelCapabilityRuntime)
	if !ok || !runtimeOK || !modelRuntimeOK || s.modelCapabilities == nil {
		return false, domain.NewError(domain.CodeHostNotReady, "OpenMausBot message dispatch is unavailable")
	}
	var tokenBytes [32]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		return false, fmt.Errorf("create OpenMausBot message lease token: %w", err)
	}
	claim, found, err := store.ClaimNextOpenMausBotMessage(ctx, hex.EncodeToString(tokenBytes[:]), 90*time.Second)
	if err != nil || !found {
		return found, err
	}
	if claim.ReconcileOnly {
		return true, s.reconcileOpenMausBotMessageDispatch(ctx, store, runtime, claim)
	}
	return true, s.dispatchOpenMausBotQueuedMessage(ctx, store, modelRuntime, runtime, claim)
}

func (s *OpenMausBotService) dispatchOpenMausBotQueuedMessage(ctx context.Context, store OpenMausBotMessageStore,
	modelRuntime OpenMausBotModelCapabilityRuntime, runtime OpenMausBotMessageRuntime, claim OpenMausBotMessageDispatchClaim) error {
	delivery := claim.Delivery
	bot, err := s.activeBot(ctx, delivery.OwnerID, delivery.BotID)
	if err != nil {
		if domain.CodeOf(err) == domain.CodeNotFound || domain.CodeOf(err) == domain.CodeConflict {
			_, _, finishErr := store.CompleteOpenMausBotMessageDispatch(ctx, claim, OpenMausBotMessageDispositionRejected, "", "", time.Time{})
			return finishErr
		}
		_, releaseErr := store.ReleaseOpenMausBotMessageDispatch(ctx, claim, time.Now().Add(5*time.Second))
		return errors.Join(err, releaseErr)
	}
	conversation, err := s.conversationStore.GetOpenMausBotConversation(ctx, delivery.OwnerID, delivery.BotID, delivery.ConversationID)
	if err != nil {
		if domain.CodeOf(err) == domain.CodeNotFound || domain.CodeOf(err) == domain.CodeConflict {
			_, _, finishErr := store.CompleteOpenMausBotMessageDispatch(ctx, claim, OpenMausBotMessageDispositionRejected, "", "", time.Time{})
			return finishErr
		}
		_, releaseErr := store.ReleaseOpenMausBotMessageDispatch(ctx, claim, time.Now().Add(5*time.Second))
		return errors.Join(err, releaseErr)
	}
	if conversation.State != OpenMausBotConversationActive || conversation.RuntimeID == "" {
		_, _, err := store.CompleteOpenMausBotMessageDispatch(ctx, claim, OpenMausBotMessageDispositionRejected, "", "", time.Time{})
		return err
	}
	if delivery.DelegationRequested && !s.OpenMausBotDelegationWriteEnabled() {
		_, _, finishErr := store.CompleteOpenMausBotMessageDispatch(ctx, claim, OpenMausBotMessageDispositionRejected, "", "", time.Time{})
		return finishErr
	}
	if _, ref := decodeOpenMausBotFile(delivery.Content); ref != nil {
		if _, err := s.attachmentReader.readConversationFiles(ctx, delivery.OwnerID, conversationFileQuery(bot.ID, conversation.ID, ref)); err != nil || s.resourceCapabilities == nil {
			_, _, finishErr := store.CompleteOpenMausBotMessageDispatch(ctx, claim, OpenMausBotMessageDispositionRejected, "", "", time.Time{})
			return finishErr
		}
	}
	capability, err := s.modelCapabilities.IssueForDispatch(ctx, claim, bot.RuntimeID, conversation.RuntimeID)
	if err != nil {
		if domain.CodeOf(err) == domain.CodeForbidden {
			_, _, finishErr := store.CompleteOpenMausBotMessageDispatch(ctx, claim, OpenMausBotMessageDispositionRejected, "", "", time.Time{})
			return errors.Join(err, finishErr)
		}
		_, releaseErr := store.ReleaseOpenMausBotMessageDispatch(ctx, claim, time.Now().Add(5*time.Second))
		return errors.Join(domain.NewError(domain.CodeHostNotReady, "OpenMausBot model capability is unavailable"), releaseErr)
	}
	resourceCapability, err := s.issueOpenMausBotResourceCapability(ctx, delivery, capability, bot.RuntimeID, conversation.RuntimeID, &claim)
	if err != nil {
		resourceErr := revokeOpenMausBotResourceCapability(ctx, s.resourceCapabilities, delivery)
		modelErr := revokeOpenMausBotModelCapability(ctx, s.modelCapabilities, capability)
		_, releaseErr := store.ReleaseOpenMausBotMessageDispatch(ctx, claim, time.Now().Add(5*time.Second))
		return errors.Join(resourceErr, modelErr, domain.NewError(domain.CodeHostNotReady, "OpenMausBot resource capability is unavailable"), releaseErr)
	}
	started, err := store.BeginOpenMausBotMessageDispatch(ctx, claim)
	if err != nil {
		resourceErr := revokeOpenMausBotResourceCapability(ctx, s.resourceCapabilities, delivery)
		modelErr := revokeOpenMausBotModelCapability(ctx, s.modelCapabilities, capability)
		return errors.Join(resourceErr, modelErr, err)
	}
	if !started {
		resourceErr := revokeOpenMausBotResourceCapability(ctx, s.resourceCapabilities, delivery)
		modelErr := revokeOpenMausBotModelCapability(ctx, s.modelCapabilities, capability)
		return errors.Join(resourceErr, modelErr, domain.NewError(domain.CodeConflict, "OpenMausBot message dispatch lease expired"))
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	sendCtx := context.WithValue(callCtx, openMausBotDelegationKey{}, delivery.DelegationRequested)
	receipt, sendErr := s.sendOpenMausBotMessageWithCapabilities(sendCtx, modelRuntime, delivery.OwnerID, bot.RuntimeID,
		conversation.RuntimeID, delivery.SendID, delivery.Content, capability, resourceCapability)
	cancel()
	if sendErr != nil {
		if errors.Is(sendErr, ErrOpenMausBotRuntimeBusy) {
			resourceErr := revokeOpenMausBotResourceCapability(ctx, s.resourceCapabilities, delivery)
			_, err := s.modelCapabilities.ConfirmBusy(ctx, capability, delivery, claim.LeaseToken,
				time.Now().Add(openMausBotMessageRetryDelay(delivery.DispatchAttempts)))
			return errors.Join(resourceErr, err)
		}
		if openMausBotMessageSendWasDefinitelyRejected(sendErr) {
			resourceErr := revokeOpenMausBotResourceCapability(ctx, s.resourceCapabilities, delivery)
			modelErr := revokeOpenMausBotModelCapability(ctx, s.modelCapabilities, capability)
			_, _, err := store.CompleteOpenMausBotMessageDispatch(ctx, claim, OpenMausBotMessageDispositionRejected, "", "", time.Time{})
			return errors.Join(resourceErr, modelErr, err)
		}
		messageID, found, reconcileErr := findOpenMausBotTranscriptMessage(ctx, runtime, delivery, bot.RuntimeID, conversation.RuntimeID)
		if reconcileErr == nil && found {
			_, _, err := store.CompleteOpenMausBotMessageDispatch(ctx, claim, OpenMausBotMessageDispositionAccepted, messageID, "", time.Time{})
			return err
		}
		_, _, finishErr := store.CompleteOpenMausBotMessageDispatch(ctx, claim, OpenMausBotMessageDispositionUnknown, "", "",
			time.Now().Add(openMausBotMessageReconcileDelay))
		return errors.Join(sendErr, reconcileErr, finishErr)
	}
	disposition := OpenMausBotMessageDispositionAccepted
	if receipt.Queued {
		disposition = OpenMausBotMessageDispositionRuntimeQueued
	}
	_, _, err = store.CompleteOpenMausBotMessageDispatch(ctx, claim, disposition, receipt.RuntimeMessageID, receipt.QueueID, time.Time{})
	return err
}

func (s *OpenMausBotService) reconcileOpenMausBotMessageDispatch(ctx context.Context, store OpenMausBotMessageStore,
	runtime OpenMausBotMessageRuntime, claim OpenMausBotMessageDispatchClaim) error {
	delivery := claim.Delivery
	bot, err := s.activeBot(ctx, delivery.OwnerID, delivery.BotID)
	if err != nil {
		_, _, finishErr := store.CompleteOpenMausBotMessageDispatch(ctx, claim, OpenMausBotMessageDispositionUnknown, "", "",
			time.Now().Add(openMausBotMessageReconcileDelay))
		return errors.Join(err, finishErr)
	}
	conversation, err := s.conversationStore.GetOpenMausBotConversation(ctx, delivery.OwnerID, delivery.BotID, delivery.ConversationID)
	if err != nil || conversation.RuntimeID == "" {
		_, _, finishErr := store.CompleteOpenMausBotMessageDispatch(ctx, claim, OpenMausBotMessageDispositionUnknown, "", "",
			time.Now().Add(openMausBotMessageReconcileDelay))
		return errors.Join(err, finishErr)
	}
	messageID, found, err := findOpenMausBotTranscriptMessage(ctx, runtime, delivery, bot.RuntimeID, conversation.RuntimeID)
	if err != nil {
		_, _, finishErr := store.CompleteOpenMausBotMessageDispatch(ctx, claim, OpenMausBotMessageDispositionUnknown, "", "",
			time.Now().Add(openMausBotMessageReconcileDelay))
		return errors.Join(err, finishErr)
	}
	if found {
		_, _, err = store.CompleteOpenMausBotMessageDispatch(ctx, claim, OpenMausBotMessageDispositionAccepted, messageID, "", time.Time{})
		return err
	}
	_, _, err = store.CompleteOpenMausBotMessageDispatch(ctx, claim, OpenMausBotMessageDispositionUnknown, "", "",
		time.Now().Add(openMausBotMessageReconcileDelay))
	return err
}

const openMausBotMessageReconcileDelay = 15 * time.Second

func openMausBotMessageRetryDelay(attempts int) time.Duration {
	if attempts < 0 {
		attempts = 0
	}
	if attempts > 5 {
		attempts = 5
	}
	return time.Duration(1<<attempts) * time.Second
}

func openMausBotMessageSendWasDefinitelyRejected(err error) bool {
	switch domain.CodeOf(err) {
	case domain.CodeInvalidArgument, domain.CodeNotFound, domain.CodeForbidden, domain.CodeConflict,
		domain.CodeUnauthenticated, domain.CodeRateLimited:
		return true
	default:
		return false
	}
}

func findOpenMausBotTranscriptMessage(ctx context.Context, runtime OpenMausBotMessageRuntime,
	delivery OpenMausBotMessageDelivery, runtimeBotID, runtimeConversationID string) (string, bool, error) {
	const pageLimit = 200
	const maximumPages = 20
	before := ""
	foundID := ""
	for pageNumber := 0; pageNumber < maximumPages; pageNumber++ {
		page, err := runtime.ListOpenMausBotMessages(ctx, delivery.OwnerID, runtimeBotID, runtimeConversationID, before, pageLimit)
		if err != nil {
			return "", false, openMausBotUnavailable(err)
		}
		if len(page.Items) > pageLimit {
			return "", false, errors.New("OpenMausBot returned an invalid reconciliation page")
		}
		for _, message := range page.Items {
			if message.SendID != delivery.SendID {
				continue
			}
			id, transcriptText, matches := openMausBotTranscriptMessageMatch(message.Payload, delivery.SendID)
			if !matches || transcriptText != delivery.Content || id == "" || (foundID != "" && foundID != id) {
				return "", false, domain.NewError(domain.CodeConflict, "OpenMausBot transcript message does not match its queued delivery")
			}
			foundID = id
		}
		if foundID != "" {
			return foundID, true, nil
		}
		if !page.HasMore || len(page.Items) == 0 {
			return "", false, nil
		}
		oldestID, _ := boundedOpenMausBotRequestString(openMausBotJSONFields(page.Items[0].Payload), "id", 128)
		if !validOpenMausBotClientMessageID(oldestID) || oldestID == before {
			return "", false, errors.New("OpenMausBot returned a non-advancing reconciliation cursor")
		}
		before = oldestID
	}
	// A bounded scan that cannot find the target is not evidence of rejection.
	return "", false, nil
}

func openMausBotJSONFields(payload json.RawMessage) map[string]json.RawMessage {
	fields := make(map[string]json.RawMessage)
	if len(payload) == 0 || json.Unmarshal(payload, &fields) != nil {
		return nil
	}
	return fields
}

func openMausBotTranscriptMessageMatch(payload json.RawMessage, sendID string) (string, string, bool) {
	fields := openMausBotJSONFields(payload)
	if fields == nil {
		return "", "", false
	}
	id, idValid := boundedOpenMausBotRequestString(fields, "id", 128)
	role, roleValid := boundedOpenMausBotRequestString(fields, "role", 32)
	kind, kindValid := boundedOpenMausBotRequestString(fields, "kind", 32)
	messageText, textValid := boundedOpenMausBotRequestString(fields, "text", 100_000)
	messageSendID, sendIDValid := boundedOpenMausBotRequestString(fields, "sendId", 256)
	matched := idValid && validOpenMausBotClientMessageID(id) && roleValid && role == "user" && kindValid && kind == "text" &&
		textValid && messageText != "" && sendIDValid && messageSendID == sendID
	if !matched {
		return "", "", false
	}
	return id, messageText, true
}

// If a process died or its database result was lost, a stale sending row is
// only evidence of an unresolved outcome. Project it as unknown without
// mutating it or allowing a concurrent first sender to dispatch twice.
func projectIndeterminateOpenMausBotDelivery(value OpenMausBotMessageDelivery) OpenMausBotMessageDelivery {
	if value.State == OpenMausBotMessageSending && !value.UpdatedAt.IsZero() && time.Since(value.UpdatedAt) >= 2*time.Minute {
		value.State = OpenMausBotMessageUnknown
	}
	return value
}

func projectOpenMausBotReplayDelivery(value OpenMausBotMessageDelivery) OpenMausBotMessageDelivery {
	return projectIndeterminateOpenMausBotDelivery(value)
}

func (s *OpenMausBotService) issueOpenMausBotResourceCapability(ctx context.Context, delivery OpenMausBotMessageDelivery,
	modelCapability, runtimeBotID, runtimeConversationID string, claim *OpenMausBotMessageDispatchClaim) (string, error) {
	if s.resourceCapabilities == nil {
		return "", nil
	}
	if _, ok := s.runtime.(OpenMausBotResourceCapabilityRuntime); !ok {
		return "", domain.NewError(domain.CodeHostNotReady, "OpenMausBot resource capability transport is unavailable")
	}
	if claim != nil {
		return s.resourceCapabilities.IssueForDispatch(ctx, *claim, modelCapability, runtimeBotID, runtimeConversationID)
	}
	return s.resourceCapabilities.IssueForSend(ctx, delivery, modelCapability, runtimeBotID, runtimeConversationID)
}

func (s *OpenMausBotService) sendOpenMausBotMessageWithCapabilities(ctx context.Context, modelRuntime OpenMausBotModelCapabilityRuntime,
	ownerID, runtimeBotID, runtimeConversationID, sendID, text, modelCapability, resourceCapability string) (OpenMausBotRuntimeSendReceipt, error) {
	if s.resourceCapabilities == nil {
		return modelRuntime.SendOpenMausBotMessageWithModelCapability(ctx, ownerID, runtimeBotID,
			runtimeConversationID, sendID, text, modelCapability)
	}
	if _, valid := openMausBotResourceCapabilityDigest(resourceCapability); !valid {
		return OpenMausBotRuntimeSendReceipt{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot resource capability is unavailable")
	}
	resourceRuntime, ok := s.runtime.(OpenMausBotResourceCapabilityRuntime)
	if !ok {
		return OpenMausBotRuntimeSendReceipt{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot resource capability transport is unavailable")
	}
	return resourceRuntime.SendOpenMausBotMessageWithCapabilities(ctx, ownerID, runtimeBotID,
		runtimeConversationID, sendID, text, modelCapability, resourceCapability)
}

func rejectUndispatchedOpenMausBotMessage(ctx context.Context, store OpenMausBotMessageStore,
	modelService *OpenMausBotModelCapabilityService, resourceService *OpenMausBotResourceCapabilityService,
	delivery OpenMausBotMessageDelivery) OpenMausBotMessageDelivery {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	// The runtime has not been called. Even an ambiguous Issue commit cannot
	// make the bearer available to it. Fence any committed turn before failing.
	_ = modelService.RevokeSend(cleanupCtx, delivery.OwnerID, delivery.BotID, delivery.ConversationID, delivery.SendID)
	if resourceService != nil {
		_ = resourceService.RevokeSend(cleanupCtx, delivery.OwnerID, delivery.BotID, delivery.ConversationID, delivery.SendID)
	}
	rejected, err := store.SetOpenMausBotMessageState(cleanupCtx, delivery.OwnerID, delivery.BotID,
		delivery.ConversationID, delivery.ClientMessageID, OpenMausBotMessageRejected, "", "")
	if err == nil {
		return rejected
	}
	return delivery
}

func revokeOpenMausBotModelCapability(ctx context.Context, service *OpenMausBotModelCapabilityService, token string) error {
	revokeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return service.Revoke(revokeCtx, token)
}

func revokeOpenMausBotResourceCapability(ctx context.Context, service *OpenMausBotResourceCapabilityService, delivery OpenMausBotMessageDelivery) error {
	if service == nil {
		return nil
	}
	revokeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return service.RevokeSend(revokeCtx, delivery.OwnerID, delivery.BotID, delivery.ConversationID, delivery.SendID)
}

func (s *OpenMausBotService) StreamConversationEvents(ctx context.Context, principal identity.Principal, botID, conversationID, cursor string,
	emit func(OpenMausBotRuntimeEvent) error) error {
	if emit == nil {
		return domain.InvalidArgument("events", "event writer is required")
	}
	if err := validateConversationPrincipal(principal, identity.ScopeTaskRead); err != nil {
		return err
	}
	if cursor != "" && (len(cursor) > 256 || strings.ContainsAny(cursor, "\x00\r\n")) {
		return domain.InvalidArgument("cursor", "event cursor is invalid")
	}
	bot, err := s.activeBot(ctx, principal.UserID, botID)
	if err != nil {
		return err
	}
	conversation, err := s.conversationStore.GetOpenMausBotConversation(ctx, principal.UserID, botID, conversationID)
	if err != nil {
		return err
	}
	if conversation.State != OpenMausBotConversationActive || conversation.RuntimeID == "" {
		return domain.NewError(domain.CodeConflict, "conversation is not active")
	}
	runtime, ok := s.runtime.(OpenMausBotMessageRuntime)
	if !ok {
		return domain.NewError(domain.CodeHostNotReady, "OpenMausBot events are unavailable")
	}
	return openMausBotUnavailable(runtime.StreamOpenMausBotEvents(ctx, principal.UserID, bot.RuntimeID, conversation.RuntimeID, cursor, emit))
}

func openMausBotMessageSendID(ownerID, botID, conversationID, clientMessageID string) string {
	digest := sha256.Sum256([]byte(ownerID + "\x00" + botID + "\x00" + conversationID + "\x00" + clientMessageID))
	return "morde_" + hex.EncodeToString(digest[:])
}

func validOpenMausBotClientMessageID(value string) bool {
	if len(value) < 8 || len(value) > 128 {
		return false
	}
	for index := range value {
		char := value[index]
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') && char != '_' && char != '-' {
			return false
		}
	}
	return true
}

func validOpenMausBotIdempotencyKey(value string) bool {
	if len(value) < 8 || len(value) > 128 {
		return false
	}
	for index := range value {
		char := value[index]
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') &&
			char != '.' && char != '_' && char != '~' && char != '-' {
			return false
		}
	}
	return true
}

func attachOpenMausBotMessageDelivery(payload json.RawMessage, delivery OpenMausBotMessageDelivery) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil || fields == nil {
		return nil, errors.New("OpenMausBot returned an invalid message")
	}
	clientID, err := json.Marshal(delivery.ClientMessageID)
	if err != nil {
		return nil, err
	}
	state, err := json.Marshal(delivery.State)
	if err != nil {
		return nil, err
	}
	var text string
	if string(fields["role"]) == `"user"` && json.Unmarshal(fields["text"], &text) == nil {
		if body, ref := decodeOpenMausBotFile(text); ref != nil {
			fields["text"], err = json.Marshal(body)
			if err != nil {
				return nil, err
			}
			fields["workspace_file"], err = json.Marshal(ref)
			if err != nil {
				return nil, err
			}
		}
	}
	fields["client_message_id"] = clientID
	fields["delivery_state"] = state
	return json.Marshal(fields)
}
