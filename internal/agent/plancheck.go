package agent

import (
	"context"
	"fmt"
	"github.com/open-ssl/harness_ade_core/supervisor"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"selfide/internal/agentcfg"
	"selfide/internal/claude"
	"selfide/internal/gitx"
	"selfide/internal/store"
	"selfide/internal/workspaces"
)

// Final validation of a completed plan. When the last item is closed, a check agent (the
// verifier's model and tools, with limits sized for a whole plan) compares the result with the
// plan: every item against the code, every artifact the plan names (a spec file, a Figma link,
// any other document) against the implementation, and the full diff since the plan was accepted.
// A plan without artifacts is its own spec. It runs in any mode; the agent reaches the
// workspace's connectors (Figma, Jira, ...) through the IDE's proxy like any other worker.

// PlanBase: the working tree when the plan was accepted (see treeSnap), kept across restarts.
type PlanBase struct {
	Rev       string   `json:"rev,omitempty"`
	Untracked []string `json:"untracked,omitempty"`
}

func (b *PlanBase) snap() *treeSnap {
	if b == nil {
		return nil
	}
	s := &treeSnap{rev: b.Rev, untracked: map[string]bool{}}
	for _, f := range b.Untracked {
		s.untracked[f] = true
	}
	return s
}

func planBaseOf(root string) *PlanBase {
	s := takeSnapshot(root)
	b := &PlanBase{Rev: s.rev}
	for f := range s.untracked {
		b.Untracked = append(b.Untracked, f)
	}
	slices.Sort(b.Untracked)
	return b
}

// PlanVerdict: the final check's result, shown with the plan.
type PlanVerdict struct {
	Status string `json:"status"` // pass | fail | none | error
	Text   string `json:"text,omitempty"`
	At     int64  `json:"at"`
}

// defaultMaxReviewRounds: reviews of one plan before the loop stops for the user
// (settings planAuto.maxReviewRounds).
const defaultMaxReviewRounds = 8

const planCheckMaxDiff = 50000

var (
	planURLRe  = regexp.MustCompile(`https?://[^\s)\]>"'` + "`" + `]+`)
	planPathRe = regexp.MustCompile(`(?:~|\.{1,2})?[\w./@-]*[\w@-]\.(?:md|markdown|txt|pdf|png|jpe?g|gif|webp|svg|json|ya?ml|html?|csv|docx?|xlsx?|fig)\b`)
)

// planArtifacts: the links and files the plan names, files resolved against the project root.
func planArtifacts(root, source string) (urls, files []string) {
	for _, u := range planURLRe.FindAllString(source, -1) {
		u = strings.TrimRight(u, ".,;:")
		if !slices.Contains(urls, u) {
			urls = append(urls, u)
		}
	}
	cleaned := planURLRe.ReplaceAllString(source, " ")
	for _, p := range planPathRe.FindAllString(cleaned, -1) {
		abs := store.ExpandHome(p)
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(root, abs)
		}
		line := p
		if st, err := os.Stat(abs); err != nil {
			line += " (not found)"
		} else if st.IsDir() {
			continue
		} else if abs != p {
			line += " → " + abs
		}
		if !slices.Contains(files, line) {
			files = append(files, line)
		}
	}
	return urls, files
}

