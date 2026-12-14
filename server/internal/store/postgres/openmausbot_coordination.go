package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

func coordinationDenied() error {
	return domain.NewError(domain.CodeUnauthenticated, "OpenMausBot coordination is unavailable")
}

// Lock the selected participants after the existing owner, bot, conversation,
// delivery and root turn locks. A changed selection invalidates the entire send.
func coordinationTargets(ctx context.Context, tx pgx.Tx, root app.OpenMausBotModelCapability) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT b.upstream_bot_id,cardinality(d.delegated_bot_ids)
FROM openmausbot_message_deliveries d
JOIN openmausbot_conversation_mappings c USING(owner_id,bot_id,conversation_id)
JOIN openmausbot_bot_mappings b ON b.owner_id=d.owner_id AND b.bot_id=ANY(d.delegated_bot_ids)
WHERE d.owner_id=$1 AND d.bot_id=$2 AND d.conversation_id=$3 AND d.send_id=$4
 AND d.state IN ('sending','accepted') AND d.stop_requested_at IS NULL AND d.delegated_revoked_at IS NULL
 AND (d.runtime_message_id IS NULL OR d.runtime_message_id=$5)
 AND c.scope_key='' AND c.state='active' AND c.conversation_mark<>'archived' AND c.participant_bot_ids @> d.delegated_bot_ids
 AND b.state='active' AND b.scope_key='' AND b.bot_id<>d.bot_id
ORDER BY b.bot_id FOR SHARE OF b`, root.OwnerID, root.BotID, root.ConversationID, root.SendID, root.RuntimeMessageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var count int
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id, &count); err != nil || !domain.ValidBotProfileID(id) || id == root.RuntimeBotID {
			return nil, coordinationDenied()
		}
		ids = append(ids, id)
	}
	if rows.Err() != nil || count < 1 || count > 4 || len(ids) != count {
		return nil, coordinationDenied()
	}
	return ids, nil
}

func (s *Store) CoordinationTargets(ctx context.Context, root app.OpenMausBotModelCapability, digest []byte) ([]string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := checkOpenMausBotModelTurn(ctx, tx, root); err != nil {
		return nil, err
	}
	var matches bool
	if err := tx.QueryRow(ctx, `SELECT sha256(convert_to(content,'UTF8'))=$3 FROM openmausbot_message_deliveries
WHERE owner_id=$1 AND send_id=$2`, root.OwnerID, root.SendID, digest).Scan(&matches); err != nil || !matches {
		return nil, coordinationDenied()
	}
	return coordinationTargets(ctx, tx, root)
}

func (s *Store) CreateCoordinationTurn(ctx context.Context, root app.OpenMausBotModelCapability, e app.OpenMausBotCoordinationExecution, digest []byte) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := checkOpenMausBotModelTurn(ctx, tx, root); err != nil {
		return err
	}
	ids, err := coordinationTargets(ctx, tx, root)
	if err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `INSERT INTO openmausbot_coordination_turns
(owner_id,root_turn_id,bot_id,runtime_bot_id,runtime_thread_id,node_id,execution_id,kind,capability_digest,expires_at)
SELECT t.owner_id,t.id,b.bot_id,b.upstream_bot_id,$4,$5,$6,$7,$8,t.expires_at
FROM openmausbot_model_turns t
JOIN openmausbot_bot_mappings b ON b.owner_id=t.owner_id AND b.upstream_bot_id=$3 AND b.state='active' AND b.scope_key=''
WHERE t.owner_id=$1 AND t.id=$2 AND t.runtime_execution_id<>$6 AND (
 ($7='child' AND b.upstream_bot_id=ANY($9::text[]) AND b.bot_id<>t.bot_id) OR
 ($7='wake' AND b.bot_id=t.bot_id AND t.runtime_execution_id=$5 AND EXISTS (
   SELECT 1 FROM openmausbot_coordination_turns child WHERE child.root_turn_id=t.id AND child.kind='child'
    AND child.revoked_at IS NULL AND child.runtime_bot_id=ANY($9::text[]))))
