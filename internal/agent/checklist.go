package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"selfide/internal/settings"
	"slices"
	"strings"
	"time"

	"selfide/internal/claude"
	"selfide/internal/shell"
	"selfide/internal/workspaces"
)

// Checklist commands: a command with kind "checklist" runs its steps one by one, each as its own
// `claude -p --resume` turn of the chat's session with only that step's tools, permissions,
// integrations and skills. Pre-flight checks the workspace before anything runs.

type CommandInput struct {
	Name     string `json:"name"`
	Label    string `json:"label,omitempty"`
	Required bool   `json:"required,omitempty"`
}

type Preflight struct {
	Integrations []string `json:"integrations"`
	Skills       []string `json:"skills"`
	// CLIs: a binary name ("gh") must be on PATH; a command line ("gh auth status") must exit 0.
	CLIs []string `json:"clis"`
}

type CommandStep struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Prompt string `json:"prompt"`
	// ModeID: models and effort for the step ("" = the command's mode).
	ModeID string `json:"modeId,omitempty"`
	// Tools: built-in tools the step sees (--tools).
	Tools []string `json:"tools"`
	// Allow: tools that run without asking (--allowedTools), e.g. Bash(git checkout:*).
	Allow []string `json:"allow"`
	// PermissionMode for the step ("" = default: only what Allow lists).
	PermissionMode   string   `json:"permissionMode,omitempty"`
	Integrations     []string `json:"integrations"`
	IntegrationTools []string `json:"integrationTools,omitempty"` // tool names of those servers; empty = all
	Skills           bool     `json:"skills,omitempty"`
	Confirm          string   `json:"confirm"` // auto | ask
	Tier             string   `json:"tier,omitempty"`
	EscalateOnFail   bool     `json:"escalateOnFail,omitempty"`
}

type command struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Label     string         `json:"label"`
	ModeID    string         `json:"modeId"`
	Prefix    string         `json:"prefix"`
	Suffix    string         `json:"suffix"`
	Kind      string         `json:"kind"` // "" | prompt | checklist
	Inputs    []CommandInput `json:"inputs"`
	Preflight Preflight      `json:"preflight"`
	Steps     []CommandStep  `json:"steps"`
}

// ---------- chat item ----------

type PreflightCheck struct {
	Kind   string `json:"kind"` // integration | skill | cli | input
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

type ChecklistStep struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Status    string   `json:"status"` // pending | waiting | running | done | error | skipped
	Confirm   string   `json:"confirm"`
	Grants    []string `json:"grants"`
	StartedAt int64    `json:"startedAt,omitempty"`
	EndedAt   int64    `json:"endedAt,omitempty"`
	Result    string   `json:"result,omitempty"`
}

type ChecklistState struct {
	CommandID string            `json:"commandId"`
	Label     string            `json:"label"`
	Status    string            `json:"status"` // preflight | running | waiting | done | failed | stopped
	Inputs    map[string]string `json:"inputs"`
	Preflight []PreflightCheck  `json:"preflight"`
	Steps     []ChecklistStep   `json:"steps"`
}

// checklistRun is a running checklist of a chat.
type checklistRun struct {
	itemID string
	decide chan string // continue | skip | stop
	stop   bool
}

// stepTurn: what Send needs to run one checklist step.
type stepTurn struct {
	commandID    string // the checklist command the step belongs to (agent availability)
	mode         claude.Mode
	prompt       string
	integrations []string
	intTools     []string
	onDone       func(ok bool, result string)
}

// ---------- inputs and templates ----------

var kvRe = regexp.MustCompile(`(?:^|\s)([A-Za-z_][\w-]*)=("[^"]*"|\S+)`)

// parseInputs: name=value pairs; the remaining text fills the first input still empty.
func parseInputs(defs []CommandInput, text string) map[string]string {
	vals := map[string]string{}
	names := map[string]bool{}
	for _, d := range defs {
		names[d.Name] = true
	}
	rest := kvRe.ReplaceAllStringFunc(text, func(m string) string {
		sm := kvRe.FindStringSubmatch(m)
		if !names[sm[1]] {
			return m
		}
		vals[sm[1]] = strings.Trim(sm[2], `"`)
		return " "
	})
	rest = strings.TrimSpace(rest)
	for _, d := range defs {
		if vals[d.Name] == "" && rest != "" {
			vals[d.Name] = rest
			rest = ""
		}
	}
	vals[""] = strings.TrimSpace(text)
	return vals
}