// planCheckInput: the full plan, its items with their states, its artifacts and the diff since
// the plan was accepted (the diff is cut last).
func planCheckInput(root, title, source string, items []PlanItem, base *PlanBase, connectorTools []string, history []PlanVerdict, partial ...bool) string {
	var b strings.Builder
	part := len(partial) > 0 && partial[0]
	b.WriteString("<plan title=\"" + title + "\">\n" + strings.TrimSpace(source) + "\n</plan>\n")
	if part {
		b.WriteString("<scope>PARTIAL plan: items marked [x] are done and are what you review; items marked [ ] or [~] are not implemented yet, do not report them (or what depends only on them) as gaps. The review itself is NOT reduced: for the done items do the complete review: the business problem of the whole plan, the logic, the code as it really is, running the behaviour, the tests and the business scenarios, with the same depth and every step as a final review.</scope>\n")
	}
	b.WriteString("<items>\n")
	for _, it := range items {
		box := " "
		switch it.State {
		case "done":
			box = "x"
		case "skipped":
			box = "-"
		}
		b.WriteString(strings.Repeat("  ", it.Depth) + "- [" + box + "] " + it.Num + ". " + it.Text + "\n")
	}
	b.WriteString("</items>\n<artifacts>\n")
	urls, files := planArtifacts(root, source)
	for _, f := range files {
		b.WriteString("file: " + f + "\n")
	}
	for _, u := range urls {
		b.WriteString("link: " + u + "\n")
	}
	b.WriteString("</artifacts>\n")
	if len(urls) > 0 {
		if len(connectorTools) > 0 {
			b.WriteString("<connectors>" + strings.Join(connectorTools, ", ") + "</connectors>\n")
		} else {
			b.WriteString("<connectors>none: links that need a connector are \"not verified\"</connectors>\n")
		}
	}
	if h := reviewHandoff(root); h != "" {
		b.WriteString("<handoff note=\"written by the author for you: stands, how to sign in (connector tools, never the browser form unless stated), what to open, commands, expected numbers. Check independently, do not ask for these again\">\n" + h + "\n</handoff>\n")
	}
	if mp := mapReviewInput(root, title+"\n"+source); mp != "" {
		b.WriteString(mp + "\n")
	}
	if len(history) > 0 {
		b.WriteString("<review_history>\n")
		for i, h := range history {
			b.WriteString(fmt.Sprintf("round %d: %s\n%s\n", i+1, h.Status, strings.TrimSpace(h.Text)))
		}
		b.WriteString("</review_history>\n")
	}
	d := requestDiff(root, base.snap())
	if !part && len(history) > 0 {
		b.WriteString(incrementalNote + "\n")
	}
	if d == "" {
		b.WriteString("<diff>no changes since the plan was accepted</diff>")
	} else {
		if r := []rune(d); len(r) > planCheckMaxDiff {
			d = string(r[:planCheckMaxDiff]) + "\n… diff cut here: read the remaining files listed in the stat above"
		}
		b.WriteString("<diff note=\"every change since the plan was accepted\">\n" + d + "\n</diff>")
	}
	return b.String()
}

// planReviewer: the "plan-reviewer" check agent; without a model of its own it runs on the
// mode's heavy model (the lead's tier), never the light one the per-request verifier uses.
func planReviewer(md claude.Mode) (agentcfg.Agent, bool) {
	a, ok := agentcfg.ByID("plan-reviewer", agentcfg.KindCheck)
	if !ok {
		return a, false
	}
	if a.Model == "" {
		// Author and reviewer come from different model families (no shared blind spots) when a
		// connected subscription allows it; an explicit model in the agent file always wins.
		a.Model = pickCrossFamily(authorModels(md), reviewerCandidates())
	}
	if a.Model == "" {
		a.Model = md.HeavyModel
	}
	if a.Model == "" {
		a.Model = "opus"
	}
	return a, true
}

// noFixRe: a "FIX:" line that says there is nothing to fix ("none", "нет блокирующих замечаний"); never a plan item.
var noFixRe = regexp.MustCompile(`(?i)^(none|n/a|nothing|no (blocking |further |more )?(issues|problems|gaps|fixes|findings|remarks)|нет([[:space:].,:;]|$)|ничего|замечаний нет|—|-)`)

// askLineRe / noteLineRe: findings that are not defects. ASK = a decision only the owner can make, NOTE = hygiene beyond the plan.
var (
	askLineRe  = regexp.MustCompile(`(?m)^\s*(?:[-*]\s*|\d+[.)]\s*)?(?:\*\*)?ASK:(?:\*\*)?\s*(.+?)\s*$`)
	noteLineRe = regexp.MustCompile(`(?m)^\s*(?:[-*]\s*|\d+[.)]\s*)?(?:\*\*)?NOTE:(?:\*\*)?\s*(.+?)\s*$`)
)

func reviewLines(re *regexp.Regexp, report string) []string {
	var out []string
	for _, m := range re.FindAllStringSubmatch(report, -1) {
		if t := strings.TrimSpace(m[1]); t != "" && !noFixRe.MatchString(t) {
			out = append(out, t)
		}
	}
	return out
}

var fixLineRe = regexp.MustCompile(`(?m)^\s*(?:[-*]\s*|\d+[.)]\s*)?(?:\*\*)?FIX:(?:\*\*)?\s*(.+?)\s*$`)

