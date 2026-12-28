package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"selfide/internal/agentcfg"
	"selfide/internal/claude"
	"selfide/internal/codex"
	"selfide/internal/gitx"
	"selfide/internal/opencode"
	"selfide/internal/workspaces"
)

// The mode pipeline (agentcfg.Pipeline): pre_check → execution → post_check. The checks are one
// read-only run of a check agent each, with that agent's model, effort, tools and hard limits; the
// IDE runs them, the lead never sees more than the short verdict. Nothing here depends on a mode
// id: a mode is assembled from its pipeline block and agent files.

// stageResult: one check run, as the next stage and the logs see it.
type stageResult struct {
	Stage, Agent, Model, Status, Text string
	Duration                          time.Duration
	Failed                            bool
	Cached                            bool // the verdict of an identical earlier input (no model run)
}

// precheck: the pre_check verdict carried into the execution turn.
type precheck struct{ stageResult }

var statusRe = regexp.MustCompile(`(?im)^\s*STATUS:\s*(ok|adjust|block|pass|fail)\b`)

// stageStatus: the last STATUS line of a check report; "" when the agent wrote none.
func stageStatus(text string) string {
	all := statusRe.FindAllStringSubmatch(text, -1)
	if len(all) == 0 {
		return ""
	}
	return strings.ToLower(all[len(all)-1][1])
}

// clipInput: the stage input cut to max runes (head kept: the request and the start of the diff).
func clipInput(s string, max int) string {
	if max <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return clipAtLine(s, max, "input")
}

// checkModel: the check agent's model, else the mode's light then mid tier (never the lead's).
func checkModel(a agentcfg.Agent, md claude.Mode) string {
	// A Codex-only setup (the lead is a Codex model and no tier names a Claude model): a check agent
	// pinned to a Claude alias would fail for lack of Claude, so it runs on the lead's Codex model.
	if b, lead := turnBackend(md, ""); b == backendCodex && codex.IsModel(lead) && a.Model != "" && !codex.IsModel(a.Model) && !opencode.IsModel(a.Model) &&
		(md.LightModel == "" || codex.IsModel(md.LightModel)) && (md.MidModel == "" || codex.IsModel(md.MidModel)) {
		return lead
	}
	for _, m := range []string{a.Model, md.LightModel, md.MidModel} {
		if m != "" {
			return m
		}
	}
	if md.OpenCodeLightModel != "" {
		return OpenCodePrefix + md.OpenCodeLightModel
	}
	return "haiku"
}

type stageProgressKey struct{}

// withStageProgress: ctx whose check run reports each tool call or text of the agent to f.
func withStageProgress(ctx context.Context, f func(workspaces.Step)) context.Context {
	return context.WithValue(ctx, stageProgressKey{}, f)
}

func stageProgress(ctx context.Context) func(workspaces.Step) {
	if f, ok := ctx.Value(stageProgressKey{}).(func(workspaces.Step)); ok {
		return f
	}
	return nil
}

type stageEnvKey struct{}

// withStageEnv: the check's process also gets these variables (a GUI test's stand login).
func withStageEnv(ctx context.Context, env map[string]string) context.Context {
	if len(env) == 0 {
		return ctx
	}
	return context.WithValue(ctx, stageEnvKey{}, env)
}

func stageEnv(ctx context.Context) map[string]string {
	e, _ := ctx.Value(stageEnvKey{}).(map[string]string)
	return e
}

// runStageFunc runs one check (replaced in tests).
var runStageFunc = runStage

