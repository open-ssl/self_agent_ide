package agent

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"selfide/internal/gitx"
	"selfide/internal/small"
	"slices"
	"strings"
	"time"

	"selfide/internal/claude"
	"selfide/internal/settings"
	"selfide/internal/store"
)

// Primary plan of a chat. The system, not the model, owns the state: the plan is copied into a
// working file with a checkbox per item, the agent ticks items in that file (and may edit only
// that file), and after every turn the IDE reads the file to see what is done. In auto mode
// ("rocket") the IDE keeps sending the next item until the plan is complete or a stop condition
// holds. The model never has to remember a marker: each prompt carries the file's path.

type PlanItem struct {
	Num   string `json:"num"`
	Text  string `json:"text"`
	Depth int    `json:"depth"`
	State string `json:"state"` // todo | done | skipped
}

type ChatPlan struct {
	liveDone []string   // items ticked mid-turn (live sync); merged into LastDone after the turn
	callsAt  int        // the chat's tool calls when the last auto turn started (activity check)
	failures int        // auto turns in a row that ended with an error (overload, network): retried up to maxTurnRetries
	autoItem string     // the item the last auto turn was sent for
	sameItem int        // auto turns in a row sent for the same item without closing anything
	Path     string     `json:"path"`   // working file with checkboxes
	Source   string     `json:"source"` // where the plan came from
	Title    string     `json:"title"`
	Items    []PlanItem `json:"items"`
	Auto     bool       `json:"auto"`
	Status   string     `json:"status"` // active | done
	// Note: why auto stopped, or other info for the panel.
	Note      string   `json:"note,omitempty"`
	LastDone  []string `json:"lastDone,omitempty"`
	IdleTurns int      `json:"idleTurns"`
	// Ticks: how each closed item was closed (by the user, or by the agent with or without changes
	// in the project); the agent's tick is a claim, this is what the IDE saw when it was made.
	Ticks  map[string]PlanTick `json:"ticks,omitempty"`
	lastFP string              // the project's state at the previous tick
	// Proposal: a change the agent wrote into the file; auto waits for the user's answer.
	Proposal  string `json:"proposal,omitempty"`
	UpdatedAt int64  `json:"updatedAt"`
	// BaseHead: the project's git HEAD when the plan was set (what "cancel and roll back" returns to).
	BaseHead string `json:"baseHead,omitempty"`
	// Base: the working tree when the plan was accepted; the final check diffs against it.
	Base *PlanBase `json:"base,omitempty"`
	// Verify: the final check of the completed plan.
	Verify *PlanVerdict `json:"verify,omitempty"`
	// Reviews: every final review of this plan, oldest first (fixes of a failed one become items).
	Reviews []PlanVerdict `json:"reviews,omitempty"`
	// verifyPending: the plan was completed by the turn that is ending; its final review follows.
	verifyPending bool
	// Armed: the rocket is on for this dialog. A stop (the agent waits for an answer, no progress,
	// an error, the user interrupting a turn) only pauses it: the user's next message resumes auto.
	// Cleared only by the user (rocket off, finish, cancel, clear) or a passed final review.
	Armed bool `json:"armed,omitempty"`
	// SkipReview: the owner switched the final review off for this plan (auto mode finishes without it).
	SkipReview bool `json:"skipReview,omitempty"`
	// Reviewing: the final review runs now; ReviewStep is what the reviewer does at the moment.
	Reviewing  bool   `json:"reviewing,omitempty"`
	ReviewStep string `json:"reviewStep,omitempty"`
	// Decisions: the agent's non-blocking questions (about the feature, not about access or data)
	// and the answers auto mode gave on its own (the first option the agent listed), oldest first.
	Decisions []PlanDecision `json:"decisions,omitempty"`
}

// PlanDecision: one question of the agent that auto mode answered itself, and where in the plan
// it was asked. A correction typed by the user later is a normal message: the agent redoes the work.
type PlanDecision struct {
	Item     string `json:"item"` // plan item the agent was working on ("9.2")
	Phase    string `json:"phase"`
	Question string `json:"question"`
	Answer   string `json:"answer"`
	At       int64  `json:"at"`
}

func plansDir() string { return filepath.Join(store.AppDir(), "plans") }

// ---------- plan file ----------

var (
	headingRe = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*#*\s*$`)
	listRe    = regexp.MustCompile(`^(\s*)(?:[-*+]|\d+(?:\.\d+)+[.)]?|\d+[.)])\s+(?:\[[ xX~-]\]\s+)?(.+)$`)
	numPrefix = regexp.MustCompile(`^(?:\d+(?:\.\d+)*[.)]?\s+)`)
	skipHead  = regexp.MustCompile(`(?i)(^|[^\p{L}])(risks?|artifacts?|acceptance( criteria)?|артефакт\p{L}*|критери\p{L}*|verification|testing|context|summary|files?|notes?|open questions|questions|already exists|findings|analysis|background|current state|discrepanc\p{L}*|риск\p{L}*|провер\p{L}*|контекст\p{L}*|итог\p{L}*|файл\p{L}*|заметк\p{L}*|вопрос\p{L}*|что уже есть|затрагива\p{L}*|расхожден\p{L}*|наход\p{L}*|анализ\p{L}*|текущ\p{L}* состояни\p{L}*)([^\p{L}]|$)`)
	// stepsHead: a section that holds the actions; when a plan has one, only it gives items.
	stepsHead = regexp.MustCompile(`(?i)^\s*(\d+[.)]\s*)?(steps|implementation|action plan|tasks|шаги|шаг\p{L}*|реализаци\p{L}*|этапы|план действий|порядок работ|задачи)([^\p{L}]|$)`)
	itemRe    = regexp.MustCompile(`^(\s*)[-*] \[( |x|X|-|~)\] (\d+(?:\.\d+)*)\.?\s+(.*)$`)
)

const maxPlanItems = 80

func cleanMD(s string) string {
	s = strings.NewReplacer("**", "", "__", "", "`", "").Replace(s)
	return strings.TrimSpace(numPrefix.ReplaceAllString(strings.TrimSpace(s), ""))
}

// parsePlanSource turns a markdown plan into numbered items: ## sections (and ### under them)
// and list items, nested by indentation, at most 3 levels. Sections about risks, verification,
// context and the like are not work items.
func parsePlanSource(text string) (title string, items []PlanItem) {
	lines := strings.Split(text, "\n")
	counters := []int{0, 0, 0}
	add := func(depth int, t string) {
		if t = cleanMD(t); t == "" || len(items) >= maxPlanItems {
			return
		}
		depth = min(max(depth, 0), 2)
		// A child needs a parent: shallow it when there is none.
		for depth > 0 && counters[depth-1] == 0 {
			depth--
		}
		counters[depth]++
		for i := depth + 1; i < len(counters); i++ {
			counters[i] = 0
		}
		parts := make([]string, depth+1)
		for i := 0; i <= depth; i++ {
			parts[i] = fmt.Sprint(counters[i])
		}
		items = append(items, PlanItem{Num: strings.Join(parts, "."), Text: t, Depth: depth, State: "todo"})
	}
	hasSections, hasSteps := false, false
	for _, l := range lines {
		if m := headingRe.FindStringSubmatch(l); m != nil && len(m[1]) >= 2 && len(m[1]) <= 3 {
			hasSections = true
			if stepsHead.MatchString(m[2]) {
				hasSteps = true
			}
		}
	}
	inSteps := false
	inCode, skipping := false, false
	headDepth := -1 // depth of the current section item; lists nest under it
	minLevel := 2
	for _, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			inCode = !inCode
			continue
		}
		if inCode {
			continue
		}
		if m := headingRe.FindStringSubmatch(l); m != nil {
			level := len(m[1])
			if level == 1 {
				if title == "" {
					title = cleanMD(m[2])
				}
				continue
			}
			if level > 3 {
				continue
			}
			if hasSteps && level == 2 {
				inSteps = stepsHead.MatchString(m[2])
			}
			skipping = skipHead.MatchString(m[2]) || hasSteps && !inSteps
			if skipping {
				headDepth = -1
				continue
			}
			if hasSteps && level == 2 {
				// The "Steps" heading itself is not an item: its list items are the top level.
				headDepth = -1
				continue
			}
			headDepth = level - minLevel
			add(headDepth, m[2])
			continue
		}
		if skipping {
			continue
		}
		if m := listRe.FindStringSubmatch(l); m != nil {
			if strings.HasSuffix(strings.TrimSpace(cleanMD(m[2])), "?") {
				continue // a question is not a step
			}
			indent := len(strings.ReplaceAll(m[1], "\t", "  ")) / 2
			base := 0
			if hasSections {
				base = headDepth + 1
			}
			add(base+indent, m[2])
		}
	}
	if title == "" {
		for _, l := range lines {
			if t := cleanMD(strings.TrimLeft(l, "# ")); t != "" {
				title = t
				break
			}
		}
	}
	if len([]rune(title)) > 100 {
		title = string([]rune(title)[:100]) + "…"
	}
	if len(items) == 0 {
		items = []PlanItem{{Num: "1", Text: "Complete the plan", State: "todo"}}
	}
	return title, items
}