// reviewFixes: the FIX lines of a review; a failed review without any is one item (its report).
func reviewFixes(report string) []string {
	var out []string
	for _, m := range fixLineRe.FindAllStringSubmatch(report, -1) {
		if t := strings.TrimSpace(m[1]); t != "" && !noFixRe.MatchString(t) && len(out) < 30 {
			out = append(out, t)
		}
	}
	if len(out) == 0 && !askLineRe.MatchString(report) && !noteLineRe.MatchString(report) {
		if t := strings.Join(strings.Fields(report), " "); t != "" {
			if r := []rune(t); len(r) > 600 {
				t = string(r[:600]) + "…"
			}
			out = append(out, t)
		}
	}
	return out
}

// addReviewItems appends a top-level item "Review fixes (round N)" with one child per fix and
// reopens the plan. Caller holds m.mu.
func (p *ChatPlan) addReviewItems(round int, fixes []string) error {
	top := 0
	for _, it := range p.Items {
		head, _, _ := strings.Cut(it.Num, ".")
		var n int
		if _, err := fmt.Sscanf(head, "%d", &n); err == nil && n > top {
			top = n
		}
	}
	num := fmt.Sprint(top + 1)
	p.Items = append(p.Items, PlanItem{Num: num, Text: fmt.Sprintf(p.tr("Review fixes (round %d)", "Правки по ревью (раунд %d)"), round), State: "todo"})
	for i, f := range fixes {
		p.Items = append(p.Items, PlanItem{Num: fmt.Sprintf("%s.%d", num, i+1), Text: f, Depth: 1, State: "todo"})
	}
	p.Status = "active"
	p.UpdatedAt = now()
	return p.write(p.fullSource())
}

// planConnectors: every connector of the workspace that is not off, plus the chat's pinned ones:
// the artifacts decide what the check needs. Call with m.mu held.
func (m *Manager) planConnectors(ctx context.Context, c *Chat, root string) (context.Context, []string) {
	if m.Workspaces == nil {
		return ctx, nil
	}
	ws := m.workspace(root)
	ids := m.connectorIDs(c, root)
	cfg, tools := workspaces.WorkerMCP(ws, ids, m.SelfBin)
	if cfg == "" {
		return ctx, nil
	}
	return workspaces.WithWorkerMCP(ctx, cfg, tools), tools
}

// reviewStepText: one reviewer step as the plan panel shows it ("Read docs/spec.md", "Bash: go test ./...").
func reviewStepText(s workspaces.Step) string {
	clip := func(t string, n int) string {
		t = strings.Join(strings.Fields(t), " ")
		if r := []rune(t); len(r) > n {
			return string(r[:n]) + "…"
		}
		return t
	}
	if s.Tool == "" {
		return clip(s.Text, 140)
	}
	arg := ""
	for _, k := range []string{"file_path", "path", "pattern", "command", "query", "url", "fileKey", "spreadsheet_id"} {
		if v, ok := s.Input[k].(string); ok && v != "" {
			arg = v
			break
		}
	}
	name := s.Tool
	if strings.HasPrefix(name, "mcp__") {
		name = strings.Join(strings.Split(strings.TrimPrefix(name, "mcp__"), "__"), " · ")
	}
	if arg == "" {
		return name
	}
	return name + ": " + clip(arg, 110)
}

// endReview clears the review state. Caller holds m.mu.
func (m *Manager) endReview(c *Chat) {
	if p := c.Plan; p != nil && p.Reviewing {
		p.Reviewing, p.ReviewStep = false, ""
		m.emitPlan(c)
	}
}

// runPlanCheck reviews the completed plan. A failed review turns its findings into new plan items
// and reopens the plan; when the plan ran on auto, auto goes on with them, and the next completion
// is reviewed again, until a review passes or the round limit is reached.
// guiAsync: the GUI check's result, produced next to the review.
type guiAsync struct {
	g   guiRun
	ran bool
}

func (m *Manager) runPlanCheck(c *Chat, req SendRequest, md claude.Mode) {
	m.runPlanCheckOpt(c, req, md, false)
}