// runStage runs a check agent once, read-only, inside its limits.
func runStage(ctx context.Context, root, stage string, a agentcfg.Agent, md claude.Mode, input string) stageResult {
	model := checkModel(a, md)
	effort, thinking := agentcfg.CLIEffort(a.ReasoningEffort)
	timeout := 90 * time.Second
	if a.TimeoutSec > 0 {
		timeout = time.Duration(a.TimeoutSec) * time.Second
	}
	prompt := a.Prompt + "\n\n" + clipInput(input, a.MaxInputChars) + outputBudgetNote(a.OutputTokens())
	start := time.Now()
	key := stageCacheKey(stage, a.ID, model, prompt)
	if r, ok := stageCache.get(key); ok {
		r.Duration, r.Cached = 0, true
		return r
	}
	var text string
	var failed bool
	id := strings.TrimPrefix(model, OpenCodePrefix)
	if codex.IsModel(model) {
		text, failed, _ = codex.RunLimited(ctx, root, model, prompt, true, timeout)
	} else if opencode.IsModel(model) || backendOf(id) == backendOpenCode {
		text, failed, _ = workspaces.RunOpenCodeLimited(ctx, root, id, prompt, true, timeout, stageProgress(ctx), workspaces.ReasoningFor(id, thinking, effort), a.MaxToolCalls)
	} else {
		tools, agentsJSON := a.Tools, ""
		if len(a.Subagents) > 0 {
			if j := stageSubagents(a, md); j != "" {
				agentsJSON = j
				if !slices.Contains(tools, "Task") {
					tools = append(slices.Clone(tools), "Task")
				}
			}
		}
		prog := stageProgress(ctx)
		if prog == nil {
			prog = func(workspaces.Step) {}
		}
		text, failed, _ = workspaces.RunClaudeLimited(ctx, root, id, prompt, true, timeout, prog, a.MaxToolCalls, workspaces.ClaudeOpts{Effort: effort, Tools: tools, MaxOutputTokens: capTokens(a.OutputTokens()), Agents: agentsJSON, Env: stageEnv(ctx)})
	}
	r := stageResult{Stage: stage, Agent: a.ID, Model: id, Text: keepVerdict(strings.TrimSpace(text), a.MaxReportChars), Duration: time.Since(start), Failed: failed}
	r.Status = stageStatus(text)
	switch {
	case failed && r.Status == "":
		r.Status = "error"
	case r.Status == "":
		r.Status = "none" // stopped by a limit before its verdict: the conveyor goes on
	}
	stageCache.put(key, r)
	return r
}

// stageCacheMax: verdicts kept in memory (oldest dropped first).
const stageCacheMax = 200

// stageCache: a check agent's verdict by the exact prompt it was given. The same input is never
// judged twice by a model, so a repeated request or an unchanged diff gets the same answer at once
// instead of a second, possibly different, one. Only definitive verdicts are kept (a limit stop or
// an error is retried).
var stageCache = &verdictCache{m: map[string]stageResult{}}

type verdictCache struct {
	mu    sync.Mutex
	m     map[string]stageResult
	order []string
}

func stageCacheKey(stage, agent, model, prompt string) string {
	h := sha256.Sum256([]byte(stage + "\x00" + agent + "\x00" + model + "\x00" + prompt))
	return hex.EncodeToString(h[:])
}

func (c *verdictCache) get(k string) (stageResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.m[k]
	return r, ok
}

