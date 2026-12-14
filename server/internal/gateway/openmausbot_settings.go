package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"unicode/utf8"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

const openMausBotSettingsSkillWireLimit = 4096

// GetOpenMausBotSettingsSnapshot reads three narrowly scoped runtime DTOs and
// projects only the fields approved for Morde's read-only settings summary.
func (m *OpenMausBotManager) GetOpenMausBotSettingsSnapshot(ctx context.Context, ownerID, botID string) (app.OpenMausBotRuntimeSettingsSnapshot, error) {
	if !domain.ValidBotProfileID(botID) {
		return app.OpenMausBotRuntimeSettingsSnapshot{}, errors.New("OpenMausBot Bot id is invalid")
	}

	botResponse, status, err := m.doForUser(ctx, ownerID, http.MethodGet, "/api/bots/"+botID+"?messages=0", nil)
	if err != nil {
		return app.OpenMausBotRuntimeSettingsSnapshot{}, err
	}
	if status == http.StatusNotFound {
		return app.OpenMausBotRuntimeSettingsSnapshot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	if status != http.StatusOK {
		return app.OpenMausBotRuntimeSettingsSnapshot{}, fmt.Errorf("OpenMausBot settings Bot read returned status %d", status)
	}
	var botEnvelope struct {
		Bot struct {
			ID             string `json:"id"`
			ModelSelection *struct {
				Model string `json:"model"`
			} `json:"modelSelection"`
		} `json:"bot"`
	}
	if err := decodeOpenMausBotJSON(botResponse, &botEnvelope); err != nil || botEnvelope.Bot.ID != botID {
		return app.OpenMausBotRuntimeSettingsSnapshot{}, errors.New("OpenMausBot returned an invalid settings Bot identity")
	}
	modelID := ""
	if botEnvelope.Bot.ModelSelection != nil {
		modelID = botEnvelope.Bot.ModelSelection.Model
	}

	skillResponse, status, err := m.doForUser(ctx, ownerID, http.MethodGet, "/api/bots/"+botID+"/skills", nil)
	if err != nil {
		return app.OpenMausBotRuntimeSettingsSnapshot{}, err
	}
	if status == http.StatusNotFound {
		return app.OpenMausBotRuntimeSettingsSnapshot{}, domain.NewError(domain.CodeNotFound, "Bot skills not found")
	}
	if status != http.StatusOK {
		return app.OpenMausBotRuntimeSettingsSnapshot{}, fmt.Errorf("OpenMausBot settings skills read returned status %d", status)
	}
	var skillsEnvelope struct {
		Skills  json.RawMessage `json:"skills"`
		Library json.RawMessage `json:"library"`
	}
	if err := decodeOpenMausBotJSON(skillResponse, &skillsEnvelope); err != nil || !isOpenMausBotJSONArray(skillsEnvelope.Skills) {
		return app.OpenMausBotRuntimeSettingsSnapshot{}, errors.New("OpenMausBot returned an invalid skills summary")
	}
	skillsComplete := skillsEnvelope.Library != nil
	if skillsComplete && !isOpenMausBotJSONArray(skillsEnvelope.Library) {
		return app.OpenMausBotRuntimeSettingsSnapshot{}, errors.New("OpenMausBot returned an invalid skills library marker")
	}
	var wireSkills []struct {
		Name    string `json:"name"`
		Enabled *bool  `json:"enabled"`
		Origin  string `json:"origin"`
	}
	if err := json.Unmarshal(skillsEnvelope.Skills, &wireSkills); err != nil {
		return app.OpenMausBotRuntimeSettingsSnapshot{}, fmt.Errorf("decode OpenMausBot settings skills: %w", err)
	}
	if len(wireSkills) > openMausBotSettingsSkillWireLimit {
		return app.OpenMausBotRuntimeSettingsSnapshot{}, errors.New("OpenMausBot returned too many skills")
	}
	skills := make([]app.OpenMausBotSettingsSkill, 0)
	for _, skill := range wireSkills {
		// The upstream skills collection mixes Bot-owned, shared library,
		// imported-global, native and project skills. Only the explicit private
		// origin is a reliable Bot-owned signal.
		if skill.Origin != "private" {
			continue
		}
		if skill.Enabled == nil || !validOpenMausBotSettingsSkillName(skill.Name) {
			return app.OpenMausBotRuntimeSettingsSnapshot{}, errors.New("OpenMausBot returned an invalid Bot-owned skill")
		}
		skills = append(skills, app.OpenMausBotSettingsSkill{Name: skill.Name, Enabled: *skill.Enabled})
	}

	memoryResponse, status, err := m.doForUser(ctx, ownerID, http.MethodGet, "/api/bots/"+botID+"/memory/capacity", nil)
	if err != nil {
		return app.OpenMausBotRuntimeSettingsSnapshot{}, err
	}
	if status == http.StatusNotFound {
		return app.OpenMausBotRuntimeSettingsSnapshot{}, domain.NewError(domain.CodeNotFound, "Bot memory metadata not found")
	}
	if status != http.StatusOK {
		return app.OpenMausBotRuntimeSettingsSnapshot{}, fmt.Errorf("OpenMausBot settings memory read returned status %d", status)
	}
	var memoryEnvelope struct {
		Index *struct {
			Bytes *int64 `json:"bytes"`
		} `json:"index"`
	}
	if err := decodeOpenMausBotJSON(memoryResponse, &memoryEnvelope); err != nil || memoryEnvelope.Index == nil || memoryEnvelope.Index.Bytes == nil ||
		*memoryEnvelope.Index.Bytes < 0 {
		return app.OpenMausBotRuntimeSettingsSnapshot{}, errors.New("OpenMausBot returned invalid memory metadata")
	}

	return app.OpenMausBotRuntimeSettingsSnapshot{BotID: botID, ModelID: modelID, Skills: skills,
		SkillsComplete:   skillsComplete,
		MemoryIndexBytes: *memoryEnvelope.Index.Bytes}, nil
}

func validOpenMausBotSettingsSkillName(value string) bool {
	if len(value) < 1 || len(value) > 64 || !utf8.ValidString(value) {
		return false
	}
	for index := range value {
		char := value[index]
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') || (char == '-' && index > 0 && index < len(value)-1) {
			continue
		}
		return false
	}
	return true
}

var _ app.OpenMausBotSettingsRuntime = (*OpenMausBotManager)(nil)
