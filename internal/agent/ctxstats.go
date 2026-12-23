package agent

import (
	"encoding/json"
	"math"
	"sort"
	"strings"

	"selfide/internal/claude"
)

// Context breakdown. The CLI reports only totals per API call (uncached input, cache read,
// cache write, output), so the measured growth of the prompt between two calls of the main
// agent is split across what was added in between (user message, assistant output, tool
// results...) in proportion to character-based estimates. Totals always match the measured
// context; the split is approximate.

// Categories of the main agent's context.
const (
	CatSystem      = "system"      // system prompt, tool schemas, CLAUDE.md (first call minus the first message)
	CatUser        = "user"        // user messages
	CatAssistant   = "assistant"   // assistant text
	CatThinking    = "thinking"    // thinking blocks
	CatToolInputs  = "toolInputs"  // tool_use blocks (arguments)
	CatToolResults = "toolResults" // tool results
	CatAttachments = "attachments" // attached files and images read into the context
	CatHandbacks   = "handbacks"   // sub-agent final answers returned to the main agent
	CatSummary     = "summary"     // compaction summary
	CatUntracked   = "untracked"   // context from before tracking started (older chats)
)

const (
	maxTurns     = 100
	maxSubagents = 100
	maxTop       = 20
	imageTokens  = 1600 // a full-size image; smaller ones are scaled by their pixels
	// resumeSlack: growth a resumed call may show beyond the new content's estimate
	// (system reminders, tool schemas of on-demand integrations).
	resumeSlack = 4000
)

type CacheStats struct {
	Input      float64 `json:"input"`      // uncached input tokens
	CacheRead  float64 `json:"cacheRead"`  // input served from the prompt cache
	CacheWrite float64 `json:"cacheWrite"` // input written to the cache
	Output     float64 `json:"output"`
}

func (c *CacheStats) add(e claude.Event) {
	c.Input += e.InputTokens
	c.CacheRead += e.CacheRead
	c.CacheWrite += e.CacheWrite
	c.Output += e.OutputTokens
}

// Consumer is one large item in the context (a tool result, an attachment, a message).
type Consumer struct {
	Label    string  `json:"label"`
	Category string  `json:"category"`
	Tokens   float64 `json:"tokens"`
	Turn     int     `json:"turn"`
}

type TurnStat struct {
	// ItemID: the user message the turn answers (follow-up and checklist turns share it).
	ItemID    string             `json:"itemId,omitempty"`
	Turn      int                `json:"turn"`
	Ts        int64              `json:"ts"`
	Prompt    string             `json:"prompt"`
	Calls     int                `json:"calls"`
	StartCtx  float64            `json:"startCtx"`
	EndCtx    float64            `json:"endCtx"`
	Growth    map[string]float64 `json:"growth"` // tokens added per category during the turn
	Cache     CacheStats         `json:"cache"`
	Compacted bool               `json:"compacted,omitempty"`
	// Trimmed: tokens of old tool results removed from the session right before this turn.
	Trimmed   float64 `json:"trimmed,omitempty"`
	ToolCalls int     `json:"toolCalls"`
	Subagents int     `json:"subagents"`
	// Integrations connected for this turn.
	Integrations []string `json:"integrations,omitempty"`
	// Cost of the turn (USD, from the CLI result) and its split per model.
	CostUSD float64            `json:"costUSD,omitempty"`
	Models  []claude.ModelCost `json:"models,omitempty"`
	// Route: how the model was chosen (router decision), empty when fixed by mode or chat.
	Route *RouteInfo `json:"route,omitempty"`
}

type SubagentStat struct {
	ItemID      string     `json:"itemId"`
	Type        string     `json:"type"`
	Description string     `json:"description"`
	Model       string     `json:"model,omitempty"`
	Turn        int        `json:"turn"`
	Calls       int        `json:"calls"`
	PeakContext float64    `json:"peakContext"` // the sub-agent's own context at its largest
	Cache       CacheStats `json:"cache"`       // summed over its calls
	Handback    float64    `json:"handback"`    // tokens its answer added to the main context
	Status      string     `json:"status"`
}

