package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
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

type managedBotModel struct {
	InstanceID string `json:"instanceId"`
	Model      string `json:"model"`
}

func (m *OpenMausBotManager) OpenMausBotModelWriteEnabled() bool {
	return m != nil && m.modelGatewayURL != "" && (m.modelCatalogForUser != nil || m.modelIDsForUser != nil)
}

// HasOpenMausBotCreationModel mirrors the managed runtime's default selection requirement.
func (m *OpenMausBotManager) HasOpenMausBotCreationModel(ownerID string) (bool, error) {
	if !m.OpenMausBotModelWriteEnabled() {
		return false, nil
	}
	catalog, err := m.availableModelCatalog(ownerID)
	return len(catalog.ModelIDs) != 0, err
}

// SetOpenMausBotModel never forwards a caller-supplied provider, credential or endpoint.
// Verify the persisted selection separately so a stale write response cannot confirm a change.
func (m *OpenMausBotManager) SetOpenMausBotModel(ctx context.Context, ownerID, botID, modelID string) error {
	if !m.OpenMausBotModelWriteEnabled() {
		return domain.NewError(domain.CodeHostNotReady, "Managed model selection is unavailable")
	}
	if !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) || !domain.ValidModelConnectionID(modelID) {
		return domain.InvalidArgument("model", "Invalid Bot model selection")
	}
	catalog, err := m.availableModelCatalog(ownerID)
	if err != nil {
		return err
	}
	if !slices.Contains(catalog.ModelIDs, modelID) {
		return domain.NewError(domain.CodeForbidden, "Model is unavailable for this user")
	}
	selection := managedBotModel{InstanceID: "morde", Model: modelID}
	payload, err := json.Marshal(selection)
	if err != nil {
		return err
	}
	path := "/api/bots/" + botID
	_, status, err := m.doForUser(ctx, ownerID, http.MethodPatch, path+"/model", payload)
	if err != nil {
		return err
	}
	switch status {
	case http.StatusOK:
	case http.StatusNotFound:
		return domain.NewError(domain.CodeNotFound, "Bot not found")
	case http.StatusBadRequest, http.StatusConflict:
		return domain.NewError(domain.CodeConflict, "Bot model selection changed")
	default:
		return errors.New("OpenMausBot model update failed")
	}
	data, status, err := m.doForUser(ctx, ownerID, http.MethodGet, path+"?messages=0", nil)
	if err != nil {
		return err
	}
	var result struct {
		Bot struct {
			ID        string          `json:"id"`
			Selection managedBotModel `json:"modelSelection"`
		} `json:"bot"`
	}
	if status != http.StatusOK || decodeOpenMausBotJSON(data, &result) != nil {
		return errors.New("cannot verify OpenMausBot model selection")
	}
	if result.Bot.ID != botID || result.Bot.Selection != selection {
		return domain.NewError(domain.CodeConflict, "Bot model selection could not be confirmed")
	}
	return nil
}
