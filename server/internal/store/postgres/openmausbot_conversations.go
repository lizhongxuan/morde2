package postgres

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

func (s *Store) ReserveOpenMausBotConversation(ctx context.Context, ownerID, botID, conversationID, requestKey string, requestHash []byte,
	title string) (app.OpenMausBotConversation, bool, error) {
	if !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) || !domain.ValidConversationID(conversationID) ||
		requestKey == "" || len(requestHash) != 32 {
		return app.OpenMausBotConversation{}, false, domain.InvalidArgument("conversation", "OpenMausBot conversation reservation is invalid")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotConversation{}, false, fmt.Errorf("begin OpenMausBot conversation reservation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var locked bool
	if err := tx.QueryRow(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0)) IS NULL`,
		openMausBotAdvisoryKey(ownerID, botID, requestKey)).Scan(&locked); err != nil {
		return app.OpenMausBotConversation{}, false, fmt.Errorf("lock OpenMausBot conversation request: %w", err)
	}
	var existingID string
	err = tx.QueryRow(ctx, `SELECT conversation_id FROM openmausbot_conversation_mappings
WHERE owner_id=$1 AND bot_id=$2 AND create_request_key=$3`, ownerID, botID, requestKey).Scan(&existingID)
	if err == nil {
		value, found, err := getOpenMausBotConversationTx(ctx, tx, ownerID, botID, existingID)
		if err != nil {
			return app.OpenMausBotConversation{}, false, err
		}
		if !found {
			return app.OpenMausBotConversation{}, false, errors.New("OpenMausBot conversation request exists without its mapping")
		}
		var savedHash []byte
		if err := tx.QueryRow(ctx, `SELECT request_hash FROM openmausbot_conversation_mappings WHERE conversation_id=$1`, existingID).Scan(&savedHash); err != nil {
			return app.OpenMausBotConversation{}, false, fmt.Errorf("read OpenMausBot conversation request: %w", err)
		}
		if !bytes.Equal(savedHash, requestHash) {
			return app.OpenMausBotConversation{}, false, domain.NewError(domain.CodeConflict, "idempotency key was used for a different conversation")
		}
		if err := tx.Commit(ctx); err != nil {
			return app.OpenMausBotConversation{}, false, fmt.Errorf("commit OpenMausBot conversation replay: %w", err)
		}
		return value, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotConversation{}, false, fmt.Errorf("check OpenMausBot conversation request: %w", err)
	}
	var botState string
	if err := tx.QueryRow(ctx, `SELECT state FROM openmausbot_bot_mappings WHERE owner_id=$1 AND bot_id=$2 FOR SHARE`, ownerID, botID).Scan(&botState); errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotConversation{}, false, domain.NewError(domain.CodeNotFound, "Bot not found")
	} else if err != nil {
		return app.OpenMausBotConversation{}, false, fmt.Errorf("check OpenMausBot conversation Bot: %w", err)
	}
	if botState != string(app.OpenMausBotActive) {
		return app.OpenMausBotConversation{}, false, domain.NewError(domain.CodeConflict, "Bot is not active")
	}
	if _, err := tx.Exec(ctx, `INSERT INTO openmausbot_conversation_mappings
(conversation_id,owner_id,bot_id,scope_key,create_request_key,request_hash,title,state)
VALUES ($1,$2,$3,'',$4,$5,$6,'creating')`, conversationID, ownerID, botID, requestKey, requestHash, title); err != nil {
		return app.OpenMausBotConversation{}, false, fmt.Errorf("reserve OpenMausBot conversation mapping: %w", err)
	}
	value, found, err := getOpenMausBotConversationTx(ctx, tx, ownerID, botID, conversationID)
	if err != nil || !found {
		if err != nil {
			return app.OpenMausBotConversation{}, false, err
		}
		return app.OpenMausBotConversation{}, false, errors.New("OpenMausBot conversation reservation was not persisted")
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotConversation{}, false, fmt.Errorf("commit OpenMausBot conversation reservation: %w", err)
	}
	return value, false, nil
}

func (s *Store) GetOpenMausBotConversation(ctx context.Context, ownerID, botID, conversationID string) (app.OpenMausBotConversation, error) {
	value, found, err := getOpenMausBotConversationTx(ctx, s.pool, ownerID, botID, conversationID)
	if err != nil {
		return app.OpenMausBotConversation{}, err
	}
	if !found {
		return app.OpenMausBotConversation{}, domain.NewError(domain.CodeNotFound, "conversation not found")
	}
	return value, nil
}

func (s *Store) ListOpenMausBotConversations(ctx context.Context, ownerID, botID string) ([]app.OpenMausBotConversation, error) {
	if !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) {
		return nil, domain.InvalidArgument("conversation", "OpenMausBot conversation owner or Bot is invalid")
	}
	rows, err := s.pool.Query(ctx, `SELECT conversation_id,owner_id,bot_id,COALESCE(upstream_thread_id,''),
create_request_key,title,state,created_at,updated_at
FROM openmausbot_conversation_mappings
WHERE owner_id=$1 AND bot_id=$2 AND state IN ('creating','active')
ORDER BY updated_at DESC,conversation_id LIMIT 500`, ownerID, botID)
	if err != nil {
		return nil, fmt.Errorf("list OpenMausBot conversation mappings: %w", err)
	}
	defer rows.Close()
	values := make([]app.OpenMausBotConversation, 0)
	for rows.Next() {
		var value app.OpenMausBotConversation
		if err := rows.Scan(&value.ID, &value.OwnerID, &value.BotID, &value.RuntimeID, &value.CreateRequestKey,
			&value.Title, &value.State, &value.CreatedAt, &value.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan OpenMausBot conversation mapping: %w", err)
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate OpenMausBot conversation mappings: %w", err)
	}
	return values, nil
}

func (s *Store) ActivateOpenMausBotConversation(ctx context.Context, ownerID, botID, conversationID, runtimeID, title string) (app.OpenMausBotConversation, error) {
	if !validOpenMausBotThreadID(runtimeID) {
		return app.OpenMausBotConversation{}, domain.InvalidArgument("runtime_thread_id", "OpenMausBot thread id is invalid")
	}
	result, err := s.pool.Exec(ctx, `UPDATE openmausbot_conversation_mappings SET upstream_thread_id=$4,title=$5,state='active',updated_at=clock_timestamp()
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND (state='creating' OR (state='active' AND upstream_thread_id=$4))`,
		ownerID, botID, conversationID, runtimeID, title)
	if err != nil {
		return app.OpenMausBotConversation{}, fmt.Errorf("activate OpenMausBot conversation mapping: %w", err)
	}
	if result.RowsAffected() != 1 {
		return app.OpenMausBotConversation{}, domain.NewError(domain.CodeConflict, "OpenMausBot conversation mapping changed")
	}
	return s.GetOpenMausBotConversation(ctx, ownerID, botID, conversationID)
}

func (s *Store) UpdateOpenMausBotConversationTitle(ctx context.Context, ownerID, botID, conversationID, title string) (app.OpenMausBotConversation, error) {
	result, err := s.pool.Exec(ctx, `UPDATE openmausbot_conversation_mappings SET title=$4,updated_at=clock_timestamp()
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND state='active'`, ownerID, botID, conversationID, title)
	if err != nil {
		return app.OpenMausBotConversation{}, fmt.Errorf("update OpenMausBot conversation title: %w", err)
	}
	if result.RowsAffected() != 1 {
		return app.OpenMausBotConversation{}, domain.NewError(domain.CodeNotFound, "conversation not found")
	}
	return s.GetOpenMausBotConversation(ctx, ownerID, botID, conversationID)
}

func (s *Store) SetOpenMausBotConversationState(ctx context.Context, ownerID, botID, conversationID string, state app.OpenMausBotConversationState) error {
	if !validOpenMausBotConversationState(state) {
		return domain.InvalidArgument("state", "OpenMausBot conversation state is invalid")
	}
	result, err := s.pool.Exec(ctx, `UPDATE openmausbot_conversation_mappings SET state=$4,updated_at=clock_timestamp()
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND (
 state=$4 OR (state IN ('creating','active','deleting') AND $4='deleted') OR
 (state IN ('creating','active') AND $4='deleting'))`, ownerID, botID, conversationID, string(state))
	if err != nil {
		return fmt.Errorf("update OpenMausBot conversation state: %w", err)
	}
	if result.RowsAffected() != 1 {
		return domain.NewError(domain.CodeNotFound, "conversation not found")
	}
	return nil
}

type openMausBotConversationQuery interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func getOpenMausBotConversationTx(ctx context.Context, query openMausBotConversationQuery, ownerID, botID, conversationID string) (app.OpenMausBotConversation, bool, error) {
	var value app.OpenMausBotConversation
	err := query.QueryRow(ctx, `SELECT conversation_id,owner_id,bot_id,COALESCE(upstream_thread_id,''),
create_request_key,title,state,created_at,updated_at
FROM openmausbot_conversation_mappings WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3`, ownerID, botID, conversationID).
		Scan(&value.ID, &value.OwnerID, &value.BotID, &value.RuntimeID, &value.CreateRequestKey, &value.Title, &value.State, &value.CreatedAt, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotConversation{}, false, nil
	}
	if err != nil {
		return app.OpenMausBotConversation{}, false, fmt.Errorf("read OpenMausBot conversation mapping: %w", err)
	}
	return value, true, nil
}

func validOpenMausBotConversationState(value app.OpenMausBotConversationState) bool {
	switch value {
	case app.OpenMausBotConversationCreating, app.OpenMausBotConversationActive, app.OpenMausBotConversationDeleting, app.OpenMausBotConversationDeleted:
		return true
	default:
		return false
	}
}

func validOpenMausBotThreadID(value string) bool {
	if len(value) < 8 || len(value) > 128 {
		return false
	}
	for i := 0; i < len(value); i++ {
		char := value[i]
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') && char != '_' && char != '-' {
			return false
		}
	}
	return true
}
