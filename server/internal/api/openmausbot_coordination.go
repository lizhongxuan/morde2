package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
)

const coordinationAuthorizationPath = "/model/v1/openmausbot/coordination-capability"

type OpenMausBotCoordinationAuthority interface {
	Authorize(context.Context, string, string, string) (app.OpenMausBotCoordinationGrant, error)
	BindActive(context.Context, string) (app.OpenMausBotModelCapability, string, error)
}

func coordinationBearer(value string) string {
	parts := strings.Fields(value)
	if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") && strings.HasPrefix(parts[1], app.OpenMausBotCoordinationPrefix) {
		return parts[1]
	}
	return ""
}

func (h *api) authorizeCoordination(c *gin.Context) {
	bridge := c.Request.Header.Values("X-Morde-OpenMausBot-Capability")
	if h.deps.CoordinationAuthority == nil || !localRoutineRequest(c) || len(bridge) != 1 || bridge[0] == "" ||
		len(c.Request.Header.Values("Authorization")) != 0 || c.Request.URL.RawQuery != "" {
		unauthenticated(c)
		return
	}
	var request struct {
		OwnerID     string `json:"ownerId"`
		ExecutionID string `json:"executionId"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
	if !decodeStrictOpenMausBotRoutineJSON(c, &request) {
		return
	}
	grant, err := h.deps.CoordinationAuthority.Authorize(c.Request.Context(), request.OwnerID, request.ExecutionID, bridge[0])
	if err != nil {
		unauthenticated(c)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, grant)
}