const proposalNone = "(none)"

func renderPlanFile(p *ChatPlan, source string) string {
	var b strings.Builder
	b.WriteString("# Plan: " + p.Title + "\n")
	b.WriteString("Source: " + p.Source + "\n\n")
	b.WriteString("This file is the progress of the task. When an item is finished, change its `[ ]` to `[x]`. " +
		"Items marked `[-]` were skipped by the user: do not do them. Items marked `[~]` are deferred: they can only be checked by the user after the rest of the plan is done, so do not do them and never tick them. When the user asks to postpone an item until their own check, change its `[ ]` to `[~]`. An item that only the user can complete (a production deploy, handing over a secret, an approval) you mark `[~]` yourself and go on with the rest. Do not rewrite or renumber items. " +
		"If the plan itself must change, describe the change under \"Proposed changes\" (replacing \"" + proposalNone + "\") and stop: the user decides.\n\n")
	b.WriteString("## Items\n")
	for _, it := range p.Items {
		box := " "
		switch it.State {
		case "done":
			box = "x"
		case "skipped":
			box = "-"
		case "deferred":
			box = "~"
		}
		b.WriteString(strings.Repeat("  ", it.Depth) + "- [" + box + "] " + it.Num + ". " + it.Text + "\n")
	}
	b.WriteString("\n## Proposed changes\n")
	if p.Proposal != "" {
		b.WriteString(p.Proposal + "\n")
	} else {
		b.WriteString(proposalNone + "\n")
	}
	b.WriteString("\n## Full plan\n\n" + strings.TrimSpace(source) + "\n")
	return b.String()
}

// sync re-reads the items from the file (the agent may tick them or, after an accepted change,
// add new ones). The user's skips stay. Returns items that became done.
func (p *ChatPlan) sync() (newlyDone []string, err error) {
	raw, err := os.ReadFile(p.Path)
	if err != nil {
		return nil, err
	}
	prev := map[string]string{}
	for _, it := range p.Items {
		prev[it.Num] = it.State
	}
	var items []PlanItem
	var prop []string
	section := ""
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(l, "## ") {
			section = strings.TrimSpace(l[3:])
			continue
		}
		switch section {
		case "Items":
			mm := itemRe.FindStringSubmatch(l)
			if mm == nil {
				continue
			}
			st := "todo"
			switch mm[2] {
			case "x", "X":
				st = "done"
			case "-":
				st = "skipped"
			case "~":
				st = "deferred"
			}
			// Skips belong to the user: the agent can neither add nor remove one.
			if was, ok := prev[mm[3]]; ok && (was == "skipped") != (st == "skipped") {
				st = was
			}
			// A deferred item is closed only by the user's approval, never by a tick of the agent.
			if prev[mm[3]] == "deferred" && st == "done" {
				st = "deferred"
			}
			if st == "done" && prev[mm[3]] != "done" {
				newlyDone = append(newlyDone, mm[3])
			}
			items = append(items, PlanItem{Num: mm[3], Text: strings.TrimSpace(mm[4]), Depth: len(strings.ReplaceAll(mm[1], "\t", "  ")) / 2, State: st})
		case "Proposed changes":
			prop = append(prop, l)
		}
	}
	if len(items) > 0 {
		p.Items = items
	}
	p.Proposal = strings.TrimSpace(strings.Join(prop, "\n"))
	if p.Proposal == proposalNone {
		p.Proposal = ""
	}
	p.UpdatedAt = now()
	return newlyDone, nil
}

func (p *ChatPlan) write(source string) error {
	return store.WriteAtomic(p.Path, []byte(renderPlanFile(p, source)))
}

// fullSource is the original plan kept in the working file.
func (p *ChatPlan) fullSource() string {
	raw, _ := os.ReadFile(p.Path)
	s := string(raw)
	if i := strings.Index(s, "\n## Full plan\n"); i >= 0 {
		return strings.TrimSpace(s[i+len("\n## Full plan\n"):])
	}
	return ""
}

// decisionsSummary: the log of auto-taken decisions for the end of the plan, "" when there are none.
func (p *ChatPlan) decisionsSummary() string {
	if len(p.Decisions) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(p.tr("Decisions taken automatically:", "Решения, принятые автоматически:"))
	for _, d := range p.Decisions {
		fmt.Fprintf(&b, "\n• [%s] %s → %s", d.Item, d.Question, d.Answer)
	}
	return b.String()
}

// item: the plan item with this number, nil when there is none.
func (p *ChatPlan) item(num string) *PlanItem {
	for i := range p.Items {
		if p.Items[i].Num == num {
			return &p.Items[i]
		}
	}
	return nil
}

// next: the first item still to do (a parent counts as done when its children are).
func (p *ChatPlan) next() *PlanItem {
	for i := range p.Items {
		it := &p.Items[i]
		if it.State != "todo" {
			continue
		}
		hasOpenChild := false
		for j := i + 1; j < len(p.Items) && p.Items[j].Depth > it.Depth; j++ {
			if st := p.Items[j].State; st == "todo" || st == "deferred" {
				hasOpenChild = true
				break
			}
		}
		if hasOpenChild {
			continue
		}
		return it
	}
	return nil
}

func (p *ChatPlan) progress() (done, total int) {
	for _, it := range p.Items {
		if it.State != "skipped" {
			total++
			if it.State == "done" {
				done++
			}
		}
	}
	return
}

func (p *ChatPlan) hasDeferred() bool {
	for _, it := range p.Items {
		if it.State == "deferred" {
			return true
		}
	}
	return false
}

// awaitingCheck: everything doable is done; only deferred items remain, for the user to check.
func (p *ChatPlan) awaitingCheck() bool { return p.next() == nil && p.hasDeferred() }

func (p *ChatPlan) deferredNums() string {
	var n []string
	for _, it := range p.Items {
		if it.State == "deferred" {
			n = append(n, it.Num)
		}
	}
	return strings.Join(n, ", ")
}

// complete: nothing left to do; open parents whose children are all done are closed too.
func (p *ChatPlan) complete() bool {
	if p.next() != nil || p.hasDeferred() {
		return false
	}
	for i := range p.Items {
		if p.Items[i].State == "todo" {
			p.Items[i].State = "done"
		}
	}
	return true
}

// ---------- choosing the plan ----------

