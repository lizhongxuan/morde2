package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"morde/server/internal/domain"
)

type openMausBotSettingsRuntimeStub struct {
	*openMausBotTaskRuntimeStub
	snapshot OpenMausBotRuntimeSettingsSnapshot
	err      error
}

func (r *openMausBotSettingsRuntimeStub) GetOpenMausBotSettingsSnapshot(_ context.Context, _, botID string) (OpenMausBotRuntimeSettingsSnapshot, error) {
	if r.err != nil {
		return OpenMausBotRuntimeSettingsSnapshot{}, r.err
	}
	if r.snapshot.BotID == "" {
		r.snapshot.BotID = botID
	}
	return r.snapshot, nil
}

func TestOpenMausBotSettingsSummaryProjectsOnlyOwnerMappedFields(t *testing.T) {
	service, runtime, principal, bot, _, _ := newOpenMausBotTaskServiceForTest(t)
	settings := &openMausBotSettingsRuntimeStub{openMausBotTaskRuntimeStub: runtime,
		snapshot: OpenMausBotRuntimeSettingsSnapshot{BotID: bot.RuntimeID, ModelID: "claude-sonnet-5", SkillsComplete: true,
			MemoryIndexBytes: 24, Skills: []OpenMausBotSettingsSkill{{Name: "zeta", Enabled: false}, {Name: "alpha", Enabled: true}}}}
	service.runtime = settings

	value, err := service.GetSettingsSummary(context.Background(), principal, bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	if value.BotID != bot.ID || value.DisplayName != "Main" || value.ModelID != "claude-sonnet-5" || value.MemoryIndexBytes != 24 ||
		!value.SkillsComplete || len(value.Skills) != 2 || value.Skills[0].Name != "alpha" || value.Skills[1].Name != "zeta" {
		t.Fatalf("settings summary = %+v", value)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"runtime-private", "owner_id", "secret", "memory text", "connector", "command", "arguments"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("settings summary contains forbidden field or text %q: %s", forbidden, encoded)
		}
	}
}

func TestOpenMausBotSettingsSummaryIsOwnerScopedAndFailsClosed(t *testing.T) {
	service, runtime, principal, bot, _, _ := newOpenMausBotTaskServiceForTest(t)
	settings := &openMausBotSettingsRuntimeStub{openMausBotTaskRuntimeStub: runtime,
		snapshot: OpenMausBotRuntimeSettingsSnapshot{BotID: bot.RuntimeID, MemoryIndexBytes: 0}}
	service.runtime = settings
	if _, err := service.GetSettingsSummary(context.Background(), openMausBotTestPrincipal("u8765432"), bot.ID); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("foreign owner summary error = %v", err)
	}
	settings.snapshot.BotID = "bot_ffffffffffffffffffffffffffffffff"
	if _, err := service.GetSettingsSummary(context.Background(), principal, bot.ID); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("mismatched runtime identity error = %v", err)
	}
	settings.snapshot.BotID = bot.RuntimeID
	settings.snapshot.ModelID = "sk-test-secret-do-not-return"
	if _, err := service.GetSettingsSummary(context.Background(), principal, bot.ID); domain.CodeOf(err) != domain.CodeHostNotReady {
		t.Fatalf("secret-like model id error = %v", err)
	}
	settings.snapshot.ModelID = "model"
	settings.snapshot.MemoryIndexBytes = -1
	if _, err := service.GetSettingsSummary(context.Background(), principal, bot.ID); domain.CodeOf(err) != domain.CodeHostNotReady {
		t.Fatalf("negative memory bytes error = %v", err)
	}
}

func TestOpenMausBotSettingsSummaryRejectsAmbiguousSkills(t *testing.T) {
	service, runtime, principal, bot, _, _ := newOpenMausBotTaskServiceForTest(t)
	settings := &openMausBotSettingsRuntimeStub{openMausBotTaskRuntimeStub: runtime,
		snapshot: OpenMausBotRuntimeSettingsSnapshot{BotID: bot.RuntimeID, Skills: []OpenMausBotSettingsSkill{
			{Name: "private", Enabled: true}, {Name: "private", Enabled: false},
		}}}
	service.runtime = settings
	if _, err := service.GetSettingsSummary(context.Background(), principal, bot.ID); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("duplicate skills error = %v", err)
	}
	settings.snapshot.Skills = []OpenMausBotSettingsSkill{{Name: "Uppercase", Enabled: true}}
	if _, err := service.GetSettingsSummary(context.Background(), principal, bot.ID); domain.CodeOf(err) != domain.CodeHostNotReady {
		t.Fatalf("invalid skill name error = %v", err)
	}
}

var _ OpenMausBotSettingsRuntime = (*openMausBotSettingsRuntimeStub)(nil)

type modelBindingRuntime struct {
	*openMausBotTaskRuntimeStub
	calls [][3]string
}

func (r *modelBindingRuntime) OpenMausBotModelWriteEnabled() bool { return true }
func (r *modelBindingRuntime) SetOpenMausBotModel(_ context.Context, owner, bot, model string) error {
	r.calls = append(r.calls, [3]string{owner, bot, model})
	return nil
}

func TestOpenMausBotSetModelRequiresActiveOwnerMapping(t *testing.T) {
	service, runtime, principal, bot, _, _ := newOpenMausBotTaskServiceForTest(t)
	ctx := context.Background()
	if service.OpenMausBotModelWriteEnabled() {
		t.Fatal("read-only runtime offered writes")
	}
	writer := &modelBindingRuntime{openMausBotTaskRuntimeStub: runtime}
	service.runtime = writer
	if !service.OpenMausBotModelWriteEnabled() {
		t.Fatal("managed runtime missing")
	}
	if err := service.SetBotModel(ctx, openMausBotTestPrincipal("u8765432"), bot.ID, "p1234567"); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("foreign Bot: %v", err)
	}
	if err := service.SetBotModel(ctx, principal, bot.ID, "free-form-model"); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("arbitrary model: %v", err)
	}
	if err := service.SetBotModel(ctx, principal, bot.ID, "p1234567"); err != nil {
		t.Fatal(err)
	}
	if len(writer.calls) != 1 || writer.calls[0] != [3]string{principal.UserID, bot.RuntimeID, "p1234567"} {
		t.Fatalf("unexpected runtime target: %v", writer.calls)
	}
}
