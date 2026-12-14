package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

const (
	openMausBotMessageActiveDeliveryLimit = 200
	openMausBotMessagePageDeliveryLimit   = 400
)

const openMausBotMessageDeliveryColumns = `owner_id,bot_id,conversation_id,client_message_id,idempotency_key,
send_id,content,state,queued,COALESCE(runtime_message_id,''),COALESCE(queue_id,''),created_at,updated_at,
dispatch_state,dispatch_attempts,COALESCE(dispatch_lease_token,''),dispatch_lease_expires_at,next_dispatch_at,
(cardinality(delegated_bot_ids)>0 AND delegated_revoked_at IS NULL)`

const openMausBotMessageDeliverySummaryColumns = `owner_id,bot_id,conversation_id,client_message_id,idempotency_key,
send_id,state,queued,COALESCE(runtime_message_id,''),COALESCE(queue_id,''),created_at,updated_at`

var _ app.OpenMausBotMessageStore = (*Store)(nil)

func (s *Store) ReserveOpenMausBotMessage(ctx context.Context, ownerID, botID, conversationID, clientMessageID, idempotencyKey,
	sendID, content string, requestHash []byte) (app.OpenMausBotMessageDelivery, bool, error) {
	return s.reserveOpenMausBotMessage(ctx, ownerID, botID, conversationID, clientMessageID, idempotencyKey, sendID, content, requestHash, nil)
}

func (s *Store) ReserveOpenMausBotDelegatedMessage(ctx context.Context, ownerID string, cmd app.SendOpenMausBotMessageCommand, sendID string, requestHash []byte) (app.OpenMausBotMessageDelivery, bool, error) {
	if len(cmd.DelegatedBotIDs) < 1 || len(cmd.DelegatedBotIDs) > 4 || cmd.WorkspaceFile != nil {
		return app.OpenMausBotMessageDelivery{}, false, domain.InvalidArgument("delegated_bot_ids", "invalid message collaborators")
	}
	return s.reserveOpenMausBotMessage(ctx, ownerID, cmd.BotID, cmd.ConversationID, cmd.ClientMessageID, cmd.IdempotencyKey, sendID, cmd.Text, requestHash, cmd.DelegatedBotIDs)
}

