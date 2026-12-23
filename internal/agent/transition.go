package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"selfide/internal/claude"
	"selfide/internal/settings"
	"selfide/internal/small"
)

// Stage transitions: before a turn, a local detector decides whether the message moves the work
// to another stage (discussion → coding, → planning) that the current mode cannot do. The rule
// is the same for every mode: it looks at what a mode may do (its capability), never at its id.
//   - stay: the current mode fits (or nothing points elsewhere);
//   - switch_mode: switch the mode in this chat (the chat is small);
//   - handoff_new_chat: compress the chat into a briefing and continue in a new chat in the target mode.

const (
	ActionStay    = "stay"
	ActionSwitch  = "switch_mode"
	ActionHandoff = "handoff_new_chat"

	intentAct  = "act"  // wants changes made
	intentPlan = "plan" // wants a plan written
	intentRun  = "run"  // wants something executed (scripts, backtests, tests, calculations)
	intentNone = ""

	// Defaults of settings.stageTransitions.
	defaultHandoffMinTokens = 800_000
	defaultHandoffMinCalls  = 300
	transitionAskTimeout    = 3 * time.Second
)

// Capability of a mode, from its properties.
const (
	capSafe = "safe" // guard hook, nothing may change
	capPlan = "plan" // permission mode plan: writes a plan, no edits
	capRead = "read" // edits disallowed
	capEdit = "edit"
)

func modeCap(m claude.Mode) string {
	switch {
	case m.SafeGuard:
		return capSafe
	case m.PermissionMode == "plan":
		return capPlan
	case readOnlyMode(m):
		return capRead
	}
	return capEdit
}

// Transition: the detector's decision for one message.
type Transition struct {
	Action     string  `json:"action"`
	From       string  `json:"from"`
	FromLabel  string  `json:"fromLabel"`
	To         string  `json:"to,omitempty"`
	ToLabel    string  `json:"toLabel,omitempty"`
	Intent     string  `json:"intent,omitempty"`
	Reason     string  `json:"reason"`
	Source     string  `json:"source"` // heuristic | ollama:… | apple | none
	Confidence float64 `json:"confidence"`
	// Confirm: ask the user even under the "auto" policy (the switch drops a Safe mode's guard).
	Confirm bool `json:"confirm,omitempty"`
	// Profile: how much machinery the message needs (see profile.go); a matching custom command
	// is only offered.
	Profile *Profile `json:"profile,omitempty"`
}

// TransitionPolicy: settings.stageTransitions.
type TransitionPolicy struct {
	// Mode: off | ask (one-click confirmation, default) | auto.
	Mode string `json:"mode"`
	// Handoff: auto (new chat when the chat is large, default) | always | never (switch in place).
	Handoff string `json:"handoff"`
	// HandoffMinTokens / HandoffMinCalls: "large" for Handoff auto.
	HandoffMinTokens int `json:"handoffMinTokens"`
	HandoffMinCalls  int `json:"handoffMinCalls"`
	// ActMode / PlanMode: the target mode ids ("" = the first suitable mode, see pickTarget).
	ActMode  string `json:"actMode"`
	PlanMode string `json:"planMode"`
}

func policyFrom(v any) TransitionPolicy {
	var p TransitionPolicy
	if b, err := json.Marshal(v); err == nil {
		_ = json.Unmarshal(b, &p)
	}
	if p.Mode == "" {
		p.Mode = "ask"
	}
	if p.Handoff == "" {
		p.Handoff = "auto"
	}
	if p.HandoffMinTokens <= 0 {
		p.HandoffMinTokens = defaultHandoffMinTokens
	}
	if p.HandoffMinCalls <= 0 {
		p.HandoffMinCalls = defaultHandoffMinCalls
	}
	return p
}