// runPlanCheckOpt: partial = the plan is not complete; only its done items are reviewed, and the
// verdict neither finishes the plan nor continues auto.
func (m *Manager) runPlanCheckOpt(c *Chat, req SendRequest, md claude.Mode, partial bool) {
	m.mu.Lock()
	p := c.Plan
	a, ok := planReviewer(md)
	if p == nil || !ok {
		m.endReview(c)
		if c.Status == "running" {
			m.setStatus(c, "idle")
			m.afterStatus(c)
		}
		m.mu.Unlock()
		return
	}
	title, items, base, history := p.Title, slices.Clone(p.Items), p.Base, slices.Clone(p.Reviews)
	source := p.fullSource()
	ctx, tools := m.planConnectors(context.Background(), c, req.ProjectRoot)
	p.Reviewing, p.ReviewStep = true, ""
	p.Note = fmt.Sprintf(p.tr("Review in progress (round %d)", "Идёт ревью (раунд %d)"), len(history)+1)
	m.sysItem(c, "info", p.tr("Plan review started: ", "Началось ревью плана: ")+a.Label+" ("+a.Model+")")
	m.emitPlan(c)
	m.mu.Unlock()
	ctx = withStageProgress(ctx, func(s workspaces.Step) {
		t := reviewStepText(s)
		if t == "" {
			return
		}
		m.mu.Lock()
		if c.Plan == p && p.Reviewing {
			p.ReviewStep = t
			m.emitPlan(c)
		}
		m.mu.Unlock()
	})

	// The reviewers can use the UI like the GUI check does: a headless browser, nothing on screen. Without it a reviewer
	// can only ask the coder for a "browser check", which no code change can satisfy and which comes back every round.
	needUI := !partial && planNeedsUI(items, postChangedPaths(req.ProjectRoot, base.snap()))
	if needUI {
		ws := m.workspace(req.ProjectRoot)
		if cfg, gt := workspaces.MCPConfig(ws, m.connectorIDs(c, req.ProjectRoot), nil, m.SelfBin, workspaces.SelfOptions{AllowGUI: true, GUIBackground: true}); cfg != "" {
			ctx = workspaces.WithWorkerMCP(ctx, cfg, gt)
			tools = append(tools, "headless browser (GUI tools)")
		}
	}
	input := planCheckInput(req.ProjectRoot, title, source, items, base, tools, history, partial)
	if blk := workspaceEnvBlock(m.workspace(req.ProjectRoot)); blk != "" {
		input = blk + "\n" + input
	}
	// The GUI check and the system-map refresh depend on the finished code, not on the reviewer's verdict:
	// they run while the reviewer reads, so the whole review costs the slowest of the three, not their sum.
	// A GUI defect still fails the review; a failed review simply discards the GUI result (the fixes change the UI).
	var guiCh chan guiAsync
	var mapDone chan struct{}
	if !partial {
		guiCh = make(chan guiAsync, 1)
		planText := planRequestText(title, items)
		baseSnap := base.snap()
		go func() {
			g, ran := m.guiVerdict(c, req, md, planText, baseSnap)
			guiCh <- guiAsync{g, ran}
		}()
		mapDone = make(chan struct{})
		go func() {
			defer close(mapDone)
			m.mapRefresh(c, req, md)
		}()
	}
	r := m.fanOutReview(ctx, c, req.ProjectRoot, a, md, input, partial, needUI)
	// A review that did not reach a verdict (error, limit stop) is run once more: the owner is away.
	if r.Status != agentcfg.StatusPass && r.Status != agentcfg.StatusFail {
		m.mu.Lock()
		interrupted := m.interrupted[c.ID]
		m.mu.Unlock()
		if !interrupted {
			r = m.fanOutReview(ctx, c, req.ProjectRoot, a, md, input, partial, needUI)
		}
	}
	// The UI was tested through the GUI on the stand (gui_check) while the reviewer worked; its defects
	// fail an accepted review like the reviewer's own FIX lines.
	if guiCh != nil {
		g := <-guiCh
		if r.Status == agentcfg.StatusPass && g.ran && g.g.Status == agentcfg.StatusFail {
			r.Status = agentcfg.StatusFail
			r.Text = strings.TrimSpace(statusRe.ReplaceAllString(r.Text, "")) + "\n\nGUI check on the stand:\n" + strings.TrimSpace(statusRe.ReplaceAllString(g.g.Text, ""))
		}
	}
	if mapDone != nil {
		<-mapDone
	}
	// Only defects fail a review: owner questions and hygiene are reported, they never reopen the plan.
	if r.Status == agentcfg.StatusFail && len(reviewFixes(r.Text)) == 0 {
		r.Status = agentcfg.StatusPass
	}
	if asks, notes := reviewLines(askLineRe, r.Text), reviewLines(noteLineRe, r.Text); len(asks)+len(notes) > 0 {
		var b strings.Builder
		if len(asks) > 0 {
			b.WriteString("Decisions for the owner (the review went on with its assumptions):\n- " + strings.Join(asks, "\n- "))
		}
		if len(notes) > 0 {
			if b.Len() > 0 {
				b.WriteString("\n\n")
			}
			b.WriteString("Beyond the plan (not done, not blocking):\n- " + strings.Join(notes, "\n- "))
		}
		m.note(c, "info", b.String())
	}

	m.mu.Lock()
	p.Reviewing, p.ReviewStep = false, ""
	_, txt := stageItem(r)
	// The verdict is the answer of the review, not a grey status line: its own block, coloured by status.
	m.push(c, &Item{Kind: "system", ID: newID(), Level: "review", Name: r.Status, Text: txt, Ts: now()})
	var next *SendRequest
	if c.Plan == p && !m.interrupted[c.ID] {
		v := PlanVerdict{Status: r.Status, Text: strings.TrimSpace(statusRe.ReplaceAllString(r.Text, "")), At: now()}
		p.Verify = &v
		if !partial {
			p.Reviews = append(p.Reviews, v)
		}
		round := len(p.Reviews)
		switch {
		case partial:
			switch r.Status {
			case agentcfg.StatusPass:
				p.Note = p.tr("Partial review passed: the done items are fine", "Частичное ревью пройдено: выполненные пункты в порядке")
			case agentcfg.StatusFail:
				fixes := reviewFixes(v.Text)
				if err := p.addReviewItems(round, fixes); err != nil {
					m.sysItem(c, "error", "Could not add the review fixes to the plan: "+err.Error())
				}
				p.Note = fmt.Sprintf(p.tr("Partial review found %d gap(s): added to the plan", "Частичное ревью нашло недочётов: %d — добавлены в план"), len(fixes))
			default:
				p.Note = p.tr("The review did not finish: ", "Ревью не завершилось: ") + r.Status
			}
			m.sysItem(c, "info", p.Note)
		case r.Status == agentcfg.StatusPass:
			p.Note = p.tr("Review passed: the feature is done", "Ревью пройдено: фича готова")
			m.sysItem(c, "info", p.handoffReport(req.ProjectRoot, v.Text))
		case r.Status != agentcfg.StatusFail:
			p.Note = p.tr("The review did not finish: ", "Ревью не завершилось: ") + r.Status
		case reviewStuck(p.Reviews, reviewFixes(v.Text)):
			left := reviewFixes(v.Text)
			p.Status, p.Auto, p.Armed = "done", false, false
			p.Note = fmt.Sprintf(p.tr("The review stopped repeating itself: %d point(s) are left for you", "Ревью перестало сходиться: %d пункт(ов) оставлено вам"), len(left))
			m.sysItem(c, "warning", p.Note+":\n- "+strings.Join(left, "\n- "))
		case round > m.autoSettings().MaxReview:
			p.Note = fmt.Sprintf(p.tr("Review still fails after %d rounds: decide yourself", "Ревью не пройдено после %d раундов: решение за вами"), round-1)
			m.sysItem(c, "warning", p.Note)
		default:
			fixes := reviewFixes(v.Text)
			if err := p.addReviewItems(round, fixes); err != nil {
				m.sysItem(c, "error", "Could not add the review fixes to the plan: "+err.Error())
				break
			}
			p.Note = fmt.Sprintf(p.tr("Review found %d gap(s): the plan is reopened", "Ревью нашло недочётов: %d — план снова открыт"), len(fixes))
			m.sysItem(c, "info", p.Note)
			if p.Armed {
				p.Auto, p.IdleTurns, p.sameItem, p.autoItem = true, 0, 0, ""
				if it := p.next(); it != nil {
					m.sysItem(c, "info", p.tr("Auto plan → ", "Авто-план → ")+it.Num+" "+it.Text)
					next = &SendRequest{ChatID: c.ID, ProjectRoot: req.ProjectRoot, ModeID: m.rocketModeID(c), Overrides: req.Overrides, Memory: req.Memory,
						Vars: req.Vars, planContinue: fillAutoPrompt(m.autoSettings().Prompt, p, it)}
				}
			}
		}
		if r.Status == agentcfg.StatusPass {
			p.Armed = false // the feature is done: the dialog's rocket ends here
		}
		m.emitPlan(c)
	}
	if next == nil && c.Status == "running" {
		m.setStatus(c, "idle")
		m.afterStatus(c)
	}
	m.persist(c, true)
	m.mu.Unlock()
	if next != nil {
		if err := m.Send(*next); err != nil {
			m.mu.Lock()
			m.sysItem(c, "error", err.Error())
			m.setStatus(c, "error")
			m.mu.Unlock()
		}
	}
}

