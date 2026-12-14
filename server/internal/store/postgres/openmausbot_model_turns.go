package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

var _ app.OpenMausBotModelCapabilityStore = (*Store)(nil)

func (s *Store) CreateOpenMausBotModelCapability(ctx context.Context, value app.OpenMausBotModelCapability, digest []byte) (app.OpenMausBotModelCapability, error) {
	if len(digest) != 32 || value.Scope != app.OpenMausBotModelCapabilityScope {
		return app.OpenMausBotModelCapability{}, domain.InvalidArgument("capability", "OpenMausBot model authorization is invalid")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotModelCapability{}, fmt.Errorf("begin OpenMausBot model authorization: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockOpenMausBotModelTarget(ctx, tx, value, true); err != nil {
		return app.OpenMausBotModelCapability{}, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO openmausbot_model_turns
(owner_id,bot_id,conversation_id,send_id,capability_digest,scope,expires_at)
VALUES ($1,$2,$3,$4,$5,$6,clock_timestamp()+interval '30 minutes')
ON CONFLICT (owner_id,send_id) DO NOTHING RETURNING id::text,expires_at`,
		value.OwnerID, value.BotID, value.ConversationID, value.SendID, digest, value.Scope).Scan(&value.TurnID, &value.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotModelCapability{}, domain.NewError(domain.CodeConflict, "OpenMausBot model authorization already exists")
	}
	if err != nil {
		return app.OpenMausBotModelCapability{}, fmt.Errorf("create OpenMausBot model authorization: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotModelCapability{}, fmt.Errorf("commit OpenMausBot model authorization: %w", err)
	}
	return value, nil
}

func (s *Store) CreateOpenMausBotModelCapabilityForDispatch(ctx context.Context, value app.OpenMausBotModelCapability,
	digest []byte, claim app.OpenMausBotMessageDispatchClaim) (app.OpenMausBotModelCapability, error) {
	if len(digest) != 32 || value.Scope != app.OpenMausBotModelCapabilityScope || !validOpenMausBotMessageClaim(claim) ||
		claim.ReconcileOnly || claim.Delivery.OwnerID != value.OwnerID || claim.Delivery.BotID != value.BotID ||
		claim.Delivery.ConversationID != value.ConversationID || claim.Delivery.SendID != value.SendID {
		return app.OpenMausBotModelCapability{}, domain.InvalidArgument("capability", "OpenMausBot dispatch authorization is invalid")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotModelCapability{}, fmt.Errorf("begin OpenMausBot dispatch authorization: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	attempts, busyConfirmed, err := lockOpenMausBotModelDispatchTarget(ctx, tx, value, claim)
	if err != nil {
		return app.OpenMausBotModelCapability{}, err
	}
	var turnID, runtimeMessageID, runtimeExecutionID string
	var revoked bool
	err = tx.QueryRow(ctx, `SELECT id::text,COALESCE(runtime_message_id,''),COALESCE(runtime_execution_id,''),revoked_at IS NOT NULL
FROM openmausbot_model_turns WHERE owner_id=$1 AND send_id=$2 FOR UPDATE`, value.OwnerID, value.SendID).
		Scan(&turnID, &runtimeMessageID, &runtimeExecutionID, &revoked)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `INSERT INTO openmausbot_model_turns
(owner_id,bot_id,conversation_id,send_id,capability_digest,scope,expires_at)
VALUES ($1,$2,$3,$4,$5,$6,clock_timestamp()+interval '30 minutes')
ON CONFLICT (owner_id,send_id) DO NOTHING RETURNING id::text,expires_at`,
			value.OwnerID, value.BotID, value.ConversationID, value.SendID, digest, value.Scope).
			Scan(&value.TurnID, &value.ExpiresAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return app.OpenMausBotModelCapability{}, domain.NewError(domain.CodeConflict, "OpenMausBot dispatch authorization changed")
		}
		if err != nil {
			return app.OpenMausBotModelCapability{}, fmt.Errorf("create OpenMausBot dispatch authorization: %w", err)
		}
	} else if err != nil {
		return app.OpenMausBotModelCapability{}, fmt.Errorf("lock OpenMausBot dispatch authorization: %w", err)
	} else {
		if runtimeMessageID != "" || runtimeExecutionID != "" || (attempts > 0 && !busyConfirmed) {
			return app.OpenMausBotModelCapability{}, domain.NewError(domain.CodeConflict, "OpenMausBot dispatch authorization is not rotatable")
		}
		var ledgerExists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (
  SELECT 1 FROM model_call_ledger WHERE source='openmausbot' AND openmausbot_turn_id=$1::uuid
)`, turnID).Scan(&ledgerExists); err != nil {
			return app.OpenMausBotModelCapability{}, fmt.Errorf("check OpenMausBot dispatch ledger: %w", err)
		}
		if ledgerExists {
			return app.OpenMausBotModelCapability{}, domain.NewError(domain.CodeConflict, "OpenMausBot dispatch authorization has model usage")
		}
		if !revoked {
			result, err := tx.Exec(ctx, `UPDATE openmausbot_model_turns SET revoked_at=clock_timestamp()
WHERE id=$1::uuid AND owner_id=$2 AND bot_id=$3 AND conversation_id=$4 AND send_id=$5
  AND revoked_at IS NULL AND runtime_message_id IS NULL AND runtime_execution_id IS NULL
  AND NOT EXISTS (SELECT 1 FROM model_call_ledger WHERE source='openmausbot' AND openmausbot_turn_id=$1::uuid)`,
				turnID, value.OwnerID, value.BotID, value.ConversationID, value.SendID)
			if err != nil {
				return app.OpenMausBotModelCapability{}, fmt.Errorf("revoke prior OpenMausBot dispatch authorization: %w", err)
			}
			if result.RowsAffected() != 1 {
				return app.OpenMausBotModelCapability{}, domain.NewError(domain.CodeConflict, "OpenMausBot dispatch authorization changed")
			}
		}
		err = tx.QueryRow(ctx, `UPDATE openmausbot_model_turns SET capability_digest=$2,expires_at=clock_timestamp()+interval '30 minutes',revoked_at=NULL
WHERE id=$1::uuid AND owner_id=$3 AND bot_id=$4 AND conversation_id=$5 AND send_id=$6
  AND revoked_at IS NOT NULL AND runtime_message_id IS NULL AND runtime_execution_id IS NULL
  AND NOT EXISTS (SELECT 1 FROM model_call_ledger WHERE source='openmausbot' AND openmausbot_turn_id=$1::uuid)
RETURNING expires_at`, turnID, digest, value.OwnerID, value.BotID, value.ConversationID, value.SendID).Scan(&value.ExpiresAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return app.OpenMausBotModelCapability{}, domain.NewError(domain.CodeConflict, "OpenMausBot dispatch authorization changed")
		}
		if err != nil {
			return app.OpenMausBotModelCapability{}, fmt.Errorf("rotate OpenMausBot dispatch authorization: %w", err)
		}
		value.TurnID = turnID
	}
	result, err := tx.Exec(ctx, `UPDATE openmausbot_message_deliveries SET dispatch_capability_issued=true
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND send_id=$4 AND client_message_id=$5
  AND state='queued' AND dispatch_state='claimed' AND dispatch_lease_token=$6
  AND dispatch_lease_expires_at>clock_timestamp() AND dispatch_capability_issued=false AND stop_requested_at IS NULL`,
		value.OwnerID, value.BotID, value.ConversationID, value.SendID, claim.Delivery.ClientMessageID, claim.LeaseToken)
	if err != nil {
		return app.OpenMausBotModelCapability{}, fmt.Errorf("mark OpenMausBot dispatch capability issued: %w", err)
	}
	if result.RowsAffected() != 1 {
		return app.OpenMausBotModelCapability{}, domain.NewError(domain.CodeConflict, "OpenMausBot dispatch claim changed")
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotModelCapability{}, fmt.Errorf("commit OpenMausBot dispatch authorization: %w", err)
	}
	return value, nil
}