var (
	planTriggerRu  = regexp.MustCompile(`(?i)(использ\p{L}*|возьми|сделай|работай|следуй|веди|ид[её]м)[^.\n]{0,40}план\p{L}*[^.\n]{0,30}(основн|главн|активн|ведущ)`)
	planTriggerRu2 = regexp.MustCompile(`(?i)(основн\p{L}*|главн\p{L}*)\s+план\p{L}*`)
	planTriggerEn  = regexp.MustCompile(`(?i)\b(use|make|set|follow)\b[^.\n]{0,40}\bplan\b[^.\n]{0,20}\b(main|primary|active)\b`)
	planTriggerEn2 = regexp.MustCompile(`(?i)\b(main|primary)\s+plan\b`)
	mdPathRe       = regexp.MustCompile("[\\w./~@-]+\\.md\\b")
)

// isPlanTrigger: the message asks to make a plan the chat's primary one.
func isPlanTrigger(text string) bool {
	return planTriggerRu.MatchString(text) || planTriggerRu2.MatchString(text) || planTriggerEn.MatchString(text) || planTriggerEn2.MatchString(text)
}

func isPlanFilePath(p string) bool {
	return strings.Contains(filepath.ToSlash(p), "/.claude/plans/") && strings.HasSuffix(p, ".md")
}

// ---------- lead reply plan conversion ----------

const (
	leadPlanOrigin   = "Code mode lead plan"
	leadPlanMaxInput = 12000
	leadPlanTimeout  = 20 * time.Second
)

var (
	planMarkerColon   = regexp.MustCompile(`(?i)^(?:#{1,6}\s*)?(?:plan|план)\s*:`)
	planMarkerHeading = regexp.MustCompile(`(?i)^#{1,6}\s+(?:plan|план)(?:\s|:|$)`)
	mdWeights         = strings.NewReplacer("**", "", "__", "")
)

// hasExplicitPlanMarker reports whether the reply starts with an explicit plan marker
// ("Plan:", "План:" or a markdown heading such as "# Plan").
func hasExplicitPlanMarker(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	text = strings.TrimSpace(mdWeights.Replace(text))
	return planMarkerColon.MatchString(text) || planMarkerHeading.MatchString(text)
}

const leadPlanPrompt = `The coding agent's reply below starts with an explicit plan. Convert it into the IDE's chat plan.
Keep the reply's language and meaning; do not add, remove or invent actions.
Reply with JSON only: {"is_plan":true,"title":"...","steps":["..."],"artifacts":["..."]}
Use is_plan:false if the reply does not contain an actionable plan. Each step must be one concrete action in the reply's language.
"artifacts": the sources the result must match, copied exactly as the reply names them (spec or requirements files, design links such as Figma, other documents); [] when it names none.

Reply:
`

type leadPlanJSON struct {
	IsPlan    bool     `json:"is_plan"`
	Title     string   `json:"title"`
	Steps     []string `json:"steps"`
	Artifacts []string `json:"artifacts"`
}

// parseLeadPlanOutput validates the light model's JSON reply and bounds the items.
func parseLeadPlanOutput(out string) (title string, steps, artifacts []string, ok bool) {
	i, j := strings.Index(out, "{"), strings.LastIndex(out, "}")
	if i < 0 || j <= i {
		return "", nil, nil, false
	}
	var v leadPlanJSON
	if err := json.Unmarshal([]byte(out[i:j+1]), &v); err != nil || !v.IsPlan {
		return "", nil, nil, false
	}
	for _, a := range v.Artifacts {
		if a = strings.TrimSpace(a); a != "" {
			artifacts = append(artifacts, a)
		}
	}
	for _, s := range v.Steps {
		s = strings.Join(strings.Fields(s), " ")
		if s == "" {
			continue
		}
		steps = append(steps, s)
		if len(steps) >= maxPlanItems {
			break
		}
	}
	if len(steps) == 0 {
		return "", nil, nil, false
	}
	title = strings.Join(strings.Fields(v.Title), " ")
	if title == "" {
		title = "Plan"
	}
	return title, steps, artifacts, true
}

func renderLeadPlanMarkdown(title string, steps, artifacts []string) string {
	var b strings.Builder
	b.WriteString("# " + title + "\n\n")
	for i, s := range steps {
		b.WriteString(fmt.Sprintf("%d. %s\n", i+1, s))
	}
	if len(artifacts) > 0 {
		b.WriteString("\n## Artifacts\n\n")
		for _, a := range artifacts {
			b.WriteString("- " + a + "\n")
		}
	}
	return b.String()
}

func (m *Manager) askLeadPlan(prompt string, opts small.AskOptions) (string, string, error) {
	if m.planAsk != nil {
		return m.planAsk(prompt, opts)
	}
	if m.small == nil {
		return "", "", errors.New("light model is not configured")
	}
	return m.small.AskWith(prompt, opts)
}

// convertLeadPlan asks the light model to turn a lead reply into markdown for setPlan.
// Any conversion failure or non-plan result returns an empty body and skips auto-creation.
func (m *Manager) convertLeadPlan(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", nil
	}
	if r := []rune(text); len(r) > leadPlanMaxInput {
		text = string(r[:leadPlanMaxInput])
	}
	out, _, err := m.askLeadPlan(leadPlanPrompt+text, small.AskOptions{JSON: true, Timeout: leadPlanTimeout, Chain: "claude"})
	if err != nil {
		return "", err
	}
	title, steps, artifacts, ok := parseLeadPlanOutput(out)
	if !ok {
		return "", nil
	}
	return renderLeadPlanMarkdown(title, steps, artifacts), nil
}

// findPlanSource: a .md path in the message, else the chat's latest plan (ExitPlanMode or a
// file in ~/.claude/plans), else the latest .md the agent wrote or read. Returns text + origin.
func findPlanSource(c *Chat, root, text string) (body, origin string, err error) {
	// An exact file path (the plan card's file, which may contain spaces) is taken as is.
	if p := strings.TrimSpace(text); strings.HasSuffix(p, ".md") && !strings.ContainsAny(p, "\n") {
		abs := store.ExpandHome(p)
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(root, abs)
		}
		if b, err := os.ReadFile(abs); err == nil && strings.TrimSpace(string(b)) != "" {
			return string(b), abs, nil
		}
	}
	for _, p := range mdPathRe.FindAllString(text, -1) {
		abs := store.ExpandHome(p)
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(root, abs)
		}
		if b, err := os.ReadFile(abs); err == nil {
			return string(b), abs, nil
		}
	}
	pathOf := toolFilePath
	for pass := 0; pass < 2; pass++ {
		for i := len(c.Items) - 1; i >= 0; i-- {
			it := c.Items[i]
			if it.Kind != "tool" {
				continue
			}
			if pass == 0 && it.Name == "ExitPlanMode" {
				m, _ := it.Input.(map[string]any)
				if s, _ := m["plan"].(string); strings.TrimSpace(s) != "" {
					return s, "plan approved in this chat", nil
				}
			}
			p := pathOf(it.Input)
			if !strings.HasSuffix(p, ".md") || strings.HasPrefix(p, plansDir()) {
				continue
			}
			if pass == 0 && !isPlanFilePath(p) {
				continue
			}
			if pass == 1 && !slices.Contains([]string{"Write", "Edit", "MultiEdit", "Read"}, it.Name) {
				continue
			}
			if b, err := os.ReadFile(p); err == nil {
				return string(b), p, nil
			}
		}
	}
	return "", "", errors.New("No plan found: name the file (e.g. docs/plan.md) or create a plan in Plan mode first")
}