// handoffReport: what the owner reads after an unattended run: the plan, the review, the decisions
// taken on the way, the items left for the owner's own check and the files changed since the plan began.
func (p *ChatPlan) handoffReport(root, verdict string) string {
	done, total := p.progress()
	var b strings.Builder
	fmt.Fprintf(&b, p.tr("Ready for your review: %s\nItems done: %d of %d · review rounds: %d", "Готово к вашей проверке: %s\nПунктов выполнено: %d из %d · раундов ревью: %d"), p.Title, done, total, len(p.Reviews))
	if d := p.deferredNums(); d != "" {
		fmt.Fprintf(&b, "\n"+p.tr("Left for your own check: %s", "Оставлено на вашу проверку: %s"), d)
	}
	if v := strings.TrimSpace(verdict); v != "" {
		if r := []rune(v); len(r) > 800 {
			v = string(r[:800]) + "…"
		}
		b.WriteString("\n" + p.tr("Reviewer: ", "Ревьюер: ") + v)
	}
	if sum := p.decisionsSummary(); sum != "" {
		b.WriteString("\n" + sum)
	}
	if p.BaseHead != "" {
		if out, err := gitx.Run(root, 15*time.Second, "diff", "--stat", p.BaseHead); err == nil && strings.TrimSpace(out) != "" {
			b.WriteString("\n" + p.tr("Changes since the plan began:\n", "Изменения с начала плана:\n") + strings.TrimSpace(out))
		}
	}
	return b.String()
}

