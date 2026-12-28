package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/open-ssl/harness_ade_core/binding"
	"github.com/open-ssl/harness_ade_core/supervisor"

	"selfide/internal/agentcfg"
	"selfide/internal/claude"
	"selfide/internal/codex"
	"selfide/internal/gitx"
	"selfide/internal/opencode"
	"selfide/internal/sysmap"
	"selfide/internal/workspaces"
)

// Supervisor mode is orchestrated by the harness (harness_ade_core/supervisor): the lead returns a JSON plan, the IDE runs the
// tasks on the tier models, checks the diff and hands the lead one report. The lead calls no
// sub-agents and edits nothing itself.

type orchTier struct {
	Model     string
	OpenCode  bool
	Reasoning string // reasoningEffort of an OpenCode model (workspaces.ReasoningFor)
	// Role: the cognitive role the tier runs as; Binding is its resolved model, effort and thinking.
	Role    string
	Binding claude.ResolvedBinding
}

type orchestration struct {
	Light, Mid orchTier
	// scout/rev: the role bound on a model of its own (an explicit role entry); nil = the Mid tier.
	scout     *orchTier
	rev       *orchTier
	Tiers     supervisor.Tiers
	recon     *reconCtx // set when scouts run before the lead's first turn
	execCalls int       // tool-call cap of an executor whose task sets none (settings supervisor.execMaxToolCalls; 0 = none)
	noReads   bool      // the lead answers from the scouts' findings: Read/Grep/shell are off (read-only modes)
	backend   string    // the lead's backend: the harness loop is the same for every provider
	siblings  bool      // the plan runs several tasks (set before dispatch)
	worktrees bool      // parallel edit tasks each work in their own git worktree
	chatID    string
	wtPaths   sync.Map // task ID → worktree path of that task (shown on its agent card)
	smu       sync.Mutex
	stats     map[string]*taskStats     // by task id
	agents    map[string]agentcfg.Agent // the agent files of this turn (nil = built-in defaults)
	noScouts  bool                      // the scout agent is off here: no recon before the lead
	exec      agentcfg.Execution        // the mode pipeline's execution stage (parallel sub-tasks)
	connIDs   []string                  // ids of the connectors the executors may use (only a task that names one gets it)
}

// needsConnector: whether a task's text names one of the connectors (its id or an mcp__ tool).
func (o *orchestration) needsConnector(t supervisor.Task) bool {
	text := strings.ToLower(t.Prompt + " " + t.Acceptance)
	if strings.Contains(text, "mcp__") {
		return true
	}
	for _, id := range o.connIDs {
		if id != "" && strings.Contains(text, strings.ToLower(id)) {
			return true
		}
	}
	return false
}

// orchFor: nil unless this turn runs through the harness plan loop. The loop does not depend on the
// provider of the lead or of the executors: the lead answers with a JSON plan, the IDE runs it.
func orchFor(md claude.Mode, backend string) *orchestration {
	if !md.Supervisor {
		return nil
	}
	o := &orchestration{backend: backend}
	switch {
	case md.OpenCodeLightModel != "":
		o.Light = orchTier{Model: md.OpenCodeLightModel, OpenCode: true, Reasoning: workspaces.ReasoningFor(md.OpenCodeLightModel, claude.TierThinking(md, "light"), claude.TierEffort(md, "light"))}
	case md.LightModel != "":
		o.Light = orchTier{Model: md.LightModel}
	}
	switch {
	case md.OpenCodeModel != "":
		o.Mid = orchTier{Model: md.OpenCodeModel, OpenCode: true, Reasoning: workspaces.ReasoningFor(md.OpenCodeModel, claude.TierThinking(md, "mid"), claude.TierEffort(md, "mid"))}
	case md.MidModel != "" && md.MidModel != md.HeavyModel:
		o.Mid = orchTier{Model: md.MidModel}
	}
	// Cognitive roles: each exec slot resolves its own role binding (a model of its own, an effort
	// of its own, a disabled role). A role with no entry of its own keeps the tier above; a mode
	// with no explicit roles never reads the global layer (claude.MergeRoles).
	o.Light = roleTier(md, claude.RoleUtility, o.Light)
	o.Mid = roleTier(md, claude.RoleExecutor, o.Mid)
	if b := ModeRoles(md)[claude.RoleReviewer]; !b.Disabled && md.Roles != nil && b.Model != "" {
		// An explicit reviewer bound apart from the executor owns read-only reviews.
		rev := orchTierOf(md, b)
		o.rev = &rev
	}
	if b := ModeRoles(md)[claude.RoleScout]; !b.Disabled && md.Roles != nil && b.Model != "" {
		sc := orchTierOf(md, b)
		o.scout = &sc
	}
	o.Tiers = supervisor.Tiers{Light: o.Light.label(), Mid: o.Mid.label(), CanEdit: !readOnlyMode(md), Skills: md.Skills} // readOnlyMode includes Safe mode: executors only read
	if !supervisor.Orchestrated(supervisor.Supervisor, o.Tiers) {
		return nil
	}
	return o
}

// orchTierOf: the executor of one role, as its own model, backend and reasoning (its own effort and
// thinking, not the tier's).
func orchTierOf(md claude.Mode, b claude.ResolvedBinding) orchTier {
	id := strings.TrimPrefix(b.Model, OpenCodePrefix)
	if codex.IsModel(b.Model) {
		return orchTier{Model: b.Model, Role: b.Role, Binding: b}
	}
	if !opencode.IsModel(b.Model) {
		if backendOf(id) != backendOpenCode {
			return orchTier{Model: id, Role: b.Role, Binding: b}
		}
	}
	return orchTier{Model: id, OpenCode: true, Reasoning: workspaces.ReasoningFor(id, b.Thinking, b.Effort), Role: b.Role, Binding: b}
}

// roleTier: the tier as the role's binding (a model of its own, an effort of its own, a disabled
// role → no executor). A role with no entry of its own, an empty model (inherits the tier's) or a
// mode without roles keeps the tier as it is.
func roleTier(md claude.Mode, role string, cur orchTier) orchTier {
	b := ModeRoles(md)[role]
	if md.Roles == nil || b.Role == "" || b.Model == "" {
		return cur
	}
	if b.Disabled {
		return orchTier{Role: role, Binding: b}
	}
	return orchTierOf(md, b)
}

