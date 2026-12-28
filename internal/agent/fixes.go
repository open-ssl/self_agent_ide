package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"selfide/internal/small"
)

// Fix: a correction the user typed in a coding mode. It stays in the chat's list until a light
// model finds in the agent's report that the turn closed it. With the rocket on, the IDE keeps
// sending the agent the open corrections until none is left.

type Fix struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	Done   bool   `json:"done"`
	Report string `json:"report,omitempty"` // what the check found in the report
	Ts     int64  `json:"ts"`
	DoneAt int64  `json:"doneAt,omitempty"`
	// FromIdx: the chat step (len of items) at which the correction appeared; the check reads the
	// agent's answers from there on, not just the last one.
	FromIdx int `json:"fromIdx,omitempty"`
}

const fixStuckLimit = 3

const fixCheckPrompt = `You check a coding agent's report. For each numbered user correction you get the agent's answers since it appeared (the agent may have done it differently from the wording). status: "done" if the work made it or reached the same result another way; "dropped" if it became obsolete, was replaced by a later request or was declined; otherwise "open". Judge by what the report shows: "done" needs the change made AND checked by the means that were available (tests, typecheck, build, a run, the whole set the change touches, not one example). If the agent says honestly that one check could not be run here (for example the GUI could not be launched) but the rest passed and nothing else is missing, that is still "done" and the note names the unverified part. A report that only says it changed code without any check, that shows a failing check, or that leaves a formula or data error unexplained, is "open" and the note says what check is missing. A difference that the report shows to be a genuine difference in the source data, shown to the user, counts as done. note: a few words of evidence. Reply with JSON only: {"items":[{"n":1,"status":"done","note":"..."}]}

Corrections:
`

func isCodingMode(id string) bool { return id == "code" || id == "bug" || id == "factory" }

func pendingFixes(c *Chat) []Fix {
	var out []Fix
	for _, f := range c.Fixes {
		if !f.Done {
			out = append(out, *f)
		}
	}
	return out
}

// emitFixes sends the whole list. Caller holds m.mu.
func (m *Manager) emitFixes(c *Chat) {
	cp := make([]Fix, 0, len(c.Fixes))
	for _, f := range c.Fixes {
		cp = append(cp, *f)
	}
	syncFixesFile(c)
	m.emit(Event{"type": "fixes", "chatId": c.ID, "fixes": cp, "fixAuto": c.FixAuto})
	m.persist(c, false)
}

const fixExtractPrompt = `Extract action items from a user's message to a coding agent. Each item answers "What to do?": one short task that starts with a verb in the infinitive / imperative, in the language of the message (Russian: "Исправить …", "Переработать …", "Убрать …"). One message may hold several items or none. A complaint or a "why does X happen" about wrong behaviour is an item to fix it. Skip chit-chat, thanks, "continue"/"go on" and pure questions with nothing to change. Never repeat a task: skip every item that means the same as one in the existing list (even worded differently), and do not return two items with the same meaning. Do not copy the message text; name the task. Reply with JSON only: {"items":["..."]}
`

// addFix extracts the action items of a message sent in a coding mode and adds them to the
// chat's corrections in the background. Caller holds m.mu.
func (m *Manager) addFix(c *Chat, text string) {
	text = strings.TrimSpace(text)
	if text == "" || m.small == nil {
		return
	}
	var known []string
	for _, f := range c.Fixes {
		known = append(known, f.Text)
	}
	go m.extractFixes(c, text, known, len(c.Items))
}

// extractFixes asks a light model for the message's action items. Must run without m.mu.
func (m *Manager) extractFixes(c *Chat, text string, open []string, from int) {
	var b strings.Builder
	b.WriteString(fixExtractPrompt)
	if len(open) > 0 {
		b.WriteString("\nExisting items:\n")
		for _, o := range open {
			b.WriteString("- " + o + "\n")
		}
	}
	b.WriteString("\nMessage:\n" + text)
	prompt := b.String()
	out, src, err := m.small.AskWith(prompt, small.AskOptions{Timeout: 180 * time.Second, LocalTimeout: 20 * time.Second, JSON: true})
	var v struct {
		Items []string `json:"items"`
	}
	i, j := strings.Index(out, "{"), strings.LastIndex(out, "}")
	if err == nil && (i < 0 || j <= i || json.Unmarshal([]byte(out[i:j+1]), &v) != nil) {
		err = errors.New("no JSON in the answer")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.sysItem(c, "error", "Corrections: could not extract items: "+err.Error())
		return
	}
	n := estTokens(len([]rune(prompt + out)))
	m.noteLocal(c, "fix items", src, n, n)
	added := 0
	for _, it := range v.Items {
		if it = strings.TrimSpace(it); it != "" && !hasFix(c, it) {
			c.Fixes = append(c.Fixes, &Fix{ID: newID(), Text: it, Ts: now(), FromIdx: from})
			added++
		}
	}
	if added > 0 {
		m.emitFixes(c)
	}
}