// ModelStat: requests and tokens of one model, aggregated from usage events.
type ModelStat struct {
	Requests   int     `json:"requests"`
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
}

func (t *ctxTracker) modelCall(e claude.Event) {
	if e.Model == "" {
		return
	}
	if t.b.ModelStats == nil {
		t.b.ModelStats = map[string]*ModelStat{}
	}
	m := t.b.ModelStats[e.Model]
	if m == nil {
		m = &ModelStat{}
		t.b.ModelStats[e.Model] = m
	}
	m.Requests++
	m.Input += e.InputTokens
	m.Output += e.OutputTokens
	m.CacheRead += e.CacheRead
	m.CacheWrite += e.CacheWrite
}

// ContextBreakdown is persisted with the chat (ContextUsage.Breakdown).
type ContextBreakdown struct {
	Categories map[string]float64 `json:"categories"`
	Tools      map[string]float64 `json:"tools"` // tool name → result tokens in context
	Top        []Consumer         `json:"top"`
	LastCall   CacheStats         `json:"lastCall"`
	Totals     CacheStats         `json:"totals"` // main agent, whole session
	Calls      int                `json:"calls"`
	Turns      []TurnStat         `json:"turns"`
	Subagents  []SubagentStat     `json:"subagents"`
	// ModelStats: per model (main + subagents) requests and tokens over the session.
	ModelStats  map[string]*ModelStat `json:"modelStats,omitempty"`
	Compactions int                   `json:"compactions,omitempty"`
	// Trimmed: tokens of old tool results removed from the CLI session ("No, send here");
	// PendingTrim is shown on the next turn and then cleared.
	Trimmed     float64 `json:"trimmed,omitempty"`
	PendingTrim float64 `json:"pendingTrim,omitempty"`
	// CostUSD: whole-session cost; ModelCost: per-model cost over the session.
	CostUSD   float64            `json:"costUSD,omitempty"`
	ModelCost map[string]float64 `json:"modelCost,omitempty"`
	// Tracker state: last measured context and content not yet seen by a call (final answer).
	LastCtx float64   `json:"lastCtx"`
	Pending []pending `json:"pending,omitempty"`
}

func estTokens(chars int) float64 { return math.Ceil(float64(chars) / 3.5) }

func imageEst(a *Attachment) float64 {
	if a == nil || a.Width == nil || a.Height == nil || *a.Width <= 0 || *a.Height <= 0 {
		return imageTokens
	}
	w, h := *a.Width, *a.Height
	if s := 1568 / math.Max(w, h); s < 1 {
		w, h = w*s, h*s
	}
	return math.Min(imageTokens, math.Ceil(w*h/750))
}

// pending: content added since the last call, attributed at the next one.
type pending struct {
	Cat   string        `json:"cat"`
	Label string        `json:"label"`
	Est   float64       `json:"est"`
	Tool  string        `json:"tool,omitempty"`
	sub   *SubagentStat `json:"-"`
}

type ctxTracker struct {
	b          *ContextBreakdown
	turn       *TurnStat
	resumed    bool
	pend       []pending
	lastMsg    string
	compacted  bool
	toolNames  map[string]string // tool_use id → tool name
	toolPaths  map[string]string // tool_use id → file_path (Read)
	attach     map[string]*Attachment
	subs       map[string]*SubagentStat // Task tool_use id → stat
	subLastMsg map[string]string
}

