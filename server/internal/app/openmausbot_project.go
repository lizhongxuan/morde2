package app

import (
	"context"

	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
	"morde/server/internal/domain/project"
)

// OpenMausBotProjectSpace is a membership snapshot. Its ID is public to
// members and is never accepted as proof of authority.
type OpenMausBotProjectSpace struct {
	ProjectID, SpaceID, ActorID string
	Role                        project.Role
	BudgetConfigured            bool
}

type OpenMausBotProjectSpaceStore interface {
	GetOpenMausBotProjectSpace(context.Context, string, string) (OpenMausBotProjectSpace, error)
}

type OpenMausBotProjectService struct {
	store  OpenMausBotProjectSpaceStore
	access ProjectAccessChecker
}

func NewOpenMausBotProjectService(store OpenMausBotProjectSpaceStore, access ProjectAccessChecker) *OpenMausBotProjectService {
	return &OpenMausBotProjectService{store: store, access: access}
}

// ReadOpenMausBotProjectSpace applies the same minimum role as GetBudget.
// Current membership is independently rechecked under the database lock.
func (s *OpenMausBotProjectService) ReadOpenMausBotProjectSpace(ctx context.Context, principal identity.Principal, projectID string) (OpenMausBotProjectSpace, error) {
	var empty OpenMausBotProjectSpace
	if s == nil || s.store == nil || s.access == nil || ctx == nil {
		return empty, domain.NewError(domain.CodeHostNotReady, "project space unavailable")
	}
	if err := validateProjectPrincipal(principal); err != nil {
		return empty, err
	}
	member, err := s.access.RequireAccess(ctx, principal, projectID, project.RoleViewer)
	if err != nil {
		return empty, err
	}
	value, err := s.store.GetOpenMausBotProjectSpace(ctx, principal.UserID, projectID)
	if err != nil {
		return empty, err
	}
	if !project.ValidID(projectID) || member.UserID != principal.UserID || member.ProjectID != projectID || member.Role != value.Role ||
		!project.ValidRole(value.Role) || value.ActorID != principal.UserID || value.ProjectID != projectID || !domain.ValidServiceInstanceID(value.SpaceID) {
		return empty, domain.NewError(domain.CodeNotFound, "project space unavailable")
	}
	return value, nil
}