// Queueing on explicit busy is atomic with revoking the one-send capability.
// This leaves a durable proof that rotation is allowed after the old digest is
// already unusable, while stop/unknown/bound/used turns remain fenced.
func (s *Store) ConfirmOpenMausBotModelCapabilityBusy(ctx context.Context, digest []byte,
	delivery app.OpenMausBotMessageDelivery, leaseToken string, nextDispatchAt time.Time) (app.OpenMausBotMessageDelivery, error) {
	if len(digest) != 32 || !domain.ValidUserID(delivery.OwnerID) || !domain.ValidBotProfileID(delivery.BotID) ||
		!domain.ValidConversationID(delivery.ConversationID) || !validOpenMausBotClientMessageID(delivery.ClientMessageID) ||
		delivery.SendID != openMausBotMessageSendID(delivery.OwnerID, delivery.BotID, delivery.ConversationID, delivery.ClientMessageID) ||
		nextDispatchAt.IsZero() || (leaseToken != "" && !validOpenMausBotMessageMetadata(leaseToken)) {
		return app.OpenMausBotMessageDelivery{}, domain.InvalidArgument("capability", "OpenMausBot busy confirmation is invalid")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotMessageDelivery{}, fmt.Errorf("begin OpenMausBot busy confirmation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var conversationState string
	if err := tx.QueryRow(ctx, `SELECT state FROM openmausbot_conversation_mappings
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 FOR SHARE`, delivery.OwnerID, delivery.BotID, delivery.ConversationID).
		Scan(&conversationState); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return app.OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeConflict, "OpenMausBot conversation changed")
		}
		return app.OpenMausBotMessageDelivery{}, fmt.Errorf("lock OpenMausBot busy conversation: %w", err)
	}
	var state, dispatchState, currentLeaseToken string
	var queued, stopped, leaseActive, busyConfirmed bool
	err = tx.QueryRow(ctx, `SELECT state,dispatch_state,queued,stop_requested_at IS NOT NULL,
  COALESCE(dispatch_lease_token,''),COALESCE(dispatch_lease_expires_at>clock_timestamp(),false),
  dispatch_busy_confirmed_at IS NOT NULL
FROM openmausbot_message_deliveries
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND client_message_id=$4 AND send_id=$5
FOR UPDATE`, delivery.OwnerID, delivery.BotID, delivery.ConversationID, delivery.ClientMessageID, delivery.SendID).
		Scan(&state, &dispatchState, &queued, &stopped, &currentLeaseToken, &leaseActive, &busyConfirmed)
	if err == nil && !stopped && queued && state == string(app.OpenMausBotMessageQueued) && busyConfirmed &&
		((dispatchState == string(app.OpenMausBotMessageDispatchPending) && currentLeaseToken == "") ||
			(dispatchState == string(app.OpenMausBotMessageDispatchClaimed) && currentLeaseToken != "" && leaseActive)) {
		var turnID string
		turnErr := tx.QueryRow(ctx, `SELECT id::text FROM openmausbot_model_turns
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND send_id=$4 AND capability_digest=$5
  AND revoked_at IS NOT NULL AND runtime_message_id IS NULL AND runtime_execution_id IS NULL
FOR SHARE`, delivery.OwnerID, delivery.BotID, delivery.ConversationID, delivery.SendID, digest).Scan(&turnID)
		if turnErr == nil {
			var ledgerExists bool
			if ledgerErr := tx.QueryRow(ctx, `SELECT EXISTS (
  SELECT 1 FROM model_call_ledger WHERE source='openmausbot' AND openmausbot_turn_id=$1::uuid
)`, turnID).Scan(&ledgerExists); ledgerErr != nil {
				return app.OpenMausBotMessageDelivery{}, fmt.Errorf("check repeated OpenMausBot busy model usage: %w", ledgerErr)
			} else if !ledgerExists {
				updated, scanErr := scanOpenMausBotMessageDelivery(tx.QueryRow(ctx, `SELECT `+openMausBotMessageDeliveryColumns+`
FROM openmausbot_message_deliveries WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND client_message_id=$4 AND send_id=$5`,
					delivery.OwnerID, delivery.BotID, delivery.ConversationID, delivery.ClientMessageID, delivery.SendID))
				if scanErr != nil {
					return app.OpenMausBotMessageDelivery{}, fmt.Errorf("read repeated OpenMausBot busy result: %w", scanErr)
				}
				if err := tx.Commit(ctx); err != nil {
					return app.OpenMausBotMessageDelivery{}, fmt.Errorf("commit repeated OpenMausBot busy confirmation: %w", err)
				}
				return updated, nil
			}
		}
	}
	if err != nil || stopped || state != string(app.OpenMausBotMessageSending) || queued ||
		(leaseToken == "" && (dispatchState != string(app.OpenMausBotMessageDispatchDirect) || currentLeaseToken != "")) ||
		(leaseToken != "" && (dispatchState != string(app.OpenMausBotMessageDispatchSending) || currentLeaseToken != leaseToken || !leaseActive)) {
		return app.OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeConflict, "OpenMausBot busy result is no longer applicable")
	}
	var turnID string
	err = tx.QueryRow(ctx, `SELECT id::text FROM openmausbot_model_turns
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND send_id=$4 AND capability_digest=$5
  AND revoked_at IS NULL AND runtime_message_id IS NULL AND runtime_execution_id IS NULL
FOR UPDATE`, delivery.OwnerID, delivery.BotID, delivery.ConversationID, delivery.SendID, digest).Scan(&turnID)
	if err != nil {
		return app.OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeConflict, "OpenMausBot busy authorization changed")
	}
	var ledgerExists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (
  SELECT 1 FROM model_call_ledger WHERE source='openmausbot' AND openmausbot_turn_id=$1::uuid
)`, turnID).Scan(&ledgerExists); err != nil {
		return app.OpenMausBotMessageDelivery{}, fmt.Errorf("check OpenMausBot busy model usage: %w", err)
	}
	if ledgerExists {
		return app.OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeConflict, "OpenMausBot busy authorization has model usage")
	}
	result, err := tx.Exec(ctx, `UPDATE openmausbot_model_turns SET revoked_at=clock_timestamp()