var tplRe = regexp.MustCompile(`\{\{\s*([\w.-]+)\s*\}\}`)

// renderStep fills {{input}}, {{input.x}}, {{steps.id.result}} / {{steps.id}}, {{workspace}},
// {{file}}, {{selection}}, {{branch}}. Unknown names stay as written.
func renderStep(t string, inputs, results map[string]string, ws string, v Vars) string {
	return tplRe.ReplaceAllStringFunc(t, func(m string) string {
		key := tplRe.FindStringSubmatch(m)[1]
		switch {
		case key == "input":
			return inputs[""]
		case strings.HasPrefix(key, "input."):
			return inputs[strings.TrimPrefix(key, "input.")]
		case strings.HasPrefix(key, "steps."):
			id := strings.TrimSuffix(strings.TrimPrefix(key, "steps."), ".result")
			if r, ok := results[id]; ok {
				return r
			}
		case key == "workspace":
			return ws
		case key == "file":
			return v.File
		case key == "selection":
			return v.Selection
		case key == "branch":
			return v.Branch
		}
		return m
	})
}

// grants describes what a step may use, for the checklist card.
func grants(s CommandStep, base claude.Mode) []string {
	var g []string
	pm := s.PermissionMode
	if pm == "" {
		pm = "default"
	}
	g = append(g, "permissions: "+pm)
	if len(s.Tools) > 0 {
		g = append(g, "tools: "+strings.Join(s.Tools, ", "))
	}
	if len(s.Allow) > 0 {
		g = append(g, "allowed: "+strings.Join(s.Allow, ", "))
	}
	for _, id := range s.Integrations {
		if len(s.IntegrationTools) > 0 {
			g = append(g, "MCP "+id+": "+strings.Join(s.IntegrationTools, ", "))
		} else {
			g = append(g, "MCP "+id)
		}
	}
	if s.Skills {
		g = append(g, "skills")
	}
	return g
}

// ---------- pre-flight ----------

func preflight(cmd command, ws workspaces.Workspace, inputs map[string]string) []PreflightCheck {
	var out []PreflightCheck
	for _, in := range cmd.Inputs {
		if in.Required {
			out = append(out, PreflightCheck{Kind: "input", Name: in.Name, OK: inputs[in.Name] != "", Detail: ifEmpty(inputs[in.Name] != "", "missing: /"+cmd.Name+" "+in.Name+"=…")})
		}
	}
	need := slices.Clone(cmd.Preflight.Integrations)
	for _, s := range cmd.Steps {
		for _, id := range s.Integrations {
			if !slices.Contains(need, id) {
				need = append(need, id)
			}
		}
	}
	for _, id := range need {
		in := ws.Integration(id)
		ok := in != nil && in.Server != nil && in.Policy != "off"
		detail := ""
		switch {
		case in == nil:
			detail = "not in workspace " + ws.Name
		case in.Policy == "off":
			detail = "turned off in workspace " + ws.Name
		}
		out = append(out, PreflightCheck{Kind: "integration", Name: id, OK: ok, Detail: detail})
	}
	skills := workspaces.SkillNames(ws)
	for _, s := range cmd.Preflight.Skills {
		ok := slices.Contains(skills, s)
		out = append(out, PreflightCheck{Kind: "skill", Name: s, OK: ok, Detail: ifEmpty(ok, "not in the skill folders of "+ws.Name)})
	}
	env := workspaces.EnvList(ws)
	for _, c := range cmd.Preflight.CLIs {
		ok, detail := checkCLI(c, env)
		out = append(out, PreflightCheck{Kind: "cli", Name: c, OK: ok, Detail: detail})
	}
	return out
}

func ifEmpty(ok bool, s string) string {
	if ok {
		return ""
	}
	return s
}

func checkCLI(c string, env []string) (bool, string) {
	c = strings.TrimSpace(c)
	if !strings.ContainsAny(c, " \t") {
		if _, err := exec.LookPath(c); err != nil {
			return false, "not found on PATH"
		}
		return true, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := shell.Command(ctx, "", nil, c)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 200 {
			msg = msg[:200] + "…"
		}
		if msg == "" {
			msg = err.Error()
		}
		return false, msg
	}
	return true, ""
}

