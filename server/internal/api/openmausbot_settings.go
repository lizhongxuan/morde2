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
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

type openMausBotSettingsSummaryResponse struct {
	BotID            string                             `json:"bot_id"`
	DisplayName      string                             `json:"display_name"`
	ModelID          string                             `json:"model_id,omitempty"`
	Skills           []openMausBotSettingsSkillResponse `json:"skills"`
	SkillsComplete   bool                               `json:"skills_complete"`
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
			SkillsComplete: value.SkillsComplete, MemoryIndexBytes: value.MemoryIndexBytes,
			Tools: []string{}, ToolsAvailable: false, ToolsBlockedBy: []string{"T09", "T10"}}
		for _, skill := range value.Skills {
			response.Skills = append(response.Skills, openMausBotSettingsSkillResponse{Name: skill.Name, Enabled: skill.Enabled})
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