func newCtxTracker(c *Chat, prompt, shown string, atts []Attachment, resumed bool) *ctxTracker {
	var b *ContextBreakdown
	if c.Context != nil && c.Context.Breakdown != nil && resumed {
		b = c.Context.Breakdown
	} else {
		b = &ContextBreakdown{}
		if c.Context != nil && resumed {
			b.LastCtx = c.Context.UsedTokens
			b.Categories = map[string]float64{CatUntracked: c.Context.UsedTokens}
		}
	}
	if b.Categories == nil {
		b.Categories = map[string]float64{}
	}
	if b.Tools == nil {
		b.Tools = map[string]float64{}
	}
	n := 1
	if len(b.Turns) > 0 {
		n = b.Turns[len(b.Turns)-1].Turn + 1
	}
	t := &ctxTracker{b: b, resumed: resumed, toolNames: map[string]string{}, toolPaths: map[string]string{},
		attach: map[string]*Attachment{}, subs: map[string]*SubagentStat{}, subLastMsg: map[string]string{},
		turn: &TurnStat{Turn: n, Ts: now(), Prompt: clip(strings.TrimSpace(shown), 80), StartCtx: b.LastCtx, Growth: map[string]float64{}}}
	for i := range atts {
		t.attach[atts[i].Path] = &atts[i]
	}
	t.turn.Trimmed, b.PendingTrim = b.PendingTrim, 0
	t.pend = append(t.pend, b.Pending...)
	b.Pending = nil
	t.pend = append(t.pend, pending{Cat: CatUser, Label: "User message: " + clip(strings.TrimSpace(shown), 60), Est: estTokens(len([]rune(prompt)))})
	return t
}

func (t *ctxTracker) toolUse(e claude.Event) {
	t.toolNames[e.ID] = e.Name
	if in, ok := e.Input.(map[string]any); ok {
		if p, _ := in["file_path"].(string); p != "" {
			t.toolPaths[e.ID] = p
		}
	}
	if e.ParentToolUseID != "" {
		return
	}
	t.turn.ToolCalls++
}

func (t *ctxTracker) subagentStart(id string, it *Item) {
	s := &SubagentStat{ItemID: it.ID, Type: it.Agent.Type, Description: it.Agent.Description, Model: it.Agent.Model, Turn: t.turn.Turn, Status: "running"}
	t.subs[id] = s
	t.turn.Subagents++
}

func (t *ctxTracker) toolResult(e claude.Event) {
	if e.ParentToolUseID != "" {
		return // stays inside the sub-agent's context
	}
	name := t.toolNames[e.ToolUseID]
	est := estTokens(len([]rune(e.Content)))
	if s := t.subs[e.ToolUseID]; s != nil {
		s.Status = "done"
		if e.IsError {
			s.Status = "error"
		}
		t.pend = append(t.pend, pending{Cat: CatHandbacks, Label: "Sub-agent " + s.Type + ": " + clip(s.Description, 50), Est: est, sub: s, Tool: name})
		return
	}
	path := t.toolPaths[e.ToolUseID]
	a := t.attach[path]
	cat := CatToolResults
	if a != nil {
		cat = CatAttachments
	}
	if e.Images > 0 {
		est += float64(e.Images) * imageEst(a)
	}
	if e.Docs > 0 {
		d := 3000.0
		if a != nil && a.Size > 0 {
			d = math.Max(d, a.Size/20) // PDFs: text plus page images, very rough
		}
		est += float64(e.Docs) * d
	}
	label := name
	if path != "" {
		label += " " + shortPath(path)
	}
	t.pend = append(t.pend, pending{Cat: cat, Label: label, Est: est, Tool: name})
}

func shortPath(p string) string {
	parts := strings.Split(p, "/")
	if len(parts) > 2 {
		return "…/" + strings.Join(parts[len(parts)-2:], "/")
	}
	return p
}