// ---------- running ----------

// startChecklist validates and starts a checklist command. Caller does not hold m.mu.
func (m *Manager) startChecklist(c *Chat, req SendRequest, cmd command, text string, mode claude.Mode, modes []claude.Mode) error {
	if len(cmd.Steps) == 0 {
		return errors.New("Checklist command /" + cmd.Name + " has no steps")
	}
	if b, _ := turnBackend(mode, ""); b != backendClaude {
		return errors.New("Checklist command /" + cmd.Name + " needs a Claude lead model: this mode is led by an OpenCode model")
	}
	ws := m.workspace(req.ProjectRoot)
	inputs := parseInputs(cmd.Inputs, text)
	checks := preflight(cmd, ws, inputs)

	label := cmd.Label
	if label == "" {
		label = "/" + cmd.Name
	}
	state := &ChecklistState{CommandID: cmd.ID, Label: label, Status: "running", Inputs: map[string]string{}, Preflight: checks}
	for k, v := range inputs {
		if k != "" {
			state.Inputs[k] = v
		}
	}
	for _, s := range cmd.Steps {
		confirm := s.Confirm
		if confirm == "" {
			confirm = "auto"
		}
		state.Steps = append(state.Steps, ChecklistStep{ID: s.ID, Title: s.Title, Status: "pending", Confirm: confirm, Grants: grants(s, mode)})
	}
	failed := slices.ContainsFunc(checks, func(p PreflightCheck) bool { return !p.OK })
	if failed {
		state.Status = "failed"
		for i := range state.Steps {
			state.Steps[i].Status = "skipped"
		}
	}

	m.mu.Lock()
	if m.running[c.ID] != nil || m.checklists[c.ID] != nil {
		m.mu.Unlock()
		return errors.New("The agent is still working in this chat. Wait for the response or stop it (⌘.)")
	}
	c.Archived = false
	shown := strings.TrimSpace(req.Text)
	if !c.TitleLocked && !slices.ContainsFunc(c.Items, func(i *Item) bool { return i.Kind == "user" }) {
		if t := FallbackTitle(label + " " + inputs[""]); t != "" {
			c.Title = t
			m.emit(Event{"type": "title", "chatId": c.ID, "title": t})
		}
	}
	m.push(c, &Item{Kind: "user", ID: newID(), Text: shown, ModeID: mode.ID, SentPrompt: shown, Ts: now()})
	item := &Item{Kind: "checklist", ID: newID(), Text: label, Ts: now(), Checklist: state}
	m.push(c, item)
	if failed {
		var miss []string
		for _, p := range checks {
			if !p.OK {
				miss = append(miss, p.Kind+" "+p.Name)
			}
		}
		m.sysItem(c, "error", "Pre-flight failed: "+strings.Join(miss, ", ")+". Nothing was run.")
		m.mu.Unlock()
		return nil
	}
	run := &checklistRun{itemID: item.ID, decide: make(chan string, 1)}
	m.checklists[c.ID] = run
	m.setStatus(c, "running")
	m.mu.Unlock()

	go m.runChecklist(c, req, cmd, inputs, mode, modes, ws, run)
	return nil
}

