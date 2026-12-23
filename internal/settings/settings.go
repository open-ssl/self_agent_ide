// Package settings: global and per-project configs. Data stays generic JSON
// (shapes are defined by src/shared/types.ts); only the fields the backend needs are typed.
package settings

import (
	"encoding/json"
	"path/filepath"
	"slices"

	"selfide/internal/defaults"
	"selfide/internal/imgctx"
	"selfide/internal/store"
)

type M = map[string]any

func file(name string) string              { return filepath.Join(store.AppDir(), name) }
func projectFile(root, name string) string { return filepath.Join(root, ".self_ide", name) }

// DeepMerge: objects merge recursively, everything else (arrays included) is replaced by `over`.
func DeepMerge(base, over any) any {
	b, ok := base.(M)
	if !ok {
		if over == nil {
			return base
		}
		return over
	}
	out := M{}
	for k, v := range b {
		out[k] = v
	}
	if o, ok := over.(M); ok {
		for k, v := range o {
			if cur, has := out[k]; has {
				out[k] = DeepMerge(cur, v)
			} else {
				out[k] = v
			}
		}
	}
	return out
}

// mergeByID: project items override global ones with the same id; new ones are appended.
func mergeByID(global, project []M) []M {
	out := slices.Clone(global)
	for _, p := range project {
		i := slices.IndexFunc(out, func(g M) bool { return g["id"] == p["id"] })
		if i < 0 {
			out = append(out, p)
			continue
		}
		merged := M{}
		for k, v := range out[i] {
			merged[k] = v
		}
		for k, v := range p {
			merged[k] = v
		}
		out[i] = merged
	}
	return out
}

// Russian texts of built-in modes from v0.1; fields still equal to them are upgraded.
var legacy = map[string]map[string]string{
	"plan":     {"label": "План", "prefix": "Составь подробный план решения задачи. Не меняй файлы. Изучи код, перечисли шаги, риски и затрагиваемые файлы."},
	"analysis": {"label": "Анализ", "prefix": "Проведи глубокий анализ. Только чтение, ничего не изменяй.", "suffix": "В конце дай краткий вывод простыми словами."},
	"qa":       {"suffix": "Ответь кратко и по делу."},
	"code":     {"label": "Код"},
	"safe":     {"prefix": "БЕЗОПАСНЫЙ РЕЖИМ. Запрещено удалять, перезаписывать или изменять что-либо: файлы, данные в БД, конфигурацию, процессы. Разрешено только чтение (логи, SELECT-запросы, просмотр состояния)."},
}

func findByID(list []M, id any) M {
	for _, m := range list {
		if m["id"] == id {
			return m
		}
	}
	return nil
}

type Service struct{}

func New() *Service { return &Service{} }

func (s *Service) Get() M {
	var stored M
	store.ReadJSON(file("settings.json"), &stored)
	if migrateOllama(stored) {
		_ = store.WriteJSONLocked(file("settings.json"), stored)
	}
	return DeepMerge(defaults.Settings(), stored).(M)
}

func (s *Service) Set(v M) error { return store.WriteJSONLocked(file("settings.json"), v) }