func (t orchTier) label() string {
	switch {
	case t.Model == "":
		return ""
	case codex.IsModel(t.Model):
		return "codex · " + codex.ModelID(t.Model)
	case t.OpenCode:
		return "opencode · " + t.Model
	}
	return t.Model
}

// note: the lead's instructions for this turn (per-message, so the cached prefix stays stable).
func (o *orchestration) note() string {
	return supervisor.Instructions(o.Tiers) + "\n\n" + o.prompt("supervisor")
}

// prompt: the role's prompt from its agent file (agentcfg), else the built-in default.
func (o *orchestration) prompt(role string) string {
	if a, ok := o.agents[role]; ok {
		return a.Prompt
	}
	return agentcfg.Default(role).Prompt
}

// withAgents applies the agent files to this turn: prompts, the model and reasoning effort of each
// role, and which roles may run. A role runs only where its file allows the mode/command and, when
// the mode has a lead agent, only if the lead lists it in subs (nil = no lead agent). A role that may
// not run is switched off: its work falls to the next role or the lead. nil = no orchestration is
// left (the supervisor rules are off, or no executor remains).
func (o *orchestration) withAgents(md claude.Mode, commandID string, subs []string) *orchestration {
	o.agents = map[string]agentcfg.Agent{}
	for _, r := range agentcfg.Roles {
		a, _ := agentcfg.Get(r) // a broken file falls back to the defaults
		o.agents[r] = a
	}
	on := func(r string) bool {
		return o.agents[r].Allowed(md.ID, commandID) && (subs == nil || slices.Contains(subs, r))
	}
	if !o.agents["supervisor"].Allowed(md.ID, commandID) {
		return nil
	}
	o.Light = o.bindAgent(md, "utility", o.Light)
	o.Mid = o.bindAgent(md, "executor", o.Mid)
	if a := o.agents["reviewer"]; a.Model != "" || a.ReasoningEffort != "" {
		base := o.Mid
		if o.rev != nil {
			base = *o.rev
		}
		rev := o.bindAgent(md, "reviewer", base)
		o.rev = &rev
	}
	if a := o.agents["scout"]; a.Model != "" || a.ReasoningEffort != "" {
		base := o.Mid
		if o.scout != nil {
			base = *o.scout
		}
		sc := o.bindAgent(md, "scout", base)
		o.scout = &sc
	}
	if !on("utility") {
		o.Light = orchTier{}
	}
	if !on("executor") {
		o.Mid = orchTier{}
		if o.rev != nil && on("reviewer") && !o.Tiers.CanEdit {
			// A read-only lead with a reviewer but no executor (deep): every task is a read-only
			// review, so the reviewer is the plan loop's mid tier.
			o.Mid = *o.rev
		}
	}
	if !on("reviewer") {
		o.rev = nil
	}
	o.noScouts = !on("scout")
	if o.noScouts {
		o.scout = nil
	}
	o.Tiers.Light, o.Tiers.Mid = o.Light.label(), o.Mid.label()
	if !supervisor.Orchestrated(supervisor.Supervisor, o.Tiers) {
		return nil
	}
	return o
}

// bindAgent: the tier as the role agent's file binds it: its own model (any backend) and its own
// reasoning effort; an empty model keeps the tier's model with the agent's effort.
func (o *orchestration) bindAgent(md claude.Mode, role string, cur orchTier) orchTier {
	a := o.agents[role]
	effort, thinking := agentcfg.CLIEffort(a.ReasoningEffort)
	if a.Model != "" {
		if effort == "" {
			effort, thinking = cur.Binding.Effort, cur.Binding.Thinking
		}
		t := orchTierOf(md, claude.ResolvedBinding{Role: role, Model: a.Model, Effort: effort, Thinking: thinking})
		return t
	}
	if effort == "" || cur.Model == "" {
		return cur
	}
	cur.Role = role
	cur.Binding.Role, cur.Binding.Effort, cur.Binding.Thinking = role, effort, thinking
	if cur.OpenCode {
		cur.Reasoning = workspaces.ReasoningFor(cur.Model, thinking, effort)
	}
	return cur
}

// agentOf: the role's agent file of this turn (defaults when the turn has none).
func (o *orchestration) agentOf(role string) agentcfg.Agent {
	if a, ok := o.agents[role]; ok {
		return a
	}
	return agentcfg.Default(role)
}

// limits: the hard budget of one task of the role (agent file; 0 = the harness default).
func (o *orchestration) limits(role string) (time.Duration, int) {
	a, ok := o.agents[role]
	if !ok {
		a = agentcfg.Default(role)
	}
	return time.Duration(a.TimeoutSec) * time.Second, a.MaxReportChars
}

// clipReport: an executor's report cut to max characters, so the lead never parses pages of output.
func clipReport(text string, max int) string {
	if max <= 0 || len([]rune(text)) <= max {
		return text
	}
	return clipAtLine(text, max, "report")
}

// shapeLead: the lead of an orchestrated turn plans and checks; it starts no sub-agents and edits nothing.
func (o *orchestration) shapeLead(opts *claude.TurnOptions) {
	opts.Mode.Supervisor = false
	opts.Mode.OpenCodeModel, opts.Mode.OpenCodeLightModel = "", ""
	g := claude.ModeGuard{Label: opts.Mode.Label}
	if opts.ModeGuard != nil {
		g = *opts.ModeGuard
	}
	// Same tool rights as any agent of the mode; only sub-agent starts are off for the lead.
	deny := []string{"Task", "Agent"}
	if o.noReads { // the scouts already read everything: a read-only lead answers from their findings
		deny = append(deny, "Read", "Grep", "Glob", "LS", "Bash")
	}
	for _, t := range deny {
		if !slices.Contains(g.Deny, t) {
			g.Deny = append(g.Deny, t)
		}
	}
	opts.ModeGuard = &g
	if o.backend == backendOpenCode {
		// No PreToolUse hook there: the same limit goes to opencode's permission rules.
		for _, t := range deny {
			if !slices.Contains(opts.Mode.DisallowedTools, t) {
				opts.Mode.DisallowedTools = append(slices.Clone(opts.Mode.DisallowedTools), t)
			}
		}
	}
}

