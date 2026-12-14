package app

import (
	"context"
	"sort"
	"strings"
	"unicode/utf8"

	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

const (
	openMausBotSettingsSkillLimit = 256
	openMausBotSettingsMaxBytes   = int64(1 << 40)
)

type OpenMausBotSettingsSkill struct {
	Revision string
	Name     string
	Enabled  bool
}

// OpenMausBotRuntimeSettingsSnapshot contains only upstream fields allowed in
// the settings summary. It has no settings, memory text, tools, connectors or
// secret fields.
type OpenMausBotRuntimeSettingsSnapshot struct {
	BotID            string
	ModelID          string
	Skills           []OpenMausBotSettingsSkill
	SkillsComplete   bool
	MemoryEnabled    *bool
	MemoryIndexBytes int64
}

// OpenMausBotSettingsRuntime is a read-only runtime port. It has no mutation
// methods by design.
type OpenMausBotSettingsRuntime interface {
	GetOpenMausBotSettingsSnapshot(context.Context, string, string) (OpenMausBotRuntimeSettingsSnapshot, error)
}

type OpenMausBotSettingsSummary struct {
	BotID            string
	DisplayName      string
	ModelID          string
	Skills           []OpenMausBotSettingsSkill
	SkillsComplete   bool
	MemoryEnabled    *bool
	MemoryIndexBytes int64
}

func (s *OpenMausBotService) GetSettingsSummary(ctx context.Context, principal identity.Principal, botID string) (OpenMausBotSettingsSummary, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskRead); err != nil {
		return OpenMausBotSettingsSummary{}, err
	}
	bot, err := s.activeBot(ctx, principal.UserID, botID)
	if err != nil {
		return OpenMausBotSettingsSummary{}, err
	}
	runtime, ok := s.runtime.(OpenMausBotSettingsRuntime)
	if !ok {
		return OpenMausBotSettingsSummary{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot settings summaries are unavailable")
	}
	snapshot, err := runtime.GetOpenMausBotSettingsSnapshot(ctx, principal.UserID, bot.RuntimeID)
	if err != nil {
		return OpenMausBotSettingsSummary{}, openMausBotUnavailable(err)
	}
	if snapshot.BotID != bot.RuntimeID {
		return OpenMausBotSettingsSummary{}, domain.NewError(domain.CodeConflict, "OpenMausBot returned a different Bot identity")
	}
	if snapshot.MemoryIndexBytes < 0 || snapshot.MemoryIndexBytes > openMausBotSettingsMaxBytes {
		return OpenMausBotSettingsSummary{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned invalid memory metadata")
	}
	if snapshot.ModelID != "" && !validOpenMausBotSettingsModelID(snapshot.ModelID) {
		return OpenMausBotSettingsSummary{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid model identifier")
	}
	if !utf8.ValidString(bot.Name) || utf8.RuneCountInString(bot.Name) < 1 || utf8.RuneCountInString(bot.Name) > 80 ||
		containsOpenMausBotCredentialMarker(bot.Name) {
		return OpenMausBotSettingsSummary{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot Bot has an invalid display name")
	}
	if len(snapshot.Skills) > openMausBotSettingsSkillLimit {
		return OpenMausBotSettingsSummary{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned too many skills")
	}

	skills := make([]OpenMausBotSettingsSkill, 0, len(snapshot.Skills))
	seen := make(map[string]struct{}, len(snapshot.Skills))
	for _, skill := range snapshot.Skills {
		if !validOpenMausBotSettingsSkillName(skill.Name) {
			return OpenMausBotSettingsSummary{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid skill name")
		}
		if _, duplicate := seen[skill.Name]; duplicate {
			return OpenMausBotSettingsSummary{}, domain.NewError(domain.CodeConflict, "OpenMausBot returned duplicate skill names")
		}
		seen[skill.Name] = struct{}{}
		skills = append(skills, skill)
	}
	sort.SliceStable(skills, func(i, j int) bool { return skills[i].Name < skills[j].Name })

	return OpenMausBotSettingsSummary{BotID: bot.ID, DisplayName: bot.Name, ModelID: snapshot.ModelID,
		Skills: skills, SkillsComplete: snapshot.SkillsComplete, MemoryEnabled: snapshot.MemoryEnabled, MemoryIndexBytes: snapshot.MemoryIndexBytes}, nil
}

func validOpenMausBotSettingsModelID(value string) bool {
	if len(value) < 1 || len(value) > 200 || !utf8.ValidString(value) || strings.TrimSpace(value) != value ||
		strings.ContainsAny(value, "\x00\r\n\t ") {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || strings.ContainsRune("._:/@+-[]", r) {
			continue
		}
		return false
	}
	lower := strings.ToLower(value)
	if containsOpenMausBotCredentialMarker(lower) {
		return false
	}
	for _, prefix := range []string{"api-key-", "api_key-"} {
		if strings.HasPrefix(lower, prefix) {
			return false
		}
	}
	return true
}

func containsOpenMausBotCredentialMarker(value string) bool {
	lower := strings.ToLower(value)
	if strings.Contains(lower, "bearer ") {
		return true
	}
	for _, marker := range []string{"sk-", "rk-", "pk-", "ghp_", "gho_", "ghu_", "ghs_", "ghr_", "xoxb-", "xoxp-", "xoxa-", "xoxr-", "xoxs-", "aiza"} {
		for offset := 0; offset < len(lower); {
			relative := strings.Index(lower[offset:], marker)
			if relative < 0 {
				break
			}
			start := offset + relative
			rest := lower[start+len(marker):]
			length := 0
			for index := 0; index < len(rest); index++ {
				char := rest[index]
				if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') || char == '_' || char == '-' {
					length++
					continue
				}
				break
			}
			if length >= 12 {
				return true
			}
			offset = start + len(marker)
		}
	}
	return false
}

func validOpenMausBotSettingsSkillName(value string) bool {
	if len(value) < 1 || len(value) > 64 || containsOpenMausBotCredentialMarker(value) {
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

// Model binding is the only writable setting exposed by this port.
type OpenMausBotModelWriter interface {
	OpenMausBotModelWriteEnabled() bool
	SetOpenMausBotModel(ctx context.Context, ownerID, botID, modelID string) error
}

func (s *OpenMausBotService) OpenMausBotModelWriteEnabled() bool {
	if s == nil {
		return false
	}
	writer, ok := s.runtime.(OpenMausBotModelWriter)
	return ok && writer.OpenMausBotModelWriteEnabled()
}

func (s *OpenMausBotService) SetBotModel(ctx context.Context, principal identity.Principal, botID, modelID string) error {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskSubmit); err != nil {
		return err
	}
	if !domain.ValidModelConnectionID(modelID) {
		return domain.InvalidArgument("model", "Expected a Morde connection identifier")
	}
	bot, err := s.activeBot(ctx, principal.UserID, botID)
	if err != nil {
		return err
	}
	writer, ok := s.runtime.(OpenMausBotModelWriter)
	if !ok || !writer.OpenMausBotModelWriteEnabled() {
		return domain.NewError(domain.CodeHostNotReady, "Managed model selection is unavailable")
	}
	if err := writer.SetOpenMausBotModel(ctx, principal.UserID, bot.RuntimeID, modelID); err != nil {
		return openMausBotUnavailable(err)
	}
	return nil
}

type OpenMausBotMemoryWriter interface {
	SetOpenMausBotMemory(context.Context, string, string, bool) error
}

func (s *OpenMausBotService) SetBotMemory(ctx context.Context, principal identity.Principal, botID string, enabled bool) error {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskSubmit); err != nil {
		return err
	}
	bot, err := s.activeBot(ctx, principal.UserID, botID)
	if err != nil {
		return err
	}
	writer, ok := s.runtime.(OpenMausBotMemoryWriter)
	if !ok {
		return domain.NewError(domain.CodeHostNotReady, "Bot memory settings are unavailable")
	}
	if err := writer.SetOpenMausBotMemory(ctx, principal.UserID, bot.RuntimeID, enabled); err != nil {
		return openMausBotUnavailable(err)
	}
	return nil
}

type openMausBotSkillWriter interface {
	SetOpenMausBotSkill(context.Context, string, string, OpenMausBotSettingsSkill) error
}

func (s *OpenMausBotService) SetBotSkill(ctx context.Context, principal identity.Principal, botID string, change OpenMausBotSettingsSkill) error {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskSubmit); err != nil {
		return err
	}
	if !validOpenMausBotSettingsSkillName(change.Name) || !ValidOpenMausBotDigest(change.Revision) {
		return domain.InvalidArgument("skill", "Invalid private skill selection")
	}
	writer, ok := s.runtime.(openMausBotSkillWriter)
	if !ok {
		return domain.NewError(domain.CodeHostNotReady, "Private skill changes unavailable")
	}
	summary, err := s.GetSettingsSummary(ctx, principal, botID)
	if err != nil {
		return err
	}
	for _, skill := range summary.Skills {
		if skill.Name == change.Name && skill.Revision == change.Revision && skill.Enabled != change.Enabled {
			bot, err := s.activeBot(ctx, principal.UserID, botID)
			if err != nil {
				return err
			}
			if err := writer.SetOpenMausBotSkill(ctx, principal.UserID, bot.RuntimeID, change); err != nil {
				return openMausBotUnavailable(err)
			}
			return nil
		}
	}
	return domain.NewError(domain.CodeConflict, "Private skill is no longer available")
}
