package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
)

const routineAuthorizationPath = "/model/v1/openmausbot/routine-capability"

type OpenMausBotRoutineAuthority interface {
	Authorize(context.Context, app.OpenMausBotRoutineScope, string) (string, error)
	BindActive(context.Context, string) (app.OpenMausBotRoutineModelCapability, error)
}

func routineBearer(value string) string {
	parts := strings.Fields(value)
	if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") && strings.HasPrefix(parts[1], app.OpenMausBotRoutineModelCapabilityPrefix) {
		return parts[1]
	}
	return ""
}

func localRoutineRequest(c *gin.Context) bool {
	for _, header := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-IP", "Cookie"} {
		if len(c.Request.Header.Values(header)) != 0 {
			return false
		}
	}
	return localOpenMausBotModelRequest(c.Request.RemoteAddr, false)
}

func (h *api) authorizeRoutine(c *gin.Context) {
	bridge := c.Request.Header.Values("X-Morde-OpenMausBot-Capability")
	if h.deps.RoutineAuthority == nil || !localRoutineRequest(c) || len(bridge) != 1 || bridge[0] == "" ||
		len(c.Request.Header.Values("Authorization")) != 0 || c.Request.URL.RawQuery != "" {
		unauthenticated(c)
		return
	}
	var request struct {
		OwnerID   string `json:"ownerId"`
		BotID     string `json:"botId"`
		RoutineID string `json:"routineId"`
		RunID     string `json:"runId"`
		ThreadID  string `json:"threadId"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2048)
	if !decodeStrictOpenMausBotRoutineJSON(c, &request) {
		return
	}
	token, err := h.deps.RoutineAuthority.Authorize(c.Request.Context(), app.OpenMausBotRoutineScope{
		OwnerID: request.OwnerID, RuntimeBotID: request.BotID, RoutineID: request.RoutineID, RunID: request.RunID, ThreadID: request.ThreadID,
	}, bridge[0])
	if err != nil || token == "" {
		unauthenticated(c)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"capability": token})
}