func fixRussian(fixes []Fix) bool {
	for _, f := range fixes {
		for _, r := range f.Text {
			if unicode.Is(unicode.Cyrillic, r) {
				return true
			}
		}
	}
	return false
}

func fixPrompt(pend []Fix) string {
	var b strings.Builder
	if fixRussian(pend) {
		b.WriteString("Закрой правки пользователя, пока не закроешь все. В отчёте по каждой напиши, что сделано и где:\n")
	} else {
		b.WriteString("Close the user's corrections until all are closed. In your report, for each one say what you changed and where:\n")
	}
	for i, f := range pend {
		fmt.Fprintf(&b, "%d. %s\n", i+1, f.Text)
	}
	b.WriteString("\n" + autonomyRules + "\n" + auditRules)
	return b.String()
}

// fixDecisions logs the non-blocking questions auto corrections answer themselves (first listed
// option) and returns the text that carries the answers into the next turn. Must run with m.mu held.
func (m *Manager) fixDecisions(c *Chat, ds []PlanDecision, ru bool) string {
	var b strings.Builder
	b.WriteString("The owner is not available: your questions are answered with the first option you listed, take these decisions as final and go on without asking again:")
	for _, d := range ds {
		m.sysItem(c, "info", map[bool]string{true: "Решение: ", false: "Decision: "}[ru]+d.Question+" → "+d.Answer)
		fmt.Fprintf(&b, "\n- %s → %s", d.Question, d.Answer)
	}
	return b.String()
}

// checkFixes asks a light model which open corrections the report closes. Must run without m.mu.
func (m *Manager) checkFixes(c *Chat, open []Fix, reply string) map[string]string {
	if m.small == nil || strings.TrimSpace(reply) == "" {
		return nil
	}
	var b strings.Builder
	b.WriteString(fixCheckPrompt)
	m.mu.Lock()
	for i, f := range open {
		ev := strings.TrimSpace(assistantTextSince(c, f.FromIdx))
		if ev == "" {
			ev = reply
		}
		if r := []rune(ev); len(r) > 2500 {
			ev = string(r[len(r)-2500:])
		}
		fmt.Fprintf(&b, "%d. %s\nAnswers since then:\n%s\n---\n", i+1, f.Text, ev)
	}
	m.mu.Unlock()
	prompt := b.String()
	var src string
	var out string
	notes, err := askFixVerdicts(open, fixRetryBase, func() (string, error) {
		o, s, e := m.small.AskWith(prompt, small.AskOptions{Timeout: 180 * time.Second, LocalTimeout: 20 * time.Second, JSON: true})
		out, src = o, s
		if e == nil {
			m.mu.Lock()
			n := estTokens(len([]rune(prompt + o)))
			m.noteLocal(c, "fix check", s, n, n)
			m.mu.Unlock()
		}
		return o, e
	})
	_ = out
	_ = src
	if err != nil {
		// Not silent: with no answer nothing gets closed and the user must see why.
		m.mu.Lock()
		m.sysItem(c, "error", "Corrections: could not check what was closed: "+err.Error())
		m.mu.Unlock()
		return nil
	}
	return notes
}

// fixRetryBase: the first pause between attempts to get a valid verdict; it doubles each time.
const fixRetryBase = 2 * time.Second

// askFixVerdicts asks up to 3 times (pauses base, 2*base) until the answer is valid JSON.
func askFixVerdicts(open []Fix, base time.Duration, ask func() (string, error)) (map[string]string, error) {
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(base << (attempt - 1))
		}
		out, err := ask()
		if err != nil {
			last = err
			continue
		}
		if notes, ok := parseFixVerdicts(out, open); ok {
			return notes, nil
		}
		last = fmt.Errorf("the model returned invalid JSON")
	}
	return nil, last
}