// The request identity, current conversation roster and explicit consent for
// this send are checked and committed in the same reservation transaction.
func (s *Store) reserveOpenMausBotMessage(ctx context.Context, ownerID, botID, conversationID, clientMessageID, idempotencyKey,
	sendID, content string, requestHash []byte, delegated []string) (app.OpenMausBotMessageDelivery, bool, error) {
	if !validOpenMausBotMessageReservation(ownerID, botID, conversationID, clientMessageID, idempotencyKey, sendID, content, requestHash) {
		return app.OpenMausBotMessageDelivery{}, false, domain.InvalidArgument("message", "OpenMausBot message reservation is invalid")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotMessageDelivery{}, false, fmt.Errorf("begin OpenMausBot message reservation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock both unique identities in stable order. This makes the idempotency and
	// client-message checks atomic even when requests race with different keys.
	lockKeys := []string{
		ownerID + ":" + conversationID + ":client:" + clientMessageID,
		ownerID + ":" + conversationID + ":idem:" + idempotencyKey,
	}
	if lockKeys[0] > lockKeys[1] {
		lockKeys[0], lockKeys[1] = lockKeys[1], lockKeys[0]
	}
	for _, key := range lockKeys {
		var locked bool
		if err := tx.QueryRow(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0)) IS NULL`, key).Scan(&locked); err != nil {
			return app.OpenMausBotMessageDelivery{}, false, fmt.Errorf("lock OpenMausBot message identity: %w", err)
		}
	}

	var conversationState string
	var mark app.OpenMausBotConversationMark
	var participants []string
	if err := tx.QueryRow(ctx, `SELECT state,conversation_mark,participant_bot_ids FROM openmausbot_conversation_mappings
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND scope_key='' FOR UPDATE`, ownerID, botID, conversationID).Scan(&conversationState, &mark, &participants); errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotMessageDelivery{}, false, domain.NewError(domain.CodeNotFound, "conversation not found")
	} else if err != nil {
		return app.OpenMausBotMessageDelivery{}, false, fmt.Errorf("check OpenMausBot message conversation: %w", err)
	}
	if conversationState != string(app.OpenMausBotConversationActive) {
		return app.OpenMausBotMessageDelivery{}, false, domain.NewError(domain.CodeConflict, "conversation is not active")
	}
	var blockedByEarlierMessage bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (
  SELECT 1 FROM openmausbot_message_deliveries
  WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3
    AND dispatch_state IN ('direct','pending','claimed','sending','unknown','reconciling')
)`, ownerID, botID, conversationID).Scan(&blockedByEarlierMessage); err != nil {
		return app.OpenMausBotMessageDelivery{}, false, fmt.Errorf("check OpenMausBot message queue head: %w", err)
	}

	rows, err := tx.Query(ctx, `SELECT `+openMausBotMessageDeliveryColumns+`
FROM openmausbot_message_deliveries
WHERE owner_id=$1 AND conversation_id=$2 AND (client_message_id=$3 OR idempotency_key=$4)
ORDER BY client_message_id FOR UPDATE`, ownerID, conversationID, clientMessageID, idempotencyKey)
	if err != nil {
		return app.OpenMausBotMessageDelivery{}, false, fmt.Errorf("read OpenMausBot message reservation: %w", err)
	}
	var existing []app.OpenMausBotMessageDelivery
	for rows.Next() {
		value, scanErr := scanOpenMausBotMessageDelivery(rows)
		if scanErr != nil {
			rows.Close()
			return app.OpenMausBotMessageDelivery{}, false, fmt.Errorf("scan OpenMausBot message reservation: %w", scanErr)
		}
		existing = append(existing, value)
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		return app.OpenMausBotMessageDelivery{}, false, fmt.Errorf("iterate OpenMausBot message reservations: %w", rowsErr)
	}
	if len(existing) > 1 {
		return app.OpenMausBotMessageDelivery{}, false, domain.NewError(domain.CodeIdempotencyConflict, "message and idempotency identities refer to different deliveries")
	}
	if len(existing) == 1 {
		value := existing[0]
		if value.OwnerID != ownerID || value.BotID != botID || value.ConversationID != conversationID ||
			value.ClientMessageID != clientMessageID || value.IdempotencyKey != idempotencyKey || value.SendID != sendID || value.Content != content {
			return app.OpenMausBotMessageDelivery{}, false, domain.NewError(domain.CodeIdempotencyConflict, "message identity was already used for a different request")
		}
		var storedHash []byte
		var savedDelegates []string
		if err := tx.QueryRow(ctx, `SELECT request_hash,delegated_bot_ids FROM openmausbot_message_deliveries
WHERE owner_id=$1 AND conversation_id=$2 AND client_message_id=$3`, ownerID, conversationID, clientMessageID).Scan(&storedHash, &savedDelegates); err != nil {
			return app.OpenMausBotMessageDelivery{}, false, fmt.Errorf("read OpenMausBot message request hash: %w", err)
		}
		if !bytes.Equal(storedHash, requestHash) || !slices.Equal(savedDelegates, delegated) {
			return app.OpenMausBotMessageDelivery{}, false, domain.NewError(domain.CodeIdempotencyConflict, "idempotency key was used for different message content")
		}
		if err := tx.Commit(ctx); err != nil {
			return app.OpenMausBotMessageDelivery{}, false, fmt.Errorf("commit OpenMausBot message replay: %w", err)
		}
		return value, true, nil
	}
	if mark == app.OpenMausBotConversationArchived {
		return app.OpenMausBotMessageDelivery{}, false, domain.NewError(domain.CodeConflict, "restore archived conversation before sending")
	}
	if len(delegated) > 0 {
		for _, id := range delegated {
			if id == botID || !slices.Contains(participants, id) {
				return app.OpenMausBotMessageDelivery{}, false, domain.NewError(domain.CodeForbidden, "collaborator not in current conversation")
			}
		}
		var authorized int
		err := tx.QueryRow(ctx, `SELECT count(*) FROM (SELECT bot_id FROM openmausbot_bot_mappings
          WHERE owner_id=$1 AND scope_key='' AND state='active' AND bot_id=ANY($2::text[]) ORDER BY bot_id FOR SHARE) b`, ownerID, delegated).Scan(&authorized)
		if err != nil {
			return app.OpenMausBotMessageDelivery{}, false, fmt.Errorf("lock selected collaborators: %w", err)
		}
		if authorized != len(delegated) {
			return app.OpenMausBotMessageDelivery{}, false, domain.NewError(domain.CodeForbidden, "collaborator unavailable")
		}
	}
	if blockedByEarlierMessage {
		var activeDeliveries int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM openmausbot_message_deliveries
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3
  AND dispatch_state IN ('direct','pending','claimed','sending','unknown','reconciling')`,
			ownerID, botID, conversationID).Scan(&activeDeliveries); err != nil {
			return app.OpenMausBotMessageDelivery{}, false, fmt.Errorf("count OpenMausBot active message deliveries: %w", err)
		}
		if activeDeliveries >= openMausBotMessageActiveDeliveryLimit {
			return app.OpenMausBotMessageDelivery{}, false, domain.NewError(domain.CodeQueueFull, "conversation message queue is full; wait for pending messages to finish")
		}
	}

	state := app.OpenMausBotMessageSending
	dispatchState := app.OpenMausBotMessageDispatchDirect
	queued := false
	if blockedByEarlierMessage {
		state = app.OpenMausBotMessageQueued
		dispatchState = app.OpenMausBotMessageDispatchPending
		queued = true
	}
	var value app.OpenMausBotMessageDelivery
	value, err = scanOpenMausBotMessageDelivery(tx.QueryRow(ctx, `INSERT INTO openmausbot_message_deliveries
(owner_id,bot_id,conversation_id,client_message_id,idempotency_key,send_id,content,request_hash,state,queued,dispatch_state,delegated_bot_ids)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,coalesce($12::text[],'{}'))
RETURNING `+openMausBotMessageDeliveryColumns,
		ownerID, botID, conversationID, clientMessageID, idempotencyKey, sendID, content, requestHash, state, queued, dispatchState, delegated))
	if err != nil {
		var postgresErr *pgconn.PgError
		if errors.As(err, &postgresErr) && postgresErr.Code == "23505" {
			return app.OpenMausBotMessageDelivery{}, false, domain.NewError(domain.CodeIdempotencyConflict, "message identity was already used")
		}
		return app.OpenMausBotMessageDelivery{}, false, fmt.Errorf("insert OpenMausBot message reservation: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotMessageDelivery{}, false, fmt.Errorf("commit OpenMausBot message reservation: %w", err)
	}
	return value, false, nil
}

func (s *Store) SetOpenMausBotMessageState(ctx context.Context, ownerID, botID, conversationID, clientMessageID string,
	state app.OpenMausBotMessageState, runtimeMessageID, queueID string) (app.OpenMausBotMessageDelivery, error) {
	if !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) || !domain.ValidConversationID(conversationID) ||
		!validOpenMausBotClientMessageID(clientMessageID) || !validOpenMausBotMessageState(state) ||
		!validOpenMausBotMessageMetadata(runtimeMessageID) || !validOpenMausBotMessageMetadata(queueID) ||
		(state == app.OpenMausBotMessageSending && (runtimeMessageID != "" || queueID != "")) {
		return app.OpenMausBotMessageDelivery{}, domain.InvalidArgument("message_state", "OpenMausBot message state is invalid")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotMessageDelivery{}, fmt.Errorf("begin OpenMausBot message state update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := scanOpenMausBotMessageDelivery(tx.QueryRow(ctx, `SELECT `+openMausBotMessageDeliveryColumns+`
FROM openmausbot_message_deliveries
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND client_message_id=$4
FOR UPDATE`, ownerID, botID, conversationID, clientMessageID))
	currentState := current.State
	if errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeNotFound, "message delivery not found")
	}
	if err != nil {
		return app.OpenMausBotMessageDelivery{}, fmt.Errorf("read OpenMausBot message state: %w", err)
	}
	if currentState == app.OpenMausBotMessageAccepted &&
		(state == app.OpenMausBotMessageQueued || state == app.OpenMausBotMessageUnknown || state == app.OpenMausBotMessageRejected) {
		if current.RuntimeMessageID != "" && runtimeMessageID != "" && current.RuntimeMessageID != runtimeMessageID {
			return app.OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeConflict, "OpenMausBot message delivery identity changed")
		}
		if current.QueueID != "" && queueID != "" && current.QueueID != queueID {
			return app.OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeConflict, "OpenMausBot message queue identity changed")
		}
		if err := tx.Commit(ctx); err != nil {
			return app.OpenMausBotMessageDelivery{}, fmt.Errorf("commit OpenMausBot accepted message state: %w", err)
		}
		return current, nil
	}
	if !openMausBotMessageTransitionAllowed(currentState, state, current.RuntimeMessageID, current.QueueID, runtimeMessageID, queueID) {
		return app.OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeConflict, "OpenMausBot message delivery state changed")
	}
	dispatchState := app.OpenMausBotMessageDispatchDone
	nextDispatchAt := time.Now()
	switch state {
	case app.OpenMausBotMessageSending:
		dispatchState = app.OpenMausBotMessageDispatchDirect
	case app.OpenMausBotMessageQueued:
		if queueID == "" {
			dispatchState = app.OpenMausBotMessageDispatchPending
			nextDispatchAt = time.Now().Add(time.Second)
		}
	case app.OpenMausBotMessageUnknown:
		dispatchState = app.OpenMausBotMessageDispatchUnknown
		nextDispatchAt = time.Now().Add(15 * time.Second)
	}

	var updated app.OpenMausBotMessageDelivery
	updated, err = scanOpenMausBotMessageDelivery(tx.QueryRow(ctx, `UPDATE openmausbot_message_deliveries
SET state=$5,queued=$6,runtime_message_id=NULLIF($7,''),queue_id=NULLIF($8,''),dispatch_state=$10,
  dispatch_lease_token=NULL,dispatch_lease_expires_at=NULL,next_dispatch_at=$11,updated_at=clock_timestamp()
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND client_message_id=$4 AND state=$9
RETURNING `+openMausBotMessageDeliveryColumns,
		ownerID, botID, conversationID, clientMessageID, state, state == app.OpenMausBotMessageQueued,
		runtimeMessageID, queueID, currentState, dispatchState, nextDispatchAt))
	if errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeConflict, "OpenMausBot message delivery changed concurrently")
	}
	if err != nil {
		return app.OpenMausBotMessageDelivery{}, fmt.Errorf("update OpenMausBot message state: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotMessageDelivery{}, fmt.Errorf("commit OpenMausBot message state update: %w", err)
	}
	return updated, nil
}

func (s *Store) ClaimNextOpenMausBotMessage(ctx context.Context, leaseToken string, leaseDuration time.Duration) (app.OpenMausBotMessageDispatchClaim, bool, error) {
	if len(leaseToken) != 64 || !validOpenMausBotMessageMetadata(leaseToken) || leaseDuration < 10*time.Second || leaseDuration > 5*time.Minute {
		return app.OpenMausBotMessageDispatchClaim{}, false, domain.InvalidArgument("message_lease", "OpenMausBot message lease is invalid")
	}
	for _, char := range leaseToken {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return app.OpenMausBotMessageDispatchClaim{}, false, domain.InvalidArgument("message_lease", "OpenMausBot message lease is invalid")
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotMessageDispatchClaim{}, false, fmt.Errorf("begin OpenMausBot message queue claim: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var ownerID, botID, conversationID, clientMessageID string
	err = tx.QueryRow(ctx, `SELECT conversation.owner_id,conversation.bot_id,conversation.conversation_id,head.client_message_id
FROM openmausbot_conversation_mappings AS conversation
JOIN LATERAL (
  SELECT delivery.client_message_id,delivery.state,delivery.dispatch_state,delivery.created_at,
    delivery.next_dispatch_at,delivery.dispatch_lease_expires_at,delivery.updated_at
  FROM openmausbot_message_deliveries AS delivery
  WHERE delivery.owner_id=conversation.owner_id AND delivery.bot_id=conversation.bot_id
    AND delivery.conversation_id=conversation.conversation_id
    AND delivery.dispatch_state IN ('direct','pending','claimed','sending','unknown','reconciling')
  ORDER BY delivery.created_at,delivery.client_message_id
  LIMIT 1
) AS head ON true
WHERE conversation.scope_key='' AND (
  (head.dispatch_state='pending' AND head.state='queued' AND head.next_dispatch_at<=clock_timestamp()) OR
  (head.dispatch_state='unknown' AND head.state='unknown' AND head.next_dispatch_at<=clock_timestamp()) OR
  (head.dispatch_state='claimed' AND head.dispatch_lease_expires_at<=clock_timestamp()) OR
  (head.dispatch_state='sending' AND head.dispatch_lease_expires_at<=clock_timestamp()) OR
  (head.dispatch_state='reconciling' AND head.dispatch_lease_expires_at<=clock_timestamp()) OR
  (head.dispatch_state='direct' AND head.updated_at<=clock_timestamp()-interval '2 minutes')
)
AND NOT EXISTS (
  SELECT 1 FROM openmausbot_message_deliveries AS lease
  WHERE lease.owner_id=conversation.owner_id AND lease.bot_id=conversation.bot_id
    AND lease.conversation_id=conversation.conversation_id
    AND lease.dispatch_lease_expires_at>clock_timestamp()
)
ORDER BY head.created_at,conversation.owner_id,conversation.bot_id,conversation.conversation_id
FOR UPDATE OF conversation SKIP LOCKED
LIMIT 1`).Scan(&ownerID, &botID, &conversationID, &clientMessageID)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := tx.Commit(ctx); err != nil {
			return app.OpenMausBotMessageDispatchClaim{}, false, fmt.Errorf("commit empty OpenMausBot message queue claim: %w", err)
		}
		return app.OpenMausBotMessageDispatchClaim{}, false, nil
	}
	if err != nil {
		return app.OpenMausBotMessageDispatchClaim{}, false, fmt.Errorf("select OpenMausBot message queue head: %w", err)
	}
	var current app.OpenMausBotMessageDelivery
	current, err = scanOpenMausBotMessageDelivery(tx.QueryRow(ctx, `SELECT `+openMausBotMessageDeliveryColumns+`
FROM openmausbot_message_deliveries
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND client_message_id=$4
FOR UPDATE`, ownerID, botID, conversationID, clientMessageID))
	if err != nil {
		return app.OpenMausBotMessageDispatchClaim{}, false, fmt.Errorf("lock OpenMausBot message queue head: %w", err)
	}
	now := time.Now().UTC()
	leaseExpires := now.Add(leaseDuration)
	reconcileOnly := current.DispatchState == app.OpenMausBotMessageDispatchUnknown ||
		current.DispatchState == app.OpenMausBotMessageDispatchReconciling ||
		current.DispatchState == app.OpenMausBotMessageDispatchSending ||
		current.DispatchState == app.OpenMausBotMessageDispatchDirect
	state := current.State
	dispatchState := app.OpenMausBotMessageDispatchClaimed
	queued := true
	if reconcileOnly {
		state = app.OpenMausBotMessageUnknown
		dispatchState = app.OpenMausBotMessageDispatchReconciling
		queued = false
	}
	var claimed app.OpenMausBotMessageDelivery
	claimed, err = scanOpenMausBotMessageDelivery(tx.QueryRow(ctx, `UPDATE openmausbot_message_deliveries
SET state=$5,queued=$6,dispatch_state=$7,dispatch_lease_token=$8,dispatch_lease_expires_at=$9,
  dispatch_capability_issued=false,updated_at=clock_timestamp()
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND client_message_id=$4
RETURNING `+openMausBotMessageDeliveryColumns,
		ownerID, botID, conversationID, clientMessageID, state, queued, dispatchState, leaseToken, leaseExpires))
	if err != nil {
		return app.OpenMausBotMessageDispatchClaim{}, false, fmt.Errorf("claim OpenMausBot message queue head: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotMessageDispatchClaim{}, false, fmt.Errorf("commit OpenMausBot message queue claim: %w", err)
	}
	return app.OpenMausBotMessageDispatchClaim{Delivery: claimed, LeaseToken: leaseToken, ReconcileOnly: reconcileOnly}, true, nil
}

func (s *Store) BeginOpenMausBotMessageDispatch(ctx context.Context, claim app.OpenMausBotMessageDispatchClaim) (bool, error) {
	if !validOpenMausBotMessageClaim(claim) || claim.ReconcileOnly {
		return false, domain.InvalidArgument("message_lease", "OpenMausBot message dispatch claim is invalid")
	}
	tag, err := s.pool.Exec(ctx, `UPDATE openmausbot_message_deliveries
SET state='sending',queued=false,dispatch_state='sending',dispatch_attempts=dispatch_attempts+1,
  dispatch_busy_confirmed_at=NULL,dispatch_capability_issued=false,updated_at=clock_timestamp()
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND client_message_id=$4 AND send_id=$5
  AND state='queued' AND dispatch_state='claimed' AND dispatch_lease_token=$6
  AND dispatch_lease_expires_at>clock_timestamp() AND stop_requested_at IS NULL AND dispatch_capability_issued=true`,
		claim.Delivery.OwnerID, claim.Delivery.BotID, claim.Delivery.ConversationID, claim.Delivery.ClientMessageID,
		claim.Delivery.SendID, claim.LeaseToken)
	if err != nil {
		return false, fmt.Errorf("begin OpenMausBot message dispatch: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (s *Store) CompleteOpenMausBotMessageDispatch(ctx context.Context, claim app.OpenMausBotMessageDispatchClaim,
	disposition app.OpenMausBotMessageDispatchDisposition, runtimeMessageID, queueID string, nextDispatchAt time.Time) (app.OpenMausBotMessageDelivery, bool, error) {
	if !validOpenMausBotMessageClaim(claim) || !validOpenMausBotMessageMetadata(runtimeMessageID) ||
		!validOpenMausBotMessageMetadata(queueID) || (nextDispatchAt.IsZero() && (disposition == app.OpenMausBotMessageDispositionBusy ||
		disposition == app.OpenMausBotMessageDispositionUnknown || disposition == app.OpenMausBotMessageDispositionRetry)) {
		return app.OpenMausBotMessageDelivery{}, false, domain.InvalidArgument("message_dispatch", "OpenMausBot message dispatch result is invalid")
	}
	var state app.OpenMausBotMessageState
	var dispatchState app.OpenMausBotMessageDispatchState
	var queued bool
	switch disposition {
	case app.OpenMausBotMessageDispositionAccepted:
		state, dispatchState = app.OpenMausBotMessageAccepted, app.OpenMausBotMessageDispatchDone
	case app.OpenMausBotMessageDispositionRuntimeQueued:
		if queueID == "" || runtimeMessageID != "" {
			return app.OpenMausBotMessageDelivery{}, false, domain.InvalidArgument("message_dispatch", "OpenMausBot runtime queue receipt is invalid")
		}
		state, dispatchState, queued = app.OpenMausBotMessageQueued, app.OpenMausBotMessageDispatchDone, true
	case app.OpenMausBotMessageDispositionBusy:
		return app.OpenMausBotMessageDelivery{}, false, domain.InvalidArgument("message_dispatch", "busy results must atomically revoke the model authorization")
	case app.OpenMausBotMessageDispositionRetry:
		if queueID != "" || runtimeMessageID != "" {
			return app.OpenMausBotMessageDelivery{}, false, domain.InvalidArgument("message_dispatch", "OpenMausBot retry receipt is invalid")
		}
		state, dispatchState, queued = app.OpenMausBotMessageQueued, app.OpenMausBotMessageDispatchPending, true
	case app.OpenMausBotMessageDispositionUnknown:
		if queueID != "" || runtimeMessageID != "" {
			return app.OpenMausBotMessageDelivery{}, false, domain.InvalidArgument("message_dispatch", "OpenMausBot unknown receipt is invalid")
		}
		state, dispatchState = app.OpenMausBotMessageUnknown, app.OpenMausBotMessageDispatchUnknown
	default:
		return app.OpenMausBotMessageDelivery{}, false, domain.InvalidArgument("message_dispatch", "OpenMausBot message dispatch result is invalid")
	}
	if state == app.OpenMausBotMessageAccepted && !validOpenMausBotClientMessageID(runtimeMessageID) {
		return app.OpenMausBotMessageDelivery{}, false, domain.InvalidArgument("message_dispatch", "OpenMausBot accepted message identity is invalid")
	}
	if state == app.OpenMausBotMessageQueued && dispatchState == app.OpenMausBotMessageDispatchDone && !validOpenMausBotMessageMetadata(queueID) {
		return app.OpenMausBotMessageDelivery{}, false, domain.InvalidArgument("message_dispatch", "OpenMausBot runtime queue identity is invalid")
	}
	var next any
	if !nextDispatchAt.IsZero() {
		next = nextDispatchAt
	}
	updated, err := scanOpenMausBotMessageDelivery(s.pool.QueryRow(ctx, `UPDATE openmausbot_message_deliveries
SET state=$7,queued=$8,dispatch_state=$9,queue_id=NULLIF($10,''),runtime_message_id=NULLIF($11,''),
  dispatch_lease_token=NULL,dispatch_lease_expires_at=NULL,
  next_dispatch_at=COALESCE($12,clock_timestamp()),updated_at=clock_timestamp()
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND client_message_id=$4 AND send_id=$5
  AND dispatch_lease_token=$6 AND dispatch_state IN ('claimed','sending','reconciling')
RETURNING `+openMausBotMessageDeliveryColumns,
		claim.Delivery.OwnerID, claim.Delivery.BotID, claim.Delivery.ConversationID, claim.Delivery.ClientMessageID,
		claim.Delivery.SendID, claim.LeaseToken, state, queued, dispatchState, queueID, runtimeMessageID, next))
	if errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotMessageDelivery{}, false, nil
	}
	if err != nil {
		return app.OpenMausBotMessageDelivery{}, false, fmt.Errorf("complete OpenMausBot message dispatch: %w", err)
	}
	return updated, true, nil
}

func (s *Store) ReleaseOpenMausBotMessageDispatch(ctx context.Context, claim app.OpenMausBotMessageDispatchClaim, nextDispatchAt time.Time) (bool, error) {
	if !validOpenMausBotMessageClaim(claim) || nextDispatchAt.IsZero() {
		return false, domain.InvalidArgument("message_lease", "OpenMausBot message dispatch claim is invalid")
	}
	state, dispatchState, queued := app.OpenMausBotMessageQueued, app.OpenMausBotMessageDispatchPending, true
	if claim.ReconcileOnly {
		state, dispatchState, queued = app.OpenMausBotMessageUnknown, app.OpenMausBotMessageDispatchUnknown, false
	}
	tag, err := s.pool.Exec(ctx, `UPDATE openmausbot_message_deliveries
SET state=$7,queued=$8,dispatch_state=$9,dispatch_lease_token=NULL,dispatch_lease_expires_at=NULL,
  dispatch_capability_issued=false,next_dispatch_at=$10,updated_at=clock_timestamp()
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND client_message_id=$4 AND send_id=$5
  AND dispatch_lease_token=$6 AND dispatch_state IN ('claimed','reconciling')`,
		claim.Delivery.OwnerID, claim.Delivery.BotID, claim.Delivery.ConversationID, claim.Delivery.ClientMessageID,
		claim.Delivery.SendID, claim.LeaseToken, state, queued, dispatchState, nextDispatchAt)
	if err != nil {
		return false, fmt.Errorf("release OpenMausBot message dispatch claim: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (s *Store) RequestOpenMausBotMessageReconciliation(ctx context.Context, ownerID, botID, conversationID, clientMessageID, sendID string) error {
	if !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) || !domain.ValidConversationID(conversationID) ||
		!validOpenMausBotClientMessageID(clientMessageID) || sendID != openMausBotMessageSendID(ownerID, botID, conversationID, clientMessageID) {
		return domain.InvalidArgument("message", "OpenMausBot reconciliation request is invalid")
	}
	_, err := s.pool.Exec(ctx, `UPDATE openmausbot_message_deliveries
SET state='unknown',queued=false,dispatch_state='unknown',next_dispatch_at=clock_timestamp(),updated_at=clock_timestamp()
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND client_message_id=$4 AND send_id=$5
  AND dispatch_lease_token IS NULL AND state IN ('sending','unknown')`, ownerID, botID, conversationID, clientMessageID, sendID)
	if err != nil {
		return fmt.Errorf("request OpenMausBot message reconciliation: %w", err)
	}
	return nil
}

func validOpenMausBotMessageClaim(claim app.OpenMausBotMessageDispatchClaim) bool {
	return domain.ValidUserID(claim.Delivery.OwnerID) && domain.ValidBotProfileID(claim.Delivery.BotID) &&
		domain.ValidConversationID(claim.Delivery.ConversationID) && validOpenMausBotClientMessageID(claim.Delivery.ClientMessageID) &&
		claim.Delivery.SendID == openMausBotMessageSendID(claim.Delivery.OwnerID, claim.Delivery.BotID, claim.Delivery.ConversationID, claim.Delivery.ClientMessageID) &&
		len(claim.LeaseToken) == 64
}

func (s *Store) ListOpenMausBotMessageDeliveries(ctx context.Context, ownerID, botID, conversationID string) ([]app.OpenMausBotMessageDelivery, error) {
	if !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) || !domain.ValidConversationID(conversationID) {
		return nil, domain.InvalidArgument("conversation", "OpenMausBot message conversation is invalid")
	}
	rows, err := s.pool.Query(ctx, `SELECT `+openMausBotMessageDeliveryColumns+`
FROM openmausbot_message_deliveries
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3
ORDER BY created_at,client_message_id`, ownerID, botID, conversationID)
	if err != nil {
		return nil, fmt.Errorf("list OpenMausBot message deliveries: %w", err)
	}
	defer rows.Close()
	values := make([]app.OpenMausBotMessageDelivery, 0)
	for rows.Next() {
		value, err := scanOpenMausBotMessageDelivery(rows)
		if err != nil {
			return nil, fmt.Errorf("scan OpenMausBot message delivery: %w", err)
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate OpenMausBot message deliveries: %w", err)
	}
	return values, nil
}

func (s *Store) ListOpenMausBotMessageDeliveriesForPage(ctx context.Context, ownerID, botID, conversationID string,
	sendIDs []string) ([]app.OpenMausBotMessageDelivery, error) {
	if !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) || !domain.ValidConversationID(conversationID) || len(sendIDs) > 200 {
		return nil, domain.InvalidArgument("conversation", "OpenMausBot message page is invalid")
	}
	for _, sendID := range sendIDs {
		if !validOpenMausBotMessageMetadata(sendID) {
			return nil, domain.InvalidArgument("send_id", "OpenMausBot message identity is invalid")
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT `+openMausBotMessageDeliverySummaryColumns+`
FROM openmausbot_message_deliveries
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3
  AND (send_id=ANY($4::text[]) OR dispatch_state IN ('direct','pending','claimed','sending','unknown','reconciling'))
ORDER BY created_at,client_message_id
LIMIT $5`, ownerID, botID, conversationID, sendIDs, openMausBotMessagePageDeliveryLimit+1)
	if err != nil {
		return nil, fmt.Errorf("list OpenMausBot page message deliveries: %w", err)
	}
	defer rows.Close()
	values := make([]app.OpenMausBotMessageDelivery, 0, len(sendIDs))
	for rows.Next() {
		value, err := scanOpenMausBotMessageDeliverySummary(rows)
		if err != nil {
			return nil, fmt.Errorf("scan OpenMausBot page message delivery: %w", err)
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate OpenMausBot page message deliveries: %w", err)
	}
	if len(values) > openMausBotMessagePageDeliveryLimit {
		return nil, errors.New("OpenMausBot active message deliveries exceed the bounded page limit")
	}
	return values, nil
}

func (s *Store) ReconcileOpenMausBotMessageAccepted(ctx context.Context, ownerID, botID, conversationID, clientMessageID,
	sendID, runtimeMessageID, transcriptText string) (app.OpenMausBotMessageDelivery, error) {
	if !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) || !domain.ValidConversationID(conversationID) ||
		!validOpenMausBotClientMessageID(clientMessageID) || !validOpenMausBotMessageMetadata(sendID) ||
		!validOpenMausBotClientMessageID(runtimeMessageID) || !utf8.ValidString(transcriptText) || strings.TrimSpace(transcriptText) == "" ||
		len(transcriptText) > 100_000 || sendID != openMausBotMessageSendID(ownerID, botID, conversationID, clientMessageID) {
		return app.OpenMausBotMessageDelivery{}, domain.InvalidArgument("message", "OpenMausBot message reconciliation is invalid")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotMessageDelivery{}, fmt.Errorf("begin OpenMausBot message reconciliation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var value app.OpenMausBotMessageDelivery
	err = tx.QueryRow(ctx, `UPDATE openmausbot_message_deliveries
SET state='accepted',queued=false,dispatch_state='done',dispatch_lease_token=NULL,dispatch_lease_expires_at=NULL,
  next_dispatch_at=clock_timestamp(),runtime_message_id=$6,updated_at=clock_timestamp()
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND client_message_id=$4 AND send_id=$5
AND content=$7
AND (state IN ('sending','unknown','queued') OR (state='accepted' AND (runtime_message_id IS NULL OR runtime_message_id='')))
AND (runtime_message_id IS NULL OR runtime_message_id='' OR runtime_message_id=$6)
RETURNING `+openMausBotMessageDeliverySummaryColumns,
		ownerID, botID, conversationID, clientMessageID, sendID, runtimeMessageID, transcriptText).Scan(
		&value.OwnerID, &value.BotID, &value.ConversationID, &value.ClientMessageID, &value.IdempotencyKey,
		&value.SendID, &value.State, &value.Queued, &value.RuntimeMessageID, &value.QueueID, &value.CreatedAt, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		var contentMatches bool
		err = tx.QueryRow(ctx, `SELECT `+openMausBotMessageDeliverySummaryColumns+`, content=$6
FROM openmausbot_message_deliveries
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND client_message_id=$4 AND send_id=$5
		FOR UPDATE`, ownerID, botID, conversationID, clientMessageID, sendID, transcriptText).Scan(
			&value.OwnerID, &value.BotID, &value.ConversationID, &value.ClientMessageID, &value.IdempotencyKey,
			&value.SendID, &value.State, &value.Queued, &value.RuntimeMessageID, &value.QueueID, &value.CreatedAt, &value.UpdatedAt,
			&contentMatches)
		if errors.Is(err, pgx.ErrNoRows) {
			return app.OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeNotFound, "message delivery not found")
		}
		if err != nil {
			return app.OpenMausBotMessageDelivery{}, fmt.Errorf("read OpenMausBot message reconciliation state: %w", err)
		}
		if !contentMatches && value.State != app.OpenMausBotMessageAccepted {
			if err := tx.Commit(ctx); err != nil {
				return app.OpenMausBotMessageDelivery{}, fmt.Errorf("commit unmatched OpenMausBot message transcript: %w", err)
			}
			return value, nil
		}
		if !contentMatches || value.State != app.OpenMausBotMessageAccepted || value.RuntimeMessageID != runtimeMessageID {
			return app.OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeConflict, "OpenMausBot message reconciliation conflicts with delivery state")
		}
	} else if err != nil {
		return app.OpenMausBotMessageDelivery{}, fmt.Errorf("reconcile OpenMausBot message delivery: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotMessageDelivery{}, fmt.Errorf("commit OpenMausBot message reconciliation: %w", err)
	}
	return value, nil
}

type openMausBotMessageRow interface {
	Scan(dest ...any) error
}

func scanOpenMausBotMessageDelivery(row openMausBotMessageRow) (app.OpenMausBotMessageDelivery, error) {
	var value app.OpenMausBotMessageDelivery
	var leaseExpires pgtype.Timestamptz
	err := row.Scan(&value.OwnerID, &value.BotID, &value.ConversationID, &value.ClientMessageID, &value.IdempotencyKey,
		&value.SendID, &value.Content, &value.State, &value.Queued, &value.RuntimeMessageID, &value.QueueID,
		&value.CreatedAt, &value.UpdatedAt, &value.DispatchState, &value.DispatchAttempts, &value.DispatchLeaseToken,
		&leaseExpires, &value.NextDispatchAt, &value.DelegationRequested)
	if leaseExpires.Valid {
		value.DispatchLeaseExpiresAt = leaseExpires.Time
	} else {
		value.DispatchLeaseToken = ""
	}
	return value, err
}

func scanOpenMausBotMessageDeliverySummary(row openMausBotMessageRow) (app.OpenMausBotMessageDelivery, error) {
	var value app.OpenMausBotMessageDelivery
	err := row.Scan(&value.OwnerID, &value.BotID, &value.ConversationID, &value.ClientMessageID, &value.IdempotencyKey,
		&value.SendID, &value.State, &value.Queued, &value.RuntimeMessageID, &value.QueueID, &value.CreatedAt, &value.UpdatedAt)
	return value, err
}

func validOpenMausBotMessageReservation(ownerID, botID, conversationID, clientMessageID, idempotencyKey, sendID, content string,
	requestHash []byte) bool {
	if !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) || !domain.ValidConversationID(conversationID) ||
		!validOpenMausBotClientMessageID(clientMessageID) || !validOpenMausBotIdempotencyKey(idempotencyKey) ||
		!utf8.ValidString(content) || strings.TrimSpace(content) == "" || len(content) > 100_000 || len(requestHash) != sha256.Size ||
		!validOpenMausBotMessageMetadata(sendID) {
		return false
	}
	if sendID != openMausBotMessageSendID(ownerID, botID, conversationID, clientMessageID) {
		return false
	}
	payload, err := json.Marshal(struct {
		ClientMessageID string `json:"client_message_id"`
		IdempotencyKey  string `json:"idempotency_key"`
		Text            string `json:"text"`
	}{clientMessageID, idempotencyKey, content})
	if err != nil {
		return false
	}
	digest := sha256.Sum256(payload)
	return bytes.Equal(requestHash, digest[:])
}