// executorTier: the executor a task runs on, by the cognitive role it plays: a scout → the scout
// role, a read-only review → the reviewer, a light mechanical task → the utility, an edit → the
// executor. A role that is switched off (a null entry) leaves its task to the executor tier.
func (o *orchestration) executorTier(t supervisor.Task) orchTier {
	tier, _ := o.Tiers.Route(t)
	ro := t.ReadOnly || !o.Tiers.CanEdit
	if t.Scout {
		if o.scout != nil {
			return *o.scout
		}
		return o.Mid
	}
	if ro {
		if o.rev != nil {
			return *o.rev
		}
		return o.Mid
	}
	if tier == binding.Light && o.Light.Model != "" {
		return o.Light
	}
	return o.Mid
}

// executor runs a task on the model of its tier (OpenCode CLI or Claude CLI).
func (o *orchestration) executor(root string, progress func(t supervisor.Task, st workspaces.Step)) supervisor.Executor {
	return func(ctx context.Context, t supervisor.Task) (supervisor.Outcome, error) {
		tier, _ := o.Tiers.Route(t)
		ro := t.ReadOnly || !o.Tiers.CanEdit
		// Roles: a scout, a read-only review, a light mechanical task and an edit each get their
		// own binding; a disabled tier falls back to the other one.
		tt := o.executorTier(t)
		if tt.Model == "" {
			tt = o.Mid
			if tt.Model == "" {
				tt = o.Light
			}
		}
		prompt := t.Prompt
		if t.Acceptance != "" && !t.Scout {
			prompt += "\n\nAcceptance: " + t.Acceptance
		}
		if len(t.Scope) > 0 && !ro && !t.Scout {
			// The product map's rules for the sections these files belong to: the executor sees what must stay true there.
			if mc := sysmap.TaskContext(root, t.Scope, 1500); mc != "" {
				prompt += "\n\nProduct map, the sections your files belong to (keep these rules true; do not touch other sections):\n" + mc
			}
		}
		if len(t.Scope) > 0 && !ro {
			prompt += "\n\nChange only: " + strings.Join(t.Scope, ", ") + ". Start by reading exactly these files, then edit. Report the changed files and what you ran."
		}
		needEvidence := !ro && !t.Scout && strings.TrimSpace(t.Acceptance) != ""
		if needEvidence {
			prompt += "\n\nEnd your report with a `## Evidence report` block, one line per acceptance point: `- [R<n>] <requirement> | check: <what you checked> | result: pass|fail | proof: <output>`."
		}
		role := "executor"
		switch {
		case t.Scout:
			role = "scout"
		case ro:
			role = "reviewer"
		case tier == binding.Light && tt.Model == o.Light.Model:
			role = "utility"
		}
		prompt += "\n\n" + o.prompt(role)
		if !ro && o.siblings {
			prompt += execRulesSiblings
		}
		// A parallel edit task works in its own git worktree; its patch is applied to the project afterwards.
		runRoot := root
		var wt *taskWorktree
		if wantTaskWorktree(o.worktrees, ro, t.Scout) {
			if w, err := newTaskWorktree(root, o.chatID, t.ID); err == nil {
				wt, runRoot = w, w.path
				o.wtPaths.Store(t.ID, w.path)
				defer w.remove()
			}
		}
		// Scales with the files the task names: 180s + 60s per file, cap 600s; light tasks 120s.
		timeout := 600 * time.Second
		if len(t.Scope) > 0 {
			timeout = time.Duration(min(600, 180+60*len(t.Scope))) * time.Second
		}
		if tier == binding.Light {
			timeout = 120 * time.Second
		}
		hard, maxReport := o.limits(role)
		if hard > 0 { // the role's hard limit: a hung task never holds the round
			timeout = min(timeout, hard)
		}
		if t.TimeoutSec > 0 { // a hard budget from the plan (scouts)
			timeout = min(timeout, time.Duration(t.TimeoutSec)*time.Second)
		}
		st := o.stat(t.ID, tier, tt.label())
		st.Role = role
		st.scope = t.Scope
		if !o.needsConnector(t) {
			ctx = workspaces.WithoutWorkerMCP(ctx) // ~tools of every connector would be re-read by each step of this executor
		}
		runCtx, stopFn := context.WithCancel(ctx)
		defer func() { stopFn() }()
		stop := func() { stopFn() }
		// Edit tasks are stopped after execExploreLimit steps with no change (read-only ones may explore).
		report := func(step workspaces.Step) {
			stalled := st.add(step.Tool, step.Input, !ro)
			progress(t, step)
			if stalled {
				stop()
			}
		}
		var text string
		var failed, partial bool
		maxCalls := t.MaxToolCalls
		if maxCalls == 0 && !t.Scout {
			maxCalls = o.execCalls
		}
		if n := o.agentOf(role).MaxToolCalls; n > 0 && (maxCalls == 0 || n < maxCalls) {
			maxCalls = n // the role's own cap on tool calls (a looping executor is stopped)
		}
		// The caps are counted by the harness (workspaces.Run*Limited), not left to the prompt.
		runOnce := func(p string) (string, bool, bool) {
			if codex.IsModel(tt.Model) {
				return codex.RunLimited(runCtx, runRoot, tt.Model, p, ro, timeout)
			}
			if tt.OpenCode {
				return workspaces.RunOpenCodeLimited(runCtx, runRoot, tt.Model, p, ro, timeout, report, tt.Reasoning, maxCalls)
			}
			return workspaces.RunClaudeLimited(runCtx, runRoot, tt.Model, p, ro, timeout, report, maxCalls, workspaces.ClaudeOpts{Effort: tt.Binding.Effort, Tools: o.agentOf(role).Tools})
		}
		text, failed, partial = runOnce(prompt)
		// An edit task must prove its acceptance points: one reminder when the evidence report is missing or incomplete.
		if needEvidence && !failed && !partial && ctx.Err() == nil && !EvidenceComplete(ParseEvidence(text), 1) {
			text2, failed2, partial2 := runOnce(prompt + "\n\nYour previous report had no complete `## Evidence report` (every line needs check, result pass|fail and proof). Do not redo the work: only verify and send the report.")
			if !failed2 && !partial2 {
				text, failed, partial = text2, failed2, partial2
			}
		}
		st.mu.Lock()
		st.Duration = time.Since(st.started)
		stalled, trimmed, steps, edits := st.Stalled, st.Trimmed, st.Steps, st.Edits
		st.mu.Unlock()
		if trimmed && ctx.Err() == nil {
			text = fmt.Sprintf("The executor made %d edit(s) and was stopped after %d more verification steps (%d steps in all). Its edits stand; check the diff against the acceptance criteria.", edits, execVerifyLimit, steps)
			failed = false
		}
		st.mu.Lock()
		junk := st.Junk
		st.mu.Unlock()
		// A stalled or junk-looping task with no edits is retried ONCE on a stronger tier, in this round.
		if (junk || stalled) && edits == 0 && !ro && !t.Scout && ctx.Err() == nil && !tt.OpenCode && !codex.IsModel(tt.Model) && strings.Contains(strings.ToLower(tt.Model), "haiku") {
			tt.Model = "sonnet"
			st.mu.Lock()
			st.Stalled, st.Junk, st.Trimmed, st.idle, st.junk, st.Steps, st.Model = false, false, false, 0, 0, 0, tt.label()
			st.mu.Unlock()
			stopFn()
			var retryStop context.CancelFunc
			runCtx, retryStop = context.WithCancel(ctx)
			defer retryStop()
			text, failed, partial = runOnce(prompt)
			st.mu.Lock()
			stalled, junk, edits, steps = st.Stalled, st.Junk, st.Edits, st.Steps
			st.mu.Unlock()
		}
		if (junk || stalled) && ctx.Err() == nil {
			if edits > 0 {
				// The edits stand: the task is merged and accepted normally, with a note.
				if failed {
					text = "" // the killed run's error text is noise
				}
				text = strings.TrimSpace(fmt.Sprintf("Note: the harness stopped the executor after %d edit(s) (%d steps) because it stalled; its edits stand. Check the diff against the acceptance criteria.\n%s", edits, steps, text))
				failed, partial = false, false
			} else if junk {
				text = fmt.Sprintf("Stopped by the harness: the executor ran %d junk shell commands (whole-suite runs, listing ~/.self_ide). Next plan: give this task the exact files and edits.", execJunkLimit)
				failed = true
			} else {
				text = fmt.Sprintf("Stopped by the harness: %d steps in a row without changing anything (%d steps in all). The task prompt does not name the exact files and edits. Next plan: give this task the exact file paths, the symbols to change and the concrete edits (or split it).", st.idleLimit(), steps)
				failed = true
			}
		}
		if partial && ctx.Err() == nil && strings.TrimSpace(text) == "" {
			text = fmt.Sprintf("Stopped by the harness at the %s time limit (%s) with no report.", role, timeout)
		}
		if wt != nil && !failed && ctx.Err() == nil {
			if err := wt.merge(); err != nil {
				text, failed = "Merge of this task's worktree failed: "+err.Error()+" Next plan: give the tasks disjoint files or add dependsOn.", true
			}
		}
		out := supervisor.Outcome{Text: clipReport(text, maxReport), Model: tt.label(), Partial: partial && !failed}
		if failed && t.Scout {
			// One dead scout must not fail the phase: the lead gets what it said and goes on.
			out.Partial = true
			out.Text = clipReport("[scout stopped, no findings] "+firstChars(text, 300), maxReport)
			return out, nil
		}
		if failed {
			return out, fmt.Errorf("%s", firstChars(text, 400))
		}
		return out, nil
	}
}

