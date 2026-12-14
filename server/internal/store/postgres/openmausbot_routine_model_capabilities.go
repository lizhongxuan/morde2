package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

var _ app.OpenMausBotRoutineModelCapabilityStore = (*Store)(nil)

func (s *Store) CreateOpenMausBotRoutineModelCapability(ctx context.Context, value app.OpenMausBotRoutineModelCapability,
	digest []byte) (app.OpenMausBotRoutineModelCapability, error) {
	if len(digest) != 32 || value.Scope != app.OpenMausBotRoutineModelCapabilityScope || value.RuntimeExecutionID != "" ||
		!domain.ValidUserID(value.OwnerID) || !domain.ValidBotProfileID(value.BotID) || !domain.ValidBotProfileID(value.RuntimeBotID) ||
		!validRoutineCapabilityID(value.RoutineID) || !validRoutineCapabilityID(value.RoutineRunID) || !validOpenMausBotThreadID(value.RuntimeConversationID) {
		return app.OpenMausBotRoutineModelCapability{}, domain.InvalidArgument("capability", "openmausbot routine model authorization is invalid")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotRoutineModelCapability{}, fmt.Errorf("begin OpenMausBot routine model authorization: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockOpenMausBotRoutineModelTarget(ctx, tx, value); err != nil {
		return app.OpenMausBotRoutineModelCapability{}, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO openmausbot_routine_model_turns
(owner_id,bot_id,scope_key,runtime_bot_id,routine_id,routine_run_id,runtime_conversation_id,capability_digest,scope,expires_at)
VALUES ($1,$2,'',$3,$4,$5,$6,$7,$8,clock_timestamp()+interval '30 minutes')
RETURNING id::text,expires_at`, value.OwnerID, value.BotID, value.RuntimeBotID, value.RoutineID, value.RoutineRunID,
		value.RuntimeConversationID, digest, value.Scope).Scan(&value.TurnID, &value.ExpiresAt)
	if err != nil {
		return app.OpenMausBotRoutineModelCapability{}, fmt.Errorf("create OpenMausBot routine model authorization: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotRoutineModelCapability{}, fmt.Errorf("commit OpenMausBot routine model authorization: %w", err)
	}
	return value, nil
}

func (s *Store) GetOpenMausBotRoutineModelCapability(ctx context.Context, digest []byte) (app.OpenMausBotRoutineModelCapability, error) {
	if len(digest) != 32 {
		return app.OpenMausBotRoutineModelCapability{}, domain.NewError(domain.CodeUnauthenticated, "openmausbot routine model authorization is unavailable")
	}
	var value app.OpenMausBotRoutineModelCapability
	err := s.pool.QueryRow(ctx, `SELECT t.id::text,t.owner_id,t.bot_id,t.runtime_bot_id,t.routine_id,t.routine_run_id,
t.runtime_conversation_id,COALESCE(t.runtime_execution_id,''),t.scope,t.expires_at
FROM openmausbot_routine_model_turns t
JOIN users u ON u.id=t.owner_id AND u.status='approved'
JOIN openmausbot_bot_mappings b ON b.bot_id=t.bot_id AND b.owner_id=t.owner_id AND b.scope_key=''
  AND b.upstream_bot_id=t.runtime_bot_id AND b.state='active'
WHERE t.capability_digest=$1 AND t.revoked_at IS NULL AND t.expires_at>clock_timestamp()`, digest).Scan(
		&value.TurnID, &value.OwnerID, &value.BotID, &value.RuntimeBotID, &value.RoutineID, &value.RoutineRunID,
		&value.RuntimeConversationID, &value.RuntimeExecutionID, &value.Scope, &value.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotRoutineModelCapability{}, domain.NewError(domain.CodeUnauthenticated, "openmausbot routine model authorization is unavailable")
	}
	if err != nil {
		return app.OpenMausBotRoutineModelCapability{}, fmt.Errorf("read OpenMausBot routine model authorization: %w", err)
	}
	return value, nil
}

func (s *Store) BindOpenMausBotRoutineModelExecution(ctx context.Context, value app.OpenMausBotRoutineModelCapability,
	runtimeExecutionID string) (app.OpenMausBotRoutineModelCapability, error) {
	if !validOpenMausBotThreadID(runtimeExecutionID) || !domain.ValidServiceInstanceID(value.TurnID) ||
		value.Scope != app.OpenMausBotRoutineModelCapabilityScope {
		return app.OpenMausBotRoutineModelCapability{}, domain.InvalidArgument("capability", "openmausbot routine model execution is invalid")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotRoutineModelCapability{}, fmt.Errorf("begin OpenMausBot routine execution binding: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockOpenMausBotRoutineModelTarget(ctx, tx, value); err != nil {
		return app.OpenMausBotRoutineModelCapability{}, err
	}
	err = tx.QueryRow(ctx, `UPDATE openmausbot_routine_model_turns SET runtime_execution_id=$9
WHERE id=$1::uuid AND owner_id=$2 AND bot_id=$3 AND runtime_bot_id=$4 AND routine_id=$5 AND routine_run_id=$6
  AND runtime_conversation_id=$7 AND scope=$8 AND revoked_at IS NULL AND expires_at>clock_timestamp()
  AND (runtime_execution_id IS NULL OR runtime_execution_id=$9)
RETURNING runtime_execution_id`, value.TurnID, value.OwnerID, value.BotID, value.RuntimeBotID, value.RoutineID,
		value.RoutineRunID, value.RuntimeConversationID, value.Scope, runtimeExecutionID).Scan(&value.RuntimeExecutionID)
	if err != nil {
		return app.OpenMausBotRoutineModelCapability{}, domain.NewError(domain.CodeUnauthenticated, "openmausbot routine model execution is unavailable")
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotRoutineModelCapability{}, fmt.Errorf("commit OpenMausBot routine execution binding: %w", err)
	}
	return value, nil
}

func (s *Store) RevokeOpenMausBotRoutineModelCapability(ctx context.Context, digest []byte) error {
	if len(digest) != 32 {
		return domain.InvalidArgument("capability", "openmausbot routine model authorization is invalid")
	}
	if _, err := s.pool.Exec(ctx, `UPDATE openmausbot_routine_model_turns
SET revoked_at=COALESCE(revoked_at,clock_timestamp()) WHERE capability_digest=$1`, digest); err != nil {
		return fmt.Errorf("revoke OpenMausBot routine model authorization: %w", err)
	}
	return nil
}

func lockOpenMausBotRoutineModelTarget(ctx context.Context, tx pgx.Tx, value app.OpenMausBotRoutineModelCapability) error {
	unavailable := func() error {
		return domain.NewError(domain.CodeUnauthenticated, "openmausbot routine model authorization is unavailable")
	}
	var userStatus string
	if err := tx.QueryRow(ctx, `SELECT status FROM users WHERE id=$1 FOR SHARE`, value.OwnerID).Scan(&userStatus); err != nil || userStatus != "approved" {
		return unavailable()
	}
	var botState, runtimeBotID, scopeKey string
	if err := tx.QueryRow(ctx, `SELECT state,upstream_bot_id,scope_key FROM openmausbot_bot_mappings
WHERE owner_id=$1 AND bot_id=$2 FOR SHARE`, value.OwnerID, value.BotID).Scan(&botState, &runtimeBotID, &scopeKey); err != nil ||
		botState != "active" || scopeKey != "" || runtimeBotID != value.RuntimeBotID {
		return unavailable()
	}
	return nil
}

func validRoutineCapabilityID(value string) bool {
	if len(value) < 1 || len(value) > 128 {
		return false
	}
	for i := range value {
		char := value[i]
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') &&
			(char < '0' || char > '9') && char != '_' && char != '-' {
			return false
		}
	}
	return true
}

func checkOpenMausBotRoutineModelTurn(ctx context.Context, tx pgx.Tx, value app.OpenMausBotRoutineModelCapability) error {
	if err := lockOpenMausBotRoutineModelTarget(ctx, tx, value); err != nil {
		return err
	}
	var valid bool
	err := tx.QueryRow(ctx, `SELECT revoked_at IS NULL AND expires_at>clock_timestamp() AND scope=$8
  AND runtime_execution_id=$9
FROM openmausbot_routine_model_turns
WHERE id=$1::uuid AND owner_id=$2 AND bot_id=$3 AND runtime_bot_id=$4 AND routine_id=$5 AND routine_run_id=$6
  AND runtime_conversation_id=$7 FOR SHARE`, value.TurnID, value.OwnerID, value.BotID, value.RuntimeBotID,
		value.RoutineID, value.RoutineRunID, value.RuntimeConversationID, value.Scope, value.RuntimeExecutionID).Scan(&valid)
	if err != nil || !valid {
		return domain.NewError(domain.CodeUnauthenticated, "openmausbot routine model authorization is unavailable")
	}
	return nil
}
