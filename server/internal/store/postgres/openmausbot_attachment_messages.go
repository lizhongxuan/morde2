package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

// ReadOpenMausBotResourceMessage locks the active turn and immutable delivery
// together for this lookup. Operation admission independently locks them again.
func (s *Store) ReadOpenMausBotResourceMessage(ctx context.Context, capability app.OpenMausBotResourceCapability) (string, error) {
	var content string
	err := s.pool.QueryRow(ctx, `SELECT d.content FROM openmausbot_resource_turn_capabilities c
        JOIN openmausbot_model_turns t ON t.id=c.model_turn_id AND t.owner_id=c.owner_id
        `+openMausBotResourcePersonalTurnJoins+`
        JOIN openmausbot_message_deliveries d ON d.owner_id=t.owner_id AND d.bot_id=t.bot_id AND d.conversation_id=t.conversation_id AND d.send_id=t.send_id
        WHERE c.id=$1::uuid AND c.owner_id=$2 AND t.bot_id=$3 AND t.conversation_id=$4 AND t.send_id=$5
        AND c.scope='resource.operation' AND t.scope='chat.completions'
        AND m.upstream_bot_id=c.runtime_bot_id AND cn.upstream_thread_id=c.runtime_thread_id
        AND c.revoked_at IS NULL AND c.expires_at>clock_timestamp() AND t.revoked_at IS NULL AND t.expires_at>clock_timestamp()
        AND d.stop_requested_at IS NULL AND d.state IN ('sending','accepted') FOR SHARE OF c,t,d`,
		capability.ID, capability.OwnerID, capability.BotID, capability.ConversationID, capability.SendID).Scan(&content)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", domain.NewError(domain.CodeForbidden, "resource message not authorized")
	}
	if err != nil {
		return "", fmt.Errorf("read resource message: %w", err)
	}
	return content, nil
}
