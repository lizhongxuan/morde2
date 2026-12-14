package api

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type OpenMausBotSettingsSummaryService interface {
	GetSettingsSummary(context.Context, identity.Principal, string) (app.OpenMausBotSettingsSummary, error)
}

type openMausBotSettingsSkillResponse struct {
	Revision string `json:"revision,omitempty"`
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
}

type openMausBotSettingsSummaryResponse struct {
	BotID            string                             `json:"bot_id"`
	DisplayName      string                             `json:"display_name"`
	ModelID          string                             `json:"model_id,omitempty"`
	Skills           []openMausBotSettingsSkillResponse `json:"skills"`
	SkillsComplete   bool                               `json:"skills_complete"`
	MemoryEnabled    *bool                              `json:"memory_enabled,omitempty"`
	MemoryIndexBytes int64                              `json:"memory_index_bytes"`
	Tools            []string                           `json:"tools"`
	ToolsAvailable   bool                               `json:"tools_available"`
	ToolsBlockedBy   []string                           `json:"tools_blocked_by"`
}

type openMausBotModelService interface {
	OpenMausBotModelWriteEnabled() bool
	SetBotModel(context.Context, identity.Principal, string, string) error
}

// The settings summary remains read-only. Model changes have a separate, narrow contract.
func registerOpenMausBotSettingsRoutes(group *gin.RouterGroup, service OpenMausBotSettingsSummaryService) {
	group.GET("/bots/:id/settings-summary", getOpenMausBotSettingsSummary(service))
	writer, _ := service.(openMausBotModelService)
	group.PATCH("/bots/:id/model", patchOpenMausBotModel(writer))
	memory, _ := service.(openMausBotMemoryService)
	group.PATCH("/bots/:id/memory-mode", patchOpenMausBotMemory(memory))
	skills, _ := service.(openMausBotSkillService)
	group.PATCH("/bots/:id/private-skills/:name", patchOpenMausBotSkill(skills))
}

func getOpenMausBotSettingsSummary(service OpenMausBotSettingsSummaryService) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot settings summaries are unavailable"))
			return
		}
		botID, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok {
			return
		}
		value, err := service.GetSettingsSummary(c.Request.Context(), principal, botID)
		if err != nil {
			writeError(c, err)
			return
		}
		response := openMausBotSettingsSummaryResponse{BotID: value.BotID, DisplayName: value.DisplayName,
			ModelID: value.ModelID, Skills: make([]openMausBotSettingsSkillResponse, 0, len(value.Skills)),
			SkillsComplete: value.SkillsComplete, MemoryEnabled: value.MemoryEnabled, MemoryIndexBytes: value.MemoryIndexBytes,
			Tools: []string{}, ToolsAvailable: false, ToolsBlockedBy: []string{"T09", "T10"}}
		for _, skill := range value.Skills {
			response.Skills = append(response.Skills, openMausBotSettingsSkillResponse{Name: skill.Name, Enabled: skill.Enabled, Revision: skill.Revision})
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, response)
	}
}

func patchOpenMausBotModel(service openMausBotModelService) gin.HandlerFunc {
	type selection struct {
		InstanceID string `json:"instanceId"`
		Model      string `json:"model"`
	}
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		id, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok {
			return
		}
		var body selection
		if !decodeStrictTaskJSON(c, &body) {
			return
		}
		if c.Request.URL.RawQuery != "" || body.InstanceID != "morde" || !domain.ValidModelConnectionID(body.Model) {
			writeError(c, domain.InvalidArgument("model", "Expected a Morde model connection"))
			return
		}
		if service == nil || !service.OpenMausBotModelWriteEnabled() {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "Managed model selection is unavailable"))
			return
		}
		if err := service.SetBotModel(c.Request.Context(), principal, id, body.Model); err != nil {
			writeError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"bot": gin.H{"id": id, "modelSelection": body}})
	}
}

type openMausBotMemoryService interface {
	SetBotMemory(context.Context, identity.Principal, string, bool) error
}

func patchOpenMausBotMemory(service openMausBotMemoryService) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		id, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok {
			return
		}
		var body struct {
			Enabled *bool `json:"enabled"`
		}
		if !decodeStrictTaskJSON(c, &body) {
			return
		}
		if body.Enabled == nil || c.Request.URL.RawQuery != "" || c.Request.URL.ForceQuery {
			writeError(c, domain.InvalidArgument("enabled", "Expected a boolean memory setting"))
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "Bot memory settings unavailable"))
			return
		}
		if err := service.SetBotMemory(c.Request.Context(), principal, id, *body.Enabled); err != nil {
			writeError(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	}
}

type openMausBotSkillService interface {
	SetBotSkill(context.Context, identity.Principal, string, app.OpenMausBotSettingsSkill) error
}

func patchOpenMausBotSkill(service openMausBotSkillService) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		id, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok {
			return
		}
		var body struct {
			Enabled  *bool  `json:"enabled"`
			Revision string `json:"revision"`
		}
		if !decodeStrictTaskJSON(c, &body) {
			return
		}
		if body.Enabled == nil || !app.ValidOpenMausBotDigest(body.Revision) || c.Request.URL.RawQuery != "" || c.Request.URL.ForceQuery {
			writeError(c, domain.InvalidArgument("skill", "Expected a private skill revision and enabled flag"))
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "Private skills unavailable"))
			return
		}
		if err := service.SetBotSkill(c.Request.Context(), principal, id, app.OpenMausBotSettingsSkill{Name: c.Param("name"), Enabled: *body.Enabled, Revision: body.Revision}); err != nil {
			writeError(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	}
}
