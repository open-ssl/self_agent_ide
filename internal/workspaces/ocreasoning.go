package workspaces

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"selfide/internal/store"
)

// Reasoning of OpenCode models. DeepSeek reasons by default, a block before most tool calls: that
// doubles the time of an agent turn. opencode's `provider.<p>.models.<m>.options.reasoningEffort`
// reaches the model ("none" gives zero reasoning tokens; measured: 11-15 s against 24-28 s on the
// same prompt). The `thinking: {type: disabled}` option is ignored by the endpoint, and a
// "#variant" cannot say "none". Only DeepSeek ids are touched: other models may reject the option.
const (
	ReasoningNone    = "none"
	ReasoningDefault = "default" // the model's own default: no option is sent
)

// IsDeepSeek: an OpenCode model id ("opencode-go/deepseek-v4.1-flash", "opencode:…") of the DeepSeek family.
func IsDeepSeek(model string) bool { return strings.Contains(strings.ToLower(model), "deepseek") }

// ReasoningFor: the reasoningEffort sent for model, from the mode's Thinking switch and effort.
// Thinking off (the default) → "none"; on → the effort (xhigh and max are "high") or the model default.
func ReasoningFor(model string, thinking bool, effort string) string {
	if !IsDeepSeek(model) {
		return ReasoningDefault
	}
	if !thinking {
		return ReasoningNone
	}
	switch effort {
	case "low", "medium", "high":
		return effort
	case "xhigh", "max":
		return "high"
	}
	return ReasoningDefault
}

// ReasoningConfig: an opencode config (provider options) giving each "provider/model" its
// reasoningEffort; models with ReasoningDefault or a non-DeepSeek id are left out.
func ReasoningConfig(byModel map[string]string) map[string]any {
	providers := map[string]any{}
	for id, v := range byModel {
		prov, name, ok := strings.Cut(strings.TrimPrefix(id, "opencode:"), "/")
		if !ok || v == "" || v == ReasoningDefault || !IsDeepSeek(name) {
			continue
		}
		p, _ := providers[prov].(map[string]any)
		if p == nil {
			p = map[string]any{"models": map[string]any{}}
			providers[prov] = p
		}
		p["models"].(map[string]any)[name] = map[string]any{"options": map[string]any{"reasoningEffort": v}}
	}
	if len(providers) == 0 {
		return nil
	}
	return map[string]any{"provider": providers}
}

// ocRunConfig writes the opencode config of one run: the model's reasoningEffort and, for the
// final-report turn, every tool denied. "" when there is nothing to set. The caller removes the dir.
func ocRunConfig(model, value string, noTools bool, mcpInline string) (path, dir string) {
	cfg := ReasoningConfig(map[string]string{ResolveOpenCodeModel(model): value})
	if m := ocMCP(mcpInline); len(m) > 0 {
		if cfg == nil {
			cfg = map[string]any{}
		}
		cfg["mcp"] = m
	}
	if noTools {
		if cfg == nil {
			cfg = map[string]any{}
		}
		deny := map[string]any{}
		for _, k := range []string{"read", "grep", "glob", "list", "shell", "edit", "webfetch", "websearch", "task", "todowrite"} {
			deny[k] = "deny"
		}
		cfg["permission"] = deny
	}
	if cfg == nil {
		return "", ""
	}
	dir, err := os.MkdirTemp("", "selfide-ocrun-")
	if err != nil {
		return "", ""
	}
	b, _ := json.Marshal(cfg)
	path = filepath.Join(dir, "opencode.json")
	if err := store.WriteAtomic(path, b); err != nil {
		os.RemoveAll(dir)
		return "", ""
	}
	return path, dir
}
