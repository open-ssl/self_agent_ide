package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"selfide/internal/hcache"
	"slices"
	"strings"
	"sync"
	"time"

	"selfide/internal/claude"
	"selfide/internal/router"
	"selfide/internal/settings"
	"selfide/internal/store"
	"selfide/internal/toolout"
	"selfide/internal/workspaces"
)

// route asks the decision engine for this turn's tier and effort (heuristics first, the light
// model only when they are unsure). Called without the lock: it may take a few seconds.
func (m *Manager) route(c *Chat, md claude.Mode, text string, files int, manual string) *RouteInfo {
	m.mu.Lock()
	prev := c.RouteTier
	warm := 0
	// The 1h prompt cache is warm when the last turn ended less than ~55 min ago.
	if c.Context != nil && c.SessionID != nil && now()-c.UpdatedAt < int64(55*time.Minute/time.Millisecond) {
		warm = int(c.Context.UsedTokens)
	}
	m.mu.Unlock()
	var ask router.Asker
	if m.small != nil {
		ask = func(p string, t time.Duration) (string, string, error) {
			chain := md.RoutingBackend
			if chain == "auto" {
				chain = ""
			}
			s, src, err := m.small.AskRouterChain(p, t, chain)
			if err == nil {
				n := estTokens(len([]rune(p)) + len([]rune(s)))
				m.mu.Lock()
				m.noteLocal(c, "router", src, n, n)
				m.mu.Unlock()
			}
			return s, src, err
		}
	}
	lo, hi := claude.TierBounds(md)
	// A Claude supervisor always orchestrates on the heavy model; light/mid work goes to the executors (OpenCode or Claude subagents).
	if md.Supervisor {
		lo, hi = "heavy", "heavy"
	}
	d := router.Decide(router.Input{Text: text, Files: files, PrevTier: prev, MinTier: lo, MaxTier: hi, Manual: manual, ManualTier: manualTier(md, manual), WarmTokens: warm}, ask)
	r := &RouteInfo{Tier: d.Tier, Model: routedModel(md, d.Tier), Effort: d.Effort, Reason: d.Reason, Source: d.Source, Confidence: d.Confidence}
	if manual != "" {
		r.Model, r.Override = manual, manual
	}
	r.Direct = manual == "" && m.directSimple(md, text, files)
	m.mu.Lock()
	c.RouteTier = d.Tier
	m.mu.Unlock()
	m.emit(Event{"type": "route", "chatId": c.ID, "route": r})
	return r
}

// modeEffort: the effort the mode is set to in Settings (the role it runs as: the supervisor's own
// binding for a supervisor mode, else the session tier's role); "low" when none is set. The router
// never picks an effort.
func modeEffort(md claude.Mode) string {
	if e := roleBinding(md, routeRole(md)).Effort; e != "" {
		return e
	}
	return "low"
}

// routeRole: the cognitive role a routed lead runs as: the supervisor in a supervisor mode, the
// role of the session tier otherwise.
func routeRole(md claude.Mode) string {
	if md.Supervisor {
		return claude.RoleSupervisor
	}
	return claude.RoleForTier(claude.SessionTier(md))
}

// directSimple: a supervisor-mode request the free heuristics confidently call small (a rename, a
// typo, a lookup) is done by the lead itself: plan → executor → report costs three round trips for
// a one-line change. Off with settings routing.directSimple=false.
func (m *Manager) directSimple(md claude.Mode, text string, files int) bool {
	if !md.Supervisor {
		return false
	}
	if m.settings != nil {
		if on, ok := settings.Dig(m.settings.Get(), "routing", "directSimple").(bool); ok && !on {
			return false
		}
	}
	h, ok := router.Heuristic(router.Input{Text: text, Files: files})
	if ok && h.Tier == "light" && h.Confidence >= 0.7 {
		return true
	}
	return indivisible(text, files)
}

