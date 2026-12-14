package postgres

import (
	"bytes"
	"context"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

func (s *Store) RenewOpenMausBotModelTurn(ctx context.Context, value app.OpenMausBotModelCapability, previous, next []byte) (time.Time, error) {
	denied := domain.NewError(domain.CodeUnauthenticated, "OpenMausBot model renewal is unavailable")
	if len(previous) != 32 || len(next) != 32 || bytes.Equal(previous, next) || value.RuntimeMessageID == "" || value.RuntimeExecutionID == "" {
		return time.Time{}, denied
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockModelLedgerOwner(ctx, tx, value.OwnerID); err != nil {
		return time.Time{}, err
	}
	// Require a prior charge for this root and its still-available personal
	// or platform connection. A child, routine or unbound send cannot renew it.
	var personal bool
	var modelID, providerModel, state string
	if err := tx.QueryRow(ctx, `SELECT personal_model,model_id,provider_model,state FROM model_call_ledger
WHERE owner_id=$1 AND source='openmausbot' AND openmausbot_turn_id=$2 AND openmausbot_coordination_turn_id IS NULL
ORDER BY created_at DESC,call_id DESC LIMIT 1`, value.OwnerID, value.TurnID).Scan(&personal, &modelID, &providerModel, &state); err != nil || state != "settled" {
		return time.Time{}, denied
	}
	if !personal {
		limit, _, err := lockPlatformModelBudget(ctx, tx, value.OwnerID)
		if err != nil {
			return time.Time{}, err
		}
		var available bool
		if err := tx.QueryRow(ctx, `SELECT NOT coalesce(bool_or(state='unknown'),false) AND
COALESCE(sum(CASE WHEN state='settled' THEN input_tokens+output_tokens WHEN state='rejected' THEN 0 ELSE reserved_tokens END),0)<$2
FROM model_call_ledger WHERE owner_id=$1 AND NOT personal_model`, value.OwnerID, limit).Scan(&available); err != nil || !available {
			return time.Time{}, denied
		}
	}
	if err := checkOpenMausBotModelTurn(ctx, tx, value); err != nil {
		return time.Time{}, err
	}
	var valid bool
	if err := tx.QueryRow(ctx, `SELECT checked_at IS NOT NULL AND capability_text AND model_name=$3 AND
((owner_id IS NULL AND NOT $4) OR (owner_id=$2 AND $4))
FROM model_connections WHERE id=$1 FOR SHARE`, modelID, value.OwnerID, providerModel, personal).Scan(&valid); err != nil || !valid {
		return time.Time{}, denied
	}
	var expiry time.Time
	err = tx.QueryRow(ctx, `UPDATE openmausbot_model_turns t
SET capability_digest=$5,renewal_generation=renewal_generation+1,expires_at=clock_timestamp()+interval '30 minutes'
FROM openmausbot_message_deliveries d
JOIN openmausbot_conversation_mappings c USING(owner_id,bot_id,conversation_id)
WHERE t.id=$1 AND t.owner_id=$2 AND t.renewal_generation=$3 AND t.capability_digest=$4
 AND t.revoked_at IS NULL AND t.expires_at>clock_timestamp() AND t.expires_at<=clock_timestamp()+interval '10 minutes'
 AND t.owner_id=d.owner_id AND t.bot_id=d.bot_id AND t.conversation_id=d.conversation_id AND t.send_id=d.send_id
 AND d.stop_requested_at IS NULL AND d.state='accepted' AND d.runtime_message_id=t.runtime_message_id
 AND cardinality(d.delegated_bot_ids)=0 AND d.delegated_revoked_at IS NULL
 AND c.scope_key='' AND c.state='active' AND c.conversation_mark<>'archived'
RETURNING t.expires_at`, value.TurnID, value.OwnerID, value.RenewalGeneration, previous, next).Scan(&expiry)
	if err != nil {
		return time.Time{}, denied
	}
	return expiry, tx.Commit(ctx)
}