WHERE id=$1::uuid AND capability_digest=$2 AND revoked_at IS NULL
  AND runtime_message_id IS NULL AND runtime_execution_id IS NULL
  AND NOT EXISTS (SELECT 1 FROM model_call_ledger WHERE source='openmausbot' AND openmausbot_turn_id=$1::uuid)`, turnID, digest)
	if err != nil {
		return app.OpenMausBotMessageDelivery{}, fmt.Errorf("revoke busy OpenMausBot authorization: %w", err)
	}
	if result.RowsAffected() != 1 {
		return app.OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeConflict, "OpenMausBot busy authorization changed")
	}
	var next any = nextDispatchAt
	updated, err := scanOpenMausBotMessageDelivery(tx.QueryRow(ctx, `UPDATE openmausbot_message_deliveries
SET state='queued',queued=true,dispatch_state='pending',dispatch_lease_token=NULL,dispatch_lease_expires_at=NULL,
  dispatch_busy_confirmed_at=clock_timestamp(),dispatch_capability_issued=false,
  next_dispatch_at=$6,queue_id=NULL,runtime_message_id=NULL,updated_at=clock_timestamp()
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND client_message_id=$4 AND send_id=$5
  AND state='sending' AND queued=false AND stop_requested_at IS NULL
  AND (($7='' AND dispatch_state='direct' AND dispatch_lease_token IS NULL) OR
       ($7<>'' AND dispatch_state='sending' AND dispatch_lease_token=$7 AND dispatch_lease_expires_at>clock_timestamp()))
