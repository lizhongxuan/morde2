package app

import (
	"context"
	"strings"
	"testing"

	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type privateSkillRuntime struct {
	*openMausBotSettingsRuntimeStub
	writes       int
	owner, botID string
	change       OpenMausBotSettingsSkill
}

func (r *privateSkillRuntime) SetOpenMausBotSkill(_ context.Context, owner, botID string, change OpenMausBotSettingsSkill) error {
	r.writes++
	r.owner, r.botID, r.change = owner, botID, change
	return nil
}

func TestOpenMausBotPrivateSkillRequiresOwnerScopeAndMatchingRevision(t *testing.T) {
	service, runtime, principal, bot, _, _ := newOpenMausBotTaskServiceForTest(t)
	ctx := context.Background()
	revision := strings.Repeat("a", 64)
	writer := &privateSkillRuntime{openMausBotSettingsRuntimeStub: &openMausBotSettingsRuntimeStub{
		openMausBotTaskRuntimeStub: runtime,
		snapshot: OpenMausBotRuntimeSettingsSnapshot{BotID: bot.RuntimeID, SkillsComplete: true, Skills: []OpenMausBotSettingsSkill{
			{Name: "reviewed", Enabled: true, Revision: revision}, {Name: "pending"},
		}},
	}}
	service.runtime = writer
	pause := OpenMausBotSettingsSkill{Name: "reviewed", Revision: revision}
	apiKey := principal
	apiKey.Kind = identity.KindAPIKey
	if err := service.SetBotSkill(ctx, apiKey, bot.ID, pause); domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("principal without task scope: %v", err)
	}
	if err := service.SetBotSkill(ctx, openMausBotTestPrincipal("u8765432"), bot.ID, pause); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("foreign owner: %v", err)
	}
	for _, change := range []OpenMausBotSettingsSkill{
		{Name: "pending", Revision: revision, Enabled: true},
		{Name: "reviewed", Revision: strings.Repeat("b", 64)},
		{Name: "reviewed", Revision: revision, Enabled: true},
	} {
		if err := service.SetBotSkill(ctx, principal, bot.ID, change); domain.CodeOf(err) != domain.CodeConflict {
			t.Fatalf("invalid change to %s: %v", change.Name, err)
		}
	}
	if writer.writes != 0 {
		t.Fatal("a rejected request reached the runtime writer")
	}
	if err := service.SetBotSkill(ctx, principal, bot.ID, pause); err != nil {
		t.Fatal(err)
	}
	if writer.writes != 1 || writer.owner != principal.UserID || writer.botID != bot.RuntimeID || writer.change != pause {
		t.Fatal("unexpected private skill write")
	}
}