// parseFixVerdicts reads the model's JSON verdicts; ok=false when it is not valid JSON.
func parseFixVerdicts(out string, open []Fix) (map[string]string, bool) {
	var v struct {
		Items []struct {
			N      int    `json:"n"`
			Status string `json:"status"`
			Note   string `json:"note"`
		} `json:"items"`
	}
	i, j := strings.Index(out, "{"), strings.LastIndex(out, "}")
	if i < 0 || j <= i || json.Unmarshal([]byte(out[i:j+1]), &v) != nil {
		return nil, false
	}
	notes := map[string]string{}
	for _, it := range v.Items {
		if (it.Status == "done" || it.Status == "dropped") && it.N >= 1 && it.N <= len(open) {
			note := it.Note
			if it.Status == "dropped" {
				note = "obsolete: " + note
			}
			notes[open[it.N-1].ID] = note
		}
	}
	return notes, true
}

// fixTurn marks the corrections the report closes and, when allowNext (no plan is driving the
// chat) and the rocket is on, returns the next request for the open ones. Must run without m.mu.
func (m *Manager) fixTurn(c *Chat, open []Fix, reply string, ok bool, req SendRequest, allowNext bool) *SendRequest {
	notes := m.checkFixes(c, open, reply)
	m.mu.Lock()
	base := c.fixBase
	m.mu.Unlock()
	// A correction is code work: the model's reading of the report is not enough, this turn must
	// have changed files in the project (when the project is a git repository).
	changed := base == nil || base.rev == "" || len(postChangedPaths(req.ProjectRoot, base)) > 0
	m.mu.Lock()
	names, held := applyFixVerdicts(c, notes, changed)
	closed := len(names)
	if held > 0 {
		m.sysItem(c, "warning", fmt.Sprintf(map[bool]string{true: "Правки не закрыты: в этом ходе не изменено ни одного файла проекта (%d). Закройте вручную, если работа сделана вне проекта.", false: "Corrections not closed: this turn changed no file of the project (%d). Close them by hand if the work was done outside it."}[fixRussian(open)], held))
	}
	pend := pendingFixes(c)
	ru := fixRussian(open)
	if closed > 0 {
		c.fixStuck = 0
		m.push(c, &Item{Kind: "system", ID: newID(), Level: "info", Ts: now(), Detail: strings.Join(names, "\n"),
			Text: fmt.Sprintf(map[bool]string{true: "Правки закрыты: %d", false: "Corrections closed: %d"}[ru], closed)})
	} else {
		c.fixStuck++
	}
	why := ""
	switch {
	case len(pend) == 0:
		c.FixAuto = false
	case !c.FixAuto || !allowNext:
	case !ok:
		why = map[bool]string{true: "ход завершился ошибкой", false: "the turn ended with an error"}[ru]
	case c.fixStuck >= fixStuckLimit:
		why = map[bool]string{true: fmt.Sprintf("ни одна правка не закрыта за %d хода подряд", fixStuckLimit), false: fmt.Sprintf("no correction closed in %d turns in a row", fixStuckLimit)}[ru]
	}
	if why != "" {
		c.FixAuto = false
		m.sysItem(c, "info", map[bool]string{true: "Авто-правки остановлены: ", false: "Auto corrections stopped: "}[ru]+why)
	}
	m.emitFixes(c)
	m.mu.Unlock()
	if !c.FixAuto || !allowNext || len(pend) == 0 {
		return nil
	}
	// Only a real blocker (data, access, an approval of a risky step such as a prod deploy) ends the
	// rocket; design questions ("A or B") are answered with the first option, as in the plan.
	j := m.judgeReply(c, reply)
	if j.Blocked {
		m.mu.Lock()
		c.FixAuto = false
		m.sysItem(c, "info", map[bool]string{true: "Авто-правки остановлены: агент ждёт ответа", false: "Auto corrections stopped: the agent waits for an answer"}[ru])
		m.emitFixes(c)
		m.mu.Unlock()
		return nil
	}
	decided := ""
	if len(j.Decisions) > 0 {
		m.mu.Lock()
		decided = m.fixDecisions(c, j.Decisions, ru)
		c.fixStuck = 0
		m.mu.Unlock()
	}
	m.mu.Lock()
	m.sysItem(c, "info", map[bool]string{true: "Правки → ", false: "Corrections → "}[ru]+fmt.Sprint(len(pend)))
	m.mu.Unlock()
	return &SendRequest{ChatID: c.ID, ProjectRoot: req.ProjectRoot, ModeID: liftAutoMode(req.ModeID), Overrides: req.Overrides, Memory: req.Memory,
		Vars: req.Vars, planContinue: strings.TrimSpace(fixPrompt(pend) + "\n\n" + decided)}
}