var (
	// actRe: the user asks to carry out changes (go from talking to doing).
	actRe = regexp.MustCompile(`(?i)\b(go ahead|implement (it|this|that|the (plan|fix|change)s?)|apply (it|this|the (plan|fix|change)s?)|make (the|these|those) changes?|do it|let'?s (do|implement|build|fix) (it|this|that)|fix it|start coding)\b|приступа|реализу|внедр|внеси (правк|изменен)|сделай (это|так|по плану|правк)|давай (делать|сделаем|реализ|внедр|прав|исправ|чини)|исправь|поправь|почини|правь код|меняй код|перераскат|задеплой`)
	// runRe: the user asks to execute something (scripts usually write caches/reports, so a Safe
	// or plan mode cannot do it). Cyrillic stems without \b (ASCII-only in Go).
	runRe = regexp.MustCompile(`(?i)\b(back-?test\w*|run (the |a |this )?(script|backtest|tests?|simulation|benchmark|notebook)|execute (the |a |this )?(script|backtest))\b|б[еэ]к-?т[еэ]ст|прогон(?:\P{L}|$)|прогони|прогнать|запусти(?:те)?(?:\P{L}|$)|рассчитай|пересчитай|симуляци`)
	// planRe: the user asks for a plan.
	planRe = regexp.MustCompile(`(?i)\b(make|write|draft) a plan\b|\bplan (it|this) out\b|составь план|распиши план|сделай план|спланируй|продумай план`)
	// confirmRe: a short "yes" that means whatever the assistant just proposed (no \b: in Go it
	// is ASCII-only and never matches after a Cyrillic word).
	confirmRe = regexp.MustCompile(`(?i)^\s*(да|ага|ок|окей|хорошо|давай|делай|го|yes|yep|sure|ok|okay|do it|go)([\s!.,]+\S{0,30})?[\s!.,]*$`)
	// asksActRe: the assistant's last message offers to make the change.
	asksActRe = regexp.MustCompile(`(?i)(сделать|исправить|внести|применить|реализовать|поправить)\s*\?|(shall|should|want me to) (i )?(make|apply|implement|fix|do)`)
)

// detectIntent: heuristics first; a short confirmation of the assistant's own offer asks the
// local classifier (nil ask = heuristics only). Never the cloud.
func detectIntent(text, lastAssistant string, ask func(string) (string, string, error)) (intent, reason, source string, conf float64) {
	t := strings.TrimSpace(text)
	switch {
	case t == "" || strings.HasPrefix(t, "/"):
		return intentNone, "no message", "heuristic", 1
	case planRe.MatchString(t):
		return intentPlan, "asks for a plan", "heuristic", 0.8
	case actRe.MatchString(t):
		return intentAct, "asks to make the change", "heuristic", 0.8
	case runRe.MatchString(t):
		return intentRun, "asks to run a script/backtest/calculation", "heuristic", 0.75
	case confirmRe.MatchString(t) && asksActRe.MatchString(tail(lastAssistant, 400)):
		if ask != nil {
			if in, src, err := classifyIntent(t, lastAssistant, ask); err == nil {
				return in, "confirms the assistant's offer", src, 0.75
			}
		}
		return intentAct, "confirms the assistant's offer to change code", "heuristic", 0.7
	}
	return intentNone, "no stage change", "heuristic", 1
}

const intentPrompt = `The assistant said (end of its message):
%s

The user replied: %s

Does the user want code/files changed now ("act"), a plan written ("plan"), or only an answer ("ask")? Reply with JSON only: {"intent":"act|plan|ask"}`

func classifyIntent(text, lastAssistant string, ask func(string) (string, string, error)) (string, string, error) {
	out, src, err := ask(fmt.Sprintf(intentPrompt, tail(lastAssistant, 600), text))
	if err != nil {
		return "", "", err
	}
	var r struct {
		Intent string `json:"intent"`
	}
	if i, j := strings.Index(out, "{"), strings.LastIndex(out, "}"); i >= 0 && j > i {
		out = out[i : j+1]
	}
	if json.Unmarshal([]byte(out), &r) != nil {
		return "", "", errors.New("classifier: bad answer")
	}
	switch r.Intent {
	case "act":
		return intentAct, src, nil
	case "plan":
		return intentPlan, src, nil
	case "ask":
		return intentNone, src, nil
	}
	return "", "", errors.New("classifier: unknown intent")
}

func tail(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > n {
		r = r[len(r)-n:]
	}
	return string(r)
}

