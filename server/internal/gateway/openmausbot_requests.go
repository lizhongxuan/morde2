package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

func (m *OpenMausBotManager) RespondOpenMausBotRequest(ctx context.Context, ownerID, botID, threadID, requestID, behavior,
	message string) (app.OpenMausBotRequestRuntimeReceipt, bool, error) {
	if !domain.ValidBotProfileID(botID) || !validOpenMausBotThreadID(threadID) || !validOpenMausBotRequestID(requestID) ||
		(behavior != "allow" && behavior != "deny" && behavior != "answer") || !utf8.ValidString(message) || len(message) > 32_000 {
		return app.OpenMausBotRequestRuntimeReceipt{}, false, domain.InvalidArgument("request", "OpenMausBot request response is invalid")
	}
	if err := m.requireOpenMausBotThread(ctx, ownerID, botID, threadID); err != nil {
		return app.OpenMausBotRequestRuntimeReceipt{}, false, err
	}
	body, err := json.Marshal(struct {
		RequestID string `json:"requestId"`
		Behavior  string `json:"behavior"`
		Message   string `json:"message,omitempty"`
	}{requestID, behavior, message})
	if err != nil {
		return app.OpenMausBotRequestRuntimeReceipt{}, false, fmt.Errorf("encode OpenMausBot request response: %w", err)
	}
	response, status, err := m.doForUser(ctx, ownerID, http.MethodPost, "/api/threads/"+threadID+"/respond", body)
	if err != nil {
		return app.OpenMausBotRequestRuntimeReceipt{}, false, &app.OpenMausBotUnknownActionOutcomeError{Err: err}
	}
	if status >= http.StatusInternalServerError {
		return app.OpenMausBotRequestRuntimeReceipt{}, false, &app.OpenMausBotUnknownActionOutcomeError{Err: fmt.Errorf("OpenMausBot response returned status %d", status)}
	}
	if status != http.StatusOK {
		return app.OpenMausBotRequestRuntimeReceipt{}, false, openMausBotMessageStatusError("respond to request", status)
	}
	var wire struct {
		OK             bool   `json:"ok"`
		Outcome        string `json:"outcome"`
		AlreadySettled bool   `json:"alreadySettled"`
	}
	if err := decodeOpenMausBotJSON(response, &wire); err != nil || (!wire.OK && !wire.AlreadySettled) {
		return app.OpenMausBotRequestRuntimeReceipt{}, false, &app.OpenMausBotUnknownActionOutcomeError{Err: errors.New("OpenMausBot returned an invalid request response")}
	}
	if wire.Outcome == "unavailable" {
		return app.OpenMausBotRequestRuntimeReceipt{}, false, domain.NewError(domain.CodeConflict, "OpenMausBot request is no longer available")
	}
	return app.OpenMausBotRequestRuntimeReceipt{AlreadySettled: wire.AlreadySettled}, false, nil
}

type openMausBotGuardedSnapshot struct {
	MessageID    string  `json:"messageId"`
	ActiveLeafID *string `json:"activeLeafId"`
	Phase        string  `json:"phase"`
	ActiveTurnID *string `json:"activeTurnId"`
	ExecutionID  *string `json:"executionId"`
	Messages     []struct {
		ID       string          `json:"id"`
		ParentID *string         `json:"parentId"`
		SendID   string          `json:"sendId"`
		Role     string          `json:"role"`
		Kind     string          `json:"kind"`
		Steered  bool            `json:"steered"`
		PeerAsk  json.RawMessage `json:"peerAsk"`
	} `json:"messages"`
}

func (m *OpenMausBotManager) guardedRequestSnapshot(ctx context.Context, ownerID, botID, threadID, sendID string) (openMausBotGuardedSnapshot, error) {
	var snapshot openMausBotGuardedSnapshot
	if !domain.ValidBotProfileID(botID) || !validOpenMausBotThreadID(threadID) || !validOpenMausBotSendID(sendID) {
		return snapshot, domain.InvalidArgument("request", "OpenMausBot request target is invalid")
	}
	if err := m.requireOpenMausBotThread(ctx, ownerID, botID, threadID); err != nil {
		return snapshot, err
	}
	query := url.Values{}
	query.Set("threadId", threadID)
	path := "/api/bots/" + botID + "/requests/" + sendID + "?" + query.Encode()
	response, status, err := m.doForUser(ctx, ownerID, http.MethodGet, path, nil)
	if err != nil {
		return snapshot, err
	}
	if status != http.StatusOK {
		return snapshot, openMausBotMessageStatusError("read request snapshot", status)
	}
	if err := decodeOpenMausBotJSON(response, &snapshot); err != nil || !validOpenMausBotWireID(snapshot.MessageID) {
		return snapshot, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid request snapshot")
	}
	// The request route resolves sendID to a user message whose independently
	// generated message ID is returned in the snapshot. Verify that link rather
	// than treating the two identities as interchangeable.
	if len(snapshot.Messages) == 0 || len(snapshot.Messages) > 500 || snapshot.ActiveLeafID == nil {
		return snapshot, domain.NewError(domain.CodeConflict, "request snapshot does not prove the requested message")
	}
	source := snapshot.Messages[0]
	if source.ID != snapshot.MessageID || source.SendID != sendID || source.Role != "user" || source.Kind != "text" ||
		source.Steered || (len(source.PeerAsk) != 0 && string(source.PeerAsk) != "null") {
		return snapshot, domain.NewError(domain.CodeConflict, "request snapshot belongs to a different message")
	}
	seen := make(map[string]struct{}, len(snapshot.Messages))
	for index, message := range snapshot.Messages {
		if !validOpenMausBotWireID(message.ID) {
			return snapshot, domain.NewError(domain.CodeConflict, "request snapshot message path is invalid")
		}
		if _, duplicate := seen[message.ID]; duplicate {
			return snapshot, domain.NewError(domain.CodeConflict, "request snapshot message path is invalid")
		}
		seen[message.ID] = struct{}{}
		if index > 0 && (message.Role == "user" || message.SendID == sendID || message.ParentID == nil ||
			*message.ParentID != snapshot.Messages[index-1].ID) {
			return snapshot, domain.NewError(domain.CodeConflict, "request snapshot message path is invalid")
		}
	}
	if *snapshot.ActiveLeafID != snapshot.Messages[len(snapshot.Messages)-1].ID {
		return snapshot, domain.NewError(domain.CodeConflict, "request snapshot message path is invalid")
	}
	if !validOpenMausBotOptionalRuntimeID(snapshot.ActiveLeafID) || !validOpenMausBotOptionalTurnID(snapshot.ActiveTurnID) ||
		!validOpenMausBotOptionalRuntimeID(snapshot.ExecutionID) {
		return snapshot, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid request snapshot")
	}
	return snapshot, nil
}

