package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"selfide/internal/agentcfg"
	"selfide/internal/store"
)

// Rules for hand-edited configs; a file that breaks them is not applied (the last valid one stays).

var permissionModes = []string{"", "auto", "default", "plan", "acceptEdits", "dontAsk", "bypassPermissions"}

func init() {
	store.RegisterValidator("settings.json", validateSettings)
	store.RegisterValidator("project.json", mustObject)
	store.RegisterValidator("defaults.json", validateDefaults)
	store.RegisterValidator("modes.json", func(b []byte) error { return validateModes(b) })
	store.RegisterValidator("commands.json", validateCommands)
	store.RegisterValidator("modes-removed.json", func(b []byte) error {
		var v []string
		if json.Unmarshal(b, &v) != nil {
			return errors.New("must be a list of mode ids")
		}
		return nil
	})
	store.RegisterValidator("keymap.json", func(b []byte) error {
		var v map[string][]string
		if json.Unmarshal(b, &v) != nil {
			return errors.New(`must be {"action": ["key", ...]}`)
		}
		return nil
	})
}

func mustObject(b []byte) error {
	var v map[string]any
	if json.Unmarshal(b, &v) != nil {
		return errors.New("must be a JSON object")
	}
	return nil
}

// validateSettings: a JSON object; "roles" is optional (legacy configs without roles are valid).
func validateSettings(b []byte) error {
	var raw map[string]json.RawMessage
	if json.Unmarshal(b, &raw) != nil || raw == nil {
		return errors.New("must be a JSON object")
	}
	v, err := decodeRoles(raw)
	if err != nil {
		return err
	}
	return validateRolesField("role", v)
}

// Roles are the five built-in agent roles; a value is null (disabled) or a binding object.
var roleNames = []string{"supervisor", "scout", "executor", "reviewer", "utility"}
var effortLevels = []string{"", "low", "medium", "high", "xhigh", "max"}

// decodeRoles re-decodes the "roles" member of an object (nil when absent).
func decodeRoles(raw map[string]json.RawMessage) (any, error) {
	r, has := raw["roles"]
	if !has {
		return nil, nil
	}
	var v any
	if json.Unmarshal(r, &v) != nil {
		return nil, errors.New("roles must be a JSON object")
	}
	return v, nil
}

// validateRolesField checks roles: absent (legacy) and null are valid; an object maps known roles to
// null or a binding {model:string ("" inherits), effort:"",low,medium,high,xhigh,max, thinking:bool}.
func validateRolesField(prefix string, v any) error {
	if v == nil {
		return nil
	}
	roles, ok := v.(M)
	if !ok {
		return fmt.Errorf("%s: roles must be a JSON object", prefix)
	}
	for name, bv := range roles {
		if !slices.Contains(roleNames, name) {
			return fmt.Errorf("%s %q: unknown role", prefix, name)
		}
		if bv == nil {
			continue
		}
		bind, ok := bv.(M)
		if !ok {
			return fmt.Errorf("%s %q: must be null or an object", prefix, name)
		}
		for k := range bind {
			if k != "model" && k != "effort" && k != "thinking" {
				return fmt.Errorf("%s %q: unknown field %q", prefix, name, k)
			}
		}
		// An empty model means "inherit from the mode/global default".
		if _, ok := strField(bind, "model"); !ok {
			return fmt.Errorf("%s %q: \"model\" must be text", prefix, name)
		}
		if e, ok := strField(bind, "effort"); !ok || !slices.Contains(effortLevels, e) {
			return fmt.Errorf(`%s %q: effort must be one of "", low, medium, high, xhigh, max`, prefix, name)
		}
		if t, has := bind["thinking"]; has && t != nil {
			if _, ok := t.(bool); !ok {
				return fmt.Errorf("%s %q: \"thinking\" must be true or false", prefix, name)
			}
		}
	}
	return nil
}

func strField(m M, k string) (string, bool) {
	v, has := m[k]
	if !has || v == nil {
		return "", true
	}
	s, ok := v.(string)
	return s, ok
}

func strListField(m M, k string) bool {
	v, has := m[k]
	if !has || v == nil {
		return true
	}
	arr, ok := v.([]any)
	if !ok {
		return false
	}
	for _, x := range arr {
		if _, ok := x.(string); !ok {
			return false
		}
	}
	return true
}

func validateModes(b []byte) error {
	var list []M
	if json.Unmarshal(b, &list) != nil {
		return errors.New("must be a list of modes")
	}
	return checkModes(list)
}

func checkModes(list []M) error {
	seen := map[string]bool{}
	for i, m := range list {
		id, ok := strField(m, "id")
		if !ok || id == "" {
			return fmt.Errorf("mode #%d: \"id\" is required", i+1)
		}
		if seen[id] {
			return fmt.Errorf("mode %q: duplicate id", id)
		}
		seen[id] = true
		if pm, ok := strField(m, "permissionMode"); !ok || !slices.Contains(permissionModes, pm) {
			return fmt.Errorf("mode %q: permissionMode must be one of auto, default, plan, acceptEdits, dontAsk, bypassPermissions", id)
		}
		for _, k := range []string{"label", "prefix", "suffix", "heavyModel", "lightModel", "midModel", "routing"} {
			if _, ok := strField(m, k); !ok {
				return fmt.Errorf("mode %q: %q must be text", id, k)
			}
		}
		if r, _ := strField(m, "routing"); r != "" && r != "off" && r != "auto" {
			return fmt.Errorf("mode %q: routing must be off or auto", id)
		}
		if p, _ := strField(m, "primary"); p != "" && p != "heavy" && p != "mid" && p != "light" {
			return fmt.Errorf("mode %q: primary must be heavy, mid or light", id)
		}
		for _, k := range []string{"minTier", "maxTier"} {
			if p, _ := strField(m, k); p != "" && p != "heavy" && p != "mid" && p != "light" {
				return fmt.Errorf("mode %q: %s must be heavy, mid or light", id, k)
			}
		}
		rank := map[string]int{"light": 0, "mid": 1, "heavy": 2}
		lo, _ := strField(m, "minTier")
		hi, _ := strField(m, "maxTier")
		if lo != "" && hi != "" && rank[lo] > rank[hi] {
			return fmt.Errorf("mode %q: minTier (%s) is above maxTier (%s)", id, lo, hi)
		}
		for _, k := range []string{"allowedTools", "disallowedTools", "bashAllowlist", "tools", "integrations"} {
			if !strListField(m, k) {
				return fmt.Errorf("mode %q: %q must be a list of strings", id, k)
			}
		}
		if err := validateRolesField(fmt.Sprintf("mode %q", id), m["roles"]); err != nil {
			return err
		}
		if err := validatePipeline(id, m["pipeline"]); err != nil {
			return err
		}
	}
	return nil
}

