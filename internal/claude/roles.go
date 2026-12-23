package claude

import "strings"

// Cognitive roles: what an agent does in a turn, independent of the model tier behind it.
// A mode may bind each role to its own model and effort (Mode.Roles), layered over a global
// roles map. A role that neither layer sets inherits the legacy tier mapping.
const (
	RoleSupervisor = "supervisor" // plans and delegates (heavy tier)
	RoleScout      = "scout"      // read-only lookups and reconnaissance (mid tier)
	RoleExecutor   = "executor"   // edits by a ready plan (mid tier)
	RoleReviewer   = "reviewer"   // read-only diff review (mid tier)
	RoleUtility    = "utility"    // small mechanical jobs (light tier)
)

// Roles: every cognitive role, exactly five.
var Roles = []string{RoleSupervisor, RoleScout, RoleExecutor, RoleReviewer, RoleUtility}

// IsRole: name is one of the five roles.
func IsRole(name string) bool {
	for _, r := range Roles {
		if r == name {
			return true
		}
	}
	return false
}

// RoleBinding: a partial role override. An empty Model or Effort inherits the value below it
// (legacy mapping → global → mode); Thinking is nil unless set, so Thinking: false switches
// reasoning off explicitly. A nil *RoleBinding disables the role.
type RoleBinding struct {
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	Thinking *bool  `json:"thinking,omitempty"`
}

// ResolvedBinding: the effective binding of one role.
type ResolvedBinding struct {
	Role     string
	Tier     string
	Model    string
	Effort   string
	Thinking bool
	Disabled bool
}

// RoleForTier: the role a tier runs as: heavy→supervisor, mid→executor, light→utility.
func RoleForTier(tier string) string {
	switch tier {
	case "light":
		return RoleUtility
	case "mid":
		return RoleExecutor
	}
	return RoleSupervisor
}

// TierForRole: the legacy tier of a role: supervisor heavy; scout, executor and reviewer mid;
// utility light.
func TierForRole(role string) string {
	switch role {
	case RoleScout, RoleExecutor, RoleReviewer:
		return "mid"
	case RoleUtility:
		return "light"
	}
	return "heavy"
}

// legacyBinding: the role's binding from tiers, as before roles existed (supervisor heavy;
// scout/executor/reviewer mid; utility light). OpenCode models keep their "opencode:" prefix:
// they are never replaced by a Claude stand-in.
func legacyBinding(m Mode, role string) ResolvedBinding {
	tier := TierForRole(role)
	b := ResolvedBinding{Role: role, Tier: tier, Model: TierModel(m, tier), Effort: TierEffort(m, tier), Thinking: TierThinking(m, tier)}
	switch role {
	case RoleUtility:
		if m.OpenCodeLightModel != "" {
			b.Model = "opencode:" + strings.TrimPrefix(m.OpenCodeLightModel, "opencode:")
		}
	case RoleScout, RoleExecutor, RoleReviewer:
		if m.OpenCodeModel != "" {
			b.Model = "opencode:" + strings.TrimPrefix(m.OpenCodeModel, "opencode:")
		}
	}
	return b
}

// applyBinding: a partial override over a resolved binding. Empty strings inherit; a nil
// override disables the role. The legacy tier stays.
func applyBinding(b ResolvedBinding, o *RoleBinding) ResolvedBinding {
	if o == nil {
		b.Disabled = true
		return b
	}
	if o.Model != "" {
		b.Model = o.Model
	}
	if o.Effort != "" {
		b.Effort = o.Effort
	}
	if o.Thinking != nil {
		b.Thinking = *o.Thinking
	}
	return b
}

// applyLayer: the layer's entry for a role, when it has one. A present nil entry disables the
// role; an absent role inherits the value below.
func applyLayer(b ResolvedBinding, layer map[string]*RoleBinding, role string) ResolvedBinding {
	if o, ok := layer[role]; ok {
		return applyBinding(b, o)
	}
	return b
}

// ResolveBinding: the role's effective binding, in this order: the legacy tier mapping, then the
// global overrides (when given), then the mode's tier effort for the role's legacy tier
// (TierEffort(m, TierForRole(role)); an empty effort inherits the global layer), then the mode's
// partial overrides (Mode.Roles). The global and tier-effort layers apply only to a mode with
// explicit roles (Mode.Roles != nil): a mode without roles keeps the legacy behaviour.
// A nil binding switches the role off; empty strings inherit; Thinking=false is honoured.
func ResolveBinding(m Mode, role string, global map[string]*RoleBinding) ResolvedBinding {
	if !IsRole(role) {
		role = RoleSupervisor
	}
	b := legacyBinding(m, role)
	if m.Roles == nil {
		return b
	}
	b = applyLayer(b, global, role)
	if effort := TierEffort(m, TierForRole(role)); effort != "" {
		b.Effort = effort
	}
	return applyLayer(b, m.Roles, role)
}

// MergeRoles: the effective binding of every role, in role order, after the legacy mapping and
// the global and mode overrides. Neither argument is mutated. A mode without roles still gets
// its legacy bindings; the global layer is skipped for it.
func MergeRoles(m Mode, global map[string]*RoleBinding) map[string]ResolvedBinding {
	out := make(map[string]ResolvedBinding, len(Roles))
	for _, role := range Roles {
		out[role] = ResolveBinding(m, role, global)
	}
	return out
}
