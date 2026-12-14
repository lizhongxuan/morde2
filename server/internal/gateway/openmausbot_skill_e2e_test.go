package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

// Seed identical reviewed manifests outside the two workspaces. Import and
// approval are deliberately unavailable through the managed HTTP interface.
func seedManagedPrivateSkills(t *testing.T, root, botID string) string {
	t.Helper()
	workspace := filepath.Join(root, "workspaces", botID, "skills")
	manifest := make(map[string]any)
	for _, name := range []string{"reviewed", "pending"} {
		body := []byte("---\nname: " + name + "\ndescription: Local test\n---\nSynthetic instructions only.\n")
		dir := filepath.Join(workspace, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), body, 0o600); err != nil {
			t.Fatal(err)
		}
		manifest[name] = map[string]any{
			"description": "Local test", "enabled": name == "reviewed", "source": "fixture",
			"sha256": fmt.Sprintf("%x", sha256.Sum256(body)), "importedAt": "2026-01-01T00:00:00Z",
			"warnings": []string{}, "skippedFiles": []string{},
		}
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, "skill-state", botID)
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "skills.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(workspace, "reviewed")
}

func TestManagedOpenMausBotPrivateSkillLifecycle(t *testing.T) {
	if os.Getenv("MORDE_OPENMAUSBOT_MANAGER_E2E") != "1" {
		t.Skip("set MORDE_OPENMAUSBOT_MANAGER_E2E=1 to exercise an isolated local runtime")
	}
	const owner, first, second = openMausBotMessageTestOwner, openMausBotMessageTestBot, "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	project, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("settings must not call the model")
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(gateway.Close)
	manager, err := NewOpenMausBotManager(OpenMausBotManagerOptions{
		ProjectRoot: project, DataRoot: t.TempDir(), StartupTimeout: 45 * time.Second,
		ModelGatewayURL: gateway.URL + "/api/model/v1",
		ModelIDsForUser: func(string) ([]string, error) { return []string{"p1234567"}, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopTestManagerChildren(manager) })
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	root := filepath.Join(manager.dataRoot, openMausBotUserKey(owner), "data")
	for _, bot := range []string{first, second} {
		if _, err := manager.EnsureOpenMausBot(ctx, owner, bot, "Private skill", "Synthetic"); err != nil {
			t.Fatal(err)
		}
	}
	dir := seedManagedPrivateSkills(t, root, first)
	seedManagedPrivateSkills(t, root, second)
	read := func(t *testing.T, bot string, enabled, editable bool) string {
		t.Helper()
		snapshot, err := manager.GetOpenMausBotSettingsSnapshot(ctx, owner, bot)
		if err != nil || snapshot.BotID != bot || !snapshot.SkillsComplete || len(snapshot.Skills) != 2 {
			t.Fatalf("unexpected settings snapshot, err=%v, count=%d", err, len(snapshot.Skills))
		}
		skills := map[string]app.OpenMausBotSettingsSkill{}
		for _, skill := range snapshot.Skills {
			skills[skill.Name] = skill
		}
		if skills["pending"] != (app.OpenMausBotSettingsSkill{Name: "pending"}) {
			t.Fatal("unreviewed skill became available")
		}
		value := skills["reviewed"]
		if value.Name == "" || value.Enabled != enabled || (value.Revision != "") != editable {
			t.Fatalf("reviewed skill enabled=%t editable=%t", value.Enabled, value.Revision != "")
		}
		return value.Revision
	}
	change := func(t *testing.T, bot, name, revision string, enabled, allowed bool) {
		t.Helper()
		err := manager.SetOpenMausBotSkill(ctx, owner, bot, app.OpenMausBotSettingsSkill{
			Name: name, Revision: revision, Enabled: enabled,
		})
		if (allowed && err != nil) || (!allowed && domain.CodeOf(err) != domain.CodeConflict) {
			t.Fatalf("change %s to enabled=%t, expected allowed=%t, got %v", name, enabled, allowed, err)
		}
	}
	initial, other := read(t, first, true, true), read(t, second, true, true)
	if initial == other {
		t.Fatal("identical private skills shared a revision across Bots")
	}
	change(t, second, "reviewed", initial, false, false)
	change(t, first, "pending", initial, true, false)
	change(t, first, "reviewed", initial, false, true)
	paused := read(t, first, false, true)
	change(t, first, "reviewed", initial, true, false)
	change(t, first, "reviewed", paused, true, true)
	resumed := read(t, first, true, true)
	change(t, first, "reviewed", initial, false, false)
	change(t, first, "reviewed", resumed, false, true)
	current := read(t, first, false, true)
	change(t, first, "reviewed", paused, true, false)
	if read(t, second, true, true) != other {
		t.Fatal("a change affected another Bot")
	}
	t.Log("confirmed pause, resume, stale revision, unreviewed and cross-Bot rejection")

	original, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"SKILL.md", "extra.txt", "empty-dir", "symlink"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name)
			t.Cleanup(func() {
				var cleanupErr error
				if name == "SKILL.md" {
					cleanupErr = os.WriteFile(path, original, 0o600)
				} else {
					cleanupErr = os.Remove(path)
				}
				if cleanupErr != nil {
					t.Error(cleanupErr)
				}
			})
			var err error
			switch name {
			case "empty-dir":
				err = os.Mkdir(path, 0o700)
			case "symlink":
				err = os.Symlink(filepath.Join(dir, "SKILL.md"), path)
			default:
				err = os.WriteFile(path, []byte("changed while paused"), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			change(t, first, "reviewed", current, true, false)
			read(t, first, false, false)
		})
	}
	change(t, first, "reviewed", current, true, true)
	read(t, first, true, true)
}
