package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"selfide/internal/store"
)

func TestUpgradePermissions(t *testing.T) {
	old := M{"id": "auto", "permissionMode": "acceptEdits", "allowedTools": []any{"Bash", "WebFetch", "WebSearch"}}
	upgradePermissions(old)
	if old["permissionMode"] != "auto" || len(old["allowedTools"].([]any)) != 0 {
		t.Fatal(old)
	}
	empty := M{"id": "x", "permissionMode": "default", "allowedTools": []any{}}
	upgradePermissions(empty)
	if empty["permissionMode"] != "auto" {
		t.Fatal(empty)
	}
	// Explicit read-only setups are kept.
	ro := M{"id": "analysis", "permissionMode": "default", "allowedTools": []any{"Read"}}
	upgradePermissions(ro)
	if ro["permissionMode"] != "default" {
		t.Fatal(ro)
	}
	plan := M{"id": "plan", "permissionMode": "plan", "allowedTools": []any{}}
	upgradePermissions(plan)
	if plan["permissionMode"] != "plan" {
		t.Fatal(plan)
	}
}

// Old configs written before the cascade (no routing, no midModel) get the new defaults on load.
func TestModesMigrateRouting(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".self_ide")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	old := `[{"id":"auto","label":"Auto","heavyModel":"opus","lightModel":"haiku"},{"id":"mine","label":"Mine"}]`
	if err := os.WriteFile(filepath.Join(dir, "modes.json"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	s := New()
	for _, m := range s.GetModes("") {
		if m["builtin"] == true { // built-in modes carry their own routing (lead agents: off)
			continue
		}
		if m["routing"] != "auto" {
			t.Fatalf("mode %v: routing = %v, want auto", m["id"], m["routing"])
		}
		if m["id"] == "auto" && (m["heavyModel"] != "" || m["lightModel"] != "") {
			t.Fatal("old per-mode models must follow the global defaults:", m)
		}
	}
	heavy, mid, light := s.DefaultModels()
	if heavy != "opus" || mid != "sonnet" || light != "haiku" {
		t.Fatal(heavy, mid, light)
	}
	// Ollama is opt-in: no model and no preference by default (Apple Intelligence answers).
	if url, model, prefer := s.Ollama(); url == "" || model != "" || prefer {
		t.Fatal("ollama defaults:", url, model, prefer)
	}
	if on, _ := Dig(s.Get(), "routing", "logDecisions").(bool); on {
		t.Fatal("routing log must stay opt-in")
	}
}

func TestModesMigrateLegacyRoleBindings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".self_ide")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	old := `[{"id":"legacy","label":"Legacy","heavyModel":"opus","midModel":"mid-custom","lightModel":"light-custom",` +
		`"effort":"medium","efforts":{"heavy":"high","mid":"xhigh","light":"low"},` +
		`"thinking":{"heavy":true,"mid":false,"light":true},"custom":"preserve"}]`
	path := filepath.Join(dir, "modes.json")
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}

	modes := New().GetModes("")
	mode := findByID(modes, "legacy")
	roles := objectMap(mode["roles"])
	if len(roles) != 5 {
		t.Fatalf("migrated roles = %#v, want five", roles)
	}
	checks := map[string]M{
		"supervisor": {"model": "", "effort": "high", "thinking": true},
		"scout":      {"model": "mid-custom", "effort": "xhigh", "thinking": false},
		"executor":   {"model": "mid-custom", "effort": "xhigh", "thinking": false},
		"reviewer":   {"model": "mid-custom", "effort": "xhigh", "thinking": false},
		"utility":    {"model": "light-custom", "effort": "low", "thinking": true},
	}
	for role, want := range checks {
		if got := objectMap(roles[role]); !equalJSON(got, want) {
			t.Errorf("%s binding = %#v, want %#v", role, got, want)
		}
	}
	if mode["custom"] != "preserve" {
		t.Fatalf("custom field = %v, want preserve", mode["custom"])
	}

	var saved []M
	if !store.ReadJSON(path, &saved) {
		t.Fatal("migrated modes were not saved")
	}
	savedMode := findByID(saved, "legacy")
	if len(objectMap(savedMode["roles"])) != 5 {
		t.Fatalf("saved roles = %#v", savedMode["roles"])
	}
	if migrateLegacyModeRoles(savedMode) {
		t.Fatal("a second migration should be a no-op")
	}
}

func TestProjectModesMigrateLegacyRoleBindings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	project := t.TempDir()
	configDir := filepath.Join(project, ".self_ide")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(configDir, "modes.json")
	old := `[{"id":"code","label":"Project Code","heavyModel":"project-heavy","midModel":"project-mid","lightModel":"project-light"}]`
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}

	mode := findByID(New().GetModes(project), "code")
	roles := objectMap(mode["roles"])
	if objectMap(roles["supervisor"])["model"] != "project-heavy" ||
		objectMap(roles["scout"])["model"] != "project-mid" ||
		objectMap(roles["utility"])["model"] != "project-light" {
		t.Fatalf("project role migration = %#v", roles)
	}
	var saved []M
	if !store.ReadJSON(path, &saved) || len(objectMap(findByID(saved, "code")["roles"])) != 5 {
		t.Fatal("project modes migration was not persisted")
	}
}

func TestModesKeepExplicitRoleConfiguration(t *testing.T) {
	explicit := M{"id": "explicit", "roles": nil, "heavyModel": "legacy-heavy"}
	if migrateLegacyModeRoles(explicit) {
		t.Fatal("explicit roles key must not be migrated")
	}
	if explicit["roles"] != nil {
		t.Fatalf("explicit roles changed: %#v", explicit["roles"])
	}
}

func equalJSON(a, b any) bool {
	left, err := json.Marshal(a)
	if err != nil {
		return false
	}
	right, err := json.Marshal(b)
	if err != nil {
		return false
	}
	return string(left) == string(right)
}

func TestPipelineValidation(t *testing.T) {
	ok := []M{{"id": "x", "permissionMode": "default", "pipeline": map[string]any{
		"pre_check": map[string]any{"enabled": true, "agent": "analyst", "on_fail": "warn"},
		"execution": map[string]any{"agent": "code", "parallel": true, "max_parallel": 2},
	}}}
	if err := checkModes(ok); err != nil {
		t.Fatal(err)
	}
	for _, p := range []map[string]any{
		{"pre_check": map[string]any{"enabled": true}},
		{"post_check": map[string]any{"enabled": true, "agent": "verifier", "on_fail": "block"}},
		{"middle": map[string]any{}},
		{"execution": map[string]any{"max_parallel": 20}},
	} {
		if err := checkModes([]M{{"id": "x", "permissionMode": "default", "pipeline": p}}); err == nil {
			t.Fatalf("must reject %v", p)
		}
	}
}