// pickTarget: the mode for an intent. A configured id wins when it exists and fits; otherwise the
// first mode (in the user's order) that can do it, a supervisor mode first for changes.
func pickTarget(modes []claude.Mode, intent string, p TransitionPolicy) (claude.Mode, bool) {
	fits := func(m claude.Mode) bool {
		if intent == intentPlan {
			return modeCap(m) == capPlan
		}
		return modeCap(m) == capEdit
	}
	want := p.ActMode
	if intent == intentPlan {
		want = p.PlanMode
	}
	for _, m := range modes {
		if want != "" && m.ID == want && fits(m) {
			return m, true
		}
	}
	if intent == intentAct {
		for _, m := range modes {
			if fits(m) && m.Supervisor {
				return m, true
			}
		}
	}
	for _, m := range modes {
		if fits(m) {
			return m, true
		}
	}
	return claude.Mode{}, false
}

// ChatSize: what "large" is measured by.
type ChatSize struct {
	Tokens    int
	ToolCalls int
	Items     int
}

// DecideTransition is the whole rule, pure (unit-tested): intent → target mode → action.
func DecideTransition(cur claude.Mode, modes []claude.Mode, intent, reason, source string, conf float64, size ChatSize, p TransitionPolicy) Transition {
	t := Transition{Action: ActionStay, From: cur.ID, FromLabel: cur.Label, Intent: intent, Reason: reason, Source: source, Confidence: conf}
	if p.Mode == "off" || intent == intentNone {
		return t
	}
	c := modeCap(cur)
	// The current mode already does it. Running needs Bash without the Safe guard: an edit mode,
	// or a read mode (edits off, no guard) whose tool set has Bash.
	if intent == intentAct && c == capEdit || intent == intentPlan && c == capPlan ||
		intent == intentRun && (c == capEdit || c == capRead && hasTool(modeTools(cur), "Bash")) {
		return t
	}
	target, ok := pickTarget(modes, intent, p)
	if !ok || target.ID == cur.ID {
		t.Reason += "; no mode can do it"
		return t
	}
	t.To, t.ToLabel = target.ID, target.Label
	large := sizeLarge(size, p)
	switch {
	case size.Items == 0 || p.Handoff == "never":
		t.Action = ActionSwitch
	case p.Handoff == "always" || large:
		t.Action = ActionHandoff
	default:
		t.Action = ActionSwitch
	}
	// Leaving a Safe mode removes its guard: always the user's click.
	t.Confirm = c == capSafe
	return t
}

// TransitionRequest: the message about to be sent.
type TransitionRequest struct {
	ChatID      string `json:"chatId"`
	ProjectRoot string `json:"projectRoot"`
	ModeID      string `json:"modeId"`
	Text        string `json:"text"`
}

// DetectTransition runs the detector for a message before it is sent (no turn is started).
func (m *Manager) DetectTransition(req TransitionRequest) Transition {
	modes := m.modes(req.ProjectRoot)
	var cur claude.Mode
	for _, md := range modes {
		if md.ID == req.ModeID {
			cur = md
		}
	}
	p := policyFrom(nil)
	if m.settings != nil {
		p = policyFrom(settings.Dig(m.settings.Get(), "stageTransitions"))
	}
	if cur.ID == "" || p.Mode == "off" {
		return Transition{Action: ActionStay, From: req.ModeID, Reason: "off", Source: "none", Confidence: 1}
	}
	var size ChatSize
	last := ""
	m.mu.Lock()
	if c := m.load(req.ChatID); c != nil {
		if c.Plan != nil {
			// A plan chat is not handed off to a new chat before planChatAtK.
			p.HandoffMinTokens = max(p.HandoffMinTokens, planChatAtK*1000)
			p.HandoffMinCalls = 1 << 30
		}
		size.Items = len(c.Items)
		size.ToolCalls = c.SessionToolCalls
		if c.Context != nil {
			size.Tokens = int(c.Context.UsedTokens)
		}
		for i := len(c.Items) - 1; i >= 0; i-- {
			if c.Items[i].Kind == "assistant" {
				last = c.Items[i].Text
				break
			}
		}
	}
	m.mu.Unlock()
	var ask func(string) (string, string, error)
	if m.small != nil {
		ask = func(prompt string) (string, string, error) {
			return m.small.AskWith(prompt, small.AskOptions{Timeout: transitionAskTimeout, LocalTimeout: transitionAskTimeout, JSON: true, LocalOnly: true})
		}
	}
	intent, reason, source, conf := detectIntent(req.Text, last, ask)
	t := DecideTransition(cur, modes, intent, reason, source, conf, size, p)
	var cmds []command
	if m.settings != nil {
		b, _ := json.Marshal(m.settings.GetCommands(req.ProjectRoot))
		_ = json.Unmarshal(b, &cmds)
	}
	prof := DetectProfile(req.Text, intent, cmds, ask)
	return withProfile(t, prof, size, p)
}