// splitRe: signs that a request has several independent parts (a list, "also", "and then").
var splitRe = regexp.MustCompile(`(?im)(^\s*([-*•]|\d+[.)])\s)|\b(also|as well as|in addition|then also|а также|кроме того|ещё|еще|плюс)\b`)

// indivisible: a short single-topic request (one bug, one change) cannot run in parallel, so the plan →
// executors → report loop only adds round trips: the lead does it itself. Off with routing.directSimple=false.
func indivisible(text string, files int) bool {
	return files <= 1 && len([]rune(text)) <= 600 && !splitRe.MatchString(text) && strings.Count(text, "\n") < 4
}

// routeEffort: the effort of a routed turn is the mode's own, whichever tier the router picked.
func routeEffort(md claude.Mode, _ *RouteInfo) string { return modeEffort(md) }

// routedModel: the model a routed turn runs on, as set for the tier in Settings (from the role of
// that tier: an empty role entry inherits the tier's model). A tier set to an OpenCode model has no
// Claude id (splitOpenCodeTiers moved it to OpenCodeModel/OpenCodeLightModel): the turn then leads on
// that OpenCode model instead of falling back to the CLI's default model. A disabled role or an
// empty model keeps the tier's own model.
func routedModel(md claude.Mode, tier string) string {
	if b := roleBinding(md, claude.RoleForTier(tier)); !b.Disabled && b.Model != "" && !isTierModel(md, b.Model) {
		return b.Model
	}
	switch {
	case tier == "light" && md.LightModel == "" && md.OpenCodeLightModel != "":
		return OpenCodePrefix + md.OpenCodeLightModel
	case tier == "mid" && md.MidModel == "" && md.OpenCodeModel != "":
		return OpenCodePrefix + md.OpenCodeModel
	}
	return claude.TierModel(md, tier)
}

// isTierModel: the model is one the mode already sets for a tier: a tier set to an OpenCode model
// was moved to OpenCodeModel/OpenCodeLightModel, so the tier's own model rules (legacy) still apply.
func isTierModel(md claude.Mode, model string) bool {
	switch model {
	case md.MidModel, md.LightModel:
		return model != ""
	case OpenCodePrefix + md.OpenCodeModel:
		return md.OpenCodeModel != ""
	case OpenCodePrefix + md.OpenCodeLightModel:
		return md.OpenCodeLightModel != ""
	}
	return false
}

func isLocal(source string) bool {
	return strings.HasPrefix(source, "ollama") || source == "apple"
}

// noteLocal records a call answered by a local model (others are billed and shown as cost).
// Caller holds m.mu.
func (m *Manager) noteLocal(c *Chat, purpose, source string, tokens, saved float64) {
	if c == nil || !isLocal(source) {
		return
	}
	if c.LocalModels == nil {
		c.LocalModels = map[string]*LocalUse{}
	}
	k := purpose + " · " + source
	u := c.LocalModels[k]
	if u == nil {
		u = &LocalUse{}
		c.LocalModels[k] = u
	}
	u.Calls++
	u.Tokens += tokens
	if saved > 0 {
		u.Saved += saved
	}
	m.emit(Event{"type": "localModels", "chatId": c.ID, "localModels": c.LocalModels})
	m.persist(c, false)
}

// noteSmartBash: a smart_bash result compressed by Ollama saved the raw output's tokens minus
// the compressed answer. Caller holds m.mu.
func noteSmartBash(m *Manager, c *Chat, content string) {
	var r struct {
		Source   string `json:"source"`
		RawChars int    `json:"rawChars"`
	}
	if json.Unmarshal([]byte(content), &r) != nil || r.Source == "" || r.Source == "raw" || r.RawChars == 0 {
		return
	}
	level := r.Source
	if level == "rules" {
		level = toolout.LevelDeterministic
	}
	m.recordToolOut(c, []toolout.Result{{Level: level, RawChars: r.RawChars, OutChars: len(content)}}, false)
	m.noteLocal(c, "smart_bash", r.Source, estTokens(r.RawChars), estTokens(r.RawChars)-estTokens(len(content)))
}

