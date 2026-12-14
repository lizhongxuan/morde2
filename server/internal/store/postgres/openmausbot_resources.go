package postgres

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/audit"
	"morde/server/internal/store/postgres/sqlcgen"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var _ app.OpenMausBotResourceStore = (*Store)(nil)

type openMausBotResourceGrantRowScanner interface {
	Scan(dest ...any) error
}

func (s *Store) ListOpenMausBotResourceGrants(ctx context.Context, ownerID, botID string) ([]app.OpenMausBotResourceGrant, error) {
	if !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) {
		return nil, domain.InvalidArgument("grant", "OpenMausBot resource grant owner or Bot is invalid")
	}
	// Include revoked rows so a client can read the current version before CAS reauthorization.
	rows, err := s.pool.Query(ctx, `SELECT owner_id, bot_id, host_id, workspace_id, permissions, version, created_at, updated_at, revoked_at
FROM openmausbot_resource_grants
WHERE owner_id=$1 AND bot_id=$2
ORDER BY host_id, workspace_id`, ownerID, botID)
	if err != nil {
		return nil, fmt.Errorf("list openmausbot resource grants: %w", err)
	}
	defer rows.Close()
	values := make([]app.OpenMausBotResourceGrant, 0)
	for rows.Next() {
		value, err := scanOpenMausBotResourceGrant(rows)
		if err != nil {
			return nil, fmt.Errorf("scan openmausbot resource grant: %w", err)
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list openmausbot resource grants: %w", err)
	}
	return values, nil
}

func (s *Store) GetOpenMausBotResourceGrant(ctx context.Context, ownerID, botID, hostID, workspaceID string) (app.OpenMausBotResourceGrant, error) {
	if !validOpenMausBotResourceGrantTarget(ownerID, botID, hostID, workspaceID) {
		return app.OpenMausBotResourceGrant{}, domain.InvalidArgument("grant", "OpenMausBot resource grant target is invalid")
	}
	value, err := scanOpenMausBotResourceGrant(s.pool.QueryRow(ctx, `SELECT owner_id, bot_id, host_id, workspace_id, permissions, version, created_at, updated_at, revoked_at
FROM openmausbot_resource_grants
WHERE owner_id=$1 AND bot_id=$2 AND host_id=$3 AND workspace_id=$4`, ownerID, botID, hostID, workspaceID))
	if errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotResourceGrant{}, domain.NewError(domain.CodeNotFound, "openmausbot resource grant not found")
	}
	if err != nil {
		return app.OpenMausBotResourceGrant{}, fmt.Errorf("get openmausbot resource grant: %w", err)
	}
	return value, nil
}

func (s *Store) RecordOpenMausBotResourceOperationDenial(ctx context.Context, denial app.OpenMausBotResourceOperationDenial) error {
	if !validOpenMausBotResourceGrantTarget(denial.OwnerID, denial.BotID, denial.HostID, denial.WorkspaceID) ||
		!denial.Permission.Valid() || !denial.Reason.Valid() {
		return domain.InvalidArgument("resource_denial", "OpenMausBot resource denial audit is invalid")
	}
	params, err := auditParams(audit.Entry{
		ActorID: denial.OwnerID, ActorKind: audit.ActorClient,
		Action: audit.ActionOpenMausBotResourceDenied, Target: denial.WorkspaceID,
		Detail: map[string]any{
			"decision":            "denied",
			"reason":              string(denial.Reason),
			"resource_permission": string(denial.Permission),
			"bot_id":              denial.BotID,
			"host_id":             denial.HostID,
			"workspace_id":        denial.WorkspaceID,
		},
	})
	if err != nil {
		return fmt.Errorf("encode OpenMausBot resource denial audit: %w", err)
	}
	if _, err := sqlcgen.New(s.pool).CreateAuditLog(ctx, params); err != nil {
		return fmt.Errorf("write OpenMausBot resource denial audit: %w", err)
	}
	return nil
}

func (s *Store) PutOpenMausBotResourceGrant(ctx context.Context, value app.OpenMausBotResourceGrant, expectedVersion int64) (app.OpenMausBotResourceGrant, error) {
	permissions, err := normalizeOpenMausBotResourceGrantPermissions(value.Permissions)
	if err != nil {
		return app.OpenMausBotResourceGrant{}, err
	}
	if !validOpenMausBotResourceGrantTarget(value.OwnerID, value.BotID, value.HostID, value.WorkspaceID) || expectedVersion < 0 {
		return app.OpenMausBotResourceGrant{}, domain.InvalidArgument("grant", "OpenMausBot resource grant target or version is invalid")
	}
	permissionValues := make([]string, 0, len(permissions))
	for _, permission := range permissions {
		permissionValues = append(permissionValues, string(permission))
	}

	var row pgx.Row
	if expectedVersion == 0 {
		row = s.pool.QueryRow(ctx, `INSERT INTO openmausbot_resource_grants
(owner_id, bot_id, host_id, workspace_id, permissions, version)
VALUES ($1, $2, $3, $4, $5, 1)
ON CONFLICT (owner_id, bot_id, host_id, workspace_id) DO NOTHING
RETURNING owner_id, bot_id, host_id, workspace_id, permissions, version, created_at, updated_at, revoked_at`,
			value.OwnerID, value.BotID, value.HostID, value.WorkspaceID, permissionValues)
	} else {
		row = s.pool.QueryRow(ctx, `UPDATE openmausbot_resource_grants
SET permissions=$5, version=version+1, updated_at=statement_timestamp(), revoked_at=NULL
WHERE owner_id=$1 AND bot_id=$2 AND host_id=$3 AND workspace_id=$4 AND version=$6 AND version < 9223372036854775807
RETURNING owner_id, bot_id, host_id, workspace_id, permissions, version, created_at, updated_at, revoked_at`,
			value.OwnerID, value.BotID, value.HostID, value.WorkspaceID, permissionValues, expectedVersion)
	}
	result, err := scanOpenMausBotResourceGrant(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotResourceGrant{}, domain.NewError(domain.CodeConflict, "openmausbot resource grant version changed")
	}
	if err != nil {
		return app.OpenMausBotResourceGrant{}, fmt.Errorf("put openmausbot resource grant: %w", err)
	}
	return result, nil
}

