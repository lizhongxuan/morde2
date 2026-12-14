package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

var _ app.OpenMausBotResourceCapabilityStore = (*Store)(nil)

const openMausBotResourceCapabilityColumns = `c.id::text,t.owner_id,t.bot_id,c.runtime_bot_id,t.conversation_id,
  c.runtime_thread_id,t.send_id,t.id::text,COALESCE(t.runtime_message_id,''),COALESCE(t.runtime_execution_id,''),
  c.scope,c.expires_at,c.revoked_at`

// Issuance, verification and operation admission share the same personal
// identity boundary. A persisted turn alone cannot authorize an inactive
// user or profile, a project mapping, or a deleted conversation.
const openMausBotResourcePersonalTurnJoins = `JOIN users u ON u.id=t.owner_id AND u.status='approved'
JOIN bot_profiles p ON p.owner_id=t.owner_id AND p.id=t.bot_id AND p.project_id IS NULL AND p.state='active'
JOIN openmausbot_bot_mappings m ON m.owner_id=t.owner_id AND m.bot_id=t.bot_id AND m.scope_key='' AND m.state='active'
JOIN openmausbot_conversation_mappings cn ON cn.owner_id=t.owner_id AND cn.bot_id=t.bot_id
  AND cn.conversation_id=t.conversation_id AND cn.scope_key='' AND cn.state='active'`

func (s *Store) CreateOpenMausBotResourceCapabilityForSend(ctx context.Context, value app.OpenMausBotResourceCapability,
	resourceDigest, modelDigest []byte) (app.OpenMausBotResourceCapability, error) {
	return s.createOpenMausBotResourceCapability(ctx, value, resourceDigest, modelDigest, nil)
}

func (s *Store) CreateOpenMausBotResourceCapabilityForDispatch(ctx context.Context, value app.OpenMausBotResourceCapability,
	resourceDigest, modelDigest []byte, claim app.OpenMausBotMessageDispatchClaim) (app.OpenMausBotResourceCapability, error) {
	return s.createOpenMausBotResourceCapability(ctx, value, resourceDigest, modelDigest, &claim)
}

