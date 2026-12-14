package api

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
	"morde/server/internal/domain/project"
)

type OpenMausBotProjectReader interface {
	ReadOpenMausBotProjectSpace(context.Context, identity.Principal, string) (app.OpenMausBotProjectSpace, error)
}

// RegisterOpenMausBotProjectRoutes mounts a read-only comparison of identity
// and project budget configuration. It cannot open a conversation or activate a writer.
func RegisterOpenMausBotProjectRoutes(group *gin.RouterGroup, reader OpenMausBotProjectReader) {
	group.GET("/projects/:id/openmausbot/space", func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		projectID, ok := safeID(c, "project_id", project.ValidID)
		if !ok {
			return
		}
		if c.Request.ContentLength != 0 || c.Request.URL.RawQuery != "" {
			writeError(c, domain.InvalidArgument("project_id", "project space takes no body or query"))
			return
		}
		if reader == nil {
			serviceUnavailable(c)
			return
		}
		value, err := reader.ReadOpenMausBotProjectSpace(c.Request.Context(), principal, projectID)
		if err != nil {
			writeError(c, err)
			return
		}
		if value.ActorID != principal.UserID || value.ProjectID != projectID || !domain.ValidServiceInstanceID(value.SpaceID) || !project.ValidRole(value.Role) {
			writeError(c, domain.NewError(domain.CodeNotFound, "project space unavailable"))
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"project_id": value.ProjectID, "space_id": value.SpaceID, "actor_id": value.ActorID, "role": value.Role,
			"budget_configured": value.BudgetConfigured, "conversation_enabled": false,
		})
	})
}