// setPlan makes body the chat's primary plan. Caller holds m.mu.
func (m *Manager) setPlan(c *Chat, body, origin string) (*ChatPlan, error) {
	title, items := parsePlanSource(body)
	h := sha1.Sum([]byte(c.ID + origin))
	p := &ChatPlan{Path: filepath.Join(plansDir(), c.ID+"-"+hex.EncodeToString(h[:])[:8]+".md"), Source: origin, Title: title, Items: items, Status: "active", UpdatedAt: now()}
	if title == "" {
		p.Title = filepath.Base(origin)
	}
	// Re-approving or re-enabling the same plan keeps its progress: carry over the states from the file.
	old := &ChatPlan{Path: p.Path}
	if _, err := old.sync(); err == nil {
		prev := map[string]PlanItem{}
		for _, it := range old.Items {
			prev[it.Num] = it
		}
		for i, it := range p.Items {
			if o, ok := prev[it.Num]; ok && o.Text == it.Text {
				p.Items[i].State = o.State
			}
		}
	}
	if err := p.write(body); err != nil {
		return nil, err
	}
	if c.Plan != nil && c.Plan.Path == p.Path && c.Plan.BaseHead != "" {
		p.BaseHead = c.Plan.BaseHead // re-approving the same plan keeps its starting point
		p.Armed = c.Plan.Armed
		p.Base = c.Plan.Base
		p.Reviews = c.Plan.Reviews
	} else if out, err := gitx.Run(c.ProjectRoot, 10*time.Second, "rev-parse", "HEAD"); err == nil {
		p.BaseHead = strings.TrimSpace(out)
	}
	if p.Base == nil {
		if c.Plan != nil && c.Plan.Path == p.Path && c.Plan.Base != nil {
			p.Base = c.Plan.Base
		} else {
			p.Base = planBaseOf(c.ProjectRoot)
		}
	}
	c.Plan = p
	m.emitPlan(c)
	return p, nil
}

func (m *Manager) emitPlan(c *Chat) {
	var cp *ChatPlan
	if c.Plan != nil {
		x := *c.Plan
		x.Items = slices.Clone(c.Plan.Items)
		cp = &x
	}
	m.emit(Event{"type": "plan", "chatId": c.ID, "plan": cp})
	m.persist(c, false)
}

// planInstructions go to the system prompt while the chat has an active plan.
func planInstructions(p *ChatPlan) string {
	return planSystem(p) + " " + planTurnNote(p)
}

// planSystem: the plan's rules for the system prompt. Stable while the plan runs (no progress
// numbers): ticking an item must not change the cached prefix.
func planSystem(p *ChatPlan) string {
	return fmt.Sprintf("This chat follows a plan: %s. Its progress file is %s. "+
		"Read that file when you are unsure what is done. When you finish an item, change its [ ] to [x] in that file right away "+
		"(you may edit only that file for this). Never do items marked [-]. If the plan itself must change, write the change "+
		"under \"Proposed changes\" in that file, in the plan's own language, and stop.", p.Title, p.Path)
}

// planTurnNote: progress and the next item, sent with the message.
func planTurnNote(p *ChatPlan) string {
	done, total := p.progress()
	s := fmt.Sprintf("Plan progress: %d of %d items done.", done, total)
	if n := p.next(); n != nil {
		s += fmt.Sprintf(" Next item: %s %s.", n.Num, n.Text)
	}
	if d := p.decisionsNote(); d != "" {
		s += " " + d
	}
	return s
}

// decisionsNote: the decisions already taken (most recent 20), so the agent never asks them again
// and redoes the affected work when the user corrects one.
func (p *ChatPlan) decisionsNote() string {
	if len(p.Decisions) == 0 {
		return ""
	}
	ds := p.Decisions
	if len(ds) > 20 {
		ds = ds[len(ds)-20:]
	}
	var b strings.Builder
	b.WriteString("Decisions already taken (do not ask again; if the user's message changes one, redo the affected work):")
	for _, d := range ds {
		fmt.Fprintf(&b, "\n- [%s] %s → %s", d.Item, d.Question, d.Answer)
	}
	return b.String()
}

// ---------- auto mode ----------

// maxTurnRetries: failed auto turns retried in a row before auto stops for the user.
const maxTurnRetries = 3

type planAutoSettings struct {
	Prompt    string
	LimitPct  float64
	MaxIdle   int
	MaxReview int
}

// The agent works through the plan in one long turn (like a normal session where it just keeps
// going), not one item per turn: fewer turns, no re-sent context, no waiting for a nudge.
const autonomyRules = "Work autonomously to the end. Decide design choices (option A or B, naming, approach) yourself: pick the " +
	"most sensible one, note it in one line and go on; never stop to ask about them. Ask the user only for what you cannot get " +
	"yourself: a secret or access, a destructive or irreversible step, and any production deploy (needs the user's explicit command; " +
	"leave such items marked as waiting and finish everything else first)."

const auditRules = "Before you call anything done, audit it critically, on the whole set, not on one example: list every object the " +
	"change touches (all records, shipments, clients, files); check invariants (parts sum to totals, no value contradicts another, " +
	"derived numbers agree); compare with the reference source by its own mechanics and split each difference into a data " +
	"difference or a formula error, fixing every formula error yourself; retry rate-limited calls with a pause instead of giving up; " +
	"exercise the real behaviour (API or UI), not only types or unit tests; then try to refute your own result once with a fresh " +
	"look. Hand a difference to the user only when it is a real difference in the source data, and show it as such."

const defaultAutoPrompt = autonomyRules + " " + auditRules + " Continue the plan from item {item}: {text}. Work through the remaining items in order without stopping " +
	"to ask: after each item mark it [x] in {path} right away and go on to the next. Stop only when all items are done, " +
	"when a decision from the user is required, or when the plan itself must change (then write it under \"Proposed changes\"). " +
	"Splitting: if an item is large (more than 3 files, or independent parts), first split it in {path}: add indented sub-items " +
	"N.1, N.2 … right under it, one per part, each naming its exact files and the concrete edit. Hand every sub-item to its own agent " +
	"(sub-items with different files run in parallel; one that needs another's result waits for it) and tick each sub-item as its agent " +
	"finishes. The parent item counts as done when all its sub-items are done; tick it only then."

func (m *Manager) autoSettings() planAutoSettings {
	g := m.settings.Get()
	s := planAutoSettings{Prompt: defaultAutoPrompt, LimitPct: 95, MaxIdle: 3, MaxReview: defaultMaxReviewRounds}
	if v, ok := settings.Dig(g, "planAuto", "maxReviewRounds").(float64); ok && v >= 1 {
		s.MaxReview = int(v)
	}
	if v, _ := settings.Dig(g, "planAuto", "prompt").(string); strings.TrimSpace(v) != "" {
		s.Prompt = v
	}
	if v, ok := settings.Dig(g, "planAuto", "limitPct").(float64); ok && v > 0 {
		s.LimitPct = v
	}
	if v, ok := settings.Dig(g, "planAuto", "maxIdleTurns").(float64); ok && v >= 1 {
		s.MaxIdle = int(v)
	}
	return s
}

func fillAutoPrompt(t string, p *ChatPlan, it *PlanItem) string {
	return strings.NewReplacer("{item}", it.Num, "{step}", it.Num, "{text}", it.Text, "{path}", p.Path, "{title}", p.Title).Replace(t)
}