// usage handles one usage line. Returns true when the main context changed.
func (t *ctxTracker) usage(e claude.Event) bool {
	if e.ParentToolUseID != "" {
		s := t.subs[e.ParentToolUseID]
		if s == nil {
			return false
		}
		if s.Model == "" {
			s.Model = e.Model
		}
		if e.MsgID == "" || e.MsgID != t.subLastMsg[e.ParentToolUseID] {
			t.subLastMsg[e.ParentToolUseID] = e.MsgID
			s.Calls++
			t.modelCall(e)
			s.Cache.add(e)
			s.PeakContext = math.Max(s.PeakContext, e.InputTokens+e.CacheRead+e.CacheWrite+e.OutputTokens)
		}
		return false
	}
	changed := false
	if e.MsgID == "" || e.MsgID != t.lastMsg {
		t.lastMsg = e.MsgID
		t.modelCall(e)
		t.call(e)
		changed = true
	}
	// Content of this message enters the context of the next call.
	if e.ThinkingChars > 0 {
		t.pend = append(t.pend, pending{Cat: CatThinking, Label: "Thinking", Est: estTokens(e.ThinkingChars)})
	}
	if e.TextChars > 0 {
		t.pend = append(t.pend, pending{Cat: CatAssistant, Label: "Assistant text", Est: estTokens(e.TextChars)})
	}
	if e.ToolInputChars > 0 {
		t.pend = append(t.pend, pending{Cat: CatToolInputs, Label: "Tool calls", Est: estTokens(e.ToolInputChars)})
	}
	return changed
}

// call: a new main-agent API call; its prompt size is the measured context.
func (t *ctxTracker) call(e claude.Event) {
	b := t.b
	ctx := e.InputTokens + e.CacheRead + e.CacheWrite
	b.Calls++
	b.LastCall = CacheStats{}
	b.LastCall.add(e)
	b.Totals.add(e)
	t.turn.Calls++
	t.turn.Cache.add(e)

	if t.compacted {
		// After compaction the history is a summary; keep the system part.
		sys := math.Min(b.Categories[CatSystem], ctx)
		b.Categories = map[string]float64{CatSystem: sys}
		b.Tools = map[string]float64{}
		b.Top = nil
		t.pend = append(t.pend, pending{Cat: CatSummary, Label: "Compaction summary", Est: 1})
		b.LastCtx = sys
		t.compacted = false
	}
	if t.resumed && t.turn.Calls == 1 {
		t.resumeBaseline(ctx)
	}
	if b.LastCtx == 0 && !t.resumed && b.Calls == 1 {
		// First call of a new session: everything but the first message is system prompt and tools.
		var est float64
		for _, p := range t.pend {
			est += p.Est
		}
		sys := math.Max(0, ctx-est)
		b.Categories[CatSystem] += sys
		t.turn.Growth[CatSystem] += sys
		b.LastCtx = sys
	}
	t.distribute(ctx - b.LastCtx)
	t.reconcile(ctx)
	b.LastCtx = ctx
	t.turn.EndCtx = ctx
}

// resumeBaseline: the first call of a resumed process (--resume, or after a crash) re-reads the
// CLI's whole history from the cache. Only the growth over the last measured context belongs to
// this turn's new content; anything beyond what that content can plausibly weigh is history the
// tracker did not see and goes to "before tracking", not to the short continuation message.
func (t *ctxTracker) resumeBaseline(ctx float64) {
	b := t.b
	var est float64
	for _, p := range t.pend {
		est += p.Est
	}
	allow := est*2 + resumeSlack
	if b.LastCtx <= 0 {
		// The previous measurement was lost (crashed before any usage was saved).
		base := math.Max(0, ctx-allow)
		b.Categories[CatUntracked] += base
		b.LastCtx = base
		return
	}
	if extra := ctx - b.LastCtx - allow; extra > 0 {
		b.Categories[CatUntracked] += extra
		b.LastCtx += extra
	}
}

func (t *ctxTracker) distribute(delta float64) {
	if len(t.pend) == 0 {
		if delta > 0 {
			t.b.Categories[CatUntracked] += delta
			t.turn.Growth[CatUntracked] += delta
		}
		return
	}
	if delta < 0 {
		delta = 0
	}
	var est float64
	for _, p := range t.pend {
		est += p.Est
	}
	for _, p := range t.pend {
		share := delta / float64(len(t.pend))
		if est > 0 {
			share = delta * p.Est / est
		}
		share = math.Round(share)
		t.b.Categories[p.Cat] += share
		t.turn.Growth[p.Cat] += share
		if p.Tool != "" {
			t.b.Tools[p.Tool] += share
		}
		if p.sub != nil {
			p.sub.Handback = share
		}
		if share > 0 && p.Cat != CatThinking && p.Cat != CatAssistant && p.Cat != CatToolInputs {
			t.top(Consumer{Label: p.Label, Category: p.Cat, Tokens: share, Turn: t.turn.Turn})
		}
	}
	t.pend = nil
}