RETURNING `+openMausBotMessageDeliveryColumns,
		delivery.OwnerID, delivery.BotID, delivery.ConversationID, delivery.ClientMessageID, delivery.SendID, next, leaseToken))
	if err != nil {
		return app.OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeConflict, "OpenMausBot busy result could not be committed")
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotMessageDelivery{}, fmt.Errorf("commit OpenMausBot busy confirmation: %w", err)
	}
	return updated, nil
}

func (s *Store) GetOpenMausBotModelCapability(ctx context.Context, digest []byte) (app.OpenMausBotModelCapability, error) {
	if len(digest) != 32 {
		return app.OpenMausBotModelCapability{}, domain.NewError(domain.CodeUnauthenticated, "OpenMausBot model authorization is unavailable")
	}
	var value app.OpenMausBotModelCapability
	err := s.pool.QueryRow(ctx, `SELECT t.id::text,t.owner_id,t.bot_id,b.upstream_bot_id,t.conversation_id,
c.upstream_thread_id,t.send_id,t.scope,t.expires_at,COALESCE(t.runtime_message_id,''),COALESCE(t.runtime_execution_id,''),t.renewal_generation
FROM openmausbot_model_turns t
JOIN users u ON u.id=t.owner_id AND u.status='approved'
JOIN openmausbot_bot_mappings b ON b.owner_id=t.owner_id AND b.bot_id=t.bot_id AND b.state='active' AND b.scope_key=''
JOIN openmausbot_conversation_mappings c ON c.owner_id=t.owner_id AND c.bot_id=t.bot_id AND c.conversation_id=t.conversation_id AND c.state='active' AND c.scope_key=''
JOIN openmausbot_message_deliveries d ON d.owner_id=t.owner_id AND d.bot_id=t.bot_id AND d.conversation_id=t.conversation_id AND d.send_id=t.send_id
WHERE t.capability_digest=$1 AND t.revoked_at IS NULL AND t.expires_at>clock_timestamp()
  AND d.stop_requested_at IS NULL AND d.state IN ('sending','accepted','unknown')`, digest).Scan(
		&value.TurnID, &value.OwnerID, &value.BotID, &value.RuntimeBotID, &value.ConversationID,
		&value.RuntimeConversationID, &value.SendID, &value.Scope, &value.ExpiresAt, &value.RuntimeMessageID, &value.RuntimeExecutionID, &value.RenewalGeneration)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotModelCapability{}, domain.NewError(domain.CodeUnauthenticated, "OpenMausBot model authorization is unavailable")
	}
	if err != nil {
		return app.OpenMausBotModelCapability{}, fmt.Errorf("read OpenMausBot model authorization: %w", err)
	}
	return value, nil
}

func (s *Store) BindOpenMausBotModelExecution(ctx context.Context, value app.OpenMausBotModelCapability, messageID, executionID string) (app.OpenMausBotModelCapability, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotModelCapability{}, fmt.Errorf("begin OpenMausBot execution binding: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockOpenMausBotModelTarget(ctx, tx, value, false); err != nil {
		return app.OpenMausBotModelCapability{}, err
	}
	err = tx.QueryRow(ctx, `UPDATE openmausbot_model_turns SET runtime_message_id=$6,runtime_execution_id=$7
