package postgres

import (
	"bytes"
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

func (s *Store) RecoverOpenMausBotModelResponse(ctx context.Context, r app.ModelCallReservation) ([]byte, error) {
	if r.ProjectID != "" || (r.Source != app.ModelCallOpenMausBot && r.Source != app.ModelCallOpenMausBotRoutine) ||
		(r.Source == app.ModelCallOpenMausBot) != (r.OpenMausBot != nil) ||
		(r.Source == app.ModelCallOpenMausBotRoutine) != (r.OpenMausBotRoutineCapability != nil) {
		return nil, domain.NewError(domain.CodeUnauthenticated, "invalid model recovery identity")
	}
	var root, routine string
	if r.OpenMausBot != nil {
		root = r.OpenMausBot.TurnID
	}
	if r.OpenMausBotRoutineCapability != nil {
		routine = r.OpenMausBotRoutineCapability.TurnID
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var state, modelID, provider, storedRoot, storedRoutine, storedChild string
	var digest, sealed []byte
	var personal bool
	err = tx.QueryRow(ctx, `SELECT state,model_id,provider_model,personal_model,request_digest,
COALESCE(openmausbot_turn_id::text,''),COALESCE(openmausbot_routine_turn_id::text,''),
COALESCE(openmausbot_coordination_turn_id::text,''),openmausbot_response_ciphertext
FROM model_call_ledger WHERE owner_id=$1 AND source=$2 AND call_id=$3`, r.OwnerID, string(r.Source), r.CallID).
		Scan(&state, &modelID, &provider, &personal, &digest, &storedRoot, &storedRoutine, &storedChild, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(digest, r.RequestDigest) || modelID != r.ModelID || provider != r.ProviderModel ||
		personal != r.PersonalModel || root != storedRoot || routine != storedRoutine || r.CoordinationTurnID != storedChild {
		return nil, domain.NewError(domain.CodeIdempotencyConflict, "model call identity changed")
	}
	if state != "settled" || len(sealed) == 0 {
		return nil, domain.NewError(domain.CodeConflict, "model request was already dispatched and has no recoverable result")
	}
	if err := checkModelCaller(ctx, tx, r); err != nil {
		return nil, err
	}
	return sealed, nil
}