// reconcile keeps the categories summing to the measured context (thinking from earlier turns
// is dropped by the API, compaction shrinks history).
func (t *ctxTracker) reconcile(ctx float64) {
	c := t.b.Categories
	var sum float64
	for _, v := range c {
		sum += v
	}
	excess := sum - ctx
	if excess <= 0 {
		return
	}
	// Thinking from earlier turns is dropped first, then history the tracker never saw; the
	// measured categories (system prompt, tool results...) shrink only for what remains.
	for _, cat := range []string{CatThinking, CatUntracked} {
		d := math.Min(excess, c[cat])
		c[cat] -= d
		excess -= d
		sum -= d
	}
	if excess > 0 && sum > 0 {
		k := ctx / sum
		for key := range c {
			c[key] = math.Round(c[key] * k)
		}
	}
	for key, v := range c {
		if v <= 0 {
			delete(c, key)
		}
	}
}

func (t *ctxTracker) top(c Consumer) {
	b := t.b
	b.Top = append(b.Top, c)
	sort.SliceStable(b.Top, func(i, j int) bool { return b.Top[i].Tokens > b.Top[j].Tokens })
	if len(b.Top) > maxTop {
		b.Top = b.Top[:maxTop]
	}
}

func (t *ctxTracker) compact() {
	t.compacted = true
	t.turn.Compacted = true
	t.b.Compactions++
}

// finish closes the turn; pending content (the final answer) is counted at the next call.
// cost records the CLI-reported cost of the turn; call before finish.
func (t *ctxTracker) cost(usd float64, models []claude.ModelCost, route *RouteInfo) {
	t.turn.CostUSD, t.turn.Models, t.turn.Route = usd, models, route
	t.b.CostUSD += usd
	if len(models) > 0 && t.b.ModelCost == nil {
		t.b.ModelCost = map[string]float64{}
	}
	for _, mc := range models {
		t.b.ModelCost[mc.Model] += mc.CostUSD
	}
}

func (t *ctxTracker) finish() {
	b := t.b
	for i := range t.pend {
		t.pend[i].sub = nil
	}
	b.Pending = t.pend
	if t.turn.Calls == 0 && len(t.subs) == 0 {
		return
	}
	b.Turns = append(b.Turns, *t.turn)
	if len(b.Turns) > maxTurns {
		b.Turns = b.Turns[len(b.Turns)-maxTurns:]
	}
	ids := make([]string, 0, len(t.subs))
	for id := range t.subs {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return t.subs[ids[i]].ItemID < t.subs[ids[j]].ItemID })
	for _, id := range ids {
		s := t.subs[id]
		if s.Status == "running" {
			s.Status = "interrupted"
		}
		b.Subagents = append(b.Subagents, *s)
	}
	if len(b.Subagents) > maxSubagents {
		b.Subagents = b.Subagents[len(b.Subagents)-maxSubagents:]
	}
}

// snapshot is a deep copy for events (sent outside the manager lock).
func (u *ContextUsage) snapshot() *ContextUsage {
	if u == nil {
		return nil
	}
	cp := *u
	if u.Breakdown != nil {
		var b ContextBreakdown
		if raw, err := json.Marshal(u.Breakdown); err == nil && json.Unmarshal(raw, &b) == nil {
			cp.Breakdown = &b
		} else {
			cp.Breakdown = nil
		}
	}
	return &cp
}

// light drops the breakdown (chat lists stay small).
func (u *ContextUsage) light() *ContextUsage {
	if u == nil {
		return nil
	}
	cp := *u
	cp.Breakdown = nil
	return &cp
}