// applyFixVerdicts closes the corrections the check found done. Without file changes in the turn
// only an obsolete one ("dropped") closes; the others are held. Returns the closed ones' lines and
// the held count; the closed ids are remembered so a failed post_check can reopen them.
func applyFixVerdicts(c *Chat, notes map[string]string, changed bool) (names []string, held int) {
	c.fixClosedNow = nil
	for _, f := range c.Fixes {
		note, hit := notes[f.ID]
		if !hit || f.Done {
			continue
		}
		if !changed && !strings.HasPrefix(note, "obsolete:") {
			held++
			continue
		}
		f.Done, f.Report, f.DoneAt = true, note, now()
		c.fixClosedNow = append(c.fixClosedNow, f.ID)
		names = append(names, "• "+f.Text)
	}
	return names, held
}

// reopenClosedFixes: the checks failed, so what this request closed is open again. Returns how many.
func reopenClosedFixes(c *Chat) int {
	n := 0
	for _, f := range c.Fixes {
		if f.Done && slices.Contains(c.fixClosedNow, f.ID) {
			f.Done, f.Report, f.DoneAt = false, "", 0
			n++
		}
	}
	c.fixClosedNow = nil
	return n
}

// SetFixAuto turns the rocket for corrections on or off; on starts the open ones right away
// when the chat is idle.
func (m *Manager) SetFixAuto(chatID string, on bool) error {
	m.mu.Lock()
	c := m.load(chatID)
	if c == nil {
		m.mu.Unlock()
		return errors.New("Chat not found")
	}
	pend := pendingFixes(c)
	if on && len(pend) == 0 {
		m.mu.Unlock()
		return errors.New("This chat has no open corrections")
	}
	c.FixAuto, c.fixStuck = on, 0
	m.emitFixes(c)
	var next *SendRequest
	if on && m.running[c.ID] == nil && m.checklists[c.ID] == nil {
		next = &SendRequest{ChatID: c.ID, ProjectRoot: c.ProjectRoot, ModeID: liftAutoMode(m.lastModeID(c)), planContinue: fixPrompt(pend)}
	}
	m.mu.Unlock()
	if next != nil {
		return m.Send(*next)
	}
	return nil
}

// fixKey: a correction's text without case, punctuation and spaces (exact-duplicate guard).
func fixKey(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

func hasFix(c *Chat, text string) bool {
	k := fixKey(text)
	for _, f := range c.Fixes {
		if fixKey(f.Text) == k {
			return true
		}
	}
	return false
}

// SetFixDone marks one correction done or open by hand.
func (m *Manager) SetFixDone(chatID, fixID string, done bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.load(chatID)
	if c == nil {
		return errors.New("Chat not found")
	}
	for _, f := range c.Fixes {
		if f.ID == fixID {
			f.Done, f.Report, f.DoneAt = done, "", 0
			if done {
				f.DoneAt = now()
			}
			m.emitFixes(c)
			return nil
		}
	}
	return errors.New("Correction not found")
}

// DeleteFix removes one correction; an empty fixID clears them all.
func (m *Manager) DeleteFix(chatID, fixID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.load(chatID)
	if c == nil {
		return errors.New("Chat not found")
	}
	keep := c.Fixes[:0]
	for _, f := range c.Fixes {
		if fixID != "" && f.ID != fixID {
			keep = append(keep, f)
		}
	}
	c.Fixes = keep
	if len(pendingFixes(c)) == 0 {
		c.FixAuto = false
	}
	m.emitFixes(c)
	return nil
}
