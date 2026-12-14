package postgres

import (
	"context"
	"fmt"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/host"
)

var _ app.OpenMausBotResourceDelegationAuthorizer = (*Store)(nil)

// AuthorizeOpenMausBotResourceDelegation evaluates the Bot owner's current
// authority over the selected Host and Workspace on every call. One SQL
// statement keeps the identity, membership, Workspace and binding checks on
// the same PostgreSQL snapshot.
// Shared access maps read to workspace:file:read, terminal to terminal:control
// and UI to desktop:control. desktop:view and mcp:control do not authorize
// these actions; shared write remains denied because no file-write grant exists.
func (s *Store) AuthorizeOpenMausBotResourceDelegation(ctx context.Context, ownerID, botID, hostID, workspaceID string,
	permission app.OpenMausBotResourcePermission) error {
	if !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) || !domain.ValidHostID(hostID) ||
		!domain.ValidWorkspaceID(workspaceID) || !permission.Valid() {
		return openMausBotResourceDelegationDenied()
	}

	var allowed bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (
  SELECT 1
  FROM users AS actor
  JOIN bot_profiles AS profile
    ON profile.id=$2 AND profile.owner_id=actor.id AND profile.project_id IS NULL
   AND profile.scope_key='' AND profile.state='active'
  JOIN openmausbot_bot_mappings AS mapping
    ON mapping.bot_id=profile.id AND mapping.owner_id=profile.owner_id
   AND mapping.scope_key=profile.scope_key AND mapping.state='active'
  JOIN hosts AS h
    ON h.id=$3 AND h.deleted_at IS NULL AND h.state='running'
  JOIN users AS host_owner ON host_owner.id=h.owner_id AND host_owner.status='approved'
  JOIN workspace_bindings AS binding
    ON binding.host_id=h.id AND binding.workspace_id=$4 AND binding.owner_id=h.owner_id
   AND binding.state='active'
  JOIN workspaces AS w
    ON w.id=binding.workspace_id AND w.owner_id=binding.owner_id
   AND w.state='ready' AND w.deleted_at IS NULL
  WHERE actor.id=$1 AND actor.status='approved'
    AND CASE
      WHEN $5='write' THEN h.owner_id=actor.id AND NOT w.is_read_only
      WHEN h.owner_id=actor.id THEN TRUE
      WHEN $5='read' THEN EXISTS (
        SELECT 1 FROM host_members AS member
        WHERE member.host_id=h.id AND member.owner_id=h.owner_id AND member.user_id=actor.id
          AND member.revoked_at IS NULL AND $6=ANY(member.permissions)
      )
      WHEN $5='terminal' THEN EXISTS (
        SELECT 1 FROM host_members AS member
        WHERE member.host_id=h.id AND member.owner_id=h.owner_id AND member.user_id=actor.id
          AND member.revoked_at IS NULL AND $7=ANY(member.permissions)
      )
      WHEN $5='ui' THEN EXISTS (
        SELECT 1 FROM host_members AS member
        WHERE member.host_id=h.id AND member.owner_id=h.owner_id AND member.user_id=actor.id
          AND member.revoked_at IS NULL AND $8=ANY(member.permissions)
      )
      ELSE FALSE
    END
)`, ownerID, botID, hostID, workspaceID, string(permission), string(host.PermissionWorkspaceFileRead),
		string(host.PermissionTerminalControl), string(host.PermissionDesktopControl)).Scan(&allowed)
	if err != nil {
		return fmt.Errorf("authorize OpenMausBot resource delegation: %w", err)
	}
	if !allowed {
		return openMausBotResourceDelegationDenied()
	}
	return nil
}

func openMausBotResourceDelegationDenied() error {
	return domain.NewError(domain.CodeForbidden, "openmausbot resource action is not authorized")
}
