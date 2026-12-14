package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"morde/server/internal/app"
	"morde/server/internal/domain/project"
)

func (s *Store) GetOpenMausBotProjectSpace(ctx context.Context, actorID, projectID string) (app.OpenMausBotProjectSpace, error) {
	var result app.OpenMausBotProjectSpace
	err := s.WithTx(ctx, func(tx pgx.Tx) error {
		_, member, err := lockProjectForActorInTx(ctx, tx, actorID, projectID, project.RoleViewer, false)
		if err != nil {
			return err
		}
		result = app.OpenMausBotProjectSpace{ProjectID: projectID, ActorID: actorID, Role: member.Role}
		err = tx.QueryRow(ctx, `SELECT s.space_id::text,EXISTS(SELECT 1 FROM project_budgets b WHERE b.project_id=s.project_id)
            FROM openmausbot_project_spaces s
            JOIN openmausbot_project_memberships m ON m.project_id=s.project_id AND m.actor_id=$2
            WHERE s.project_id=$1 FOR SHARE OF s,m`, projectID, actorID).Scan(&result.SpaceID, &result.BudgetConfigured)
		if errors.Is(err, pgx.ErrNoRows) {
			return projectNotFound()
		}
		if err != nil {
			return fmt.Errorf("read project space: %w", err)
		}
		return nil
	})
	if err != nil {
		return app.OpenMausBotProjectSpace{}, err
	}
	return result, nil
}
