package api

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
)

const modelRenewalPath = "/model/v1/openmausbot/renew-capability"

type openMausBotModelRenewer interface {
	Renew(context.Context, string, string, app.OpenMausBotRenewalRuntime) (string, error)
}

func (h *api) renewModelCapability(c *gin.Context) {
	bridge := c.Request.Header.Values("X-Morde-OpenMausBot-Capability")
	current := c.Request.Header.Values("X-Morde-Model-Capability")
	service, ok := h.deps.OpenMausBotModelCapabilities.(openMausBotModelRenewer)
	runtime, active := h.deps.OpenMausBotModelExecutions.(app.OpenMausBotRenewalRuntime)
	if !ok || !active || !localRoutineRequest(c) || len(bridge) != 1 || len(current) != 1 ||
		len(c.Request.Header.Values("Authorization")) != 0 || c.Request.URL.RawQuery != "" ||
		c.Request.ContentLength != 0 || len(c.Request.TransferEncoding) != 0 {
		unauthenticated(c)
		return
	}
	next, err := service.Renew(c.Request.Context(), current[0], bridge[0], runtime)
	if err != nil || next == "" {
		unauthenticated(c)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"capability": next})
}
