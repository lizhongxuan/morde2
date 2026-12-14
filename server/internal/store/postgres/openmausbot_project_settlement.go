package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
	"morde/server/internal/domain/project"
)

type projectCallLedger struct {
	status     string
	rate       project.RateSnapshot
	held       project.Usage
	heldMicros int64
	actual     project.Usage
}

// Match the original authorization and ledger as a pair. No lookup by raw
// provider call ID, current project owner or current member is sufficient.
func lockProjectCallLedger(ctx context.Context, tx pgx.Tx, call app.OpenMausBotProjectCall) (projectCallLedger, error) {
	t := call.Thread
	var result projectCallLedger
	if !domain.ValidServiceInstanceID(t.SpaceID) || !domain.ValidServiceInstanceID(t.MemberEpoch) ||
		!domain.ValidServiceInstanceID(t.InstanceID) || !validProjectIdempotencyKey(call.CallID) {
		return result, deniedProjectCall()
	}
	err := tx.QueryRow(ctx, `SELECT l.status,l.model_id,l.rate_provider,l.rate_model,l.rate_version,l.currency,
        l.input_micros_per_million,l.output_micros_per_million,l.reserved_input_tokens,l.reserved_output_tokens,l.reserved_micros,
        coalesce(l.actual_input_tokens,0),coalesce(l.actual_output_tokens,0)
        FROM openmausbot_project_calls c
        JOIN project_budget_ledger l ON l.project_id=c.project_id AND l.call_id=c.call_id AND l.source=c.source
          AND l.actor_id=c.actor_id AND l.request_digest=c.request_digest AND l.task_id IS NULL
        JOIN openmausbot_project_writers w ON w.space_id=c.space_id AND w.generation=c.generation
        JOIN openmausbot_project_threads t ON t.space_id=c.space_id AND t.bot_id=c.bot_id AND t.conversation_id=c.conversation_id
        JOIN project_budgets b ON b.project_id=c.project_id AND b.version=c.budget_version AND b.currency=l.currency
        WHERE c.project_id=$1 AND c.call_id=$2 AND c.space_id=$3 AND c.bot_id=$4 AND c.conversation_id=$5
          AND c.actor_id=$6 AND c.actor_kind=$7 AND c.member_epoch=$8 AND c.generation=$9 AND w.instance_id=$10
          AND c.budget_version=$11 AND l.model_id=$12 AND t.upstream_bot_id=$13 AND t.upstream_thread_id=$14
        FOR UPDATE OF l`,
		t.ProjectID, call.CallID, t.SpaceID, t.BotID, t.ConversationID, t.ActorID, string(t.ActorKind), t.MemberEpoch, t.Generation, t.InstanceID,
		call.BudgetVersion, t.ModelID, t.RuntimeBotID, t.RuntimeThreadID).Scan(&result.status, &result.rate.ModelID, &result.rate.Provider,
		&result.rate.Model, &result.rate.Version, &result.rate.Currency, &result.rate.InputMicrosPerMillion, &result.rate.OutputMicrosPerMillion,
		&result.held.InputTokens, &result.held.OutputTokens, &result.heldMicros, &result.actual.InputTokens, &result.actual.OutputTokens)
	if errors.Is(err, pgx.ErrNoRows) {
		return result, deniedProjectCall()
	}
	if err != nil {
		return result, fmt.Errorf("lock project call ledger: %w", err)
	}
	if cost, err := result.rate.EstimateTokenCost(result.held); err != nil || cost != result.heldMicros {
		return result, domain.NewError(domain.CodeInvalidState, "project reservation rate mismatch")
	}
	return result, nil
}

func (s *Store) CheckOpenMausBotProjectCall(ctx context.Context, p identity.Principal, call app.OpenMausBotProjectCall) error {
	return s.WithTx(ctx, func(tx pgx.Tx) error {
		if err := checkProjectThread(ctx, tx, p, call.Thread, false); err != nil {
			return err
		}
		row, err := lockProjectCallLedger(ctx, tx, call)
		if err != nil {
			return err
		}
		if row.status != "reserved" {
			return deniedProjectCall()
		}
		// A blocked lock must not extend an expired lease.
		var current bool
		if err := tx.QueryRow(ctx, `SELECT expires_at>clock_timestamp() AND retired_at IS NULL FROM openmausbot_project_writers
            WHERE space_id=$1 AND generation=$2`, call.Thread.SpaceID, call.Thread.Generation).Scan(&current); err != nil {
			return err
		}
		if !current {
			return deniedProjectCall()
		}
		return nil
	})
}

// Reconciliation is intentionally independent from live member access: a
// revoked speaker never regains access, but incurred cost still has an owner.
func (s *Store) SettleOpenMausBotProjectCall(ctx context.Context, call app.OpenMausBotProjectCall, usage *project.Usage) error {
	var uncertain error
	err := s.WithTx(ctx, func(tx pgx.Tx) error {
		if err := lockProjectByIDInTx(ctx, tx, call.Thread.ProjectID); err != nil {
			return err
		}
		row, err := lockProjectCallLedger(ctx, tx, call)
		if err != nil {
			return err
		}
		if row.status == "settled" && usage != nil && row.actual == *usage {
			return nil
		}
		if row.status != "reserved" && row.status != "unknown" {
			return domain.NewError(domain.CodeConflict, "project receipt already settled")
		}
		status := "unknown"
		var input, output, cost *int64
		if usage != nil {
			actual, err := row.rate.EstimateTokenCost(*usage)
			if err == nil && validProjectSettlementUsage(*usage) && usage.InputTokens <= row.held.InputTokens &&
				usage.OutputTokens <= row.held.OutputTokens && actual <= row.heldMicros {
				input, output, cost = &usage.InputTokens, &usage.OutputTokens, &actual
				status = "settled"
			} else {
				uncertain = domain.NewError(domain.CodeInvalidState, "project usage exceeds or invalidates reservation")
			}
		}
		if row.status == status {
			return nil
		}
		_, err = tx.Exec(ctx, `UPDATE project_budget_ledger SET status=$3,actual_input_tokens=$4,actual_output_tokens=$5,
            actual_micros=$6,settled_at=clock_timestamp() WHERE project_id=$1 AND source='chat' AND call_id=$2`,
			call.Thread.ProjectID, call.CallID, status, input, output, cost)
		if err != nil {
			return fmt.Errorf("settle project call: %w", err)
		}
		return auditProjectCall(ctx, tx, call, status)
	})
	if err != nil {
		return err
	}
	return uncertain
}
