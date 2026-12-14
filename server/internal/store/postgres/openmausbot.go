package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

func (s *Store) ReserveOpenMausBot(ctx context.Context, ownerID, botID, requestKey string, requestHash []byte,
	name, description string) (app.OpenMausBot, bool, error) {
	if !domain.ValidUserID(ownerID) || !validOpenMausBotProfileID(botID) || requestKey == "" || len(requestHash) != 32 {
		return app.OpenMausBot{}, false, domain.InvalidArgument("bot", "OpenMausBot reservation is invalid")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBot{}, false, fmt.Errorf("begin OpenMausBot reservation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var locked bool
	if err := tx.QueryRow(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0)) IS NULL`, openMausBotAdvisoryKey(ownerID, requestKey)).Scan(&locked); err != nil {
		return app.OpenMausBot{}, false, fmt.Errorf("lock OpenMausBot create request: %w", err)
	}
	if value, found, err := getOpenMausBotTx(ctx, tx, ownerID, botID); err != nil {
		return app.OpenMausBot{}, false, err
	} else if found {
		var savedHash []byte
		if err := tx.QueryRow(ctx, `SELECT request_hash FROM openmausbot_bot_mappings WHERE owner_id=$1 AND bot_id=$2 AND scope_key=''`, ownerID, botID).Scan(&savedHash); err != nil {
			return app.OpenMausBot{}, false, fmt.Errorf("read OpenMausBot create request: %w", err)
		}
		if !bytes.Equal(savedHash, requestHash) {
			return app.OpenMausBot{}, false, domain.NewError(domain.CodeConflict, "idempotency key was used for a different Bot")
		}
		if err := tx.Commit(ctx); err != nil {
			return app.OpenMausBot{}, false, fmt.Errorf("commit OpenMausBot replay: %w", err)
		}
		return value, true, nil
	}
	// The database enforces uniqueness across scopes. Detect a collision
	// without returning another scope's Bot as an idempotent replay.
	var reserved bool
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM openmausbot_bot_mappings
WHERE owner_id=$1 AND (create_request_key=$2 OR bot_id=$3))`, ownerID, requestKey, botID).Scan(&reserved)
	if err != nil {
		return app.OpenMausBot{}, false, fmt.Errorf("check OpenMausBot create request: %w", err)
	}
	if reserved {
		return app.OpenMausBot{}, false, domain.NewError(domain.CodeConflict, "Bot identity or idempotency key is already in use")
	}
	if _, err := tx.Exec(ctx, `INSERT INTO bot_profiles(id,owner_id,project_id,is_default,state,current_version)
VALUES ($1,$2,NULL,false,'active',1)`, botID, ownerID); err != nil {
		return app.OpenMausBot{}, false, fmt.Errorf("create Morde Bot identity: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO bot_profile_versions(bot_id,version,display_name,description,created_by)
VALUES ($1,1,$2,$3,$4)`, botID, name, description, ownerID); err != nil {
		return app.OpenMausBot{}, false, fmt.Errorf("create Morde Bot profile: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO openmausbot_bot_mappings(bot_id,owner_id,scope_key,upstream_bot_id,create_request_key,request_hash,state)
VALUES ($1,$2,'',$1,$3,$4,'creating')`, botID, ownerID, requestKey, requestHash); err != nil {
		return app.OpenMausBot{}, false, fmt.Errorf("reserve OpenMausBot mapping: %w", err)
	}
	value, found, err := getOpenMausBotTx(ctx, tx, ownerID, botID)
	if err != nil || !found {
		if err != nil {
			return app.OpenMausBot{}, false, err
		}
		return app.OpenMausBot{}, false, errors.New("OpenMausBot reservation was not persisted")
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBot{}, false, fmt.Errorf("commit OpenMausBot reservation: %w", err)
	}
	return value, false, nil
}

func openMausBotAdvisoryKey(parts ...string) string {
	var key strings.Builder
	for _, part := range parts {
		key.WriteString(strconv.Itoa(len(part)))
		key.WriteByte(':')
		key.WriteString(part)
		key.WriteByte('|')
	}
	return key.String()
}

func (s *Store) GetOpenMausBot(ctx context.Context, ownerID, botID string) (app.OpenMausBot, error) {
	value, found, err := getOpenMausBotTx(ctx, s.pool, ownerID, botID)
	if err != nil {
		return app.OpenMausBot{}, err
	}
	if !found {
		return app.OpenMausBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	return value, nil
}

const openMausBotListCursorVersion = 1

type openMausBotListCursor struct {
	Version   int    `json:"v"`
	OwnerHash string `json:"o"`
	CreatedAt string `json:"a"`
	BotID     string `json:"b"`
}

type openMausBotListRow struct {
	bot       app.OpenMausBot
	createdAt time.Time
}

// ListOpenMausBots preserves the unpaged app port used by internal Bot workflows
// while keeping every SQL read bounded. The caller explicitly asks for the full
// owner-scoped collection, so this method consumes keyset pages until exhausted.
func (s *Store) ListOpenMausBots(ctx context.Context, ownerID string) ([]app.OpenMausBot, error) {
	values := make([]app.OpenMausBot, 0)
	request := app.PageRequest{Limit: app.OpenMausBotDefaultPageSize}
	seenCursors := make(map[string]struct{})
	for {
		page, err := s.ListOpenMausBotPage(ctx, ownerID, request)
		if err != nil {
			return nil, err
		}
		values = append(values, page.Items...)
		if page.NextCursor == "" {
			return values, nil
		}
		if page.NextCursor == request.Cursor {
			return nil, domain.NewError(domain.CodeInternal, "OpenMausBot list cursor did not advance")
		}
		if _, found := seenCursors[page.NextCursor]; found {
			return nil, domain.NewError(domain.CodeInternal, "OpenMausBot list cursor repeated")
		}
		seenCursors[page.NextCursor] = struct{}{}
		request.Cursor = page.NextCursor
	}
}

func (s *Store) ListOpenMausBotPage(ctx context.Context, ownerID string, request app.PageRequest) (app.OpenMausBotPage, error) {
	if !domain.ValidUserID(ownerID) {
		return app.OpenMausBotPage{}, domain.InvalidArgument("owner_id", "user id is invalid")
	}
	if request.Search != "" {
		return app.OpenMausBotPage{}, domain.InvalidArgument("search", "Bot list search is not supported")
	}
	limit := request.Limit
	if limit == 0 {
		limit = app.OpenMausBotDefaultPageSize
	}
	if limit < 1 || limit > app.OpenMausBotMaxPageSize {
		return app.OpenMausBotPage{}, domain.InvalidArgument("limit", "Bot page size is out of range")
	}
	cursor, err := decodeOpenMausBotListCursor(request.Cursor, ownerID)
	if err != nil {
		return app.OpenMausBotPage{}, err
	}
	var cursorCreatedAt any
	cursorBotID := ""
	if cursor != nil {
		cursorCreatedAt = cursor.CreatedAt
		cursorBotID = cursor.ID
	}
	rows, err := s.pool.Query(ctx, `SELECT mapping.bot_id,mapping.owner_id,mapping.upstream_bot_id,
version.display_name,version.description,mapping.state,profile.current_version,mapping.created_at
FROM openmausbot_bot_mappings mapping
JOIN bot_profiles profile ON profile.id=mapping.bot_id AND profile.owner_id=mapping.owner_id
JOIN bot_profile_versions version ON version.bot_id=profile.id AND version.version=profile.current_version
WHERE mapping.owner_id=$1 AND mapping.scope_key='' AND mapping.state IN ('creating','active')
  AND ($2::timestamptz IS NULL OR (mapping.created_at,mapping.bot_id)<($2::timestamptz,$3::text))
ORDER BY mapping.created_at DESC,mapping.bot_id DESC LIMIT $4`, ownerID, cursorCreatedAt, cursorBotID, limit+1)
	if err != nil {
		return app.OpenMausBotPage{}, fmt.Errorf("list OpenMausBot mapping page: %w", err)
	}
	defer rows.Close()
	listed := make([]openMausBotListRow, 0, limit+1)
	for rows.Next() {
		var row openMausBotListRow
		if err := rows.Scan(&row.bot.ID, &row.bot.OwnerID, &row.bot.RuntimeID, &row.bot.Name, &row.bot.Description,
			&row.bot.State, &row.bot.ProfileVersion, &row.createdAt); err != nil {
			return app.OpenMausBotPage{}, fmt.Errorf("scan OpenMausBot mapping page: %w", err)
		}
		listed = append(listed, row)
	}
	if err := rows.Err(); err != nil {
		return app.OpenMausBotPage{}, fmt.Errorf("iterate OpenMausBot mapping page: %w", err)
	}
	hasMore := int32(len(listed)) > limit
	if hasMore {
		listed = listed[:limit]
	}
	page := app.OpenMausBotPage{Items: make([]app.OpenMausBot, 0, len(listed))}
	for _, row := range listed {
		page.Items = append(page.Items, row.bot)
	}
	if hasMore && len(listed) > 0 {
		last := listed[len(listed)-1]
		page.NextCursor, err = encodeOpenMausBotListCursor(ownerID, last.createdAt, last.bot.ID)
		if err != nil {
			return app.OpenMausBotPage{}, fmt.Errorf("encode OpenMausBot list cursor: %w", err)
		}
	}
	return page, nil
}

func encodeOpenMausBotListCursor(ownerID string, createdAt time.Time, botID string) (string, error) {
	ownerDigest := sha256.Sum256([]byte(ownerID))
	payload, err := json.Marshal(openMausBotListCursor{Version: openMausBotListCursorVersion,
		OwnerHash: hex.EncodeToString(ownerDigest[:]), CreatedAt: createdAt.UTC().Format(time.RFC3339Nano), BotID: botID})
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(payload), nil
}

func decodeOpenMausBotListCursor(value, ownerID string) (*pageCursor, error) {
	if value == "" {
		return nil, nil
	}
	if len(value) > 2048 {
		return nil, domain.InvalidArgument("cursor", "Bot page cursor is invalid")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(decoded) > 1536 {
		return nil, domain.InvalidArgument("cursor", "Bot page cursor is invalid")
	}
	decoder := json.NewDecoder(bytes.NewReader(decoded))
	decoder.DisallowUnknownFields()
	var cursor openMausBotListCursor
	if err := decoder.Decode(&cursor); err != nil {
		return nil, domain.InvalidArgument("cursor", "Bot page cursor is invalid")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, domain.InvalidArgument("cursor", "Bot page cursor is invalid")
	}
	ownerDigest := sha256.Sum256([]byte(ownerID))
	// The digest detects cursor reuse across owners; it is not a signature or
	// authorization boundary. The SQL query below always scopes by ownerID.
	if cursor.Version != openMausBotListCursorVersion || cursor.OwnerHash != hex.EncodeToString(ownerDigest[:]) ||
		!domain.ValidBotProfileID(cursor.BotID) {
		return nil, domain.InvalidArgument("cursor", "Bot page cursor is invalid")
	}
	createdAt, err := time.Parse(time.RFC3339Nano, cursor.CreatedAt)
	if err != nil || createdAt.IsZero() {
		return nil, domain.InvalidArgument("cursor", "Bot page cursor is invalid")
	}
	return &pageCursor{CreatedAt: createdAt, ID: cursor.BotID}, nil
}

func (s *Store) SetOpenMausBotState(ctx context.Context, ownerID, botID string, state app.OpenMausBotState) (app.OpenMausBot, error) {
	expected, ok := previousOpenMausBotState(state)
	if !ok {
		return app.OpenMausBot{}, domain.InvalidArgument("state", "OpenMausBot state transition is invalid")
	}
	return s.TransitionOpenMausBotState(ctx, ownerID, botID, expected, state)
}

func (s *Store) TransitionOpenMausBotState(ctx context.Context, ownerID, botID string, expected, state app.OpenMausBotState) (app.OpenMausBot, error) {
	if !validOpenMausBotState(expected) || !validOpenMausBotState(state) || !validOpenMausBotTransition(expected, state) {
		return app.OpenMausBot{}, domain.InvalidArgument("state", "OpenMausBot state transition is invalid")
	}
	// The mapping row lock serializes deletion with profile-sync reservation; the
	// following UPDATE still checks the caller's expected state as a CAS guard.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBot{}, fmt.Errorf("begin OpenMausBot state update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var current app.OpenMausBotState
	err = tx.QueryRow(ctx, `SELECT state FROM openmausbot_bot_mappings WHERE owner_id=$1 AND bot_id=$2 AND scope_key='' FOR UPDATE`, ownerID, botID).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	if err != nil {
		return app.OpenMausBot{}, fmt.Errorf("lock OpenMausBot mapping for state update: %w", err)
	}
	if current != expected {
		return app.OpenMausBot{}, domain.NewError(domain.CodeConflict, "OpenMausBot state changed")
	}
	if state == app.OpenMausBotDeleting {
		var hasPendingProfileSync bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (
SELECT 1 FROM openmausbot_profile_sync_operations WHERE owner_id=$1 AND bot_id=$2
)`, ownerID, botID).Scan(&hasPendingProfileSync); err != nil {
			return app.OpenMausBot{}, fmt.Errorf("check pending OpenMausBot profile sync before delete: %w", err)
		}
		if hasPendingProfileSync {
			return app.OpenMausBot{}, domain.NewError(domain.CodeConflict, "Bot profile update is still being reconciled")
		}
	}
	result, err := tx.Exec(ctx, `UPDATE openmausbot_bot_mappings SET state=$4,updated_at=clock_timestamp()
WHERE owner_id=$1 AND bot_id=$2 AND scope_key='' AND state=$3`, ownerID, botID, string(expected), string(state))
	if err != nil {
		return app.OpenMausBot{}, fmt.Errorf("update OpenMausBot state: %w", err)
	}
	if result.RowsAffected() != 1 {
		_, found, readErr := getOpenMausBotTx(ctx, tx, ownerID, botID)
		if readErr != nil {
			return app.OpenMausBot{}, readErr
		}
		if !found {
			return app.OpenMausBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
		}
		return app.OpenMausBot{}, domain.NewError(domain.CodeConflict, "OpenMausBot state changed")
	}
	if state == app.OpenMausBotDeleted {
		if _, err := tx.Exec(ctx, `UPDATE bot_profiles SET state='disabled',updated_at=clock_timestamp()
WHERE id=$1 AND owner_id=$2 AND project_id IS NULL`, botID, ownerID); err != nil {
			return app.OpenMausBot{}, fmt.Errorf("disable deleted Morde Bot identity: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE openmausbot_conversation_mappings SET state='deleted',updated_at=clock_timestamp()
WHERE owner_id=$1 AND bot_id=$2 AND scope_key='' AND state<>'deleted'`, ownerID, botID); err != nil {
			return app.OpenMausBot{}, fmt.Errorf("retire deleted Bot conversation mappings: %w", err)
		}
	}
	value, found, err := getOpenMausBotTx(ctx, tx, ownerID, botID)
	if err != nil || !found {
		if err != nil {
			return app.OpenMausBot{}, err
		}
		return app.OpenMausBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBot{}, fmt.Errorf("commit OpenMausBot state update: %w", err)
	}
	return value, nil
}

func (s *Store) GetOpenMausBotProfileSync(ctx context.Context, ownerID, botID string) (app.OpenMausBotProfileSyncOperation, bool, error) {
	var operation app.OpenMausBotProfileSyncOperation
	err := s.pool.QueryRow(ctx, `SELECT owner_id,bot_id,base_version,target_version,
previous_name,previous_description,target_name,target_description
FROM openmausbot_profile_sync_operations JOIN openmausbot_bot_mappings USING(owner_id,bot_id)
WHERE owner_id=$1 AND bot_id=$2 AND scope_key=''`, ownerID, botID).
		Scan(&operation.OwnerID, &operation.BotID, &operation.BaseVersion, &operation.TargetVersion,
			&operation.PreviousName, &operation.PreviousDescription, &operation.TargetName, &operation.TargetDescription)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotProfileSyncOperation{}, false, nil
	}
	if err != nil {
		return app.OpenMausBotProfileSyncOperation{}, false, fmt.Errorf("read OpenMausBot profile sync operation: %w", err)
	}
	return operation, true, nil
}

func (s *Store) BeginOpenMausBotProfileSync(ctx context.Context, ownerID, botID string, expectedVersion int64,
	targetName, targetDescription string) (app.OpenMausBotProfileSyncOperation, bool, error) {
	if expectedVersion < 1 || !validOpenMausBotProfileID(botID) {
		return app.OpenMausBotProfileSyncOperation{}, false, domain.InvalidArgument("bot", "OpenMausBot profile update is invalid")
	}
	// Locking the mapping and profile makes the pending operation unique per Bot
	// and serializes it with active-to-deleting state transitions.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotProfileSyncOperation{}, false, fmt.Errorf("begin OpenMausBot profile sync: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var state app.OpenMausBotState
	var version int64
	var name, description string
	err = tx.QueryRow(ctx, `SELECT mapping.state,profile.current_version,version.display_name,version.description
FROM openmausbot_bot_mappings mapping
JOIN bot_profiles profile ON profile.id=mapping.bot_id AND profile.owner_id=mapping.owner_id
JOIN bot_profile_versions version ON version.bot_id=profile.id AND version.version=profile.current_version
WHERE mapping.owner_id=$1 AND mapping.scope_key='' AND mapping.bot_id=$2 FOR UPDATE OF mapping,profile`, ownerID, botID).
		Scan(&state, &version, &name, &description)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotProfileSyncOperation{}, false, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	if err != nil {
		return app.OpenMausBotProfileSyncOperation{}, false, fmt.Errorf("lock OpenMausBot profile for sync: %w", err)
	}
	if state != app.OpenMausBotActive {
		return app.OpenMausBotProfileSyncOperation{}, false, domain.NewError(domain.CodeConflict, "Bot is not active")
	}
	var operation app.OpenMausBotProfileSyncOperation
	err = tx.QueryRow(ctx, `SELECT owner_id,bot_id,base_version,target_version,
previous_name,previous_description,target_name,target_description
FROM openmausbot_profile_sync_operations WHERE owner_id=$1 AND bot_id=$2 FOR UPDATE`, ownerID, botID).
		Scan(&operation.OwnerID, &operation.BotID, &operation.BaseVersion, &operation.TargetVersion,
			&operation.PreviousName, &operation.PreviousDescription, &operation.TargetName, &operation.TargetDescription)
	if err == nil {
		if err := tx.Commit(ctx); err != nil {
			return app.OpenMausBotProfileSyncOperation{}, false, fmt.Errorf("commit OpenMausBot profile sync lookup: %w", err)
		}
		return operation, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotProfileSyncOperation{}, false, fmt.Errorf("read pending OpenMausBot profile sync: %w", err)
	}
	if version != expectedVersion {
		return app.OpenMausBotProfileSyncOperation{}, false, domain.NewError(domain.CodeConflict, "Bot profile version changed")
	}
	operation = app.OpenMausBotProfileSyncOperation{OwnerID: ownerID, BotID: botID, BaseVersion: version, TargetVersion: version + 1,
		PreviousName: name, PreviousDescription: description, TargetName: targetName, TargetDescription: targetDescription}
	if _, err := tx.Exec(ctx, `INSERT INTO openmausbot_profile_sync_operations
(owner_id,bot_id,base_version,target_version,previous_name,previous_description,target_name,target_description)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, operation.OwnerID, operation.BotID, operation.BaseVersion, operation.TargetVersion,
		operation.PreviousName, operation.PreviousDescription, operation.TargetName, operation.TargetDescription); err != nil {
		return app.OpenMausBotProfileSyncOperation{}, false, fmt.Errorf("persist OpenMausBot profile sync target: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotProfileSyncOperation{}, false, fmt.Errorf("commit OpenMausBot profile sync target: %w", err)
	}
	return operation, true, nil
}

func (s *Store) CompleteOpenMausBotProfileSync(ctx context.Context, operation app.OpenMausBotProfileSyncOperation) (app.OpenMausBot, error) {
	if operation.OwnerID == "" || !validOpenMausBotProfileID(operation.BotID) || operation.TargetVersion != operation.BaseVersion+1 {
		return app.OpenMausBot{}, domain.InvalidArgument("bot", "OpenMausBot profile sync operation is invalid")
	}
	// The pending row, profile version and operation removal commit atomically;
	// retries are recognized from the persisted target version.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBot{}, fmt.Errorf("begin OpenMausBot profile sync completion: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var state app.OpenMausBotState
	var version int64
	var name, description string
	err = tx.QueryRow(ctx, `SELECT mapping.state,profile.current_version,current_version.display_name,current_version.description
FROM openmausbot_bot_mappings mapping
JOIN bot_profiles profile ON profile.id=mapping.bot_id AND profile.owner_id=mapping.owner_id
JOIN bot_profile_versions current_version ON current_version.bot_id=profile.id AND current_version.version=profile.current_version
WHERE mapping.owner_id=$1 AND mapping.scope_key='' AND mapping.bot_id=$2 FOR UPDATE OF mapping,profile`, operation.OwnerID, operation.BotID).
		Scan(&state, &version, &name, &description)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	if err != nil {
		return app.OpenMausBot{}, fmt.Errorf("lock OpenMausBot profile sync completion: %w", err)
	}
	if state != app.OpenMausBotActive {
		return app.OpenMausBot{}, domain.NewError(domain.CodeConflict, "Bot is not active")
	}
	var saved app.OpenMausBotProfileSyncOperation
	err = tx.QueryRow(ctx, `SELECT owner_id,bot_id,base_version,target_version,
previous_name,previous_description,target_name,target_description
FROM openmausbot_profile_sync_operations WHERE owner_id=$1 AND bot_id=$2 FOR UPDATE`, operation.OwnerID, operation.BotID).
		Scan(&saved.OwnerID, &saved.BotID, &saved.BaseVersion, &saved.TargetVersion,
			&saved.PreviousName, &saved.PreviousDescription, &saved.TargetName, &saved.TargetDescription)
	if errors.Is(err, pgx.ErrNoRows) {
		if version == operation.TargetVersion && name == operation.TargetName && description == operation.TargetDescription {
			value, found, readErr := getOpenMausBotTx(ctx, tx, operation.OwnerID, operation.BotID)
			if readErr != nil || !found {
				if readErr != nil {
					return app.OpenMausBot{}, readErr
				}
				return app.OpenMausBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
			}
			if err := tx.Commit(ctx); err != nil {
				return app.OpenMausBot{}, fmt.Errorf("commit idempotent OpenMausBot profile sync completion: %w", err)
			}
			return value, nil
		}
		return app.OpenMausBot{}, domain.NewError(domain.CodeConflict, "OpenMausBot profile sync operation changed")
	}
	if err != nil {
		return app.OpenMausBot{}, fmt.Errorf("lock pending OpenMausBot profile sync: %w", err)
	}
	if saved != operation || version != operation.BaseVersion || name != operation.PreviousName || description != operation.PreviousDescription {
		return app.OpenMausBot{}, domain.NewError(domain.CodeConflict, "OpenMausBot profile version changed")
	}
	if _, err := tx.Exec(ctx, `INSERT INTO bot_profile_versions(bot_id,version,display_name,description,created_by)
VALUES ($1,$2,$3,$4,$5)`, operation.BotID, operation.TargetVersion, operation.TargetName, operation.TargetDescription, operation.OwnerID); err != nil {
		return app.OpenMausBot{}, fmt.Errorf("save synchronized OpenMausBot profile version: %w", err)
	}
	result, err := tx.Exec(ctx, `UPDATE bot_profiles SET current_version=$3,updated_at=clock_timestamp()
WHERE id=$1 AND owner_id=$2 AND project_id IS NULL AND current_version=$4`, operation.BotID, operation.OwnerID, operation.TargetVersion, operation.BaseVersion)
	if err != nil {
		return app.OpenMausBot{}, fmt.Errorf("advance synchronized OpenMausBot profile version: %w", err)
	}
	if result.RowsAffected() != 1 {
		return app.OpenMausBot{}, domain.NewError(domain.CodeConflict, "Bot profile version changed")
	}
	result, err = tx.Exec(ctx, `DELETE FROM openmausbot_profile_sync_operations WHERE owner_id=$1 AND bot_id=$2 AND target_version=$3`,
		operation.OwnerID, operation.BotID, operation.TargetVersion)
	if err != nil {
		return app.OpenMausBot{}, fmt.Errorf("clear synchronized OpenMausBot profile operation: %w", err)
	}
	if result.RowsAffected() != 1 {
		return app.OpenMausBot{}, domain.NewError(domain.CodeConflict, "OpenMausBot profile sync operation changed")
	}
	value, found, err := getOpenMausBotTx(ctx, tx, operation.OwnerID, operation.BotID)
	if err != nil || !found {
		if err != nil {
			return app.OpenMausBot{}, err
		}
		return app.OpenMausBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBot{}, fmt.Errorf("commit synchronized OpenMausBot profile: %w", err)
	}
	return value, nil
}

type openMausBotQuery interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func getOpenMausBotTx(ctx context.Context, query openMausBotQuery, ownerID, botID string) (app.OpenMausBot, bool, error) {
	var value app.OpenMausBot
	err := query.QueryRow(ctx, `SELECT mapping.bot_id,mapping.owner_id,mapping.upstream_bot_id,
version.display_name,version.description,mapping.state,profile.current_version
FROM openmausbot_bot_mappings mapping
JOIN bot_profiles profile ON profile.id=mapping.bot_id AND profile.owner_id=mapping.owner_id
JOIN bot_profile_versions version ON version.bot_id=profile.id AND version.version=profile.current_version
WHERE mapping.owner_id=$1 AND mapping.scope_key='' AND mapping.bot_id=$2`, ownerID, botID).
		Scan(&value.ID, &value.OwnerID, &value.RuntimeID, &value.Name, &value.Description, &value.State, &value.ProfileVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBot{}, false, nil
	}
	if err != nil {
		return app.OpenMausBot{}, false, fmt.Errorf("read OpenMausBot mapping: %w", err)
	}
	return value, true, nil
}

func validOpenMausBotProfileID(value string) bool {
	return domain.ValidBotProfileID(value)
}

func validOpenMausBotState(value app.OpenMausBotState) bool {
	switch value {
	case app.OpenMausBotCreating, app.OpenMausBotActive, app.OpenMausBotDeleting, app.OpenMausBotDeleted:
		return true
	default:
		return false
	}
}

func previousOpenMausBotState(value app.OpenMausBotState) (app.OpenMausBotState, bool) {
	switch value {
	case app.OpenMausBotActive:
		return app.OpenMausBotCreating, true
	case app.OpenMausBotDeleting:
		return app.OpenMausBotActive, true
	case app.OpenMausBotDeleted:
		return app.OpenMausBotDeleting, true
	default:
		return "", false
	}
}

func validOpenMausBotTransition(expected, next app.OpenMausBotState) bool {
	return (expected == app.OpenMausBotCreating && next == app.OpenMausBotActive) ||
		(expected == app.OpenMausBotActive && next == app.OpenMausBotDeleting) ||
		(expected == app.OpenMausBotDeleting && next == app.OpenMausBotDeleted)
}