WHERE id=$1::uuid AND owner_id=$2 AND bot_id=$3 AND conversation_id=$4 AND send_id=$5
  AND scope='chat.completions' AND revoked_at IS NULL AND expires_at>clock_timestamp()
  AND renewal_generation=$8 AND (runtime_message_id IS NULL OR (runtime_message_id=$6 AND runtime_execution_id=$7))
RETURNING runtime_message_id,runtime_execution_id`, value.TurnID, value.OwnerID, value.BotID,
		value.ConversationID, value.SendID, messageID, executionID, value.RenewalGeneration).Scan(&value.RuntimeMessageID, &value.RuntimeExecutionID)
	if err != nil {
		return app.OpenMausBotModelCapability{}, domain.NewError(domain.CodeUnauthenticated, "OpenMausBot model execution is unavailable")
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotModelCapability{}, fmt.Errorf("commit OpenMausBot execution binding: %w", err)
	}
	return value, nil
}

func (s *Store) RevokeOpenMausBotModelCapability(ctx context.Context, digest []byte) error {
	if len(digest) != 32 {
		return domain.InvalidArgument("capability", "OpenMausBot model authorization is invalid")
	}
	if _, err := s.pool.Exec(ctx, `UPDATE openmausbot_model_turns SET revoked_at=COALESCE(revoked_at,clock_timestamp()) WHERE capability_digest=$1`, digest); err != nil {
		return fmt.Errorf("revoke OpenMausBot model authorization: %w", err)
	}
	return nil
}

func (s *Store) RevokeOpenMausBotModelSend(ctx context.Context, ownerID, botID, conversationID, sendID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin OpenMausBot model send revocation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	result, err := tx.Exec(ctx, `UPDATE openmausbot_message_deliveries SET stop_requested_at=COALESCE(stop_requested_at,clock_timestamp())
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND send_id=$4`, ownerID, botID, conversationID, sendID)
	if err != nil {
		return fmt.Errorf("fence OpenMausBot model send: %w", err)
	}
	if result.RowsAffected() != 1 {
		return domain.NewError(domain.CodeNotFound, "OpenMausBot model send not found")
	}
	if _, err := tx.Exec(ctx, `UPDATE openmausbot_model_turns SET revoked_at=COALESCE(revoked_at,clock_timestamp())
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND send_id=$4`, ownerID, botID, conversationID, sendID); err != nil {
		return fmt.Errorf("revoke OpenMausBot model send: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit OpenMausBot model send revocation: %w", err)
	}
	return nil
}

// Lock in owner, Bot, conversation, delivery order. Stop takes the delivery
// lock before revoking a turn, so an issuance cannot race past a stop.
func lockOpenMausBotModelTarget(ctx context.Context, tx pgx.Tx, value app.OpenMausBotModelCapability, issuing bool) error {
	unavailable := func() error {
		return domain.NewError(domain.CodeUnauthenticated, "OpenMausBot model authorization is unavailable")
	}
	var userStatus string
	if err := tx.QueryRow(ctx, `SELECT status FROM users WHERE id=$1 FOR SHARE`, value.OwnerID).Scan(&userStatus); err != nil || userStatus != "approved" {
		return unavailable()
	}
	var botState, runtimeBotID, scope string
	if err := tx.QueryRow(ctx, `SELECT state,upstream_bot_id,scope_key FROM openmausbot_bot_mappings WHERE owner_id=$1 AND bot_id=$2 FOR SHARE`,
		value.OwnerID, value.BotID).Scan(&botState, &runtimeBotID, &scope); err != nil || botState != "active" || scope != "" || runtimeBotID != value.RuntimeBotID {
		return unavailable()
	}
	var conversationState, runtimeThreadID, conversationScope string
	if err := tx.QueryRow(ctx, `SELECT state,COALESCE(upstream_thread_id,''),scope_key FROM openmausbot_conversation_mappings
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 FOR SHARE`, value.OwnerID, value.BotID, value.ConversationID).
		Scan(&conversationState, &runtimeThreadID, &conversationScope); err != nil || conversationState != "active" || conversationScope != "" || runtimeThreadID != value.RuntimeConversationID {
		return unavailable()
	}
	var state, dispatchState, leaseToken string
	var stopped, capabilityIssued bool
	lock := " FOR SHARE"
	if issuing {
		lock = " FOR UPDATE"
	}
	if err := tx.QueryRow(ctx, `SELECT state,dispatch_state,stop_requested_at IS NOT NULL,COALESCE(dispatch_lease_token,''),dispatch_capability_issued