// setAgentWorktree records the task's worktree on its agent card (caller holds m.mu).
func setAgentWorktree(o *orchestration, taskID string, it *Item) {
	if it == nil || it.Agent == nil || it.Agent.Worktree != "" {
		return
	}
	if p, ok := o.wtPaths.Load(taskID); ok {
		it.Agent.Worktree, _ = p.(string)
	}
}

// testChangeLines returns the `TEST-CHANGE: <path> | <reason>` lines of an agent report, without the marker.
func testChangeLines(text string) []string {
	var out []string
	for _, ln := range strings.Split(text, "\n") {
		ln = strings.TrimSpace(ln)
		if rest, ok := strings.CutPrefix(ln, "TEST-CHANGE:"); ok {
			if rest = strings.TrimSpace(rest); rest != "" {
				out = append(out, rest)
			}
		}
	}
	return out
}

func firstChars(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// checks: the harness' own verification of the working tree after the tasks.
func orchChecks(root string) string {
	var b strings.Builder
	if out, err := gitx.Run(root, 20*time.Second, "diff", "--stat"); err == nil && strings.TrimSpace(out) != "" {
		b.WriteString("git diff --stat:\n" + strings.TrimSpace(out) + "\n")
	}
	if out, err := gitx.Run(root, 20*time.Second, "status", "--porcelain"); err == nil && strings.TrimSpace(out) != "" {
		b.WriteString("git status:\n" + firstChars(strings.TrimSpace(out), 1500) + "\n")
	}
	if b.Len() == 0 {
		return "no changes in the working tree"
	}
	return b.String()
}

// autoItemOf: the plan item an auto-plan turn is working on ("" when auto plan is off). Caller holds m.mu.
func autoItemOf(c *Chat) (num, path string) {
	if p := c.Plan; p != nil && p.Status == "active" && p.Auto && p.autoItem != "" {
		return p.autoItem, p.Path
	}
	return "", ""
}

// orchRun dispatches the plan and returns the lead's next turn (the report); nil = stopped.
func (m *Manager) orchRun(c *Chat, req SendRequest, o *orchestration, plan supervisor.Plan) *SendRequest {
	autoOrderTasks(&plan)
	m.mu.Lock()
	autoNum, planPath := autoItemOf(c)
	m.mu.Unlock()
	if why := checkPlan(plan, o); why != "" {
		round := req.orchRound + 1
		m.mu.Lock()
		m.sysItem(c, "info", "Supervisor plan rejected: "+why)
		m.mu.Unlock()
		return &SendRequest{ChatID: c.ID, ProjectRoot: req.ProjectRoot, ModeID: req.ModeID, Overrides: req.Overrides, Memory: req.Memory,
			Vars: req.Vars, planContinue: "The harness rejected your plan: " + why + "\nDo the exploration yourself with Read/Grep/Glob, then either answer in plain text or send a new plan whose tasks are clear (exact files, concrete edits).", orchRound: round}
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	// Executors use the chat's connectors through the same long-lived IDE processes as the lead.
	ctx, o.connIDs = m.workerConnectors(ctx, c, req.ProjectRoot)
	m.orchCancel[c.ID] = cancel
	m.setPhase(c, "running executors")
	m.sysItem(c, "info", fmt.Sprintf("Supervisor plan → %d task(s)%s", len(plan.Tasks), map[bool]string{true: ": " + plan.Summary, false: ""}[plan.Summary != ""]))
	m.mu.Unlock()
	// Each executor task is one agent card in the chat (like a Task sub-agent): its tool calls and
	// messages nest under it and it counts as a running agent while it works.
	agents := map[string]*Item{}
	began := time.Now()
	o.siblings = len(plan.Tasks) > 1 && o.exec.Parallel
	o.chatID = c.ID
	o.worktrees = o.Tiers.CanEdit && isGitRepo(req.ProjectRoot)
	res := supervisor.Dispatch(ctx, plan, o.executor(req.ProjectRoot, func(t supervisor.Task, st workspaces.Step) {
		m.mu.Lock()
		defer m.mu.Unlock()
		parent := agents[t.ID]
		if parent == nil {
			return
		}
		setAgentWorktree(o, t.ID, parent)
		if st.Tool == "" {
			m.push(c, &Item{Kind: "thinking", ID: newID(), Text: st.Text, ParentID: parent.ID, Ts: now()})
			return
		}
		name, in := execTool(st.Tool, st.Input)
		m.push(c, &Item{Kind: "tool", ID: newID(), Name: name, Input: in, ParentID: parent.ID, Ts: now()})
	}), supervisor.Options{
		Parallel: m.orchParallelFor(o, plan),
		OnStart: func(t supervisor.Task) {
			tier, model := o.Tiers.Route(t) // model is the executor's label, "opencode · …" included
			ts := now()
			it := &Item{Kind: "tool", ID: newID(), Name: "Agent", Ts: ts, Model: model,
				Input: map[string]any{"description": t.Title, "prompt": t.Prompt, "subagent_type": tier},
				Agent: &SubAgent{Type: tier, Description: t.Title, Status: "running", StartedAt: ts, Model: model}}
			m.mu.Lock()
			agents[t.ID] = it
			m.push(c, it)
			m.mu.Unlock()
		},
		OnDone: func(r supervisor.Result) {
			m.mu.Lock()
			defer m.mu.Unlock()
			if it := agents[r.Task.ID]; it != nil {
				setAgentWorktree(o, r.Task.ID, it)
				m.finishExecutor(c, it, r.Outcome.Text, r.Err != "")
			}
		},
	})
	stopped := ctx.Err() != nil
	cancel()
	if m.logOn() {
		var outs []taskOutcome
		for _, r := range res {
			outs = append(outs, taskOutcome{r.Task.ID, r.Task.Title, r.Err != "", r.Duration, utf8.RuneCountInString(r.Outcome.Text)})
		}
		appendLog("orchestration-log.jsonl", o.roundRecord(c.ID, req.ModeID, req.orchRound+1, time.Since(began), outs))
	}
	m.mu.Lock()
	for _, it := range agents { // stopped before it reported
		if it.Agent != nil && it.Agent.Status == "running" {
			m.finishExecutor(c, it, "Stopped", true)
		}
	}
	m.mu.Unlock()
	m.mu.Lock()
	delete(m.orchCancel, c.ID)
	m.mu.Unlock()
	if stopped {
		m.mu.Lock()
		delete(m.interrupted, c.ID)
		m.setStatus(c, "idle")
		m.mu.Unlock()
		return nil
	}
	round := req.orchRound + 1
	report := supervisor.Report(plan, res, orchChecks(req.ProjectRoot), round, 1200)
	if req.ModeID == "factory" {
		report += factoryReport(c.ID, res)
	}
	var texts []string
	for _, r := range res {
		texts = append(texts, r.Outcome.Text)
	}
	if lines := testChangeLines(strings.Join(texts, "\n")); len(lines) > 0 {
		report += "\n\nChanged existing tests:\n- " + strings.Join(lines, "\n- ")
	}
	if autoNum != "" {
		report += fmt.Sprintf("\n\nAuto plan (item %s): tick `[x]` in %s every item whose acceptance now holds, right away, so the user sees the progress.", autoNum, planPath)
	}
	reconDone := false
	if o.recon != nil {
		reconDone = !o.Tiers.CanEdit && supervisor.ReconAllOK(res)
		report = plainReconReport(supervisor.ReconReport(plan, res, o.recon.request, o.Tiers.CanEdit, reconDone, 2500))
		if reconDone { // every scout reported: a second round only repeats the wait
			report += " Do not send a plan: the scouts are done. Give the COMPLETE result now in plain text (for a planning request: the full plan; deliver the final plan with ExitPlanMode, or if that tool is not available write it to the plan file with Write, so the IDE shows the Accept button, then give it in the reply too). " +
				"If something is still open, put it at the end as a short list of questions, each with the default you assumed; never reply that it is too early."
		}
	}
	return &SendRequest{ChatID: c.ID, ProjectRoot: req.ProjectRoot, ModeID: req.ModeID, Overrides: req.Overrides, Memory: req.Memory,
		Vars: req.Vars, planContinue: report, orchRound: round, reconDone: reconDone}
}

// orchParallelFor: how many tasks run at once. Only a mode whose pipeline allows parallel
// sub-tasks runs them side by side (in the one working tree: tasks must have disjoint scopes, a
// task whose scope overlaps a running one waits); every other mode runs one task at a time.
// Scouts all start at once (a slice that waits for a free slot is the slow one).
func (m *Manager) orchParallelFor(o *orchestration, plan supervisor.Plan) int {
	if !o.exec.Parallel {
		return 1
	}
	n := m.orchParallel()
	if o.exec.MaxParallel > 0 {
		n = min(o.exec.MaxParallel, 8)
	}
	if o.recon != nil {
		return max(n, len(plan.Tasks))
	}
	return n
}

// checkPlan: "" when every task is clear enough to delegate; otherwise why the plan goes back to the
// lead. Executors do not explore: an edit with no scope, a lone read-only lookup or a prompt that asks
// the executor to find / investigate is the lead's own work.
func checkPlan(plan supervisor.Plan, o *orchestration) string {
	if len(plan.Tasks) == 0 {
		return "the plan has no tasks"
	}
	exploreRe := regexp.MustCompile(`(?i)\b(investigate|figure out|find out|find the (cause|reason|files?|place)|search the (repo|codebase)|explore|determine why)\b`)
	ids := map[string]bool{}
	for _, t := range plan.Tasks {
		ids[t.ID] = true
	}
	for _, t := range plan.Tasks {
		ro := t.ReadOnly || !o.Tiers.CanEdit
		for _, d := range t.DependsOn {
			if !ids[d] {
				return fmt.Sprintf("task %q depends on %q, which is not in the plan", t.ID, d)
			}
		}
		if ro {
			continue
		}
		switch {
		case len(t.Scope) == 0:
			return fmt.Sprintf("task %q changes files but has no \"scope\" (exact paths): decide the files yourself first", t.ID)
		case exploreRe.MatchString(t.Prompt):
			return fmt.Sprintf("task %q asks the executor to investigate: executors do not explore, you do; put the findings and exact edits in the prompt", t.ID)
		case len(t.Scope) > maxTaskScope:
			return fmt.Sprintf("task %q has %d files in its scope (max %d): split it into several tasks with disjoint scopes so they run side by side", t.ID, len(t.Scope), maxTaskScope)
		case len([]rune(t.Prompt)) > maxTaskPrompt:
			return fmt.Sprintf("task %q has a prompt of over %d characters: the executor starts with a clean context and gets only the task, its files/lines and 1-5 lines of context; cut the story, keep the exact edits (or split the task)", t.ID, maxTaskPrompt)
		case len([]rune(t.Prompt)) < minTaskPrompt:
			return fmt.Sprintf("task %q has a prompt of under %d characters: give the symbols to change and the concrete edit for every file", t.ID, minTaskPrompt)
		case strings.TrimSpace(t.Acceptance) == "":
			return fmt.Sprintf("task %q has no \"acceptance\": say how the result is checked (a command that must pass or the exact state of the code)", t.ID)
		case !t.ReadOnly && !t.Scout && !acceptanceHasCheck(t.Acceptance):
			return fmt.Sprintf("task %q: \"acceptance\" names no way to check the result: give a command that must pass, a GUI scenario, or a comparison with a reference", t.ID)
		}
		for _, sc := range t.Scope {
			if broadScope(sc) {
				return fmt.Sprintf("task %q has the scope %q: name exact files (or a narrow directory), not the whole project", t.ID, sc)
			}
		}
		if !promptNamesScope(t) {
			return fmt.Sprintf("task %q: its prompt names none of its scope files %v; for each file say what to change in it", t.ID, t.Scope)
		}
	}
	// Tasks that touch the same file cannot run side by side: the second would wait or overwrite the first.
	for i, a := range plan.Tasks {
		for _, b := range plan.Tasks[i+1:] {
			if (a.ReadOnly || b.ReadOnly) || slices.Contains(a.DependsOn, b.ID) || slices.Contains(b.DependsOn, a.ID) {
				continue
			}
			if f := sharedScope(a.Scope, b.Scope); f != "" {
				return fmt.Sprintf("tasks %q and %q both change %q and do not depend on each other: merge them or add dependsOn", a.ID, b.ID, f)
			}
		}
	}
	if len(plan.Tasks) == 1 && (plan.Tasks[0].ReadOnly || !o.Tiers.CanEdit) {
		return "a single read-only task: a lookup is faster done by you directly with Read/Grep"
	}
	return ""
}

const (
	maxLooseTasks = 4    // parallel tasks for fixes that name no tracked file
	maxTaskScope  = 8    // files one executor task may change; more is split into tasks
	minTaskPrompt = 120  // characters: a shorter prompt cannot carry files, symbols and edits
	maxTaskPrompt = 5000 // characters: an executor starts clean, so its task is exact edits, not the lead's history. A rejected plan costs a whole lead turn, far more than a longer prompt.
)

// autoOrderTasks fixes by itself what the harness would otherwise bounce back to the lead (a full
// lead turn that re-reads the whole thread): two edit tasks that share a file get a dependsOn in
// plan order, so they run one after the other. A pair that would form a cycle is left for checkPlan.
func autoOrderTasks(plan *supervisor.Plan) {
	deps := func(id string) []string {
		for _, t := range plan.Tasks {
			if t.ID == id {
				return t.DependsOn
			}
		}
		return nil
	}
	reaches := func(from, to string) bool {
		seen := map[string]bool{}
		var walk func(string) bool
		walk = func(id string) bool {
			if id == to {
				return true
			}
			if seen[id] {
				return false
			}
			seen[id] = true
			for _, d := range deps(id) {
				if walk(d) {
					return true
				}
			}
			return false
		}
		return walk(from)
	}
	for i := range plan.Tasks {
		for j := i + 1; j < len(plan.Tasks); j++ {
			a, b := &plan.Tasks[i], &plan.Tasks[j]
			if a.ReadOnly || b.ReadOnly || a.Scout || b.Scout || reaches(a.ID, b.ID) || reaches(b.ID, a.ID) {
				continue
			}
			if sharedScope(a.Scope, b.Scope) != "" {
				b.DependsOn = append(b.DependsOn, a.ID)
			}
		}
	}
}

func broadScope(sc string) bool {
	sc = strings.TrimSpace(sc)
	return sc == "" || sc == "." || sc == "./" || sc == "/" || sc == "*" || sc == "**" || strings.Contains(sc, "*") && !strings.Contains(strings.Trim(sc, "*/"), "/") && !strings.Contains(sc, ".")
}

// promptNamesScope: the prompt mentions at least one scope entry (full path or base name).
func promptNamesScope(t supervisor.Task) bool {
	for _, sc := range t.Scope {
		sc, _, _ = splitScope(sc)
		sc = strings.TrimRight(strings.TrimSpace(sc), "/")
		if sc != "" && (strings.Contains(t.Prompt, sc) || strings.Contains(t.Prompt, filepath.Base(sc))) {
			return true
		}
	}
	return false
}

// splitScope: a scope entry "path" or "path:from-to" (the lines the task owns) → path, from, to
// (0, 0 = the whole file).
func splitScope(sc string) (string, int, int) {
	sc = strings.TrimSpace(sc)
	i := strings.LastIndex(sc, ":")
	if i < 0 {
		return sc, 0, 0
	}
	var from, to int
	if _, err := fmt.Sscanf(sc[i+1:], "%d-%d", &from, &to); err != nil || from < 1 || to < from {
		return sc, 0, 0
	}
	return sc[:i], from, to
}

// sharedScope: a path both scopes cover (equal, or one inside the other); "" when none.
func sharedScope(a, b []string) string {
	for _, xs := range a {
		for _, ys := range b {
			x, x1, x2 := splitScope(xs)
			y, y1, y2 := splitScope(ys)
			x, y = strings.TrimRight(x, "/"), strings.TrimRight(y, "/")
			if x == y && x1 > 0 && y1 > 0 && (x2 < y1 || y2 < x1) {
				continue // the same file, disjoint line ranges: both tasks own different lines
			}
			if x == y || strings.HasPrefix(x, y+"/") || strings.HasPrefix(y, x+"/") {
				return x
			}
		}
	}
	return ""
}

// assistantTextSince: the last assistant message written at or after item index from.
func assistantTextSince(c *Chat, from int) string {
	for i := len(c.Items) - 1; i >= from && i >= 0; i-- {
		if it := c.Items[i]; it.Kind == "assistant" && strings.TrimSpace(it.Text) != "" {
			return it.Text
		}
	}
	return ""
}

// finishExecutor ends an executor's agent card. Caller holds m.mu.
func (m *Manager) finishExecutor(c *Chat, it *Item, text string, failed bool) {
	a := *it.Agent
	a.Status, a.EndedAt = "done", now()
	if failed {
		a.Status = "error"
	}
	r := clip(text, 20_000)
	it.Agent, it.Result, it.IsError = &a, &r, &failed
	m.emit(Event{"type": "itemUpdate", "chatId": c.ID, "id": it.ID, "patch": map[string]any{"agent": it.Agent, "result": r, "isError": failed}})
	m.persist(c, false)
}

// execTool maps an executor's tool call (Claude or OpenCode names and argument keys) to the Claude
// tool names and inputs the chat renders.
func execTool(tool string, in map[string]any) (string, map[string]any) {
	names := map[string]string{"read": "Read", "grep": "Grep", "glob": "Glob", "list": "LS", "ls": "LS", "shell": "Bash", "bash": "Bash", "edit": "Edit", "write": "Write", "patch": "Edit", "webfetch": "WebFetch"}
	if n, ok := names[strings.ToLower(tool)]; ok {
		tool = n
	}
	out := map[string]any{}
	for k, v := range in {
		switch k {
		case "filePath", "filepath":
			k = "file_path"
		case "oldString":
			k = "old_string"
		case "newString":
			k = "new_string"
		}
		if str, ok := v.(string); ok {
			v = clip(str, 2000) // a Write's whole file must not become a chat item
		}
		out[k] = v
	}
	return tool, out
}

// parsePlan: supervisor.ParsePlan, tolerant of the shapes models write besides the schema: an
// "acceptance" checklist as an array (the schema has a string), a "scope" or "dependsOn" given as
// one string. Without this a valid plan fails to decode and reaches the user as the final answer.
func parsePlan(text string) (supervisor.Plan, bool) {
	if p, ok := supervisor.ParsePlan(text); ok {
		return p, true
	}
	for i := strings.IndexByte(text, '{'); i >= 0 && i < len(text); {
		var obj map[string]any
		dec := json.NewDecoder(strings.NewReader(text[i:]))
		if dec.Decode(&obj) == nil {
			if tasks, ok := obj["tasks"].([]any); ok && len(tasks) > 0 {
				for _, t := range tasks {
					m, _ := t.(map[string]any)
					if m == nil {
						continue
					}
					if a, ok := m["acceptance"].([]any); ok {
						var parts []string
						for _, x := range a {
							parts = append(parts, fmt.Sprint(x))
						}
						m["acceptance"] = strings.Join(parts, "; ")
					}
					for _, k := range []string{"scope", "dependsOn"} {
						if v, ok := m[k].(string); ok {
							m[k] = []string{v}
						}
					}
				}
				if b, err := json.Marshal(obj); err == nil {
					if p, ok := supervisor.ParsePlan(string(b)); ok {
						return p, true
					}
				}
			}
		}
		next := strings.IndexByte(text[i+1:], '{')
		if next < 0 {
			break
		}
		i += next + 1
	}
	return supervisor.Plan{}, false
}

// workerConnectors: ctx carrying the connectors a chat's executors may use: the workspace's
// "always" integrations and the ones pinned in the chat. Call with m.mu held.
func (m *Manager) workerConnectors(ctx context.Context, c *Chat, root string) (context.Context, []string) {
	if m.Workspaces == nil {
		return ctx, nil
	}
	ws := m.workspace(root)
	var ids []string
	for _, in := range ws.Integrations {
		if in.Policy == "always" {
			ids = append(ids, in.ID)
		}
	}
	for _, id := range c.PinnedIntegrations {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	cfg, tools := workspaces.WorkerMCP(ws, ids, m.SelfBin)
	return workspaces.WithWorkerMCP(ctx, cfg, tools), ids
}

// delegateDirective: the harness rule appended to a plan-driven turn of a supervisor mode that can edit.
const delegateDirective = "Harness rule for this turn: do not implement and do not write files or run write commands yourself. " +
	"Reply now with ONE JSON plan (see the supervisor rules) that covers all the open items: group them into tasks by independent files, " +
	"put every shared contract (data shapes, names, ports, file layout) into each task prompt, and use dependsOn only where a task truly needs another's result. " +
	"The executors write the files in parallel; after their report you check it, tick the finished items in the plan file and finish. " +
	"Exception: if all the remaining work is one small file, do it yourself."

var planFileRe = regexp.MustCompile(`[A-Za-z0-9_./-]+\.(?:py|go|ts|tsx|js|jsx|html|css|sql|sh|json|yaml|yml|toml|md)\b`)

// planBreadth: how many distinct files the plan names. Delegation pays only when the work is wide:
// below that the executors' own start-up context costs more than the parallel writes save.
func planBreadth(p *ChatPlan) int {
	if p == nil {
		return 0
	}
	text := p.fullSource()
	for _, it := range p.Items {
		text += "\n" + it.Text
	}
	seen := map[string]bool{}
	for _, f := range planFileRe.FindAllString(text, -1) {
		seen[strings.ToLower(f)] = true
	}
	return len(seen)
}

// openReviewFixes: unfinished leaf items a review added ("Review fixes (round N)" children). They are independent
// defects in separate places, so they are fixed side by side by executors instead of one after another.
func openReviewFixes(p *ChatPlan) int {
	if p == nil {
		return 0
	}
	n, inFix := 0, false
	for _, it := range p.Items {
		if it.Depth == 0 {
			inFix = strings.HasPrefix(it.Text, "Review fixes (round") || strings.HasPrefix(it.Text, "Правки по ревью (раунд")
			continue
		}
		if inFix && it.State == "todo" {
			n++
		}
	}
	return n
}

// fixPlanFromItems turns the open review fixes into an executor plan with no lead turn in between: the fixes are
// already concrete (a reviewer found a defect in named code), so a lead turn that only re-types them as JSON and a
// second one that reads the reports are pure overhead. Fixes that touch the same file share one task (the harness
// never runs two tasks on one file side by side); a fix naming no file joins the first task. ok=false: not applicable
// (no file can be resolved, or a task would be too wide) and the lead handles the fixes as before.
func fixPlanFromItems(root string, p *ChatPlan) (plan supervisor.Plan, nums []string, ok bool) {
	if p == nil {
		return plan, nil, false
	}
	type fix struct {
		num, text string
		files     []string
	}
	var fixes []fix
	parent, inFix := "", false
	known := trackedFiles(root)
	resolve := func(name string) string {
		name = strings.TrimPrefix(name, "./")
		for _, f := range known {
			if f == name || strings.HasSuffix(f, "/"+name) {
				return f
			}
		}
		return ""
	}
	for _, it := range p.Items {
		if it.Depth == 0 {
			inFix = strings.HasPrefix(it.Text, "Review fixes (round") || strings.HasPrefix(it.Text, "Правки по ревью (раунд")
			if inFix {
				parent = it.Num
			}
			continue
		}
		if !inFix || it.State != "todo" {
			continue
		}
		f := fix{num: it.Num, text: it.Text}
		for _, m := range planFileRe.FindAllString(it.Text, -1) {
			if r := resolve(m); r != "" && !slices.Contains(f.files, r) {
				f.files = append(f.files, r)
			}
		}
		fixes = append(fixes, f)
	}
	if len(fixes) < 2 {
		return plan, nil, false
	}
	// group by shared files (union of overlapping groups)
	var groups [][]fix
	var loose []fix
	for _, f := range fixes {
		if len(f.files) == 0 {
			loose = append(loose, f)
			continue
		}
		var merged []int
		for gi, g := range groups {
			for _, x := range g {
				if sharedScope(x.files, f.files) != "" {
					merged = append(merged, gi)
					break
				}
			}
		}
		if len(merged) == 0 {
			groups = append(groups, []fix{f})
			continue
		}
		keep := merged[0]
		groups[keep] = append(groups[keep], f)
		for i := len(merged) - 1; i >= 1; i-- {
			groups[keep] = append(groups[keep], groups[merged[i]]...)
			groups = slices.Delete(groups, merged[i], merged[i]+1)
		}
	}
	// With tracked-file groups a loose fix may touch any of those files, so it joins the first group. When no fix
	// names a file of this repository (other repos, servers, scripts, data) nothing can clash on a tracked file:
	// each runs as its own task (at most maxLooseTasks, the rest spread over them) instead of in one queue.
	if len(groups) > 0 {
		groups[0] = append(groups[0], loose...)
	} else if n := min(len(loose), maxLooseTasks); n > 0 {
		groups = make([][]fix, n)
		for i, f := range loose {
			groups[i%n] = append(groups[i%n], f)
		}
	}
	if len(groups) == 0 {
		return plan, nil, false
	}
	for gi, g := range groups {
		var files []string
		var defects []string
		for _, f := range g {
			nums = append(nums, f.num)
			defects = append(defects, "- "+f.text)
			for _, x := range f.files {
				if !slices.Contains(files, x) {
					files = append(files, x)
				}
			}
		}
		if len(files) > maxTaskScope {
			return supervisor.Plan{}, nil, false
		}
		where := "\nFiles: " + strings.Join(files, ", ")
		if len(files) == 0 {
			where = "\nThese defects name no file of this repository: find the place (other repo, server, script) from the defect text."
		}
		plan.Tasks = append(plan.Tasks, supervisor.Task{
			ID: fmt.Sprintf("f%d", gi+1), Tier: "mid", Title: fmt.Sprintf("Review fixes %d", gi+1), Scope: files,
			Prompt: "A reviewer found these defects in the project at " + root + ". Fix each one: make the minimal change at the cause, edit only what these defects need " +
				"(other fixes run in parallel on other defects: do not touch theirs). Run static checks (lint, typecheck, unit tests) in the background " +
				"(run_in_background) while you continue, and use the slow ones (deploy, ssh, docker, full suites) once at the end, not after every edit. " +
				"Report in two or three lines what you changed." + where + "\nDefects:\n" + strings.Join(defects, "\n"),
			Acceptance: "every listed defect is fixed and the changed code still runs",
		})
	}
	if parent != "" {
		nums = append(nums, parent)
	}
	plan.Summary = "Review fixes, side by side, no lead turn"
	return plan, nums, true
}

// planQualityNote: per-turn rule of a planning turn (added by the harness, not part of any agent file): the checks a
// final review would otherwise demand after the code is written are cheaper as plan items done with the code.
const planQualityNote = "Planning rule: write ONE complete plan (fold every answer you were given into it; list what is still open at the end with the default you assume). " +
	"Besides the features, the plan must contain as its own items what a reviewer will otherwise send back later: automated tests for the logic, " +
	"loading, empty and error states of every screen, the state of filters (period, selection) kept in the URL, a comparison of the key numbers with an " +
	"independent source of truth, and one documented command that starts everything. " +
	"The last item is the review handoff: write " + reviewHandoffFile + " with the stand addresses (from the workspace environment), how the reviewer signs in " +
	"(the connector tool to use, never secret values), the screens and URLs to open, the commands to run and the numbers to expect, so the review only verifies and never asks for access."

var acceptanceCheckRe = regexp.MustCompile(`(?i)(run|command|check|compar|test|gui|build|typecheck|lint|curl|запуст|провер|сверк|тест|команд)`)

// acceptanceHasCheck: the acceptance text names a way to verify the result.
func acceptanceHasCheck(a string) bool { return acceptanceCheckRe.MatchString(a) }