func (s *Store) RevokeOpenMausBotResourceGrant(ctx context.Context, ownerID, botID, hostID, workspaceID string, expectedVersion int64) (app.OpenMausBotResourceGrant, error) {
	if !validOpenMausBotResourceGrantTarget(ownerID, botID, hostID, workspaceID) || expectedVersion < 1 {
		return app.OpenMausBotResourceGrant{}, domain.InvalidArgument("grant", "OpenMausBot resource grant target or version is invalid")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotResourceGrant{}, fmt.Errorf("begin resource grant revocation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	value, err := scanOpenMausBotResourceGrant(tx.QueryRow(ctx, `UPDATE openmausbot_resource_grants
SET revoked_at=statement_timestamp(), version=version+1, updated_at=statement_timestamp()
WHERE owner_id=$1 AND bot_id=$2 AND host_id=$3 AND workspace_id=$4 AND version=$5 AND revoked_at IS NULL
  AND version < 9223372036854775807
RETURNING owner_id, bot_id, host_id, workspace_id, permissions, version, created_at, updated_at, revoked_at`,
		ownerID, botID, hostID, workspaceID, expectedVersion))
	if errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotResourceGrant{}, domain.NewError(domain.CodeConflict, "openmausbot resource grant version changed")
	}
	if err != nil {
		return app.OpenMausBotResourceGrant{}, fmt.Errorf("revoke openmausbot resource grant: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE openmausbot_resource_execution_sessions
SET state='revoked',lease_version=lease_version+1,lease_expires_at=statement_timestamp(),updated_at=statement_timestamp()
WHERE owner_id=$1 AND bot_id=$2 AND host_id=$3 AND workspace_id=$4 AND state='active'`, ownerID, botID, hostID, workspaceID); err != nil {
		return app.OpenMausBotResourceGrant{}, fmt.Errorf("revoke active resource execution sessions: %w", err)
	}
	if err := cancelOrQueueRevokedOpenMausBotResourceOperations(ctx, tx, ownerID, botID, hostID, workspaceID, expectedVersion); err != nil {
		return app.OpenMausBotResourceGrant{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotResourceGrant{}, fmt.Errorf("commit resource grant revocation: %w", err)
	}
	return value, nil
}

func validOpenMausBotResourceGrantTarget(ownerID, botID, hostID, workspaceID string) bool {
	return domain.ValidUserID(ownerID) && domain.ValidBotProfileID(botID) && domain.ValidHostID(hostID) && domain.ValidWorkspaceID(workspaceID)
}

func normalizeOpenMausBotResourceGrantPermissions(values []app.OpenMausBotResourcePermission) ([]app.OpenMausBotResourcePermission, error) {
	if len(values) == 0 || len(values) > 4 {
		return nil, domain.InvalidArgument("permissions", "one or more OpenMausBot resource permissions are required")
	}
	result := append([]app.OpenMausBotResourcePermission(nil), values...)
	for index, permission := range result {
		if !permission.Valid() {
			return nil, domain.InvalidArgument("permissions", "OpenMausBot resource permission is invalid")
		}
		for previous := 0; previous < index; previous++ {
			if result[previous] == permission {
				return nil, domain.InvalidArgument("permissions", "OpenMausBot resource permissions must be unique")
			}
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	return result, nil
}

func scanOpenMausBotResourceGrant(scanner openMausBotResourceGrantRowScanner) (app.OpenMausBotResourceGrant, error) {
	var value app.OpenMausBotResourceGrant
	var permissions []string
	var revokedAt pgtype.Timestamptz
	if err := scanner.Scan(&value.OwnerID, &value.BotID, &value.HostID, &value.WorkspaceID, &permissions,
		&value.Version, &value.CreatedAt, &value.UpdatedAt, &revokedAt); err != nil {
		return app.OpenMausBotResourceGrant{}, err
	}
	value.Permissions = make([]app.OpenMausBotResourcePermission, 0, len(permissions))
	for _, permission := range permissions {
		value.Permissions = append(value.Permissions, app.OpenMausBotResourcePermission(permission))
	}
	value.CreatedAt = value.CreatedAt.UTC()
	value.UpdatedAt = value.UpdatedAt.UTC()
	if revokedAt.Valid {
		revoked := revokedAt.Time.UTC()
		value.RevokedAt = &revoked
	}
	return value, nil
}