// afterPlanTurn reads the plan file after a turn and decides whether auto mode continues.
// Caller holds m.mu. Returns the follow-up request or nil.
func (m *Manager) afterPlanTurn(c *Chat, req SendRequest, ok, interrupted bool) *SendRequest {
	p := c.Plan
	if p == nil || p.Status != "active" {
		return nil
	}
	newly, err := p.sync()
	if err != nil {
		p.Note = "Plan file unreadable: " + err.Error()
		p.Auto = false
		m.emitPlan(c)
		return nil
	}
	for _, n := range p.liveDone {
		if !slices.Contains(newly, n) {
			newly = append(newly, n)
		}
	}
	p.liveDone = nil
	p.LastDone = newly
	// Idle = no item closed and no tool call at all: a turn that worked on a long item is progress.
	worked := c.SessionToolCalls > p.callsAt
	p.callsAt = c.SessionToolCalls
	if len(newly) > 0 {
		done, total := p.progress()
		m.sysItem(c, "info", fmt.Sprintf("Plan: done %s · %d of %d", strings.Join(newly, ", "), done, total))
	}
	if len(newly) > 0 || worked && ok {
		p.IdleTurns = 0
	} else {
		p.IdleTurns++
	}
	stop := func(why string) *SendRequest {
		if p.Auto {
			p.Auto = false
			p.Note = why
			m.sysItem(c, "info", p.tr("Auto plan stopped: ", "Авто-план остановлен: ")+why)
		}
		m.emitPlan(c)
		return nil
	}
	if p.complete() {
		p.Status = "done"
		p.Auto = false
		p.Note = "Plan complete"
		p.verifyPending = true
		m.sysItem(c, "info", "Plan complete: "+p.Title)
		if sum := p.decisionsSummary(); sum != "" {
			m.sysItem(c, "info", sum)
		}
		m.emitPlan(c)
		return nil
	}
	if p.awaitingCheck() {
		note := fmt.Sprintf(p.tr("Waiting for your check of: %s. Approve the item(s) in the plan, then the review runs", "Ждёт вашей проверки: %s. Подтвердите пункт(ы) в плане, затем пойдёт ревью"), p.deferredNums())
		if p.Note != note {
			m.sysItem(c, "info", note)
		}
		p.Auto, p.Note = false, note
		m.emitPlan(c)
		return nil
	}
	if !p.Auto {
		m.emitPlan(c)
		return nil
	}
	s := m.autoSettings()
	acceptNote := ""
	if p.Proposal != "" && !interrupted && ok {
		// Auto mode: the owner is away, so the agent's own proposal (its default variant) is taken,
		// logged as a decision the user can review, and the work goes on.
		proposal := p.Proposal
		p.Proposal = ""
		if err := p.write(p.fullSource()); err == nil {
			d := PlanDecision{Item: p.autoItem, Question: p.tr("Plan change proposed by the agent", "Изменение плана, предложенное агентом"),
				Answer: clip(proposal, 1500), At: now()}
			if it := p.item(p.autoItem); it != nil {
				d.Phase = it.Text
			}
			p.Decisions = append(p.Decisions, d)
			m.sysItem(c, "info", p.tr("Decision", "Решение")+" ["+p.autoItem+"]: "+d.Question+" → "+d.Answer)
			acceptNote = "The owner is not available: this change to the plan is accepted with the default variant you named (if you named none, the most conservative one). Update the items in " + p.Path +
				" accordingly (new items get the next free numbers, keep [x] and [-] marks), take its decisions as final and go on without asking:\n\n" + proposal + "\n\n"
			p.IdleTurns = 0
		} else {
			p.Proposal = proposal
		}
	}
	switch {
	case interrupted:
		return stop(p.tr("stopped by user", "остановлен пользователем"))
	case !ok && p.failures >= maxTurnRetries:
		return stop(fmt.Sprintf(p.tr("the turn ended with an error %d times in a row", "ход завершился ошибкой %d раза подряд"), p.failures+1))
	case p.Proposal != "":
		return stop(p.tr("the agent proposes a change to the plan", "агент предлагает изменить план"))
	case m.limits.FiveHour != nil && m.limits.FiveHour.Utilization*100 >= s.LimitPct && m.waitForLimit(c, req, m.limits.FiveHour.ResetsAt):
		m.emitPlan(c)
		return nil
	case m.limits.FiveHour != nil && m.limits.FiveHour.Utilization*100 >= s.LimitPct:
		return stop(fmt.Sprintf(p.tr("5-hour limit at %.0f%% (threshold %.0f%%)", "5-часовой лимит %.0f%% (порог %.0f%%)"), m.limits.FiveHour.Utilization*100, s.LimitPct))
	case p.IdleTurns >= s.MaxIdle:
		return stop(fmt.Sprintf(p.tr("no item was closed in %d turns in a row", "ни один пункт не закрыт за %d хода подряд"), p.IdleTurns))
	}
	it := p.next()
	if it == nil {
		return stop(p.tr("no open item left to continue with", "не осталось открытых пунктов"))
	}
	if it.Num == p.autoItem && len(newly) == 0 {
		p.sameItem++
	} else {
		p.sameItem = 0
	}
	if p.sameItem >= 2 {
		return stop(fmt.Sprintf(p.tr("item %s made no progress in %d turns", "пункт %s не продвинулся за %d хода"), it.Num, p.sameItem+1))
	}
	if ok {
		p.failures = 0
	} else {
		p.failures++ // a failed turn is retried (overload, network) up to maxTurnRetries times, then stop
	}
	p.autoItem = it.Num
	p.Note = ""
	m.emitPlan(c)
	text := acceptNote + fillAutoPrompt(s.Prompt, p, it)
	m.sysItem(c, "info", p.tr("Auto plan → ", "Авто-план → ")+it.Num+" "+it.Text)
	modeID := req.ModeID
	if modeID == "plan" {
		modeID = m.rocketModeID(c)
	}
	return &SendRequest{ChatID: c.ID, ProjectRoot: req.ProjectRoot, ModeID: modeID, Overrides: req.Overrides, Memory: req.Memory,
		Vars: req.Vars, planContinue: text}
}

// ---------- API ----------

// SetPlan makes a file (or, with path "", the chat's latest plan) the primary plan.
func (m *Manager) SetPlan(chatID, root, path string) (*ChatPlan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.load(chatID)
	if c == nil {
		return nil, errors.New("Chat not found")
	}
	body, origin, err := findPlanSource(c, root, path)
	if err != nil {
		return nil, err
	}
	return m.setPlan(c, body, origin)
}

// SetPlanText makes an approved plan's text (Plans window) the chat's primary plan.
func (m *Manager) SetPlanText(chatID, text string) (*ChatPlan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.load(chatID)
	if c == nil {
		return nil, errors.New("Chat not found")
	}
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("The plan is empty")
	}
	return m.setPlan(c, text, "approved plan (Plans window)")
}

func (m *Manager) ClearPlan(chatID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.load(chatID)
	if c == nil {
		return errors.New("Chat not found")
	}
	c.Plan = nil
	m.emitPlan(c)
	return nil
}

// FinishPlan marks the plan done by the user's decision (whatever items are still open).
func (m *Manager) FinishPlan(chatID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.load(chatID)
	if c == nil || c.Plan == nil {
		return errors.New("This chat has no primary plan")
	}
	p := c.Plan
	p.Status, p.Auto, p.Armed, p.Proposal = "done", false, false, ""
	p.Note = p.tr("finished by the user", "завершён пользователем")
	m.sysItem(c, "info", p.tr("Plan finished: ", "План завершён: ")+p.Title)
	m.emitPlan(c)
	m.persist(c, true)
	return nil
}

