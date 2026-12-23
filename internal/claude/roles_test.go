package claude

import (
	"encoding/json"
	"testing"
)

func boolPtr(b bool) *bool { return &b }

// Legacy: without a roles key, each role inherits its tier.
func TestResolveBindingLegacyTiers(t *testing.T) {
	m := Mode{HeavyModel: "heavy-id", MidModel: "mid-id", LightModel: "light-id"}
	cases := map[string]string{
		RoleSupervisor: "heavy-id",
		RoleScout:      "mid-id",
		RoleExecutor:   "mid-id",
		RoleReviewer:   "mid-id",
		RoleUtility:    "light-id",
	}
	for role, want := range cases {
		b := ResolveBinding(m, role, nil)
		if b.Disabled {
			t.Errorf("%s: legacy binding must not be disabled", role)
		}
		if b.Model != want {
			t.Errorf("%s: got %q, want %q", role, b.Model, want)
		}
	}
}

// Mid roles fall back to the heavy model when midModel is empty.
func TestResolveBindingLegacyMidToHeavy(t *testing.T) {
	m := Mode{HeavyModel: "heavy-id", LightModel: "light-id"}
	for _, role := range []string{RoleScout, RoleExecutor, RoleReviewer} {
		if b := ResolveBinding(m, role, nil); b.Model != "heavy-id" {
			t.Errorf("%s: got %q, want heavy-id", role, b.Model)
		}
	}
}

// Effort and thinking for a role come from its tier.
func TestResolveBindingLegacyEffortThinking(t *testing.T) {
	m := Mode{HeavyModel: "h", MidModel: "m", LightModel: "l",
		Efforts:  map[string]string{"mid": "high", "light": "low"},
		Thinking: map[string]bool{"mid": true}}
	if b := ResolveBinding(m, RoleExecutor, nil); b.Effort != "high" || !b.Thinking {
		t.Errorf("executor: got effort=%q thinking=%v, want high/true", b.Effort, b.Thinking)
	}
	if b := ResolveBinding(m, RoleUtility, nil); b.Effort != "low" || b.Thinking {
		t.Errorf("utility: got effort=%q thinking=%v, want low/false", b.Effort, b.Thinking)
	}
}

// OpenCode models drive the mid and light roles.
func TestResolveBindingOpenCode(t *testing.T) {
	m := Mode{HeavyModel: "heavy-id", MidModel: "mid-id", LightModel: "light-id",
		OpenCodeModel: "deepseek/chat", OpenCodeLightModel: "deepseek/lite"}
	for _, role := range []string{RoleScout, RoleExecutor, RoleReviewer} {
		if b := ResolveBinding(m, role, nil); b.Model != "opencode:deepseek/chat" {
			t.Errorf("%s: got %q, want opencode:deepseek/chat", role, b.Model)
		}
	}
	if b := ResolveBinding(m, RoleUtility, nil); b.Model != "opencode:deepseek/lite" {
		t.Errorf("utility: got %q, want opencode:deepseek/lite", b.Model)
	}
	if b := ResolveBinding(m, RoleSupervisor, nil); b.Model != "heavy-id" {
		t.Errorf("supervisor: got %q, want heavy-id", b.Model)
	}
}

// An id that already carries the prefix is not doubled.
func TestResolveBindingOpenCodePrefixKept(t *testing.T) {
	m := Mode{HeavyModel: "h", OpenCodeModel: "opencode:deepseek/chat"}
	if b := ResolveBinding(m, RoleExecutor, nil); b.Model != "opencode:deepseek/chat" {
		t.Errorf("got %q, want opencode:deepseek/chat", b.Model)
	}
}

// JSON: a missing roles key is nil; an explicit {} is a non-nil empty map.
func TestModeRolesJSON(t *testing.T) {
	var missing Mode
	if err := json.Unmarshal([]byte(`{"id":"code"}`), &missing); err != nil {
		t.Fatal(err)
	}
	if missing.Roles != nil {
		t.Fatalf("missing roles: got %#v, want nil", missing.Roles)
	}
	var empty Mode
	if err := json.Unmarshal([]byte(`{"id":"code","roles":{}}`), &empty); err != nil {
		t.Fatal(err)
	}
	if empty.Roles == nil {
		t.Fatal("roles {}: got nil, want a non-nil empty map")
	}
	if len(empty.Roles) != 0 {
		t.Fatalf("roles {}: got %d entries, want 0", len(empty.Roles))
	}
}

// A binding in the mode's roles map overrides the legacy mapping for that role only.
func TestResolveBindingModeOverridesLegacy(t *testing.T) {
	var m Mode
	if err := json.Unmarshal([]byte(`{"heavyModel":"heavy-id","midModel":"mid-id","lightModel":"light-id",`+
		`"roles":{"executor":{"model":"x","effort":"low","thinking":true}}}`), &m); err != nil {
		t.Fatal(err)
	}
	b := ResolveBinding(m, RoleExecutor, nil)
	if b.Disabled || b.Model != "x" || b.Effort != "low" || !b.Thinking {
		t.Errorf("executor: got %#v, want model=x effort=low thinking=true", b)
	}
	if b := ResolveBinding(m, RoleUtility, nil); b.Model != "light-id" {
		t.Errorf("utility: got %q, want light-id", b.Model)
	}
}

