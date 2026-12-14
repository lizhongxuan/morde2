package postgres

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/audit"
	"morde/server/internal/domain/identity"
	"morde/server/internal/domain/project"
	"morde/server/internal/store/postgres/sqlcgen"
)

func deniedProjectCall() error {
	return domain.NewError(domain.CodeForbidden, "project call is not authorized")
}

// Only a separate project supervisor can provision the writer and thread.
// This lookup never touches personal Bot mappings or an account model catalog.
func resolveProjectThread(ctx context.Context, tx pgx.Tx, p identity.Principal, projectID, botID, conversationID string, exclusive bool) (app.OpenMausBotProjectThread, error) {
	var empty app.OpenMausBotProjectThread
	if (p.Kind != identity.KindSession && p.Kind != identity.KindClient) || p.Role != identity.RoleUser || !domain.ValidTokenID(p.TokenID) ||
		!domain.ValidBotProfileID(botID) || !domain.ValidConversationID(conversationID) {
		return empty, deniedProjectCall()
	}
	if _, _, err := lockProjectForActorInTx(ctx, tx, p.UserID, projectID, project.RoleMember, exclusive); err != nil {
		return empty, err
	}
	value := app.OpenMausBotProjectThread{ProjectID: projectID, ActorID: p.UserID, ActorKind: p.Kind, BotID: botID, ConversationID: conversationID}
	err := tx.QueryRow(ctx, `SELECT s.space_id::text,m.epoch::text,w.instance_id::text,w.generation,
        t.upstream_bot_id,t.upstream_thread_id,t.model_id
        FROM openmausbot_project_spaces s
        JOIN openmausbot_project_memberships m ON m.project_id=s.project_id AND m.actor_id=$2
        JOIN openmausbot_project_writers w ON w.space_id=s.space_id AND w.retired_at IS NULL
        JOIN openmausbot_project_threads t ON t.space_id=s.space_id AND t.retired_at IS NULL
        WHERE s.project_id=$1 AND t.bot_id=$3 AND t.conversation_id=$4
          AND w.expires_at>clock_timestamp() AND isfinite(w.expires_at)
          AND NOT EXISTS (SELECT 1 FROM openmausbot_project_writers newer WHERE newer.space_id=s.space_id AND newer.generation>w.generation)
        FOR SHARE OF s,m,w,t`, projectID, p.UserID, botID, conversationID).Scan(
		&value.SpaceID, &value.MemberEpoch, &value.InstanceID, &value.Generation, &value.RuntimeBotID, &value.RuntimeThreadID, &value.ModelID)
	if errors.Is(err, pgx.ErrNoRows) {
		return empty, projectNotFound()
	}
	if err != nil {
		return empty, fmt.Errorf("resolve project writer and thread: %w", err)
	}
	if !domain.ValidServiceInstanceID(value.InstanceID) || !domain.ValidServiceInstanceID(value.MemberEpoch) ||
		!domain.ValidServiceInstanceID(value.SpaceID) || !domain.ValidBotProfileID(value.RuntimeBotID) ||
		!validOpenMausBotThreadID(value.RuntimeThreadID) || !domain.ValidModelConnectionID(value.ModelID) {
		return empty, deniedProjectCall()
	}
	return value, nil
}

func (s *Store) ResolveOpenMausBotProjectThread(ctx context.Context, p identity.Principal, projectID, botID, conversationID string) (app.OpenMausBotProjectThread, error) {
	var t app.OpenMausBotProjectThread
	err := s.WithTx(ctx, func(tx pgx.Tx) error {
		var err error
		t, err = resolveProjectThread(ctx, tx, p, projectID, botID, conversationID, false)
		return err
	})
	if err != nil {
		return app.OpenMausBotProjectThread{}, err
	}
	return t, nil
}

func checkProjectThread(ctx context.Context, tx pgx.Tx, p identity.Principal, t app.OpenMausBotProjectThread, exclusive bool) error {
	if p.UserID != t.ActorID || p.Kind != t.ActorKind {
		return deniedProjectCall()
	}
	got, err := resolveProjectThread(ctx, tx, p, t.ProjectID, t.BotID, t.ConversationID, exclusive)
	if err != nil {
		return err
	}
	if got != t {
		return deniedProjectCall()
	}
	return nil
}

