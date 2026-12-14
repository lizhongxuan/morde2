package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

// OpenMausBotResourceGrantService manages per-Bot grants. The app service
// validates the owner, current Host/Workspace access and every permission.
type OpenMausBotResourceGrantService interface {
	List(context.Context, identity.Principal, string) ([]app.OpenMausBotResourceGrant, error)
	Put(context.Context, identity.Principal, app.PutOpenMausBotResourceGrantCommand) (app.OpenMausBotResourceGrant, error)
	Revoke(context.Context, identity.Principal, app.RevokeOpenMausBotResourceGrantCommand) (app.OpenMausBotResourceGrant, error)
}

type putOpenMausBotResourceGrantRequest struct {
	Permissions     []app.OpenMausBotResourcePermission `json:"permissions"`
	ExpectedVersion *int64                              `json:"expected_version"`
}

type openMausBotResourceGrantResponse struct {
	BotID       string                              `json:"bot_id"`
	HostID      string                              `json:"host_id"`
	WorkspaceID string                              `json:"workspace_id"`
	Permissions []app.OpenMausBotResourcePermission `json:"permissions"`
	Version     int64                               `json:"version"`
	CreatedAt   time.Time                           `json:"created_at"`
	UpdatedAt   time.Time                           `json:"updated_at"`
	RevokedAt   *time.Time                          `json:"revoked_at"`
}

type openMausBotResourceGrantPageResponse struct {
	BotID string                             `json:"bot_id"`
	Items []openMausBotResourceGrantResponse `json:"items"`
}

func registerOpenMausBotResourceGrantRoutes(group *gin.RouterGroup, service OpenMausBotResourceGrantService) {
	group.GET("/bots/:id/resource-grants", listOpenMausBotResourceGrants(service))
	group.PUT("/bots/:id/resource-grants/:host_id/:workspace_id", putOpenMausBotResourceGrant(service))
	group.DELETE("/bots/:id/resource-grants/:host_id/:workspace_id", revokeOpenMausBotResourceGrant(service))
}

func listOpenMausBotResourceGrants(service OpenMausBotResourceGrantService) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot resource grants are unavailable"))
			return
		}
		if c.Request.URL.RawQuery != "" {
			writeError(c, domain.InvalidArgument("query", "unexpected query parameters"))
			return
		}
		botID, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok {
			return
		}
		grants, err := service.List(c.Request.Context(), principal, botID)
		if err != nil {
			writeError(c, err)
			return
		}
		response := openMausBotResourceGrantPageResponse{BotID: botID, Items: make([]openMausBotResourceGrantResponse, 0, len(grants))}
		for _, grant := range grants {
			if grant.BotID != botID {
				writeError(c, domain.NewError(domain.CodeInternal, "OpenMausBot resource grant has an invalid Bot identity"))
				return
			}
			response.Items = append(response.Items, openMausBotResourceGrantResponseFrom(grant))
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, response)
	}
}

func putOpenMausBotResourceGrant(service OpenMausBotResourceGrantService) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot resource grants are unavailable"))
			return
		}
		if c.Request.URL.RawQuery != "" {
			writeError(c, domain.InvalidArgument("query", "unexpected query parameters"))
			return
		}
		botID, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok {
			return
		}
		hostID, ok := safeIDParam(c, "host_id", "host_id", domain.ValidHostID)
		if !ok {
			return
		}
		workspaceID, ok := safeIDParam(c, "workspace_id", "workspace_id", domain.ValidWorkspaceID)
		if !ok {
			return
		}
		var body putOpenMausBotResourceGrantRequest
		if !decodeStrictJSON(c, &body) {
			return
		}
		if body.ExpectedVersion == nil || *body.ExpectedVersion < 0 {
			writeError(c, domain.InvalidArgument("expected_version", "a non-negative expected resource grant version is required"))
			return
		}
		// Keep the public grant contract aligned with the currently available
		// read-only execution tools. Never silently downgrade a mixed request.
		for _, permission := range body.Permissions {
			if !permission.Valid() {
				writeError(c, domain.InvalidArgument("permissions", "unknown resource permission"))
				return
			}
			if permission != app.OpenMausBotResourceRead {
				writeError(c, domain.NewError(domain.CodeForbidden, "this runtime only permits read grants"))
				return
			}
		}
		grant, err := service.Put(c.Request.Context(), principal, app.PutOpenMausBotResourceGrantCommand{
			BotID: botID, HostID: hostID, WorkspaceID: workspaceID, Permissions: body.Permissions,
			ExpectedVersion: *body.ExpectedVersion,
		})
		if err != nil {
			writeError(c, err)
			return
		}
		if grant.BotID != botID || grant.HostID != hostID || grant.WorkspaceID != workspaceID || grant.RevokedAt != nil {
			writeError(c, domain.NewError(domain.CodeInternal, "OpenMausBot resource grant result does not match the request"))
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, openMausBotResourceGrantResponseFrom(grant))
	}
}

func revokeOpenMausBotResourceGrant(service OpenMausBotResourceGrantService) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot resource grants are unavailable"))
			return
		}
		botID, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok {
			return
		}
		hostID, ok := safeIDParam(c, "host_id", "host_id", domain.ValidHostID)
		if !ok {
			return
		}
		workspaceID, ok := safeIDParam(c, "workspace_id", "workspace_id", domain.ValidWorkspaceID)
		if !ok {
			return
		}
		expectedVersion, err := parseOpenMausBotResourceExpectedVersion(c.Request.URL.RawQuery)
		if err != nil {
			writeError(c, err)
			return
		}
		grant, err := service.Revoke(c.Request.Context(), principal, app.RevokeOpenMausBotResourceGrantCommand{
			BotID: botID, HostID: hostID, WorkspaceID: workspaceID, ExpectedVersion: expectedVersion,
		})
		if err != nil {
			writeError(c, err)
			return
		}
		if grant.BotID != botID || grant.HostID != hostID || grant.WorkspaceID != workspaceID || grant.RevokedAt == nil {
			writeError(c, domain.NewError(domain.CodeInternal, "OpenMausBot resource revocation does not match the request"))
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, openMausBotResourceGrantResponseFrom(grant))
	}
}

func parseOpenMausBotResourceExpectedVersion(rawQuery string) (int64, error) {
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return 0, domain.InvalidArgument("expected_version", "resource grant query parameters are invalid")
	}
	for key := range values {
		if key != "expected_version" {
			return 0, domain.InvalidArgument("query", "unexpected query parameters")
		}
	}
	items := values["expected_version"]
	if len(items) != 1 {
		return 0, domain.InvalidArgument("expected_version", "a single positive resource grant version is required")
	}
	version, err := strconv.ParseInt(items[0], 10, 64)
	if err != nil || version < 1 {
		return 0, domain.InvalidArgument("expected_version", "a single positive resource grant version is required")
	}
	return version, nil
}

func openMausBotResourceGrantResponseFrom(value app.OpenMausBotResourceGrant) openMausBotResourceGrantResponse {
	return openMausBotResourceGrantResponse{
		BotID: value.BotID, HostID: value.HostID, WorkspaceID: value.WorkspaceID,
		Permissions: append([]app.OpenMausBotResourcePermission(nil), value.Permissions...), Version: value.Version,
		CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt, RevokedAt: value.RevokedAt,
	}
}