ON CONFLICT DO NOTHING`, root.OwnerID, root.TurnID, e.BotID, e.ThreadID, e.NodeID, e.ExecutionID, e.Kind, digest, ids)
	if err != nil || result.RowsAffected() != 1 {
		return coordinationDenied()
	}
	return tx.Commit(ctx)
}

func (s *Store) ReadCoordinationTurn(ctx context.Context, digest []byte) (string, string, app.OpenMausBotCoordinationExecution, error) {
	var id, ownerID string
	var e app.OpenMausBotCoordinationExecution
	err := s.pool.QueryRow(ctx, `SELECT a.id::text,a.owner_id,encode(t.capability_digest,'hex'),t.runtime_execution_id,
root.upstream_bot_id,c.upstream_thread_id,t.runtime_message_id,t.send_id,
a.kind,a.node_id,a.runtime_bot_id,a.runtime_thread_id,a.execution_id
FROM openmausbot_coordination_turns a
JOIN openmausbot_model_turns t ON t.id=a.root_turn_id AND t.owner_id=a.owner_id
JOIN openmausbot_bot_mappings root ON root.bot_id=t.bot_id AND root.owner_id=t.owner_id AND root.scope_key='' AND root.state='active'
JOIN openmausbot_conversation_mappings c ON c.owner_id=t.owner_id AND c.bot_id=t.bot_id AND c.conversation_id=t.conversation_id
JOIN openmausbot_message_deliveries d ON d.owner_id=t.owner_id AND d.bot_id=t.bot_id AND d.conversation_id=t.conversation_id AND d.send_id=t.send_id
JOIN openmausbot_bot_mappings b ON b.owner_id=a.owner_id AND b.bot_id=a.bot_id AND b.upstream_bot_id=a.runtime_bot_id
WHERE a.capability_digest=$1 AND a.revoked_at IS NULL AND a.expires_at>clock_timestamp()
 AND b.state='active' AND b.scope_key='' AND c.scope_key='' AND c.state='active' AND c.conversation_mark<>'archived' AND c.participant_bot_ids @> d.delegated_bot_ids
 AND d.state IN ('sending','accepted') AND d.stop_requested_at IS NULL AND d.delegated_revoked_at IS NULL AND cardinality(d.delegated_bot_ids) BETWEEN 1 AND 4
 AND (d.runtime_message_id IS NULL OR d.runtime_message_id=t.runtime_message_id)
 AND (a.kind='wake' OR b.bot_id=ANY(d.delegated_bot_ids))
 AND cardinality(d.delegated_bot_ids)=(SELECT count(*) FROM openmausbot_bot_mappings p
   WHERE p.owner_id=a.owner_id AND p.state='active' AND p.scope_key='' AND p.bot_id=ANY(d.delegated_bot_ids))`, digest).
		Scan(&id, &ownerID, &e.RootDigest, &e.RootID, &e.RootBotID, &e.RootThreadID, &e.RootMessageID, &e.SendID,
			&e.Kind, &e.NodeID, &e.BotID, &e.ThreadID, &e.ExecutionID)
	if err != nil {
		return "", "", e, coordinationDenied()
	}
	return id, ownerID, e, nil
}

func checkCoordinationTurn(ctx context.Context, tx pgx.Tx, root app.OpenMausBotModelCapability, id string) error {
	ids, err := coordinationTargets(ctx, tx, root)
	if err != nil {
		return err
	}
	var valid bool
	err = tx.QueryRow(ctx, `SELECT revoked_at IS NULL AND expires_at>clock_timestamp() AND
 ((kind='wake' AND runtime_bot_id=$4 AND bot_id=$5) OR (kind='child' AND runtime_bot_id=ANY($6::text[])))
FROM openmausbot_coordination_turns WHERE id=$1 AND owner_id=$2 AND root_turn_id=$3 FOR SHARE`,
		id, root.OwnerID, root.TurnID, root.RuntimeBotID, root.BotID, ids).Scan(&valid)
	if err != nil || !valid {
		return coordinationDenied()
	}
	return nil
}