// withProfile: a composite task moving to another mode carries less history along: hand off from
// half the "large" size. A new composite task in a bloated thread (same mode) is offered a fresh
// chat with a briefing instead of running on a large cache_read. Single tasks stay as they are.
// Never under Handoff "never".
func withProfile(t Transition, prof Profile, size ChatSize, p TransitionPolicy) Transition {
	t.Profile = &prof
	if t.Action == ActionStay && prof.Kind == ProfileComposite && p.Handoff != "never" && size.Items > 0 && sizeLarge(size, p) {
		t.Action, t.To, t.ToLabel = ActionHandoff, t.From, t.FromLabel
		t.Reason = "a new multi-part task in a large thread"
		return t
	}
	// A mode switch stays in this chat (e.g. Q&A → Code); only a large thread hands off (DecideTransition).
	return t
}

// HandoffResult: the new chat and the first message to send in it.
type HandoffResult struct {
	Chat   *Chat  `json:"chat"`
	Prompt string `json:"prompt"`
}

// StartPrompt: the first message of the new chat (the briefing is its seed).
func StartPrompt(text string, target claude.Mode, fromLabel string) string {
	p := fmt.Sprintf("Continue the work from the handover briefing (the previous %s chat) in %s mode.", fromLabel, target.Label)
	switch modeCap(target) {
	case capSafe, capRead:
		p += " This mode is read-only: do not modify files."
	case capPlan:
		p += " Write the plan; do not change files."
	default:
		p += " Follow the decisions and the next step in the briefing; check the key files before editing."
	}
	return p + "\n\nThe user's request:\n" + strings.TrimSpace(text)
}

const handoffRequestMarker = "\n\nThe user's request:\n"

// ShownText: a handoff start prompt shows only the user's own request in the chat; the English
// wrapper stays in SentPrompt ("show sent request").
func ShownText(text string) string {
	if strings.HasPrefix(text, "Continue the work from the handover briefing") {
		if _, rest, ok := strings.Cut(text, handoffRequestMarker); ok {
			return strings.TrimSpace(rest)
		}
	}
	return text
}

// HandoffTo compresses chatID into a briefing, opens a new chat for modeID seeded with it, links
// the two chats and returns the start prompt for the target mode.
func (m *Manager) HandoffTo(chatID, projectRoot, modeID, text string) (*HandoffResult, error) {
	var target, from claude.Mode
	for _, md := range m.modes(projectRoot) {
		if md.ID == modeID {
			target = md
		}
	}
	if target.ID == "" {
		return nil, errors.New("Mode not found: " + modeID)
	}
	m.mu.Lock()
	if src := m.load(chatID); src != nil {
		for i := len(src.Items) - 1; i >= 0; i-- {
			if id := src.Items[i].ModeID; id != "" {
				for _, md := range m.modes(projectRoot) {
					if md.ID == id {
						from = md
					}
				}
				break
			}
		}
	}
	m.mu.Unlock()
	if from.Label == "" {
		from.Label = "previous"
	}
	c, err := m.Handover(chatID)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	c.Title = strings.TrimSuffix(c.Title, " (continued)") + " · " + target.Label
	if src := m.load(chatID); src != nil {
		src.Items = append(src.Items, &Item{Kind: "system", ID: newID(), Level: "handover", Ts: now(),
			Text: fmt.Sprintf("Continued in a new %s chat with a compact briefing.", target.Label), ChatLink: c.ID})
		m.emit(Event{"type": "item", "chatId": src.ID, "item": src.Items[len(src.Items)-1]})
		m.persist(src, false)
	}
	m.persist(c, true)
	return &HandoffResult{Chat: c, Prompt: StartPrompt(text, target, from.Label)}, nil
}