// validatePipeline: the mode's pre_check → execution → post_check block (agentcfg.Pipeline), strict:
// an unknown key or on_fail value is an error, not a silently skipped stage.
func validatePipeline(id string, v any) error {
	if v == nil {
		return nil
	}
	b, _ := json.Marshal(v)
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var p agentcfg.Pipeline
	if err := dec.Decode(&p); err != nil {
		return fmt.Errorf("mode %q: pipeline: %v", id, err)
	}
	check := func(name string, s *agentcfg.Stage, allowed ...string) error {
		if s == nil {
			return nil
		}
		if s.Enabled && s.Agent == "" && name != "post_check" {
			return fmt.Errorf("mode %q: pipeline.%s is enabled without an agent", id, name)
		}
		if s.OnFail != "" && !slices.Contains(allowed, s.OnFail) {
			return fmt.Errorf("mode %q: pipeline.%s.on_fail must be one of %s", id, name, strings.Join(allowed, ", "))
		}
		return nil
	}
	if err := check("pre_check", p.PreCheck, "block", "warn"); err != nil {
		return err
	}
	if err := check("post_check", p.PostCheck, "report", "fix"); err != nil {
		return err
	}
	if e := p.Execution; e != nil && (e.MaxParallel < 0 || e.MaxParallel > 8) {
		return fmt.Errorf("mode %q: pipeline.execution.max_parallel must be 0..8", id)
	}
	return nil
}

// ModeWarnings lists non-fatal problems of a mode, resolved against the effective heavy/mid models:
// a supervisor that can edit but has no distinct mid model silently loses implementer and reviewer.
func ModeWarnings(m M, heavy, mid string) []string {
	var out []string
	if sup, _ := m["supervisor"].(bool); !sup || toStr(m["permissionMode"]) == "plan" {
		return out
	}
	h, md := toStr(m["heavyModel"]), toStr(m["midModel"])
	if h == "" {
		h = heavy
	}
	if md == "" {
		md = mid
	}
	if md == "" || md == h {
		out = append(out, fmt.Sprintf("mode %q: mid model is empty or equals heavy; implementer/reviewer will not be created", toStr(m["id"])))
	}
	return out
}

func validateCommands(b []byte) error {
	var list []M
	if json.Unmarshal(b, &list) != nil {
		return errors.New("must be a list of commands")
	}
	return checkCommands(list)
}

func checkCommands(list []M) error {
	ids, names := map[string]bool{}, map[string]bool{}
	for i, c := range list {
		id, _ := strField(c, "id")
		name, _ := strField(c, "name")
		if id == "" || name == "" {
			return fmt.Errorf("command #%d: \"id\" and \"name\" are required", i+1)
		}
		if ids[id] || names[name] {
			return fmt.Errorf("command /%s: duplicate id or name", name)
		}
		ids[id], names[name] = true, true
		kind, _ := strField(c, "kind")
		if kind != "" && kind != "prompt" && kind != "checklist" {
			return fmt.Errorf("command /%s: kind must be prompt or checklist", name)
		}
		if kind != "checklist" {
			continue
		}
		steps, _ := c["steps"].([]any)
		if len(steps) == 0 {
			return fmt.Errorf("command /%s: a checklist needs steps", name)
		}
		sids := map[string]bool{}
		for j, x := range steps {
			s, _ := x.(M)
			sid, _ := strField(s, "id")
			if s == nil || sid == "" || sids[sid] {
				return fmt.Errorf("command /%s, step %d: a unique \"id\" is required", name, j+1)
			}
			sids[sid] = true
			if conf, _ := strField(s, "confirm"); conf != "" && conf != "auto" && conf != "ask" {
				return fmt.Errorf("command /%s, step %s: confirm must be auto or ask", name, sid)
			}
			if pm, ok := strField(s, "permissionMode"); !ok || !slices.Contains(permissionModes, pm) {
				return fmt.Errorf("command /%s, step %s: unknown permissionMode", name, sid)
			}
			for _, k := range []string{"tools", "allow", "integrations", "integrationTools"} {
				if !strListField(s, k) {
					return fmt.Errorf("command /%s, step %s: %q must be a list of strings", name, sid, k)
				}
			}
		}
	}
	return nil
}

// defaults.json in ~/.self_ide overrides the built-in settings, modes and commands.
func validateDefaults(b []byte) error {
	var d struct {
		Settings M   `json:"settings"`
		Modes    []M `json:"modes"`
		Commands []M `json:"commands"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return errors.New(`must be {"settings": {...}, "modes": [...], "commands": [...]}`)
	}
	if err := checkModes(d.Modes); err != nil {
		return err
	}
	return checkCommands(d.Commands)
}