// noteHCache: a batch/prepare result carries a footer with cache and local-model counters. It
// feeds the chat's tool-output stats (saved chars) and the local-model use; the counters also go
// to the routing log through the chat's hcache totals. Caller holds m.mu.
func noteHCache(m *Manager, c *Chat, content string) {
	st, ok := hcache.ParseFooter(content)
	if !ok {
		return
	}
	if c.HCache == nil {
		c.HCache = &hcache.Stats{}
	}
	t := c.HCache
	t.Hits += st.Hits
	t.Misses += st.Misses
	t.Invalidated += st.Invalidated
	t.Repeats += st.Repeats
	t.Calls += st.Calls
	t.RawChars += st.RawChars
	t.OutChars += st.OutChars
	if st.Fallback {
		t.Fallback = true
	}
	if st.Local != "" {
		t.Local = st.Local
		m.noteLocal(c, "prepare", st.Local, estTokens(st.RawChars), estTokens(st.RawChars)-estTokens(st.OutChars))
	}
	m.emit(Event{"type": "hcache", "chatId": c.ID, "hcache": c.HCache})
	if st.RawChars > st.OutChars {
		m.recordToolOut(c, []toolout.Result{{Level: toolout.LevelDeterministic, RawChars: st.RawChars, OutChars: st.OutChars}}, false)
	}
}

// manualTier: the mode tier a manually picked model belongs to ("custom" if none).
func manualTier(md claude.Mode, model string) string {
	switch model {
	case "":
		return ""
	case md.HeavyModel:
		return "heavy"
	case md.MidModel:
		return "mid"
	case md.LightModel:
		return "light"
	}
	return "custom"
}

// fixedRoute: the log record of a turn the router did not decide (why, and the model it ran on).
func fixedRoute(reason, model, effort string) *RouteInfo {
	return &RouteInfo{Tier: "fixed", Model: model, Effort: effort, Reason: reason, Source: "none", Confidence: 1}
}

var routeLogMu sync.Mutex

// lastUsage: the cumulative per-model usage of a chat as of its previous logged turn (the CLI
// reports session totals), to log per-turn deltas. In memory: the first record after a restart
// has no baseline and no delta.
var lastUsage = map[string]map[string]claude.ModelCost{}

// usageDelta: this turn's cache read/write per model (nil without a baseline).
func usageDelta(chatID string, now []claude.ModelCost) map[string][2]int {
	routeLogMu.Lock()
	defer routeLogMu.Unlock()
	prev, had := lastUsage[chatID]
	cur := map[string]claude.ModelCost{}
	out := map[string][2]int{}
	for _, u := range now {
		cur[u.Model] = u
		if had {
			p := prev[u.Model]
			out[u.Model] = [2]int{int(u.CacheRead - p.CacheRead), int(u.CacheWrite - p.CacheWrite)}
		}
	}
	lastUsage[chatID] = cur
	if !had {
		return nil
	}
	return out
}

