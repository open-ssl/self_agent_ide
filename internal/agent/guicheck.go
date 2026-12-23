package agent

import (
	"context"
	"fmt"
	"os"
	"strings"

	"selfide/internal/agentcfg"
	"selfide/internal/claude"
	"selfide/internal/workspaces"
)

// The gui_check stage of the pipeline: after the work (and in the final plan review) a check agent
// tests the developed UI through the GUI on the project's stand. It is generic: the stand comes
// from <project>/.self_ide/stand.json, the stage from the mode's pipeline, nothing names a project.

// guiRun: what the stage did.
type guiRun struct {
	stageResult
	canRetest bool // the stand can show the fix (deploy or local start is configured)
}

const guiDiffMax = 14000

// guiVerdict runs the GUI check when it applies: the mode has the stage, the project has a stand,
// and the work touched frontend code. ok=false = nothing was tested. Call without m.mu.
func (m *Manager) guiVerdict(c *Chat, req SendRequest, md claude.Mode, request string, base *treeSnap) (guiRun, bool) {
	st := md.Pipeline.GuiStage()
	a, ok := stageAgent(st)
	if !ok {
		return guiRun{}, false
	}
	root := req.ProjectRoot
	paths := postChangedPaths(root, base)
	stand, err := loadStand(root)
	if err != nil {
		m.note(c, "warning", "GUI check skipped: "+err.Error())
		return guiRun{}, false
	}
	if stand == nil {
		if touchesFrontend(paths, nil) {
			m.note(c, "info", "GUI check skipped: the project has no stand (.self_ide/stand.json). Add one to test the UI after a change.")
		}
		return guiRun{}, false
	}
	if !touchesFrontend(paths, stand.UIPaths) {
		return guiRun{}, false
	}

	m.mu.Lock()
	m.setPhase(c, "GUI check")
	m.mu.Unlock()
	ws := m.workspace(root)
	env, _ := workspaces.Env(ws)
	ctx := context.Background()
	stop, prepNote, err := prepareStand(ctx, root, stand, append(os.Environ(), workspaces.EnvList(ws)...))
	defer stop()
	if err != nil {
		m.note(c, "warning", "GUI check skipped: "+err.Error())
		return guiRun{}, false
	}
	if prepNote != "" {
		m.note(c, "info", "GUI check: "+prepNote)
	}
	cfg, tools := workspaces.MCPConfig(ws, nil, nil, m.SelfBin, workspaces.SelfOptions{AllowGUI: true, GUIBackground: stand.background()})
	ctx = workspaces.WithWorkerMCP(ctx, cfg, tools)
	ctx = withStageEnv(ctx, stand.secretEnv(env))

	input := "<request>\n" + strings.TrimSpace(request) + "\n</request>\n<changed>\n" + strings.Join(paths, "\n") +
		"\n</changed>\n<stand>\n" + stand.describe() + "\n</stand>\n<diff>\n" + clipInput(requestDiff(root, base), guiDiffMax) + "\n</diff>"
	m.note(c, "info", fmt.Sprintf("GUI check started on %s (%s)", stand.target(), map[bool]string{true: "background browser", false: "live screen"}[stand.background()]))
	r := runStageFunc(ctx, root, "gui_check", a, md, input)
	m.logStage(c, md, r)
	lvl, txt := stageItem(r)
	m.note(c, lvl, txt)
	return guiRun{stageResult: r, canRetest: stand.Deploy != "" || stand.Start != ""}, true
}

// note adds a chat line.
func (m *Manager) note(c *Chat, level, text string) {
	m.mu.Lock()
	m.sysItem(c, level, text)
	m.mu.Unlock()
}

// guiAfterPost: the GUI check at the end of a request whose project checks passed. It returns the
// fix request when the check found defects and the stage fixes them. Quiet inside a plan: the final
// plan review runs the check once for the whole feature.
func (m *Manager) guiAfterPost(c *Chat, req SendRequest, md claude.Mode, base *treeSnap) *SendRequest {
	m.mu.Lock()
	skip := c.Plan != nil || m.interrupted[c.ID]
	request := lastUserText(c.Items)
	m.mu.Unlock()
	if skip {
		return nil
	}
	g, ran := m.guiVerdict(c, req, md, request, base)
	if !ran || g.Status != agentcfg.StatusFail {
		return nil
	}
	if md.Pipeline.GuiStage().OnFail != "fix" || req.postRound >= maxPostFixRounds {
		return nil
	}
	if !g.canRetest {
		m.note(c, "info", "The GUI check cannot be repeated after a fix (the stand has no deploy or start command): the findings are reported only.")
		return nil
	}
	m.mu.Lock()
	stopped := m.interrupted[c.ID]
	m.mu.Unlock()
	if stopped {
		return nil
	}
	return &SendRequest{ChatID: c.ID, ProjectRoot: req.ProjectRoot, ModeID: req.ModeID, Overrides: req.Overrides, Memory: req.Memory, Vars: req.Vars,
		planContinue: guiFixPrompt(g.Text, req.postRound+1), postFixed: true, postRound: req.postRound + 1}
}

// guiFixPrompt: what the lead gets when the GUI test found defects.
func guiFixPrompt(report string, round int) string {
	body := strings.TrimSpace(statusRe.ReplaceAllString(report, ""))
	return fmt.Sprintf("The GUI test of your change on the stand found defects (fix round %d of %d). Fix exactly the FIX items below, nothing else; never revert changes that were already in the working tree before this request. The change is put on the stand and tested again after your fix.\n\n%s", round, maxPostFixRounds, body)
}

// planRequestText: the plan as the GUI tester's request.
func planRequestText(title string, items []PlanItem) string {
	var b strings.Builder
	b.WriteString("Feature (plan): " + title + "\n")
	for _, it := range items {
		fmt.Fprintf(&b, "- %s %s\n", it.Num, it.Text)
	}
	return b.String()
}