func (m *Manager) runChecklist(c *Chat, req SendRequest, cmd command, inputs map[string]string, mode claude.Mode, modes []claude.Mode, ws workspaces.Workspace, run *checklistRun) {
	results := map[string]string{}
	finish := func(status string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		st := m.checklistState(c, run)
		if st != nil {
			st.Status = status
			for i := range st.Steps {
				if st.Steps[i].Status == "pending" || st.Steps[i].Status == "waiting" {
					st.Steps[i].Status = "skipped"
				}
			}
			m.emitChecklist(c, run)
		}
		delete(m.checklists, c.ID)
		if status == "failed" {
			m.setStatus(c, "error")
		} else {
			m.setStatus(c, "idle")
		}
	}
	setStep := func(i int, f func(s *ChecklistStep)) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if st := m.checklistState(c, run); st != nil {
			f(&st.Steps[i])
			m.emitChecklist(c, run)
		}
	}
	setStatus := func(s string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if st := m.checklistState(c, run); st != nil {
			st.Status = s
			m.emitChecklist(c, run)
		}
	}
	stopped := func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return run.stop
	}

	for i, step := range cmd.Steps {
		if stopped() {
			finish("stopped")
			return
		}
		if step.Confirm == "ask" {
			setStep(i, func(s *ChecklistStep) { s.Status = "waiting" })
			setStatus("waiting")
			d := <-run.decide
			setStatus("running")
			switch d {
			case "skip":
				setStep(i, func(s *ChecklistStep) { s.Status = "skipped" })
				results[step.ID] = "(skipped)"
				continue
			case "stop":
				finish("stopped")
				return
			}
		}
		base := mode
		if step.ModeID != "" {
			for _, md := range modes {
				if md.ID == step.ModeID {
					base = md
				}
			}
		}
		sm := stepMode(base, step)
		prompt := fmt.Sprintf("[Checklist %q — step %d of %d: %s]\n%s\n\nDo only this step with the tools you have now; later steps get their own. "+
			"If something needed is missing or not allowed, stop. End with a short summary of the result, then a last line exactly "+
			"`STEP: done` or `STEP: failed — <reason>`.",
			cmd.Label, i+1, len(cmd.Steps), step.Title, renderStep(step.Prompt, inputs, results, ws.Name, req.Vars))
		// A bloated thread makes every step re-read it (cache_read): before a later step, old bulky
		// tool results leave the session (the steps share one --resume chain, so no handoff here).
		if i > 0 && m.chatLarge(c.ID) {
			if st, err := m.TrimHistory(c.ID); err == nil && st.Results > 0 {
				m.sysItem(c, "info", fmt.Sprintf("Trimmed %d older tool outputs before step %d (the thread was large).", st.Results, i+1))
			}
		}
		setStep(i, func(s *ChecklistStep) { s.Status = "running"; s.StartedAt = now() })
		run1 := func(sm claude.Mode, prompt string) ([2]string, error) {
			done := make(chan [2]string, 1)
			err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: req.ProjectRoot, ModeID: sm.ID, Overrides: req.Overrides, Vars: req.Vars,
				step: &stepTurn{commandID: cmd.ID, mode: sm, prompt: prompt, integrations: step.Integrations, intTools: step.IntegrationTools,
					onDone: func(ok bool, result string) {
						r := "ok"
						if !ok {
							r = ""
						}
						done <- [2]string{r, result}
					}}})
			if err != nil {
				return [2]string{}, err
			}
			return <-done, nil
		}
		r, err := run1(sm, prompt)
		if err != nil {
			setStep(i, func(s *ChecklistStep) { s.Status = "error"; s.EndedAt = now(); s.Result = err.Error() })
			finish("failed")
			return
		}
		result, reported := stepOutcome(r[1])
		// Cost cascade: a cheaper model failed the step → one retry on the heavy model.
		if r[0] == "ok" && !reported && step.EscalateOnFail && !stopped() &&
			(req.Overrides == nil || req.Overrides.Model == "") && claude.SessionModel(sm) != sm.HeavyModel {
			hm := sm
			hm.Primary = "heavy"
			m.mu.Lock()
			m.sysItem(c, "info", fmt.Sprintf("Step %q failed on %s; retrying once on %s.", step.Title, claude.SessionModel(sm), sm.HeavyModel))
			m.mu.Unlock()
			r2, err := run1(hm, prompt+"\n\nA previous attempt with a lighter model failed:\n"+clip(result, 2000))
			if err == nil {
				r = r2
				result, reported = stepOutcome(r[1])
			}
		}
		results[step.ID] = result
		ok := r[0] == "ok" && reported
		r[1] = result
		setStep(i, func(s *ChecklistStep) {
			s.EndedAt = now()
			s.Result = clip(r[1], 4000)
			s.Status = "done"
			if !ok {
				s.Status = "error"
			}
		})
		if !ok {
			if stopped() {
				finish("stopped")
			} else {
				finish("failed")
			}
			return
		}
	}
	finish("done")
}

var stepMarker = regexp.MustCompile("(?im)^[\\s*`_>-]*STEP:\\s*(done|failed)\\b[^\\n]*$")