func validOpenMausBotClientMessageID(value string) bool {
	if len(value) < 8 || len(value) > 128 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func validOpenMausBotIdempotencyKey(value string) bool {
	if len(value) < 8 || len(value) > 128 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') &&
			c != '.' && c != '_' && c != '~' && c != '-' {
			return false
		}
	}
	return true
}

func openMausBotMessageSendID(ownerID, botID, conversationID, clientMessageID string) string {
	digest := sha256.Sum256([]byte(ownerID + "\x00" + botID + "\x00" + conversationID + "\x00" + clientMessageID))
	return "morde_" + hex.EncodeToString(digest[:])
}

func validOpenMausBotMessageMetadata(value string) bool {
	return len(value) <= 256 && utf8.ValidString(value) && !strings.ContainsRune(value, '\x00')
}

func validOpenMausBotMessageState(state app.OpenMausBotMessageState) bool {
	switch state {
	case app.OpenMausBotMessageSending, app.OpenMausBotMessageAccepted, app.OpenMausBotMessageQueued,
		app.OpenMausBotMessageUnknown, app.OpenMausBotMessageRejected:
		return true
	default:
		return false
	}
}

func openMausBotMessageTransitionAllowed(current, next app.OpenMausBotMessageState,
	currentRuntimeID, currentQueueID, nextRuntimeID, nextQueueID string) bool {
	if current == next {
		return currentRuntimeID == nextRuntimeID && currentQueueID == nextQueueID
	}
	switch current {
	case app.OpenMausBotMessageSending:
		return next == app.OpenMausBotMessageAccepted || next == app.OpenMausBotMessageQueued ||
			next == app.OpenMausBotMessageUnknown || next == app.OpenMausBotMessageRejected
	case app.OpenMausBotMessageUnknown:
		return next == app.OpenMausBotMessageSending || next == app.OpenMausBotMessageAccepted ||
			next == app.OpenMausBotMessageQueued || next == app.OpenMausBotMessageRejected
	case app.OpenMausBotMessageQueued:
		return next == app.OpenMausBotMessageAccepted
	default:
		return false
	}
}