// No prompts, idempotency keys, digests, membership epochs or upstream IDs
// may reach the general audit stream. Roll back accounting if auditing fails.
func auditProjectCall(ctx context.Context, tx pgx.Tx, call app.OpenMausBotProjectCall, status string) error {
	t := call.Thread
	params, err := auditParams(audit.Entry{
		ActorID: t.ActorID, ActorKind: audit.ActorKind(t.ActorKind), Action: "openmausbot.project.model", Target: call.CallID,
		Detail: map[string]any{"project_id": t.ProjectID, "space_id": t.SpaceID, "bot_id": t.BotID, "conversation_id": t.ConversationID,
			"generation": t.Generation, "budget_version": call.BudgetVersion, "status": status},
	})
	if err != nil {
		return err
	}
	if _, err := sqlcgen.New(tx).CreateAuditLog(ctx, params); err != nil {
		return fmt.Errorf("audit project call: %w", err)
	}
	return nil
}

func (s *Store) ReserveOpenMausBotProjectCall(ctx context.Context, p identity.Principal, t app.OpenMausBotProjectThread, key string, bodyDigest []byte, rate project.RateSnapshot, usage project.Usage) (app.OpenMausBotProjectCall, bool, error) {
	var empty app.OpenMausBotProjectCall
	amount, err := rate.EstimateTokenCost(usage)
	if err != nil || amount < 1 || !validProjectTokenReservation(usage) || !validProjectIdempotencyKey(key) || len(bodyDigest) != 32 || rate.ModelID != t.ModelID {
		return empty, false, domain.InvalidArgument("call", "invalid project call")
	}
	digest, err := projectRequestDigest(struct {
		Thread app.OpenMausBotProjectThread
		Usage  project.Usage
		Body   []byte
	}{t, usage, bodyDigest})
	if err != nil {
		return empty, false, err
	}
	result := app.OpenMausBotProjectCall{Thread: t}
	replay := false
	err = s.WithTx(ctx, func(tx pgx.Tx) error {
		// Serialize with SetProjectBudget and all actors' admission checks.
		if err := checkProjectThread(ctx, tx, p, t, true); err != nil {
			return err
		}
		var prior []byte
		err := tx.QueryRow(ctx, `SELECT request_digest,call_id,budget_version FROM openmausbot_project_calls
            WHERE space_id=$1 AND actor_id=$2 AND request_key=$3 FOR UPDATE`, t.SpaceID, t.ActorID, key).
			Scan(&prior, &result.CallID, &result.BudgetVersion)
		if err == nil {
			if !bytes.Equal(prior, digest) {
				return domain.NewError(domain.CodeIdempotencyConflict, "project request key was already used")
			}
			replay = true
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("check project call key: %w", err)
		}
		budget, configured, err := loadCurrentProjectBudgetInTx(ctx, tx, t.ProjectID)
		if err != nil {
			return err
		}
		if !configured {
			return domain.NewError(domain.CodeQuotaExceeded, "project budget not configured")
		}
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return err
		}
		result.CallID = "ombp_" + hex.EncodeToString(id[:])
		result.BudgetVersion = budget.Version
		// Reuse only the project ledger half. ReserveProjectModelCall also
		// charges an individual token account and is deliberately inapplicable.
		if err := reserveProjectBudgetLedgerInTx(ctx, tx, app.ProjectModelReservation{
			ProjectID: t.ProjectID, ActorID: t.ActorID, Source: app.ModelCallChat, CallID: result.CallID,
			ModelID: t.ModelID, Rate: rate, Usage: usage, ReservedMicros: amount, RequestDigest: digest,
			AccountCall: app.ModelCallReservation{Principal: p},
		}); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO openmausbot_project_calls
            (space_id,project_id,bot_id,conversation_id,actor_id,actor_kind,member_epoch,generation,request_key,request_digest,call_id,budget_version)
            SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12
            WHERE EXISTS(SELECT 1 FROM openmausbot_project_writers WHERE space_id=$1 AND generation=$8
              AND retired_at IS NULL AND expires_at>clock_timestamp())`,
			t.SpaceID, t.ProjectID, t.BotID, t.ConversationID, t.ActorID, string(t.ActorKind), t.MemberEpoch, t.Generation, key, digest, result.CallID, result.BudgetVersion)
		if err != nil {
			return fmt.Errorf("reserve project authorization: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return deniedProjectCall()
		}
		return auditProjectCall(ctx, tx, result, "reserved")
	})
	if err != nil {
		return empty, false, err
	}
	return result, replay, nil
}