FROM openmausbot_message_deliveries WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND send_id=$4`+lock,
		value.OwnerID, value.BotID, value.ConversationID, value.SendID).Scan(&state, &dispatchState, &stopped, &leaseToken, &capabilityIssued); err != nil || stopped ||
		(issuing && (state != "sending" || dispatchState != "direct" || leaseToken != "" || capabilityIssued)) ||
		(!issuing && state != "sending" && state != "accepted" && state != "unknown") {
		return unavailable()
	}
	return nil
}

func lockOpenMausBotModelDispatchTarget(ctx context.Context, tx pgx.Tx, value app.OpenMausBotModelCapability,
	claim app.OpenMausBotMessageDispatchClaim) (int, bool, error) {
	unavailable := func() error {
		return domain.NewError(domain.CodeUnauthenticated, "OpenMausBot model dispatch authorization is unavailable")
	}
	var userStatus string
	if err := tx.QueryRow(ctx, `SELECT status FROM users WHERE id=$1 FOR SHARE`, value.OwnerID).Scan(&userStatus); err != nil || userStatus != "approved" {
		return 0, false, unavailable()
	}
	var botState, runtimeBotID, botScope string
	if err := tx.QueryRow(ctx, `SELECT state,upstream_bot_id,scope_key FROM openmausbot_bot_mappings