// incrementalNote: a repeat review does not start over. The first round was exhaustive; later rounds
// confirm the named fixes and look for regressions in what changed since, which is what a fix can break.
const incrementalNote = "<scope>INCREMENTAL: an earlier round already reviewed the whole plan. Now: (1) verify each FIX of <review_history> " +
	"is really done, by running or reading it; (2) review only the files changed since that round for regressions and new defects; " +
	"(3) do not redo the full review and do not re-open points that were already confirmed. Report FIX lines only for defects found now.</scope>"

// Review focuses: one monolithic reviewer walking eleven steps one after another is the slowest stage of the flow.
// The same agent runs as two specialists at once, each on its own half; the wall time is the slower of the two.
var reviewFocuses = []string{
	"<focus>BEHAVIOUR AND DATA. Do steps 5, 7, 9, 10 and 11 only: start what was built and run its real scenarios and edge cases, use it as the owner would, " +
		"and compare every number it produces with an independent source of truth, stating both values. When the input lists a headless browser, use it to open the UI, " +
		"switch periods, reload, and look at the empty, loading and error states yourself; never ask the coder to do a browser check you can do. Do not review code style or read code you do not need to run.</focus>",
	"<focus>REQUIREMENTS, CODE AND TESTS. Do steps 1, 2, 3, 4, 6 and 8 only: every item and artifact is really implemented, the solution fits the problem, " +
		"no regressions in what uses the changed code, the business scenarios have tests that assert them. Another reviewer runs the application end to end; do not.</focus>",
}

// fanOutReview runs the plan reviewer once per focus in parallel and merges the verdicts: the review fails when any
// specialist fails, passes only when all pass, and an unfinished specialist is reported as unfinished (the caller retries).
func (m *Manager) fanOutReview(ctx context.Context, c *Chat, root string, a agentcfg.Agent, md claude.Mode, input string, partial, needUI bool) stageResult {
	if partial || len(reviewFocuses) < 2 {
		r := runStageFunc(ctx, root, "plan_check", a, md, input)
		m.logStage(c, md, r)
		return r
	}
	res := make([]stageResult, len(reviewFocuses))
	var wg sync.WaitGroup
	for i, f := range reviewFocuses {
		wg.Add(1)
		go func(i int, f string) {
			defer wg.Done()
			if i == 0 && needUI {
				res[i] = m.runWithBrowser(ctx, c, root, a, md, f+"\n"+input)
				return
			}
			res[i] = runStageFunc(ctx, root, "plan_check", a, md, f+"\n"+input)
			m.logStage(c, md, res[i])
		}(i, f)
	}
	wg.Wait()
	return mergeReviews(res)
}