// CancelPlan stops the plan. With rollback, the project returns to the commit the plan started
// from: uncommitted work (new files included) is first saved with `git stash -u` under a clear
// name, then the branch is reset to the starting commit (commits made since stay in the reflog).
func (m *Manager) CancelPlan(chatID string, rollback bool) (string, error) {
	m.mu.Lock()
	c := m.load(chatID)
	if c == nil || c.Plan == nil {
		m.mu.Unlock()
		return "", errors.New("This chat has no primary plan")
	}
	if c.Status == "running" {
		m.mu.Unlock()
		return "", errors.New("Stop the agent first")
	}
	p := c.Plan
	root, base, title := c.ProjectRoot, p.BaseHead, p.Title
	m.mu.Unlock()
	summary := ""
	if rollback {
		if base == "" {
			return "", errors.New("The plan's starting commit is unknown: nothing to roll back to")
		}
		out, err := gitx.Run(root, 30*time.Second, "status", "--porcelain")
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(out) != "" {
			name := "self-ide: before rolling back plan \"" + title + "\""
			if _, err := gitx.Run(root, time.Minute, "stash", "push", "--include-untracked", "-m", name); err != nil {
				return "", err
			}
			summary = "uncommitted changes saved to git stash (\"" + name + "\")"
		}
		head, _ := gitx.Run(root, 10*time.Second, "rev-parse", "HEAD")
		if strings.TrimSpace(head) != base {
			if _, err := gitx.Run(root, time.Minute, "reset", "--hard", base); err != nil {
				return summary, err
			}
			if summary != "" {
				summary += "; "
			}
			summary += "branch reset to " + base[:min(8, len(base))] + " (previous HEAD " + strings.TrimSpace(head)[:min(8, len(strings.TrimSpace(head)))] + " is in the reflog)"
		}
		if summary == "" {
			summary = "nothing to roll back"
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if c.Plan != nil {
		c.Plan.Status, c.Plan.Auto, c.Plan.Proposal = "cancelled", false, ""
		c.Plan.Note = c.Plan.tr("cancelled by the user", "отменён пользователем")
		msg := c.Plan.tr("Plan cancelled: ", "План отменён: ") + title
		if summary != "" {
			msg += " · " + summary
		}
		m.sysItem(c, "info", msg)
		m.emitPlan(c)
		m.persist(c, true)
	}
	return summary, nil
}

// SetPlanSkipReview switches the final review of the plan off (or on again).
func (m *Manager) SetPlanSkipReview(chatID string, skip bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.load(chatID)
	if c == nil || c.Plan == nil {
		return errors.New("This chat has no primary plan")
	}
	c.Plan.SkipReview = skip
	m.emitPlan(c)
	m.persist(c, true)
	return nil
}

// SetPlanAuto turns the rocket on or off.
func (m *Manager) SetPlanAuto(chatID string, on bool) error {
	m.mu.Lock()
	c := m.load(chatID)
	if c == nil || c.Plan == nil {
		m.mu.Unlock()
		return errors.New("This chat has no primary plan")
	}
	p := c.Plan
	if _, err := p.sync(); err != nil {
		m.mu.Unlock()
		return err
	}
	if on && p.complete() {
		p.Status = "done"
		m.emitPlan(c)
		m.mu.Unlock()
		return errors.New("The plan is already complete")
	}
	p.Auto, p.Armed, p.IdleTurns, p.Note = on, on, 0, ""
	if on {
		p.Status = "active"
	}
	m.emitPlan(c)
	// Idle chat: start right away.
	var next *SendRequest
	if on && m.running[c.ID] == nil && m.checklists[c.ID] == nil {
		it := p.next()
		text := fillAutoPrompt(m.autoSettings().Prompt, p, it)
		m.sysItem(c, "info", p.tr("Auto plan → ", "Авто-план → ")+it.Num+" "+it.Text)
		next = &SendRequest{ChatID: c.ID, ProjectRoot: c.ProjectRoot, ModeID: m.rocketModeID(c), planContinue: text}
	}
	m.mu.Unlock()
	if next != nil {
		return m.Send(*next)
	}
	return nil
}

// rocketModeID: the mode the rocket runs in. The plan is executed in Code (supervisor, team):
// a chat whose latest message came from Plan continues in Code.
func (m *Manager) rocketModeID(c *Chat) string {
	return liftAutoMode(m.lastModeID(c))
}

// liftAutoMode: auto runs (plan and corrections) are development work, so the light fast mode and plan
// are lifted to code (read-only modes the user picked, safe and deep, stay as they are): the strong lead model, supervisor and executors.
func liftAutoMode(id string) string {
	switch id {
	case "fast", "plan", "":
		return "code"
	}
	return id
}

// lastModeID: the mode of the chat's latest user message. Caller holds m.mu.
func (m *Manager) lastModeID(c *Chat) string {
	for i := len(c.Items) - 1; i >= 0; i-- {
		if c.Items[i].Kind == "user" && c.Items[i].ModeID != "" {
			return c.Items[i].ModeID
		}
	}
	return "code"
}

// SetPlanItem: the user marks an item todo, done or skipped.
func (m *Manager) SetPlanItem(chatID, num, state string) error {
	if state != "todo" && state != "done" && state != "skipped" && state != "deferred" {
		return errors.New("unknown state " + state)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.load(chatID)
	if c == nil || c.Plan == nil {
		return errors.New("This chat has no primary plan")
	}
	p := c.Plan
	if _, err := p.sync(); err != nil {
		return err
	}
	src := p.fullSource()
	approved := false
	for i := range p.Items {
		if p.Items[i].Num == num {
			approved = p.Items[i].State == "deferred" && state == "done"
			p.Items[i].State = state
		}
	}
	p.recordUserTick(num, state)
	if p.Status == "done" && (p.next() != nil || p.hasDeferred()) {
		p.Status = "active"
	}
	if err := p.write(src); err != nil {
		return err
	}
	// The user's approval of the last deferred item completes the plan: the review follows.
	if approved && p.Status == "active" && p.next() == nil && !p.hasDeferred() && m.running[c.ID] == nil && m.checklists[c.ID] == nil {
		p.complete()
		p.Status, p.Auto, p.Note = "done", false, "Plan complete"
		m.sysItem(c, "info", p.tr("Your check is done: the plan is complete: ", "Проверка принята, план выполнен: ")+p.Title)
		if sum := p.decisionsSummary(); sum != "" {
			m.sysItem(c, "info", sum)
		}
		root, modeID := c.ProjectRoot, m.rocketModeID(c)
		for _, md := range m.modes(root) {
			if md.ID == modeID {
				p.Reviewing = true
				p.Note = p.tr("All items are done: the review follows", "Все пункты выполнены: идёт ревью")
				m.setStatus(c, "running")
				m.setPhase(c, "plan review")
				m.emitPlan(c)
				req := SendRequest{ChatID: c.ID, ProjectRoot: root, ModeID: modeID}
				go m.runPlanCheck(c, req, md)
				return nil
			}
		}
	}
	m.emitPlan(c)
	return nil
}

// ReviewPlan runs the plan reviewer now, on what is already done: open items are left out of the
// review. For a plan that is still in progress (coding mode, a plan set).
func (m *Manager) ReviewPlan(chatID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.load(chatID)
	if c == nil || c.Plan == nil {
		return errors.New("This chat has no primary plan")
	}
	p := c.Plan
	if p.Reviewing || m.running[c.ID] != nil || m.checklists[c.ID] != nil {
		return errors.New("Wait for the current turn or review to finish")
	}
	if _, err := p.sync(); err != nil {
		return err
	}
	if done, _ := p.progress(); done == 0 {
		return errors.New("No plan item is done yet: there is nothing to review")
	}
	root, modeID := c.ProjectRoot, m.rocketModeID(c)
	for _, md := range m.modes(root) {
		if md.ID == modeID {
			if _, ok := planReviewer(md); !ok {
				return errors.New("This mode has no plan reviewer")
			}
			p.Reviewing = true
			p.Note = p.tr("Partial review of the done items", "Частичное ревью выполненных пунктов")
			m.setStatus(c, "running")
			m.setPhase(c, "plan review")
			m.emitPlan(c)
			go m.runPlanCheckOpt(c, SendRequest{ChatID: c.ID, ProjectRoot: root, ModeID: modeID}, md, true)
			return nil
		}
	}
	return errors.New("The plan's mode was not found")
}

// RemovePlanItem takes an item (with its sub-items) out of the plan by marking it skipped: shown
// struck through and grey, not done by agents. Called again on a skipped item it brings it back to todo.
func (m *Manager) RemovePlanItem(chatID, num string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.load(chatID)
	if c == nil || c.Plan == nil {
		return errors.New("This chat has no primary plan")
	}
	p := c.Plan
	if p.Reviewing {
		return errors.New("Wait for the review to finish")
	}
	if _, err := p.sync(); err != nil {
		return err
	}
	src := p.fullSource()
	at := -1
	for i, it := range p.Items {
		if it.Num == num {
			at = i
		}
	}
	if at < 0 {
		return errors.New("No such plan item: " + num)
	}
	end := at + 1
	for end < len(p.Items) && p.Items[end].Depth > p.Items[at].Depth {
		end++
	}
	state := "skipped"
	if p.Items[at].State == "skipped" {
		state = "todo"
	}
	for i := at; i < end; i++ {
		if state == "todo" && p.Items[i].State != "skipped" {
			continue
		}
		p.Items[i].State = state
		p.recordUserTick(p.Items[i].Num, state)
	}
	if p.Status == "done" && (p.next() != nil || p.hasDeferred()) {
		p.Status = "active"
	}
	if err := p.write(src); err != nil {
		return err
	}
	m.emitPlan(c)
	m.persist(c, true)
	return nil
}

// ResolvePlanChange: accept → the agent applies the change to the items; reject → it is dropped.
func (m *Manager) ResolvePlanChange(chatID string, accept bool) error {
	m.mu.Lock()
	c := m.load(chatID)
	if c == nil || c.Plan == nil || c.Plan.Proposal == "" {
		m.mu.Unlock()
		return errors.New("No proposed plan change")
	}
	p := c.Plan
	proposal := p.Proposal
	p.Proposal = ""
	if err := p.write(p.fullSource()); err != nil {
		m.mu.Unlock()
		return err
	}
	m.emitPlan(c)
	if !accept {
		m.sysItem(c, "info", "Plan change rejected")
		m.mu.Unlock()
		return nil
	}
	m.sysItem(c, "info", "Plan change accepted")
	text := "The user accepted this change to the plan:\n\n" + proposal + "\n\nUpdate the items in " + p.Path +
		" accordingly (add new items with the next free numbers, keep [x] and [-] marks), then continue the work."
	req := SendRequest{ChatID: c.ID, ProjectRoot: c.ProjectRoot, ModeID: m.rocketModeID(c), planContinue: text}
	m.mu.Unlock()
	return m.Send(req)
}

// readOnlyMode: the mode cannot edit files on its own (Edit is disallowed or not among its tools).
func readOnlyMode(m claude.Mode) bool {
	if slices.Contains(m.DisallowedTools, "Edit") || m.SafeGuard || m.PermissionMode == "plan" {
		return true
	}
	tools := m.Tools
	if len(tools) == 0 {
		// Allowed tools are also permission rules: Bash(...) entries auto-approve commands (smart Bash adds
		// a bare "Bash") and say nothing about editing. Only a list of non-Bash tools restricts a mode.
		tools = slices.DeleteFunc(slices.Clone(m.AllowedTools), func(t string) bool { return t == "Bash" || strings.HasPrefix(t, "Bash(") })
	}
	return len(tools) > 0 && !slices.ContainsFunc(tools, func(t string) bool { return t == "Edit" || strings.HasPrefix(t, "Edit(") })
}

// liveSyncPlan re-reads the plan file right after the agent wrote it, so progress grows mid-turn.
// Caller holds m.mu.
func (m *Manager) liveSyncPlan(c *Chat, input any) {
	p := c.Plan
	if p == nil || p.Status != "active" || toolFilePath(input) != p.Path {
		return
	}
	if newly, err := p.sync(); err == nil && len(newly) > 0 {
		p.recordAgentTicks(c.ProjectRoot, newly)
		p.liveDone = append(p.liveDone, newly...)
		m.emitPlan(c)
	}
}

func toolFilePath(in any) string {
	m, _ := in.(map[string]any)
	s, _ := m["file_path"].(string)
	return s
}

// replyLanguage turns the "language" setting (auto | ru | en) into a system-prompt line;
// auto adds nothing, the agent follows the user's language.
func (m *Manager) replyLanguage() string {
	v, _ := settings.Dig(m.settings.Get(), "language").(string)
	switch v {
	case "ru":
		return "Write plans, summaries and replies in Russian. Keep code, paths and identifiers unchanged."
	case "en":
		return "Write plans, summaries and replies in English. Keep code, paths and identifiers unchanged."
	}
	return ""
}

// lastAssistantText: the agent's final words in the chat (its last reply).
func lastAssistantText(c *Chat) string {
	for i := len(c.Items) - 1; i >= 0; i-- {
		if it := c.Items[i]; it.Kind == "assistant" && strings.TrimSpace(it.Text) != "" {
			return it.Text
		}
	}
	return ""
}

// blockerRe: explicit blockers, the fallback when no local model can judge the reply. A courtesy
// question ("shall I continue?") is not a blocker: the rocket goes on.
var blockerRe = regexp.MustCompile(`(?i)(нужно от вас|нужны ответы|нужен ваш|требуется ваш|без этого не|не могу продолжить|не установлен|нет доступа|какой вариант выбрать|need from you|cannot continue|can't continue|blocked (on|by)|is not installed|no access to|which option should)`)

// looksBlocked: the reply names something only the user can provide (data, a decision, access,
// an installation) — heuristic fallback for agentWaits.
func looksBlocked(text string) bool {
	t := strings.TrimSpace(text)
	if r := []rune(t); len(r) > 1500 {
		t = string(r[len(r)-1500:])
	}
	return t != "" && blockerRe.MatchString(t)
}

const (
	waitingEN = "the agent is waiting for your answer"
	waitingRU = "агент ждёт вашего ответа"
)

// Russian: the plan is written in Russian (its title and items); its notices follow it.
func (p *ChatPlan) Russian() bool {
	if cyr.MatchString(p.Title) {
		return true
	}
	for _, it := range p.Items {
		if cyr.MatchString(it.Text) {
			return true
		}
	}
	return false
}

var cyr = regexp.MustCompile(`[А-Яа-яЁё]`)

// tr: the notice in the plan's language.
func (p *ChatPlan) tr(en, ru string) string {
	if p.Russian() {
		return ru
	}
	return en
}

const waitsPrompt = `You read the last message of a coding agent that works through a plan on its own. Decide two things.
1. "blocked": true only if the agent cannot do the remaining work without something only the user can give: missing data (a token, a name, a file), access, an installation, an approval of a risky or destructive step. A courtesy question ("shall I continue?") or a report of what was done is NOT blocked. Assumptions it can still check or work around are NOT blocked.
2. "questions": every NON-blocking question the agent asks the user about the feature itself (how it should behave, which of the listed options, yes/no on a design choice). For each give the question in the message's language and "answer": the option the agent listed FIRST (or its recommended/default one; for a yes/no question the agent's own proposal, otherwise "yes"). Do not include courtesy questions or questions that need data or access only the user has.
Reply with JSON only: {"blocked": true|false, "questions": [{"question": "...", "answer": "..."}]}

Agent's message:
`

type replyJudgment struct {
	Blocked   bool
	Decisions []PlanDecision // Item and Phase are filled by the caller
}

// judgeReply reads the agent's last reply: is it blocked on the user, and which non-blocking
// questions does it ask (with the first option as the answer). A local model judges the meaning
// (free, never the subscription); without one, only explicit blocker phrases count and no
// questions are answered (the plan stops on them as before: nothing is decided blindly).
func (m *Manager) judgeReply(c *Chat, text string) replyJudgment {
	if strings.TrimSpace(text) == "" {
		return replyJudgment{}
	}
	if m.small == nil {
		return replyJudgment{Blocked: looksBlocked(text)}
	}
	r := []rune(text)
	if len(r) > 3000 {
		text = string(r[len(r)-3000:])
	}
	out, src, err := m.small.AskWith(waitsPrompt+text, small.AskOptions{Timeout: 15 * time.Second, LocalTimeout: 15 * time.Second, JSON: true, LocalOnly: true})
	if err != nil {
		return replyJudgment{Blocked: looksBlocked(text)}
	}
	m.mu.Lock()
	n := estTokens(len([]rune(waitsPrompt + text + out)))
	m.noteLocal(c, "plan wait check", src, n, n)
	m.mu.Unlock()
	return parseReplyJudgment(out)
}

func parseReplyJudgment(out string) replyJudgment {
	var v struct {
		Blocked   any `json:"blocked"`
		Questions []struct {
			Question string `json:"question"`
			Answer   string `json:"answer"`
		} `json:"questions"`
	}
	if i, j := strings.Index(out, "{"), strings.LastIndex(out, "}"); i >= 0 && j > i {
		_ = json.Unmarshal([]byte(out[i:j+1]), &v)
	}
	var res replyJudgment
	switch w := v.Blocked.(type) {
	case bool:
		res.Blocked = w
	case string:
		res.Blocked = strings.EqualFold(w, "true") || strings.EqualFold(w, "yes") || strings.EqualFold(w, "да")
	case nil:
		low := strings.ToLower(strings.TrimSpace(out))
		res.Blocked = strings.HasPrefix(low, "yes") || strings.HasPrefix(low, "да")
	}
	if res.Blocked {
		return res
	}
	for _, q := range v.Questions {
		if strings.TrimSpace(q.Question) != "" && strings.TrimSpace(q.Answer) != "" {
			res.Decisions = append(res.Decisions, PlanDecision{Question: strings.TrimSpace(q.Question), Answer: strings.TrimSpace(q.Answer)})
		}
	}
	return res
}

// agentWaits: whether the agent's last reply is blocked on the user.
func (m *Manager) agentWaits(c *Chat, text string) bool { return m.judgeReply(c, text).Blocked }

// answerDecisions logs the questions auto mode answers itself (the log, a line in the chat per
// decision, the panel) and returns the text that carries the answers into the next turn.
func (m *Manager) answerDecisions(c *Chat, ds []PlanDecision) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := c.Plan
	if p == nil || len(ds) == 0 {
		return ""
	}
	item, phase := p.autoItem, ""
	if it := p.item(item); it != nil {
		phase = it.Text
	}
	var b strings.Builder
	b.WriteString("The owner is not available: your questions are answered with the first option you listed, take these decisions as final and go on without asking again:")
	for _, d := range ds {
		d.Item, d.Phase, d.At = item, phase, now()
		p.Decisions = append(p.Decisions, d)
		m.sysItem(c, "info", p.tr("Decision", "Решение")+" ["+item+"]: "+d.Question+" → "+d.Answer)
		fmt.Fprintf(&b, "\n- %s → %s", d.Question, d.Answer)
	}
	p.sameItem = 0 // answering is progress: the same item may be sent again
	p.IdleTurns = 0
	m.emitPlan(c)
	m.persist(c, false)
	return b.String()
}

// stopForAnswer turns the rocket off because the agent waits for the user. Caller holds m.mu.
func (m *Manager) stopForAnswer(c *Chat) {
	p := c.Plan
	if p == nil || !p.Auto {
		return
	}
	p.Auto = false
	p.Note = p.tr(waitingEN, waitingRU)
	m.sysItem(c, "info", p.tr("Auto plan stopped: ", "Авто-план остановлен: ")+p.Note)
	m.emitPlan(c)
}

// refreshPlanSource: the plan file the primary plan came from was edited after it was accepted
// (e.g. back in Plan mode): rebuild the progress file from it. Items whose text did not change
// keep their state (setPlan carries them over). Caller holds m.mu.
func (m *Manager) refreshPlanSource(c *Chat) {
	p := c.Plan
	if p == nil || !filepath.IsAbs(p.Source) {
		return
	}
	src, err := os.Stat(p.Source)
	if err != nil {
		return
	}
	cur, err := os.Stat(p.Path)
	if err != nil || !src.ModTime().After(cur.ModTime()) {
		return
	}
	body, err := os.ReadFile(p.Source)
	if err != nil || strings.TrimSpace(string(body)) == "" {
		return
	}
	auto := p.Auto
	if np, err := m.setPlan(c, string(body), p.Source); err == nil {
		np.Auto = auto
		m.sysItem(c, "info", "The plan file changed: the current plan was updated from "+filepath.Base(p.Source)+".")
	}
}

// resumeArmed: the user's own message in a chat whose rocket is armed but paused turns auto back
// on, so the plan goes on after this turn (the answer the agent waited for, or a correction).
// Caller holds m.mu.
func (m *Manager) resumeArmed(c *Chat) {
	p := c.Plan
	if p == nil || p.Status != "active" || !p.Armed || p.Auto {
		return
	}
	p.Auto, p.IdleTurns, p.sameItem, p.autoItem, p.failures, p.Note = true, 0, 0, "", 0, ""
	m.sysItem(c, "info", p.tr("Auto plan resumed: it goes on after this answer", "Авто-план возобновлён: продолжит после этого ответа"))
	m.emitPlan(c)
}

// waitForLimit: the 5-hour limit is reached, so auto pauses (still armed) and resumes by itself
// when the window resets. False when the reset time is unknown or too far away: auto stops then.
// Caller holds m.mu.
func (m *Manager) waitForLimit(c *Chat, req SendRequest, resetsAt float64) bool {
	p := c.Plan
	wait := time.Until(time.Unix(int64(resetsAt), 0))
	if resetsAt <= 0 || wait <= 0 || wait > 6*time.Hour {
		return false
	}
	at := time.Now().Add(wait)
	p.Auto = false
	p.Note = fmt.Sprintf(p.tr("5-hour limit reached: auto resumes at %s", "5-часовой лимит исчерпан: авто продолжит в %s"), at.Format("15:04"))
	m.sysItem(c, "info", p.tr("Auto plan paused: ", "Авто-план на паузе: ")+p.Note)
	time.AfterFunc(wait+30*time.Second, func() { m.resumeAfterLimit(c, p, req) })
	return true
}

// resumeAfterLimit continues a plan paused by waitForLimit, if nothing else changed meanwhile.
func (m *Manager) resumeAfterLimit(c *Chat, p *ChatPlan, req SendRequest) {
	m.mu.Lock()
	if c.Plan != p || p.Status != "active" || !p.Armed || p.Auto || m.running[c.ID] != nil || m.checklists[c.ID] != nil {
		m.mu.Unlock()
		return
	}
	it := p.next()
	if it == nil {
		m.mu.Unlock()
		return
	}
	p.Auto, p.IdleTurns, p.sameItem, p.failures, p.Note = true, 0, 0, 0, ""
	p.autoItem = it.Num
	m.sysItem(c, "info", p.tr("Limit reset: auto plan → ", "Лимит сброшен: авто-план → ")+it.Num+" "+it.Text)
	m.emitPlan(c)
	next := SendRequest{ChatID: c.ID, ProjectRoot: req.ProjectRoot, ModeID: m.rocketModeID(c), Overrides: req.Overrides, Memory: req.Memory,
		Vars: req.Vars, planContinue: fillAutoPrompt(m.autoSettings().Prompt, p, it)}
	m.mu.Unlock()
	if err := m.Send(next); err != nil {
		m.mu.Lock()
		m.sysItem(c, "error", err.Error())
		m.setStatus(c, "error")
		m.mu.Unlock()
	}
}