WHERE owner_id=$1 AND bot_id=$2 FOR SHARE`, value.OwnerID, value.BotID).Scan(&botState, &runtimeBotID, &botScope); err != nil ||
		botState != "active" || botScope != "" || runtimeBotID != value.RuntimeBotID {
		return 0, false, unavailable()
	}
	var conversationState, runtimeThreadID, conversationScope string
	if err := tx.QueryRow(ctx, `SELECT state,COALESCE(upstream_thread_id,''),scope_key FROM openmausbot_conversation_mappings
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 FOR SHARE`, value.OwnerID, value.BotID, value.ConversationID).
		Scan(&conversationState, &runtimeThreadID, &conversationScope); err != nil || conversationState != "active" ||
		conversationScope != "" || runtimeThreadID != value.RuntimeConversationID {
		return 0, false, unavailable()
	}
	var state, dispatchState, currentLeaseToken string
	var queued, stopped, leaseActive, busyConfirmed, capabilityIssued bool
	var attempts int
	err := tx.QueryRow(ctx, `SELECT state,dispatch_state,queued,stop_requested_at IS NOT NULL,
  COALESCE(dispatch_lease_token,''),COALESCE(dispatch_lease_expires_at>clock_timestamp(),false),
  dispatch_attempts,dispatch_busy_confirmed_at IS NOT NULL,dispatch_capability_issued
FROM openmausbot_message_deliveries
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND send_id=$4 AND client_message_id=$5
FOR UPDATE`, value.OwnerID, value.BotID, value.ConversationID, value.SendID, claim.Delivery.ClientMessageID).
		Scan(&state, &dispatchState, &queued, &stopped, &currentLeaseToken, &leaseActive, &attempts, &busyConfirmed, &capabilityIssued)
	if err != nil || state != string(app.OpenMausBotMessageQueued) || !queued ||
		dispatchState != string(app.OpenMausBotMessageDispatchClaimed) || currentLeaseToken != claim.LeaseToken || !leaseActive || capabilityIssued ||
		claim.Delivery.DispatchLeaseToken != claim.LeaseToken || !claim.Delivery.DispatchLeaseExpiresAt.After(time.Now()) {
		return 0, false, unavailable()
	}
	if stopped {
		return 0, false, domain.NewError(domain.CodeForbidden, "OpenMausBot message was stopped")
	}
	return attempts, busyConfirmed, nil
}

func checkOpenMausBotModelTurn(ctx context.Context, tx pgx.Tx, value app.OpenMausBotModelCapability) error {
	if err := lockOpenMausBotModelTarget(ctx, tx, value, false); err != nil {
		return err
	}
	var valid bool
	err := tx.QueryRow(ctx, `SELECT revoked_at IS NULL AND expires_at>clock_timestamp() AND scope=$6
  AND runtime_message_id=$7 AND runtime_execution_id=$8 AND renewal_generation=$9
FROM openmausbot_model_turns WHERE id=$1::uuid AND owner_id=$2 AND bot_id=$3 AND conversation_id=$4 AND send_id=$5 FOR SHARE`,
		value.TurnID, value.OwnerID, value.BotID, value.ConversationID, value.SendID, value.Scope,
		value.RuntimeMessageID, value.RuntimeExecutionID, value.RenewalGeneration).Scan(&valid)
	if err != nil || !valid {
		return domain.NewError(domain.CodeUnauthenticated, "OpenMausBot model authorization is unavailable")
	}
	return nil
}