// Layer order for effort: legacy tier → global → mode tier effort → explicit mode role override.
// A global high on the supervisor must not win over the mode's own tier effort.
func TestResolveBindingEffortLayerOrder(t *testing.T) {
	global := map[string]*RoleBinding{RoleSupervisor: {Effort: "high"}}

	// Mode tier effort is set: it overrides the global role effort.
	var m Mode
	if err := json.Unmarshal([]byte(`{"heavyModel":"heavy-id","roles":{},`+
		`"efforts":{"heavy":"low"}}`), &m); err != nil {
		t.Fatal(err)
	}
	if b := ResolveBinding(m, RoleSupervisor, global); b.Effort != "low" {
		t.Errorf("mode tier effort: got %q, want low (over global high)", b.Effort)
	}

	// No mode tier effort: the global effort is inherited.
	var inherit Mode
	if err := json.Unmarshal([]byte(`{"heavyModel":"heavy-id","roles":{}}`), &inherit); err != nil {
		t.Fatal(err)
	}
	if b := ResolveBinding(inherit, RoleSupervisor, global); b.Effort != "high" {
		t.Errorf("inherited global effort: got %q, want high", b.Effort)
	}
}

// An explicit mode role override still sits above the mode tier effort.
func TestResolveBindingRoleOverrideAboveTierEffort(t *testing.T) {
	var m Mode
	if err := json.Unmarshal([]byte(`{"heavyModel":"heavy-id","roles":{"supervisor":{"effort":"max"}},`+
		`"efforts":{"heavy":"low","mid":"low"}}`), &m); err != nil {
		t.Fatal(err)
	}
	global := map[string]*RoleBinding{RoleSupervisor: {Effort: "high"}}
	if b := ResolveBinding(m, RoleSupervisor, global); b.Effort != "max" {
		t.Errorf("role override: got %q, want max (over global high and tier low)", b.Effort)
	}
	// A role without its own override takes the mode tier effort, not the global one.
	if b := ResolveBinding(m, RoleExecutor, map[string]*RoleBinding{RoleExecutor: {Effort: "high"}}); b.Effort != "low" {
		t.Errorf("executor: got %q, want low", b.Effort)
	}
}

// An explicit null disables only that role; the rest stay enabled.
func TestResolveBindingNullDisables(t *testing.T) {
	var m Mode
	if err := json.Unmarshal([]byte(`{"heavyModel":"heavy-id","roles":{"utility":null}}`), &m); err != nil {
		t.Fatal(err)
	}
	if b := ResolveBinding(m, RoleUtility, nil); !b.Disabled {
		t.Errorf("utility: got %#v, want disabled", b)
	}
	for _, role := range []string{RoleSupervisor, RoleScout, RoleExecutor, RoleReviewer} {
		if b := ResolveBinding(m, role, nil); b.Disabled {
			t.Errorf("%s: must not be disabled", role)
		}
	}
}

// Thinking:false switches reasoning off explicitly.
func TestApplyBindingThinkingFalse(t *testing.T) {
	b := applyBinding(ResolvedBinding{Thinking: true}, &RoleBinding{Thinking: boolPtr(false)})
	if b.Thinking {
		t.Error("thinking: got true, want false")
	}
}

// MergeRoles resolves all five roles, applying global then mode overrides.
func TestMergeRoles(t *testing.T) {
	var m Mode
	if err := json.Unmarshal([]byte(`{"heavyModel":"heavy-id","midModel":"mid-id","lightModel":"light-id",`+
		`"roles":{"reviewer":{"model":"mode-reviewer"}}}`), &m); err != nil {
		t.Fatal(err)
	}
	global := map[string]*RoleBinding{RoleScout: {Model: "global-scout"}}
	got := MergeRoles(m, global)
	if len(got) != len(Roles) {
		t.Fatalf("got %d roles, want %d", len(got), len(Roles))
	}
	want := map[string]string{
		RoleSupervisor: "heavy-id",
		RoleScout:      "global-scout",
		RoleExecutor:   "mid-id",
		RoleReviewer:   "mode-reviewer",
		RoleUtility:    "light-id",
	}
	for role, model := range want {
		if got[role].Model != model {
			t.Errorf("%s: got %q, want %q", role, got[role].Model, model)
		}
	}
}

// A mode without roles keeps its legacy bindings and skips the global layer.
func TestMergeRolesLegacySkipsGlobal(t *testing.T) {
	m := Mode{HeavyModel: "heavy-id", MidModel: "mid-id", LightModel: "light-id"}
	global := map[string]*RoleBinding{RoleExecutor: {Model: "global-executor"}}
	got := MergeRoles(m, global)
	if got[RoleExecutor].Model != "mid-id" {
		t.Errorf("executor: got %q, want mid-id (global skipped)", got[RoleExecutor].Model)
	}
	if got[RoleSupervisor].Model != "heavy-id" {
		t.Errorf("supervisor: got %q, want heavy-id", got[RoleSupervisor].Model)
	}
}