// mergeReviews: the combined verdict of parallel specialists; FIX lines are deduplicated.
func mergeReviews(res []stageResult) stageResult {
	out := res[0]
	var texts []string
	seen := map[string]bool{}
	failed, unfinished := false, false
	for _, r := range res {
		switch r.Status {
		case agentcfg.StatusFail:
			failed = true
		case agentcfg.StatusPass:
		default:
			unfinished = true
			if out.Status == agentcfg.StatusPass || out.Status == agentcfg.StatusFail {
				out = r
			}
		}
		if r.Duration > out.Duration {
			out.Duration = r.Duration
		}
		var keep []string
		for _, line := range strings.Split(strings.TrimSpace(statusRe.ReplaceAllString(r.Text, "")), "\n") {
			k := strings.ToLower(strings.TrimSpace(line))
			if k != "" && fixLineRe.MatchString(line) {
				if seen[k] {
					continue
				}
				seen[k] = true
			}
			keep = append(keep, line)
		}
		if t := strings.TrimSpace(strings.Join(keep, "\n")); t != "" {
			texts = append(texts, t)
		}
	}
	switch {
	case unfinished && !failed:
		return out // the caller treats a non-verdict as unfinished and retries
	case failed:
		out.Status = agentcfg.StatusFail
	default:
		out.Status = agentcfg.StatusPass
	}
	out.Text = strings.Join(texts, "\n\n") + "\nSTATUS: " + out.Status
	return out
}

// fixWithoutLead runs the review's fixes on executors directly and hands the result to the next review, which is what
// verifies them (it confirms every FIX of its history). The lead is not asked to plan or to read the reports.
func (m *Manager) fixWithoutLead(c *Chat, req SendRequest, md claude.Mode, o *orchestration, plan supervisor.Plan, nums []string) {
	next := m.orchRun(c, req, o, plan)
	if next == nil { // stopped by the user
		return
	}
	if strings.HasPrefix(next.planContinue, "The harness rejected") { // the plan did not pass the checks: the lead takes over
		if err := m.Send(*next); err != nil {
			m.mu.Lock()
			m.sysItem(c, "error", err.Error())
			m.setStatus(c, "error")
			m.mu.Unlock()
		}
		return
	}
	m.mu.Lock()
	p := c.Plan
	if p == nil || m.interrupted[c.ID] {
		m.mu.Unlock()
		return
	}
	_, _ = p.sync()
	for i := range p.Items {
		if slices.Contains(nums, p.Items[i].Num) {
			p.Items[i].State = "done"
		}
	}
	if err := p.write(p.fullSource()); err != nil {
		m.sysItem(c, "error", "Could not save the plan: "+err.Error())
	}
	p.complete()
	p.Status, p.Auto, p.Note = "done", false, "Plan complete"
	p.Reviewing = true
	m.setPhase(c, "plan review")
	m.emitPlan(c)
	m.mu.Unlock()
	m.runPlanCheck(c, req, md)
}

// connectorIDs: every connector of the workspace that is not off, plus the chat's pinned ones.
func (m *Manager) connectorIDs(c *Chat, root string) []string {
	ws := m.workspace(root)
	var ids []string
	for _, in := range ws.Integrations {
		if in.Policy != "off" {
			ids = append(ids, in.ID)
		}
	}
	for _, id := range c.PinnedIntegrations {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// reviewFixKey: a FIX line reduced to its first words, so the same complaint worded a little differently is recognised.
func reviewFixKey(s string) string {
	var b []rune
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b = append(b, r)
		}
		if len(b) >= 48 {
			break
		}
	}
	return string(b)
}

// reviewStuck: the review loop makes no progress. Every finding must be fixed, so the loop only gives up when the same
// set of fixes came back in three rounds in a row (the coder cannot satisfy it). What is left goes to the owner as a list.
func reviewStuck(reviews []PlanVerdict, fixes []string) bool {
	if len(reviews) < 3 {
		return false
	}
	key := func(fs []string) string {
		var ks []string
		for _, f := range fs {
			ks = append(ks, reviewFixKey(f))
		}
		slices.Sort(ks)
		return strings.Join(ks, "|")
	}
	cur := key(fixes)
	for _, r := range reviews[len(reviews)-3 : len(reviews)-1] {
		if key(reviewFixes(r.Text)) != cur {
			return false
		}
	}
	return true
}

