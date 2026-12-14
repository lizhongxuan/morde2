package postgres

import (
	"context"
	"fmt"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

func (s *Store) PatchOpenMausBotPreferences(ctx context.Context, ownerID string, cmd app.PatchOpenMausBotPreferencesCommand) (app.OpenMausBotConversation, error) {
	// Lock participants in stable order through the mapping update, so revocation
	// cannot race the authorization check. Partial updates preserve unrelated fields.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotConversation{}, fmt.Errorf("begin conversation preferences: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	ids := append([]string{cmd.BotID}, cmd.ParticipantBotIDs...)
	var authorized int
	err = tx.QueryRow(ctx, `SELECT count(*) FROM (SELECT bot_id FROM openmausbot_bot_mappings
        WHERE owner_id=$1 AND bot_id=ANY($2::text[]) AND scope_key='' AND state='active' ORDER BY bot_id FOR SHARE) b`, ownerID, ids).Scan(&authorized)
	if err != nil {
		return app.OpenMausBotConversation{}, fmt.Errorf("check conversation participants: %w", err)
	}
	if authorized != len(ids) {
		return app.OpenMausBotConversation{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	tag, err := tx.Exec(ctx, `UPDATE openmausbot_conversation_mappings SET conversation_mark=coalesce($4,conversation_mark),
        participant_bot_ids=coalesce($5,participant_bot_ids)
        WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND scope_key='' AND state='active'`, ownerID, cmd.BotID, cmd.ConversationID, cmd.Mark, cmd.ParticipantBotIDs)
	if err != nil {
		return app.OpenMausBotConversation{}, fmt.Errorf("save conversation preferences: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return app.OpenMausBotConversation{}, domain.NewError(domain.CodeNotFound, "conversation not found")
	}
	value, found, err := getOpenMausBotConversationTx(ctx, tx, ownerID, cmd.BotID, cmd.ConversationID)
	if err != nil {
		return app.OpenMausBotConversation{}, err
	}
	if !found {
		return app.OpenMausBotConversation{}, domain.NewError(domain.CodeConflict, "conversation changed")
	}
	// Persist revocation in the same transaction as the roster change. Keep the
	// original IDs for idempotency, even if the user restores the previous roster.
	if cmd.ParticipantBotIDs != nil || value.Mark == app.OpenMausBotConversationArchived {
		if _, err := tx.Exec(ctx, `UPDATE openmausbot_message_deliveries SET delegated_revoked_at=clock_timestamp()
            WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3
              AND cardinality(delegated_bot_ids)>0 AND delegated_revoked_at IS NULL
              AND ($4 OR NOT (coalesce($5::text[], '{}') @> delegated_bot_ids))`,
			ownerID, cmd.BotID, cmd.ConversationID, value.Mark == app.OpenMausBotConversationArchived, value.ParticipantBotIDs); err != nil {
			return app.OpenMausBotConversation{}, fmt.Errorf("revoke removed conversation delegates: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotConversation{}, fmt.Errorf("commit conversation preferences: %w", err)
	}
	return value, nil
}
