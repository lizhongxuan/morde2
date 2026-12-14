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

// registerOpenMausBotSettingsRoutes exposes an owner-scoped read-only
// projection. Tool details remain unavailable until T09/T10 contracts exist.
func registerOpenMausBotSettingsRoutes(group *gin.RouterGroup, service OpenMausBotSettingsSummaryService) {
	group.GET("/bots/:id/settings-summary", getOpenMausBotSettingsSummary(service))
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