func (s *Store) createOpenMausBotResourceCapability(ctx context.Context, value app.OpenMausBotResourceCapability,
	resourceDigest, modelDigest []byte, claim *app.OpenMausBotMessageDispatchClaim) (app.OpenMausBotResourceCapability, error) {
	if len(resourceDigest) != 32 || len(modelDigest) != 32 || value.Scope != app.OpenMausBotResourceCapabilityScope ||
		!domain.ValidUserID(value.OwnerID) || !domain.ValidBotProfileID(value.BotID) || !domain.ValidBotProfileID(value.RuntimeBotID) ||
		!domain.ValidConversationID(value.ConversationID) || !validOpenMausBotThreadID(value.RuntimeConversationID) || !validOpenMausBotResourceSendID(value.SendID) {
		return app.OpenMausBotResourceCapability{}, domain.InvalidArgument("capability", "OpenMausBot resource authorization is invalid")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotResourceCapability{}, fmt.Errorf("begin OpenMausBot resource authorization: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Follow the queue/model-capability lock order used by dispatch and stop:
	// delivery first, then model turn. This avoids a lease/revocation deadlock.
	if claim != nil {
		if !validOpenMausBotMessageClaim(*claim) || claim.ReconcileOnly || claim.Delivery.OwnerID != value.OwnerID ||
			claim.Delivery.BotID != value.BotID || claim.Delivery.ConversationID != value.ConversationID || claim.Delivery.SendID != value.SendID {
			return app.OpenMausBotResourceCapability{}, domain.InvalidArgument("claim", "OpenMausBot resource dispatch claim is invalid")
		}
		var state, dispatchState, lease string
		var queued, leaseActive bool
		if err := tx.QueryRow(ctx, `SELECT state,dispatch_state,queued,COALESCE(dispatch_lease_token,''),
  COALESCE(dispatch_lease_expires_at>clock_timestamp(),false) FROM openmausbot_message_deliveries
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND send_id=$4 FOR UPDATE`,
			value.OwnerID, value.BotID, value.ConversationID, value.SendID).Scan(&state, &dispatchState, &queued, &lease, &leaseActive); err != nil ||
			state != string(app.OpenMausBotMessageQueued) || dispatchState != string(app.OpenMausBotMessageDispatchClaimed) ||
			!queued || lease != claim.LeaseToken || !leaseActive {
			return app.OpenMausBotResourceCapability{}, domain.NewError(domain.CodeConflict, "OpenMausBot dispatch claim changed")
		}
	} else {
		var state, dispatchState string
		var queued bool
		if err := tx.QueryRow(ctx, `SELECT state,dispatch_state,queued FROM openmausbot_message_deliveries
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND send_id=$4 FOR UPDATE`,
			value.OwnerID, value.BotID, value.ConversationID, value.SendID).Scan(&state, &dispatchState, &queued); err != nil ||
			state != string(app.OpenMausBotMessageSending) || dispatchState != string(app.OpenMausBotMessageDispatchDirect) || queued {
			return app.OpenMausBotResourceCapability{}, domain.NewError(domain.CodeConflict, "OpenMausBot direct send changed")
		}
	}

	var turnID string
	err = tx.QueryRow(ctx, `SELECT t.id::text FROM openmausbot_model_turns t
`+openMausBotResourcePersonalTurnJoins+`
WHERE t.capability_digest=$1 AND t.owner_id=$2 AND t.bot_id=$3 AND t.conversation_id=$4 AND t.send_id=$5
  AND t.scope='chat.completions' AND t.revoked_at IS NULL AND t.expires_at>clock_timestamp()
  AND m.upstream_bot_id=$6 AND cn.upstream_thread_id=$7
FOR UPDATE OF t`, modelDigest, value.OwnerID, value.BotID, value.ConversationID, value.SendID,
		value.RuntimeBotID, value.RuntimeConversationID).Scan(&turnID)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotResourceCapability{}, domain.NewError(domain.CodeUnauthenticated, "OpenMausBot model authorization is unavailable")
	}
	if err != nil {
		return app.OpenMausBotResourceCapability{}, fmt.Errorf("lock OpenMausBot model turn for resource capability: %w", err)
	}

	var stored app.OpenMausBotResourceCapability
	err = tx.QueryRow(ctx, `INSERT INTO openmausbot_resource_turn_capabilities
(model_turn_id,owner_id,runtime_bot_id,runtime_thread_id,capability_digest,scope,expires_at)
VALUES($1::uuid,$2,$3,$4,$5,$6,LEAST(clock_timestamp()+interval '30 minutes',(SELECT expires_at FROM openmausbot_model_turns WHERE id=$1::uuid)))
RETURNING id::text,expires_at`, turnID, value.OwnerID, value.RuntimeBotID, value.RuntimeConversationID, resourceDigest, value.Scope).Scan(&stored.ID, &stored.ExpiresAt)
	if err != nil {
		return app.OpenMausBotResourceCapability{}, fmt.Errorf("create OpenMausBot resource capability: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotResourceCapability{}, fmt.Errorf("commit OpenMausBot resource capability: %w", err)
	}
	stored.OwnerID, stored.BotID, stored.RuntimeBotID = value.OwnerID, value.BotID, value.RuntimeBotID
	stored.ConversationID, stored.RuntimeConversationID, stored.SendID = value.ConversationID, value.RuntimeConversationID, value.SendID
	stored.ModelTurnID, stored.Scope = turnID, value.Scope
	return stored, nil
}

func (s *Store) GetOpenMausBotResourceCapability(ctx context.Context, digest []byte) (app.OpenMausBotResourceCapability, error) {
	if len(digest) != 32 {
		return app.OpenMausBotResourceCapability{}, domain.NewError(domain.CodeUnauthenticated, "OpenMausBot resource authorization is unavailable")
	}
	var value app.OpenMausBotResourceCapability
	err := s.pool.QueryRow(ctx, `SELECT `+openMausBotResourceCapabilityColumns+`
FROM openmausbot_resource_turn_capabilities c
JOIN openmausbot_model_turns t ON t.id=c.model_turn_id AND t.owner_id=c.owner_id
`+openMausBotResourcePersonalTurnJoins+`
JOIN openmausbot_message_deliveries d ON d.owner_id=t.owner_id AND d.bot_id=t.bot_id AND d.conversation_id=t.conversation_id AND d.send_id=t.send_id
WHERE c.capability_digest=$1 AND c.scope='resource.operation' AND c.revoked_at IS NULL AND c.expires_at>clock_timestamp()
  AND t.scope='chat.completions' AND t.revoked_at IS NULL AND t.expires_at>clock_timestamp()
  AND d.stop_requested_at IS NULL AND d.state IN ('sending','accepted')
  AND m.upstream_bot_id=c.runtime_bot_id AND cn.upstream_thread_id=c.runtime_thread_id`, digest).Scan(
		&value.ID, &value.OwnerID, &value.BotID, &value.RuntimeBotID, &value.ConversationID, &value.RuntimeConversationID,
		&value.SendID, &value.ModelTurnID, &value.RuntimeMessageID, &value.RuntimeExecutionID, &value.Scope, &value.ExpiresAt, &value.RevokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotResourceCapability{}, domain.NewError(domain.CodeUnauthenticated, "OpenMausBot resource authorization is unavailable")
	}
	if err != nil {
		return app.OpenMausBotResourceCapability{}, fmt.Errorf("read OpenMausBot resource capability: %w", err)
	}
	return value, nil
}

func (s *Store) RevokeOpenMausBotResourceCapabilityForSend(ctx context.Context, ownerID, botID, conversationID, sendID string) error {
	if !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) || !domain.ValidConversationID(conversationID) || !validOpenMausBotResourceSendID(sendID) {
		return domain.InvalidArgument("capability", "OpenMausBot resource authorization scope is invalid")
	}
	_, err := s.pool.Exec(ctx, `UPDATE openmausbot_resource_turn_capabilities c SET revoked_at=clock_timestamp()
FROM openmausbot_model_turns t WHERE c.model_turn_id=t.id AND c.owner_id=t.owner_id
  AND t.owner_id=$1 AND t.bot_id=$2 AND t.conversation_id=$3 AND t.send_id=$4 AND c.revoked_at IS NULL`, ownerID, botID, conversationID, sendID)
	if err != nil {
		return fmt.Errorf("revoke OpenMausBot resource capability: %w", err)
	}
	return nil
}

func validOpenMausBotResourceSendID(value string) bool {
	if len(value) != len("morde_")+64 || !strings.HasPrefix(value, "morde_") {
		return false
	}
	for _, char := range value[len("morde_"):] {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}