// A request's delivery receipt alone is not proof that its upstream turn is
// still running. This snapshot is checked immediately before and after a
// model call; it cannot atomically fence a concurrent upstream state change.
func (m *OpenMausBotManager) OpenMausBotModelExecution(ctx context.Context, capability app.OpenMausBotModelCapability) (string, string, error) {
	snapshot, err := m.guardedRequestSnapshot(ctx, capability.OwnerID, capability.RuntimeBotID, capability.RuntimeConversationID, capability.SendID)
	if err != nil || snapshot.Phase != "working" || snapshot.ExecutionID == nil {
		return "", "", domain.NewError(domain.CodeUnauthenticated, "OpenMausBot model turn is not active")
	}
	return snapshot.MessageID, *snapshot.ExecutionID, nil
}

func (m *OpenMausBotManager) StopOpenMausBotTurn(ctx context.Context, ownerID, botID, threadID, sendID string) (
	app.OpenMausBotStopRuntimeReceipt, bool, error) {
	snapshot, err := m.guardedRequestSnapshot(ctx, ownerID, botID, threadID, sendID)
	if err != nil {
		return app.OpenMausBotStopRuntimeReceipt{}, false, err
	}
	if snapshot.Phase != "waiting" && snapshot.Phase != "working" {
		return app.OpenMausBotStopRuntimeReceipt{}, false, domain.NewError(domain.CodeConflict, "this request cannot be safely stopped from Morde")
	}
	body, err := json.Marshal(struct {
		ThreadID             string  `json:"threadId"`
		MessageID            string  `json:"messageId"`
		ExpectedActiveLeafID *string `json:"expectedActiveLeafId"`
		ExpectedTurnID       *string `json:"expectedTurnId"`
		ExpectedExecutionID  *string `json:"expectedExecutionId"`
	}{threadID, snapshot.MessageID, snapshot.ActiveLeafID, snapshot.ActiveTurnID, snapshot.ExecutionID})
	if err != nil {
		return app.OpenMausBotStopRuntimeReceipt{}, false, fmt.Errorf("encode guarded OpenMausBot stop: %w", err)
	}
	stopPath := "/api/bots/" + botID + "/requests/" + sendID + "/interrupt"
	result, status, err := m.doForUser(ctx, ownerID, http.MethodPost, stopPath, body)
	if err != nil {
		return app.OpenMausBotStopRuntimeReceipt{}, false, &app.OpenMausBotUnknownActionOutcomeError{Err: err}
	}
	if status >= http.StatusInternalServerError {
		return app.OpenMausBotStopRuntimeReceipt{}, false, &app.OpenMausBotUnknownActionOutcomeError{Err: fmt.Errorf("OpenMausBot stop returned status %d", status)}
	}
	if status != http.StatusOK {
		return app.OpenMausBotStopRuntimeReceipt{}, false, openMausBotMessageStatusError("stop request", status)
	}
	var receipt struct {
		OK      bool   `json:"ok"`
		Outcome string `json:"outcome"`
	}
	if err := decodeOpenMausBotJSON(result, &receipt); err != nil || !receipt.OK || (receipt.Outcome != "stopped" && receipt.Outcome != "already-stopped") {
		return app.OpenMausBotStopRuntimeReceipt{}, false, &app.OpenMausBotUnknownActionOutcomeError{Err: errors.New("OpenMausBot returned an invalid stop receipt")}
	}
	return app.OpenMausBotStopRuntimeReceipt{Stopped: true, AlreadyStopped: receipt.Outcome == "already-stopped"}, false, nil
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

func validOpenMausBotOptionalRuntimeID(value *string) bool {
	if value == nil {
		return true
	}
	if *value == "" || len(*value) > 128 {
		return false
	}
	for index := range *value {
		char := (*value)[index]
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') && char != '_' && char != '-' {
			return false
		}
	}
	return true
}

func validOpenMausBotOptionalTurnID(value *string) bool {
	return value == nil || (len(*value) > 0 && len(*value) <= 200 && utf8.ValidString(*value) && !strings.ContainsAny(*value, "\x00\r\n"))
}