// logRoute appends one routing record to ~/.self_ide/routing-log.jsonl when the user opted in
// (settings routing.logDecisions): the dataset for a future local router. Best effort.
func (m *Manager) logRoute(c *Chat, md claude.Mode, r *RouteInfo, e claude.Event, extra map[string]any) {
	if m.settings == nil {
		return
	}
	if on, _ := settings.Dig(m.settings.Get(), "routing", "logDecisions").(bool); !on {
		return
	}
	prompt := ""
	for i := len(c.Items) - 1; i >= 0; i-- {
		if c.Items[i].Kind == "user" {
			prompt = c.Items[i].Text
			break
		}
	}
	rec := map[string]any{"ts": time.Now().UnixMilli(), "chatId": c.ID, "mode": md.ID, "prompt": prompt,
		"route": r, "actualModel": e.ResultModel, "costUSD": e.CostUSD, "models": e.ModelUsage, "isError": e.IsError, "turnCache": usageDelta(c.ID, e.ModelUsage), "hcache": c.HCache}
	for k, v := range extra {
		rec[k] = v
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return
	}
	routeLogMu.Lock()
	defer routeLogMu.Unlock()
	// An append-only log: one complete line per write (not a document, so no temp+rename).
	f, err := os.OpenFile(filepath.Join(store.AppDir(), "routing-log.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

// guiAllowed: a mode may drive the GUI unless it is explicitly read-only (Safe guard, plan permission
// mode, Edit disallowed). readOnlyMode is not used here: it also treats any allowedTools list without
// Edit as read-only, and withGlobalAllow puts "Bash" into every mode's list, which would take the
// GUI tools away from the GUI mode itself.
func guiAllowed(md claude.Mode) bool {
	return !md.SafeGuard && md.PermissionMode != "plan" && !slices.Contains(md.DisallowedTools, "Edit")
}

// selfOptions: the IDE server's tools the mode asks for. smart_bash runs commands outside the
// Safe hook, so Safe and read-only modes never get it; it is pre-approved only where Bash is.
func (m *Manager) selfOptions(md claude.Mode, root string) workspaces.SelfOptions {
	var so workspaces.SelfOptions
	if md.CodeIndex {
		so.CodeRoot = root
	}
	if md.SmartBash && !md.SafeGuard && !readOnlyMode(md) {
		so.SmartBashRoot = root
		so.AllowSmartBash = slices.Contains(md.AllowedTools, "Bash") || md.Unrestricted()
	}
	if (md.GUI || md.GUIDelegate != "") && guiAllowed(md) {
		so.AllowGUI = true
		so.GUIBackground = md.GUIView != "live"
		so.GUIDelegateModel, so.GUIRoot = md.GUIDelegate, root
	}
	if m.settings != nil && m.settings.AppleEnabled() && !md.SafeGuard {
		so.AskLocal = true
		so.Apple = true
	}
	// An OpenCode lead runs its OpenCode tiers as native agents (opencode.Agents), not via the tools.
	ocLead := backendOf(md.HeavyModel) != backendClaude
	if md.OpenCodeModel != "" && !md.SafeGuard && !ocLead {
		// Read-only modes get the mid model's review tool only, never opencode_run.
		so.OpenCodeRoot, so.OpenCodeModel, so.OpenCodeReadOnly = root, md.OpenCodeModel, readOnlyMode(md)
	}
	if md.OpenCodeLightModel != "" && !md.SafeGuard && !ocLead {
		so.OpenCodeRoot, so.OpenCodeLightModel = root, md.OpenCodeLightModel
	}
	// An OpenCode supervisor reaches the Claude tiers through claude_ask / claude_run.
	if ocLead && md.Supervisor && !md.SafeGuard {
		so.ClaudeRoot = root
		// Only the Claude tiers set in Settings; no stand-in model when a tier is not Claude.
		so.ClaudeAskModel = claude.ClaudeModel(md.LightModel)
		if !readOnlyMode(md) && !slices.Contains(md.DisallowedTools, "Edit") {
			so.ClaudeRunModel = claude.ClaudeModel(md.MidModel)
		}
	}
	// A Claude lead reads through the light tier too: claude_ask is a read-only light-model question (code, files,
	// screenshots) so the heavy model's tokens go to reasoning and edits, not to looking things up.
	if !ocLead && md.Supervisor && !md.SafeGuard && md.LightModel != "" && backendOf(md.LightModel) == backendClaude {
		so.ClaudeRoot = root
		so.ClaudeAskModel = claude.ClaudeModel(md.LightModel)
	}
	if (so.CodeRoot != "" || so.SmartBashRoot != "") && m.settings != nil {
		so.OllamaURL, so.OllamaModel, so.PreferOllama = m.settings.Ollama()
		so.Apple = m.settings.AppleEnabled()
	}
	return so
}