// stepOutcome reads the step's own verdict (its last STEP: line) and strips the marker.
// No marker counts as done: the turn itself succeeded.
func stepOutcome(text string) (result string, ok bool) {
	all := stepMarker.FindAllStringSubmatchIndex(text, -1)
	if len(all) == 0 {
		return strings.TrimSpace(text), true
	}
	last := all[len(all)-1]
	verdict := strings.ToLower(text[last[2]:last[3]])
	line := strings.Trim(text[last[0]:last[1]], " *`_>-")
	result = strings.TrimSpace(text[:last[0]] + text[last[1]:])
	if verdict == "failed" {
		if result == "" {
			result = line
		} else {
			result += "\n\n" + line
		}
		return result, false
	}
	return result, true
}

// stepMode: the base mode's models with only the step's tools, permissions and integrations.
func stepMode(base claude.Mode, s CommandStep) claude.Mode {
	sm := base
	sm.Prefix, sm.Suffix = "", ""
	sm.Supervisor = false
	if s.Tier != "" {
		sm.Primary = s.Tier
	}
	sm.Tools = slices.Clone(s.Tools)
	sm.AllowedTools = slices.Clone(s.Allow)
	sm.PermissionMode = s.PermissionMode
	if sm.PermissionMode == "" {
		sm.PermissionMode = "default"
	}
	sm.Skills = s.Skills
	sm.Integrations = nil
	off := false
	sm.OnDemand = &off
	return sm
}

// checklistState finds the run's item. Caller holds m.mu.
func (m *Manager) checklistState(c *Chat, run *checklistRun) *ChecklistState {
	for _, it := range c.Items {
		if it.ID == run.itemID {
			return it.Checklist
		}
	}
	return nil
}

// emitChecklist sends the card's new state. Caller holds m.mu.
func (m *Manager) emitChecklist(c *Chat, run *checklistRun) {
	st := m.checklistState(c, run)
	if st == nil {
		return
	}
	cp := *st
	cp.Steps = slices.Clone(st.Steps)
	m.emit(Event{"type": "itemUpdate", "chatId": c.ID, "id": run.itemID, "patch": map[string]any{"checklist": cp}})
	m.persist(c, false)
}

// ChecklistDecision answers a step waiting for confirmation: continue | skip | stop.
func (m *Manager) ChecklistDecision(chatID, decision string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	run := m.checklists[chatID]
	if run == nil {
		return errors.New("No checklist is running in this chat")
	}
	if decision != "continue" && decision != "skip" && decision != "stop" {
		return errors.New("unknown decision " + decision)
	}
	if decision == "stop" {
		run.stop = true
	}
	select {
	case run.decide <- decision:
	default:
	}
	return nil
}

// stopChecklist: ⌘. stops the whole checklist. Caller holds m.mu.
func (m *Manager) stopChecklist(chatID string) bool {
	run := m.checklists[chatID]
	if run == nil {
		return false
	}
	run.stop = true
	select {
	case run.decide <- "stop":
	default:
	}
	return true
}

// fixChecklists: a checklist left running when the app quit is stopped. Caller holds m.mu.
func fixChecklists(c *Chat) {
	for _, it := range c.Items {
		if st := it.Checklist; st != nil && (st.Status == "running" || st.Status == "waiting") {
			st.Status = "stopped"
			for i := range st.Steps {
				switch st.Steps[i].Status {
				case "running":
					st.Steps[i].Status = "error"
				case "pending", "waiting":
					st.Steps[i].Status = "skipped"
				}
			}
		}
	}
}

// chatLarge: the chat passed the "large" size of settings.stageTransitions (tokens or tool calls).
func (m *Manager) chatLarge(chatID string) bool {
	p := policyFrom(nil)
	if m.settings != nil {
		p = policyFrom(settings.Dig(m.settings.Get(), "stageTransitions"))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.load(chatID)
	if c == nil {
		return false
	}
	return sizeLarge(chatSize(c), p)
}

func chatSize(c *Chat) ChatSize {
	s := ChatSize{Items: len(c.Items), ToolCalls: c.SessionToolCalls}
	if c.Context != nil {
		s.Tokens = int(c.Context.UsedTokens)
	}
	return s
}

// sizeLarge: the single rule for "a bloated thread" (handoff, trimming).
func sizeLarge(s ChatSize, p TransitionPolicy) bool {
	return s.Tokens >= p.HandoffMinTokens || s.ToolCalls >= p.HandoffMinCalls
}