// uiWordsRe: what a plan says about a screen the owner will use.
var uiWordsRe = regexp.MustCompile(`(?i)(\bui\b|\bgui\b|screen|page|dashboard|frontend|interface|button|form\b|chart|экран|страниц|интерфейс|дашборд|кнопк|форм[аыуе]\b|график|вёрстк|верстк)`)

// planNeedsUI: the plan's work has a user interface. Decided from the plan, not from a stand: the changed files
// (frontend code) or the plan's own words (a screen, a dashboard, a page). Such a plan is reviewed in a real browser.
func planNeedsUI(items []PlanItem, changed []string) bool {
	if touchesFrontend(changed, nil) {
		return true
	}
	for _, it := range items {
		if uiWordsRe.MatchString(it.Text) {
			return true
		}
	}
	return false
}

// isBrowserStep: a step of the headless-browser connector.
func isBrowserStep(s workspaces.Step) bool {
	return strings.Contains(s.Tool, "playwright") || strings.Contains(s.Tool, "browser_")
}

const browserDemand = "\n<must>A UI is part of this plan, and an earlier attempt of this review never opened it. Before any verdict open the application in the headless browser " +
	"(browser_navigate, browser_snapshot, browser_click ...): start it yourself if it is not running, load its first screen, walk the main scenario and the empty, error and period-switch states, and check the browser console. " +
	"A verdict on the UI without browser calls is not accepted.</must>"

// runWithBrowser runs the behaviour reviewer of a plan that has a UI. A review that did not use the browser is not a
// review of the UI: it is run once more with the demand, and when it still did not open the browser it counts as unfinished.
func (m *Manager) runWithBrowser(ctx context.Context, c *Chat, root string, a agentcfg.Agent, md claude.Mode, input string) stageResult {
	var r stageResult
	for attempt := 0; attempt < 2; attempt++ {
		var used int
		var mu sync.Mutex
		prev := stageProgress(ctx)
		cx := withStageProgress(ctx, func(s workspaces.Step) {
			if isBrowserStep(s) {
				mu.Lock()
				used++
				mu.Unlock()
			}
			if prev != nil {
				prev(s)
			}
		})
		in := input
		if attempt == 1 {
			in += browserDemand
		}
		r = runStageFunc(cx, root, "plan_check", a, md, in)
		m.logStage(c, md, r)
		mu.Lock()
		n := used
		mu.Unlock()
		if n > 0 || (r.Status != agentcfg.StatusPass && r.Status != agentcfg.StatusFail) {
			return r
		}
		if r.Status == agentcfg.StatusFail && attempt == 1 {
			return r // its defects are real even when it skipped the browser
		}
	}
	r.Status = "none"
	r.Text += "\n\nThe reviewer never opened the UI in the browser, so the UI is not reviewed."
	m.note(c, "warning", "Plan review: the UI was not opened in the browser even after a second request; the review is unfinished.")
	return r
}

// workspaceEnvBlock: the addresses kept in the workspace's environment (plain values that look like URLs or hosts)
// and the names of its Keychain secrets, so the reviewer uses the real stands instead of guessing. Secret values are never printed.
func workspaceEnvBlock(ws workspaces.Workspace) string {
	var keys []string
	for k := range ws.Env {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var b strings.Builder
	for _, k := range keys {
		v := strings.TrimSpace(ws.Env[k])
		if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") || strings.Contains(strings.ToUpper(k), "URL") || strings.Contains(strings.ToUpper(k), "HOST") {
			b.WriteString(k + "=" + v + "\n")
		} else {
			b.WriteString(k + " (set, value hidden)\n")
		}
	}
	for _, n := range ws.Secrets {
		b.WriteString(n + " (Keychain secret, in the process environment, value hidden)\n")
	}
	if b.Len() == 0 {
		return ""
	}
	return "<workspace_env note=\"real stands and credentials of this workspace are in the process environment: use these addresses, do not guess routes or hosts\">\n" + b.String() + "</workspace_env>"
}

// reviewHandoffFile: where the author leaves what a reviewer needs to verify the work without asking.
const reviewHandoffFile = ".self_ide/review-handoff.md"

// reviewHandoff: the author's verification pack (cut at 6000 characters), "" when there is none.
func reviewHandoff(root string) string {
	data, err := os.ReadFile(filepath.Join(root, reviewHandoffFile))
	if err != nil {
		return ""
	}
	t := strings.TrimSpace(string(data))
	if r := []rune(t); len(r) > 6000 {
		t = string(r[:6000]) + "…"
	}
	return t
}