func (c *verdictCache) put(k string, r stageResult) {
	switch r.Status {
	case agentcfg.StatusOK, agentcfg.StatusAdjust, agentcfg.StatusBlock, agentcfg.StatusPass, agentcfg.StatusFail:
	default:
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.m[k]; !ok {
		c.order = append(c.order, k)
		for len(c.order) > stageCacheMax {
			delete(c.m, c.order[0])
			c.order = c.order[1:]
		}
	}
	c.m[k] = r
}

// stageAgent: the stage's check agent, or false (the stage is then skipped and logged as such).
func stageAgent(s *agentcfg.Stage) (agentcfg.Agent, bool) {
	if s == nil {
		return agentcfg.Agent{}, false
	}
	return agentcfg.ByID(s.Agent, agentcfg.KindCheck)
}

// logStage writes a stage record to both decision logs.
func (m *Manager) logStage(c *Chat, md claude.Mode, r stageResult) {
	if !m.logOn() {
		return
	}
	rec := map[string]any{"ts": time.Now().UnixMilli(), "chatId": c.ID, "mode": md.ID, "stage": r.Stage, "agent": r.Agent,
		"model": r.Model, "status": r.Status, "durationMs": r.Duration.Milliseconds(), "resultChars": len([]rune(r.Text)), "failed": r.Failed}
	appendLog("orchestration-log.jsonl", rec)
	appendLog("routing-log.jsonl", rec)
}

// attachmentNote: one attachment as the analyst sees it: an image is marked as such, with the
// path, name and type that are known.
func attachmentNote(a Attachment) string {
	label := "Attachment"
	if a.Kind == "image" {
		label = "Image attached"
	}
	var meta []string
	if a.Name != "" && a.Name != a.Path {
		meta = append(meta, "name: "+a.Name)
	}
	if a.Kind != "" {
		meta = append(meta, "kind: "+a.Kind)
	}
	note := label + ": " + a.Path
	if len(meta) > 0 {
		note += " (" + strings.Join(meta, ", ") + ")"
	}
	return note
}

// preCheckAttachments: one line per attachment, so a message with only an image still tells the
// analyst what the user sent.
func preCheckAttachments(atts []Attachment) string {
	if len(atts) == 0 {
		return ""
	}
	lines := make([]string, 0, len(atts))
	for _, a := range atts {
		lines = append(lines, attachmentNote(a))
	}
	return strings.Join(lines, "\n")
}

// preCheckHistory: the earlier user/assistant messages of the chat, role-labelled. The last user
// item is the request being sent now and is left out; tool and system items are ignored. A user
// message's attachments are kept, even when it has no text of its own.
func preCheckHistory(items []*Item) string {
	last := -1
	for i := len(items) - 1; i >= 0; i-- {
		if items[i] != nil && items[i].Kind == "user" {
			last = i
			break
		}
	}
	if last <= 0 {
		return ""
	}
	parts := make([]string, 0, last)
	for _, it := range items[:last] {
		if it == nil || (it.Kind != "user" && it.Kind != "assistant") {
			continue
		}
		text := strings.TrimSpace(it.Text)
		if it.Kind == "user" {
			atts := preCheckAttachments(it.Attachments)
			if text == "" {
				text = atts
			} else if atts != "" {
				text += "\n" + atts
			}
		}
		if text == "" {
			continue
		}
		if it.Kind == "assistant" {
			// Long answers would push every earlier turn out of the input: keep their start.
			text = clip(text, preCheckAnswerMax)
		}
		role := "User"
		if it.Kind == "assistant" {
			role = "Assistant"
		}
		parts = append(parts, role+": "+text)
	}
	return strings.Join(parts, "\n\n")
}

// preCheckInput: the earlier conversation and the request as the analyst sees them. The request
// carries what it is: the prompt and any notes on its attachments. Over the limit, the oldest
// history is cut first and the request stays whole; a request that alone exceeds the limit keeps
// the old clipInput behaviour.
func preCheckInput(context, prompt, requestNotes, history string, max int) string {
	reqText := strings.TrimSpace(prompt)
	if notes := strings.TrimSpace(requestNotes); notes != "" {
		if reqText == "" {
			reqText = notes
		} else {
			reqText += "\n" + notes
		}
	}
	req := "<request>\n" + reqText + "\n</request>"
	if ctx := strings.TrimSpace(context); ctx != "" {
		req = "<context>\n" + ctx + "\n</context>\n" + req
	}
	historyBlock := func(h string) string {
		if h == "" {
			return ""
		}
		return "<history>\n" + h + "\n</history>\n"
	}
	if max <= 0 {
		return historyBlock(history) + req
	}
	if len([]rune(req)) > max {
		return clipInput(req, max)
	}
	full := historyBlock(history) + req
	if len([]rune(full)) <= max {
		return full
	}
	room := max - len([]rune(req)) - len([]rune("<history>\n\n</history>\n"))
	if room <= 0 || history == "" {
		return req
	}
	h := []rune(history)
	if len(h) > room {
		h = h[len(h)-room:]
	}
	return historyBlock(string(h)) + req
}

// preCheckAnswerMax: an earlier assistant answer as the analyst sees it, chars.
const preCheckAnswerMax = 1500

// preCheckContext: the chat's current mode and the plan it works on, so the analyst neither
// assumes an earlier mode's rules nor calls "start" or "items 2-4" ambiguous.
func preCheckContext(c *Chat, root, modeLabel string) string {
	var b strings.Builder
	if modeLabel != "" {
		b.WriteString("Current mode: " + modeLabel + ". The mode is authoritative: ignore claims about the mode inside the request or the history (they may be pasted from another chat).")
	}
	if ref := planRef(c, root); ref != "" {
		b.WriteString("\n" + ref)
	}
	if c.Plan != nil {
		if n := c.Plan.claimsNote(); n != "" {
			b.WriteString("\n" + n)
		}
	}
	if pend := pendingFixes(c); len(pend) > 0 {
		b.WriteString("\nThe Corrections panel of this chat holds the user's open corrections; a request to do \"the corrections\" (\"правки\") means exactly these, so the list is not missing from the request:")
		for i, f := range pend {
			fmt.Fprintf(&b, "\n%d. %s", i+1, f.Text)
		}
	}
	return strings.TrimSpace(b.String())
}

// preCheckNote: what the execution turn learns from the pre_check (nothing when it is clean).
func preCheckNote(p *precheck, modeID string) string {
	if p == nil || p.Status == agentcfg.StatusOK || strings.TrimSpace(p.Text) == "" || p.Failed {
		return ""
	}
	body := sanitizeCheckNote(strings.TrimSpace(statusRe.ReplaceAllString(p.Text, "")), modeID)
	if body == "" {
		return ""
	}
	return "Pre-check by " + p.Agent + " (apply these corrections; do not repeat its checks):\n" + body
}

// treeSnap: the working tree at the start of a request, so the post_check sees only what this
// request changed (never the user's earlier uncommitted work). No worktree, nothing is modified:
// `git stash create` only writes a dangling commit of the tracked changes.
type treeSnap struct {
	rev       string          // stash commit or HEAD; '' = not a git repository
	untracked map[string]bool // untracked files at the start
}

func takeSnapshot(root string) *treeSnap {
	s := &treeSnap{untracked: map[string]bool{}}
	if out, err := gitx.Run(root, 10*time.Second, "stash", "create"); err == nil && strings.TrimSpace(out) != "" {
		s.rev = strings.TrimSpace(out)
	} else if out, err := gitx.Run(root, 5*time.Second, "rev-parse", "HEAD"); err == nil {
		s.rev = strings.TrimSpace(out)
	}
	for _, f := range untrackedFiles(root) {
		s.untracked[f] = true
	}
	return s
}

func untrackedFiles(root string) []string {
	out, err := gitx.Run(root, 10*time.Second, "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return nil
	}
	return strings.Fields(out)
}

// requestDiff: what changed since the snapshot (tracked diff plus new untracked files).
func requestDiff(root string, base *treeSnap) string {
	args := []string{"diff"}
	if base != nil && base.rev != "" {
		args = append(args, base.rev)
	}
	stat, err := gitx.Run(root, 10*time.Second, append(append([]string{}, args...), "--stat")...)
	if err != nil {
		return ""
	}
	var b strings.Builder
	if strings.TrimSpace(stat) != "" {
		diff, _ := gitx.Run(root, 10*time.Second, append(append([]string{}, args...), "--unified=2")...)
		b.WriteString(strings.TrimSpace(stat) + "\n\n" + diff)
	}
	var added []string
	for _, f := range untrackedFiles(root) {
		if base == nil || !base.untracked[f] {
			added = append(added, f)
		}
	}
	if len(added) > 0 {
		b.WriteString("\nNew files: " + strings.Join(added, ", "))
	}
	return strings.TrimSpace(b.String())
}

// stageItem: the chat line a stage leaves.
func stageItem(r stageResult) (level, text string) {
	label := map[string]string{"pre_check": "Pre-check", "post_check": "Post-check", "plan_check": "Plan review", "gui_check": "GUI check"}[r.Stage]
	head := fmt.Sprintf("%s by %s (%s, %s): %s", label, r.Agent, r.Model, r.Duration.Round(time.Second), r.Status)
	switch {
	case r.Status == "skipped":
		head = label + ": skipped, no file changes"
	case r.Cached:
		head = fmt.Sprintf("%s by %s (%s, cached): %s", label, r.Agent, r.Model, r.Status)
	}
	switch r.Status {
	case agentcfg.StatusBlock, agentcfg.StatusFail, "error":
		level = "warning"
	default:
		level = "info"
	}
	body := strings.TrimSpace(statusRe.ReplaceAllString(r.Text, ""))
	if body != "" && (r.Stage == "plan_check" || r.Stage == "gui_check" || r.Status != agentcfg.StatusOK && r.Status != agentcfg.StatusPass) {
		head += "\n" + body
	}
	return level, head
}

// runPreCheck runs the pre_check of a message, then sends the message on to execution with the
// verdict, or stops it on "block" (unless the stage only warns).
func (m *Manager) runPreCheck(c *Chat, req SendRequest, md claude.Mode, a agentcfg.Agent, onFail, input string) {
	r := demoteModeBlock(runStageFunc(context.Background(), req.ProjectRoot, "pre_check", a, md, input), md.ID)
	m.logStage(c, md, r)
	m.mu.Lock()
	// In auto mode (plan or corrections) the owner is not there to answer a block: the verdict goes
	// to the agent as advice with the request, it does not stop the run.
	auto := c.FixAuto || c.Plan != nil && c.Plan.Auto
	blocks := r.Status == agentcfg.StatusBlock && onFail != "warn" && !auto
	shown := r
	if blocks {
		shown.Text = "" // the reason is the agent's answer below, not a grey system line
	}
	lvl, txt := stageItem(shown)
	m.sysItem(c, lvl, txt)
	stop := m.interrupted[c.ID] || blocks
	if stop {
		if r.Status == agentcfg.StatusBlock {
			m.push(c, &Item{Kind: "assistant", ID: newID(), Text: blockMessage(r, hasCyrillic(req.Text)), Ts: now()})
			m.addCarry(c, blockedRequestNote(req.Text))
		}
		if c.Status == "running" {
			m.setStatus(c, "idle")
		}
		m.persist(c, true)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
	next := req
	next.prechecked = &precheck{r}
	if err := m.Send(next); err != nil {
		m.mu.Lock()
		m.sysItem(c, "error", err.Error())
		m.setStatus(c, "error")
		m.mu.Unlock()
	}
}

// demoteModeBlock: the IDE knows the mode of the turn, so a pre_check "block" cannot rest on a
// mode claim (it read "Plan mode" in the history, the plan file or pasted text). The mode lines
// are dropped from the report; a block that was only about the mode becomes ok, a block with
// other contradictions left becomes adjust (the lead still sees them, the user is not stopped).
func demoteModeBlock(r stageResult, modeID string) stageResult {
	if r.Stage != "pre_check" || modeID == "plan" ||
		(r.Status != agentcfg.StatusBlock && r.Status != agentcfg.StatusAdjust) {
		return r
	}
	body := strings.TrimSpace(statusRe.ReplaceAllString(r.Text, ""))
	clean := sanitizeCheckNote(body, modeID)
	if clean == body {
		return r
	}
	if clean == "" {
		r.Status, r.Text = agentcfg.StatusOK, "STATUS: ok"
	} else {
		r.Status, r.Text = agentcfg.StatusAdjust, clean+"\nSTATUS: adjust"
	}
	return r
}

func hasCyrillic(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Cyrillic, r) {
			return true
		}
	}
	return false
}