func strList(v any) []string {
	arr, _ := v.([]any)
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func (s *Service) AddRecent(root string) error {
	st := s.Get()
	rec := append([]string{root}, slices.DeleteFunc(strList(st["recentProjects"]), func(r string) bool { return r == root })...)
	if len(rec) > 50 {
		rec = rec[:50]
	}
	st["recentProjects"] = rec
	st["hiddenRecents"] = slices.DeleteFunc(strList(st["hiddenRecents"]), func(r string) bool { return r == root })
	return s.Set(st)
}

func (s *Service) RemoveRecent(path string) error {
	st := s.Get()
	st["recentProjects"] = slices.DeleteFunc(strList(st["recentProjects"]), func(r string) bool { return r == path })
	hidden := strList(st["hiddenRecents"])
	if !slices.Contains(hidden, path) {
		hidden = append(hidden, path)
	}
	st["hiddenRecents"] = hidden
	return s.Set(st)
}

func objectMap(v any) map[string]any {
	switch m := v.(type) {
	case map[string]any:
		return m
	default:
		return nil
	}
}

// migrateLegacyModeRoles maps the old tier fields to the five cognitive roles.
// Explicit role configuration, including null, is left untouched.
func migrateLegacyModeRoles(m M) bool {
	if _, exists := m["roles"]; exists {
		return false
	}

	efforts := objectMap(m["efforts"])
	thinking := objectMap(m["thinking"])
	tierFields := map[string]string{
		"heavy": "heavyModel",
		"mid":   "midModel",
		"light": "lightModel",
	}
	roleTiers := map[string]string{
		"supervisor": "heavy",
		"scout":      "mid",
		"executor":   "mid",
		"reviewer":   "mid",
		"utility":    "light",
	}
	roles := make(M, len(roleTiers))
	for role, tier := range roleTiers {
		binding := M{"model": toStr(m[tierFields[tier]])}
		effort := toStr(efforts[tier])
		if effort == "" {
			effort = toStr(m["effort"])
		}
		if effort != "" {
			binding["effort"] = effort
		}
		if value, ok := thinking[tier].(bool); ok {
			binding["thinking"] = value
		}
		roles[role] = binding
	}
	m["roles"] = roles
	return true
}

func (s *Service) GetModes(projectRoot string) []M {
	defs := defaults.Modes()
	var stored []M
	modes := defs
	if store.ReadJSON(file("modes.json"), &stored) && stored != nil {
		migrated := false
		for _, m := range stored {
			if _, hasRoles := m["roles"]; !hasRoles {
				upgradeModels(m)
				migrated = migrateLegacyModeRoles(m) || migrated
			}
		}
		if migrated {
			_ = store.WriteJSONLocked(file("modes.json"), stored)
		}
		modes = stored
	}
	out := make([]M, 0, len(modes))
	for _, m := range modes {
		base := findByID(defs, m["id"])
		if base == nil {
			base = findByID(defs, "code")
		}
		merged := M{}
		for k, v := range base {
			merged[k] = v
		}
		if findByID(defs, m["id"]) == nil {
			// A custom mode takes the defaults' fields, not the Code mode's conveyor: its pipeline
			// is only what it declares (none = execution only, one task at a time).
			delete(merged, "pipeline")
		}
		for k, v := range m {
			merged[k] = v
		}
		if def := findByID(defs, m["id"]); def != nil {
			fillPipelineStages(merged, def)
		}
		if l, ok := legacy[toStr(m["id"])]; ok {
			if def := findByID(defs, m["id"]); def != nil {
				for k, old := range l {
					if merged[k] == old {
						merged[k] = def[k]
					}
				}
			}
		}
		upgradePermissions(merged)
		upgradeModels(merged)
		out = append(out, merged)
	}
	var removed []string
	store.ReadJSON(file("modes-removed.json"), &removed)
	for _, d := range defs {
		if findByID(out, d["id"]) == nil && !slices.Contains(removed, toStr(d["id"])) {
			out = append([]M{d}, out...)
		}
	}
	if projectRoot != "" {
		var proj []M
		if store.ReadJSON(projectFile(projectRoot, "modes.json"), &proj) && proj != nil {
			migrated := false
			for _, m := range proj {
				if _, hasRoles := m["roles"]; !hasRoles {
					upgradeModels(m)
					migrated = migrateLegacyModeRoles(m) || migrated
				}
			}
			if migrated {
				_ = store.WriteJSONLocked(projectFile(projectRoot, "modes.json"), proj)
			}
		}
		out = mergeByID(out, proj)
	}
	return out
}

func toStr(v any) string { s, _ := v.(string); return s }

func (s *Service) SetModes(modes []M) error {
	var removed []string
	store.ReadJSON(file("modes-removed.json"), &removed)
	for _, d := range defaults.Modes() {
		id := toStr(d["id"])
		if findByID(modes, id) != nil {
			removed = slices.DeleteFunc(removed, func(r string) bool { return r == id })
		} else if !slices.Contains(removed, id) {
			removed = append(removed, id)
		}
	}
	if removed == nil {
		removed = []string{}
	}
	if err := store.WriteJSON(file("modes-removed.json"), removed); err != nil {
		return err
	}
	return store.WriteJSONLocked(file("modes.json"), modes)
}

func (s *Service) ResetMode(id string) (M, error) {
	def := findByID(defaults.Modes(), id)
	if def == nil {
		return nil, nil
	}
	modes := s.GetModes("")
	for i, m := range modes {
		if m["id"] == id {
			modes[i] = def
		}
	}
	return def, s.SetModes(modes)
}

func (s *Service) GetCommands(projectRoot string) []M {
	cmds := defaults.Commands()
	var stored []M
	if store.ReadJSON(file("commands.json"), &stored) {
		cmds = stored
	}
	if projectRoot != "" {
		var proj []M
		store.ReadJSON(projectFile(projectRoot, "commands.json"), &proj)
		cmds = mergeByID(cmds, proj)
	}
	return cmds
}

func (s *Service) SetCommands(c []M) error { return store.WriteJSONLocked(file("commands.json"), c) }

func (s *Service) GetKeymap() map[string][]string {
	k := map[string][]string{}
	store.ReadJSON(file("keymap.json"), &k)
	return k
}

func (s *Service) SetKeymap(k map[string][]string) error {
	return store.WriteJSONLocked(file("keymap.json"), k)
}

func (s *Service) GetProject(root string) M {
	p := M{"additionalAllowedTools": []any{}}
	store.ReadJSON(projectFile(root, "project.json"), &p)
	return p
}

func (s *Service) SetProject(root string, v M) error {
	return store.WriteJSONLocked(projectFile(root, "project.json"), v)
}

// Typed views of settings used by other services.

func (s *Service) ClaudeBinary() string {
	return toStr(dig(s.Get(), "providers", "claude", "binaryPath"))
}

func (s *Service) Terminal() M {
	t, _ := s.Get()["terminal"].(M)
	return t
}

func dig(v any, path ...string) any {
	for _, k := range path {
		m, ok := v.(M)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

// Dig reads a nested setting, e.g. Dig(s.Get(), "autocomplete", "enabled").
func Dig(v any, path ...string) any { return dig(v, path...) }

// upgradePermissions moves modes to the "auto" permission mode where the old setup meant
// "let the agent work": the old built-in Auto/Code defaults (acceptEdits + Bash, WebFetch, WebSearch)
// and "default" with no allowed tools (which allowed nothing in -p mode). Explicit tool lists stay.
func upgradePermissions(m M) {
	allowed := strList(m["allowedTools"])
	pm := toStr(m["permissionMode"])
	oldBuiltin := (m["id"] == "auto" || m["id"] == "code") && pm == "acceptEdits" &&
		slices.Equal(allowed, []string{"Bash", "WebFetch", "WebSearch"})
	if oldBuiltin || (pm == "default" && len(allowed) == 0 && m["safeGuard"] != true) {
		m["permissionMode"] = "auto"
		m["allowedTools"] = []any{}
	}
}

// upgradeModels: the old per-mode defaults (opus / haiku) become "" so the mode follows the
// global default models from Settings → General.
func upgradeModels(m M) {
	if m["heavyModel"] == "opus" {
		m["heavyModel"] = ""
	}
	if m["lightModel"] == "haiku" {
		m["lightModel"] = ""
	}
}

// DefaultModels returns the global heavy, mid and light model ids.
func (s *Service) DefaultModels() (heavy, mid, light string) {
	g := s.Get()
	heavy = toStr(dig(g, "providers", "heavyModel"))
	mid = toStr(dig(g, "providers", "midModel"))
	light = toStr(dig(g, "providers", "smallModel"))
	return heavy, mid, light
}

// Ollama returns the local Ollama settings (providers.ollamaUrl / ollamaModel / preferOllama,
// off by default: Ollama is used only when the user turned it on AND chose a model; otherwise
// Apple Intelligence answers).
func (s *Service) Ollama() (url, model string, prefer bool) {
	g := s.Get()
	url = toStr(dig(g, "providers", "ollamaUrl"))
	model = toStr(dig(g, "providers", "ollamaModel"))
	v, ok := dig(g, "providers", "preferOllama").(bool)
	return url, model, ok && v && model != ""
}

// Images returns the image-in-context limits (settings.images; defaults when unset).
func (s *Service) Images() imgctx.Options {
	o := imgctx.Defaults()
	if b, err := json.Marshal(dig(s.Get(), "images")); err == nil {
		_ = json.Unmarshal(b, &o)
	}
	return o.Normalize()
}

// AppleEnabled: providers.appleIntelligence.enabled.
func (s *Service) AppleEnabled() bool {
	v, _ := dig(s.Get(), "providers", "appleIntelligence", "enabled").(bool)
	return v
}

// migrateOllama runs once per settings file (marker providers.localModelsV2). Ollama used to be on
// by default with a stock model; a file that still has exactly that (never customised) goes back to
// Apple Intelligence. A custom model or an explicit "off" means the user chose it: kept as is.
func migrateOllama(stored M) bool {
	if len(stored) == 0 {
		return false
	}
	pr, _ := stored["providers"].(map[string]any)
	if pr == nil {
		pr = M{}
	}
	if done, _ := pr["localModelsV2"].(bool); done {
		return false
	}
	if on, ok := pr["preferOllama"].(bool); ok && on {
		if m := toStr(pr["ollamaModel"]); m == "" || m == "qwen2.5:1.5b" {
			pr["preferOllama"] = false
			pr["ollamaModel"] = ""
		}
	}
	pr["localModelsV2"] = true
	stored["providers"] = pr
	return true
}

// newPipelineStages: stages added to the built-in modes after the first release. A stored mode that
// does not name one at all has never seen it, so it takes the default (a stage the user turned off
// is stored as {"enabled": false} and stays off).
var newPipelineStages = []string{"gui_check"}

func fillPipelineStages(merged, def M) {
	dp, _ := def["pipeline"].(map[string]any)
	sp, _ := merged["pipeline"].(map[string]any)
	if dp == nil || sp == nil {
		return
	}
	var out map[string]any
	for _, k := range newPipelineStages {
		if _, has := sp[k]; has {
			continue
		}
		if v, ok := dp[k]; ok {
			if out == nil {
				out = make(map[string]any, len(sp)+1)
				for kk, vv := range sp {
					out[kk] = vv
				}
			}
			out[k] = v
		}
	}
	if out != nil {
		merged["pipeline"] = out
	}
}