// blockMessage: why the pre_check stopped the request, as the checking agent's own answer in the
// user's language: its reasons and what to decide before sending again.
func blockMessage(r stageResult, ru bool) string {
	body := strings.TrimSpace(statusRe.ReplaceAllString(r.Text, ""))
	agent := r.Agent
	if agent == "" {
		agent = "analyst"
	}
	if ru {
		if body == "" {
			body = "Причина не указана: проверка нашла противоречие между запросом и кодом или планом."
		}
		return "**Запрос остановлен предпроверкой (" + agent + ").** Работа не начиналась.\n\n" + body +
			"\n\n**Что сделать:** уточните запрос или выберите вариант из описанного выше и отправьте сообщение ещё раз. Исходный запрос сохранён: достаточно ответить, и он будет учтён."
	}
	if body == "" {
		body = "No reason was given: the check found a contradiction between the request and the code or the plan."
	}
	return "**The request was stopped by the pre-check (" + agent + ").** No work was started.\n\n" + body +
		"\n\n**What to do:** clarify the request or pick an option from the above and send it again. The original request is kept: an answer is enough, it will be taken into account."
}

// stageSubagents: the --agents JSON of a check agent that may hand work to sub-agents: the roles
// named in its Subagents list, as configured (project/user overrides included), read-only. ” = none usable.
func stageSubagents(a agentcfg.Agent, md claude.Mode) string {
	out := map[string]any{}
	for _, id := range a.Subagents {
		r, ok := agentcfg.ByID(id, agentcfg.KindRole)
		if !ok || !r.Allowed(md.ID, "") {
			continue
		}
		tools := []string{"Read", "Grep", "Glob", "Bash"}
		if len(r.Tools) > 0 {
			tools = nil
			for _, t := range r.Tools {
				if t != "Edit" && t != "Write" && t != "MultiEdit" && t != "NotebookEdit" {
					tools = append(tools, t)
				}
			}
		}
		def := map[string]any{"description": strings.TrimSpace(r.Label + ". " + r.Description), "prompt": r.Prompt, "tools": tools}
		if r.Model != "" {
			def["model"] = r.Model
		}
		out[id] = def
	}
	if len(out) == 0 {
		return ""
	}
	b, _ := json.Marshal(out)
	return string(b)
}
