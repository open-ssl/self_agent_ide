package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"selfide/internal/small"
	"selfide/internal/store"
	"selfide/internal/workspaces"
)

// Two answers to "this chat is large":
//   - Handover: a new chat that starts from a short structured briefing instead of the history.
//   - TrimHistory: the current CLI session keeps its history, but old bulky tool results in its
//     transcript are replaced by stubs, so the next --resume re-reads far fewer tokens.

const (
	handoverMax       = 6_000  // briefing size limit, chars (~1.5k tokens)
	handoverSourceMax = 14_000 // what the summarizer reads, chars
	handoverTimeout   = 25 * time.Second
	trimKeepTurns     = 3     // tool results of the last N user turns stay as they are
	trimMinChars      = 2_000 // smaller results are kept
)

var pathLike = regexp.MustCompile(`(?:^|[\s"'(])((?:/|\./|~/)?[\w.\-]+(?:/[\w.\-]+)+\.\w{1,6})`)

// handoverSource: the conversation without raw tool output (tool name, file or command only).
func handoverSource(items []*Item) string {
	var parts []string
	for _, i := range items {
		switch i.Kind {
		case "user":
			parts = append(parts, "User: "+clip(strings.TrimSpace(i.Text), 1500))
		case "assistant":
			parts = append(parts, "Assistant: "+clip(strings.TrimSpace(i.Text), 1500))
		case "tool":
			s := "Tool " + i.Name
			if t := toolTarget(i); t != "" {
				s += ": " + clip(t, 200)
			}
			if i.IsError != nil && *i.IsError && i.Result != nil {
				s += " → error: " + lastLine(*i.Result)
			}
			parts = append(parts, s)
		case "system":
			if i.Level == "error" {
				parts = append(parts, "Error: "+clip(i.Text, 300))
			}
		}
	}
	s := strings.Join(parts, "\n")
	if len(s) > handoverSourceMax {
		// The start (the task) and the end (the current state) matter most.
		head := clip(s, handoverSourceMax/4)
		tail := s[len(s)-handoverSourceMax*3/4:]
		for len(tail) > 0 && (tail[0]&0xC0) == 0x80 {
			tail = tail[1:]
		}
		s = head + "\n…\n" + tail
	}
	return s
}

func toolTarget(i *Item) string {
	in, _ := i.Input.(map[string]any)
	for _, k := range []string{"file_path", "path", "command", "pattern", "url", "description"} {
		if v, _ := in[k].(string); v != "" {
			return v
		}
	}
	return ""
}

// keyFiles: files the chat touched (tool inputs first, then paths mentioned in messages), newest first.
func keyFiles(items []*Item, limit int) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] || len(out) >= limit {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	for i := len(items) - 1; i >= 0; i-- {
		if it := items[i]; it.Kind == "tool" {
			in, _ := it.Input.(map[string]any)
			if p, _ := in["file_path"].(string); p != "" {
				add(p)
			}
		}
	}
	for i := len(items) - 1; i >= 0; i-- {
		if it := items[i]; it.Kind == "user" || it.Kind == "assistant" {
			for _, m := range pathLike.FindAllStringSubmatch(it.Text, -1) {
				add(m[1])
			}
		}
	}
	return out
}

// changeTools: tools whose file_path the agent changed.
var changeTools = map[string]bool{"Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true}

// changedFiles: files written or edited by successful tool calls, in first-change order.
func changedFiles(items []*Item, limit int) []string {
	seen := map[string]bool{}
	var out []string
	for _, it := range items {
		if it.Kind != "tool" || !changeTools[it.Name] || (it.IsError != nil && *it.IsError) {
			continue
		}
		in, _ := it.Input.(map[string]any)
		p, _ := in["file_path"].(string)
		if p == "" {
			p, _ = in["notebook_path"].(string)
		}
		if p != "" && !seen[p] && len(out) < limit {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

func orNone(l []string) string {
	if len(l) == 0 {
		return "(none)"
	}
	return strings.Join(l, ", ")
}

const handoverPrompt = `Write a handover briefing so a fresh session can continue this work without the history.
Sections, in this order, as Markdown headings: ## Goal, ## Done, ## Changed files, ## Key files, ## Constraints & decisions, ## Next step (the open steps, in order).
Be specific (paths, symbols, commands, the current error). No raw logs, no dead ends, no drafts. At most %d characters.
Files the chat changed: %s
Files the chat touched: %s

Conversation:
%s`

// fallbackBrief: the briefing without a model, from the last messages and the touched files.
func fallbackBrief(items []*Item) string {
	var users, answers []string
	var lastErr string
	for _, i := range items {
		switch {
		case i.Kind == "user" && strings.TrimSpace(i.Text) != "":
			users = append(users, strings.TrimSpace(i.Text))
		case i.Kind == "assistant" && strings.TrimSpace(i.Text) != "":
			answers = append(answers, strings.TrimSpace(i.Text))
		case i.Kind == "system" && i.Level == "error":
			lastErr = i.Text
		case i.Kind == "tool" && i.IsError != nil && *i.IsError && i.Result != nil:
			lastErr = i.Name + " " + clip(toolTarget(i), 150) + " failed: " + lastLine(*i.Result)
		}
	}
	var b strings.Builder
	b.WriteString("## Goal\n")
	if len(users) > 0 {
		b.WriteString(clip(users[0], 700))
		if len(users) > 1 {
			b.WriteString("\n\nLatest request: " + clip(users[len(users)-1], 500))
		}
	}
	b.WriteString("\n\n## Done\n")
	from := max(0, len(answers)-4)
	for _, a := range answers[from:max(from, len(answers)-1)] {
		b.WriteString("- " + clip(strings.ReplaceAll(a, "\n", " "), 350) + "\n")
	}
	b.WriteString("\n## Changed files\n")
	for _, f := range changedFiles(items, 40) {
		b.WriteString("- " + f + "\n")
	}
	b.WriteString("\n## Key files\n")
	for _, f := range keyFiles(items, 25) {
		b.WriteString("- " + f + "\n")
	}
	b.WriteString("\n## Constraints & decisions\n")
	if lastErr != "" {
		b.WriteString("Last error: " + clip(strings.TrimSpace(lastErr), 400) + "\n")
	} else {
		b.WriteString("(see the goal)\n")
	}
	b.WriteString("\n## Next step\n")
	if len(answers) > 0 {
		last := answers[len(answers)-1]
		if len(last) > 900 {
			last = "…" + last[len(last)-900:]
		}
		b.WriteString(last)
	}
	return clipBrief(b.String())
}

// backendSwitchBrief: a compact deterministic handover when a chat moves to another backend.
// items includes the current user request (pushed early or before a pre-check): the history before
// the last user item is summarized and its last user request is carried over verbatim.
func backendSwitchBrief(c *Chat, root, modeLabel string) string {
	items := c.Items
	cut := len(items)
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind == "user" {
			cut = i
			break
		}
	}
	history := items[:cut]
	lastUser := -1
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Kind == "user" && strings.TrimSpace(history[i].Text) != "" {
			lastUser = i
			break
		}
	}
	if lastUser < 0 {
		return ""
	}
	summaryItems := history
	hasEarlier := false
	for i := 0; i < lastUser; i++ {
		if history[i].Kind == "user" && strings.TrimSpace(history[i].Text) != "" {
			hasEarlier = true
			break
		}
	}
	if hasEarlier {
		// Do not repeat the verbatim request in the summary's Latest request line.
		cp := *history[lastUser]
		cp.Text = ""
		summaryItems = append(append([]*Item{}, history[:lastUser]...), &cp)
		summaryItems = append(summaryItems, history[lastUser+1:]...)
	}
	out := "Previous conversation summary (the model backend changed; the earlier history is not resumed):\n" + fallbackBrief(summaryItems)
	if modeLabel != "" {
		out += "\n\nThe chat is now in the \"" + modeLabel + "\" mode. Rules and restrictions of earlier modes quoted in the history (e.g. read-only Plan mode) no longer apply."
	}
	out += switchPlanBlock(c, root)
	if a := lastAnswerIn(history); a != "" {
		out += "\n\nLast previous assistant answer (verbatim):\n" + clip(a, switchAnswerMax)
	}
	out += "\n\nLast previous user request (verbatim):\n" + history[lastUser].Text
	return out
}

const (
	switchPlanMax   = 16_000 // a plan is carried over whole up to this size, chars
	switchAnswerMax = 4_000
)

// switchPlanBlock: the plan the conversation works on, by path: the agent reads the file and
// continues from its open items, so edits made to the plan in Plan mode are what it follows.
func switchPlanBlock(c *Chat, root string) string {
	if ref := planRef(c, root); ref != "" {
		return "\n\n" + ref
	}
	return ""
}

// planRef: one line naming the chat's plan file (the primary plan's progress file, else the
// latest plan file of the chat). A plan that exists only as ExitPlanMode text is inlined, since
// it has no file.
func planRef(c *Chat, root string) string {
	if p := c.Plan; p != nil && p.Status == "active" {
		return "The chat follows its primary plan \"" + p.Title + "\". Read " + p.Path + " and continue from its first open [ ] item."
	}
	body, origin, err := findPlanSource(c, root, "")
	if err != nil || strings.TrimSpace(body) == "" {
		return ""
	}
	if filepath.IsAbs(origin) {
		return "The plan of this conversation is " + origin + " (prepared in Plan mode, maybe edited since). Read it before starting and implement it step by step, skipping what is already done."
	}
	return "The plan of this conversation (" + origin + "):\n" + clip(body, switchPlanMax)
}

func lastAnswerIn(items []*Item) string {
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind == "assistant" && strings.TrimSpace(items[i].Text) != "" {
			return strings.TrimSpace(items[i].Text)
		}
	}
	return ""
}

// lastLine: the last non-empty line of a tool output (usually the error), not the whole log.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return clip(strings.TrimSpace(lines[len(lines)-1]), 300)
}

func clipBrief(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > handoverMax {
		s = clip(s, handoverMax-len("…")) + "…"
	}
	return s
}

// buildHandover asks the summarizer (Ollama → Apple → light model); any failure, a timeout or an
// answer without the expected sections falls back to the deterministic briefing.
func buildHandover(items []*Item, ask func(prompt string) (string, string, error)) (brief, source string) {
	if ask != nil {
		prompt := fmt.Sprintf(handoverPrompt, handoverMax, orNone(changedFiles(items, 40)), strings.Join(keyFiles(items, 25), ", "), handoverSource(items))
		if s, src, err := ask(prompt); err == nil && strings.Contains(s, "Goal") && strings.Contains(s, "Next step") {
			return clipBrief(s), src
		}
	}
	return fallbackBrief(items), "fallback"
}

// Handover starts a new chat in the same project seeded with a briefing of chatID.
func (m *Manager) Handover(chatID string) (*Chat, error) {
	m.mu.Lock()
	src := m.load(chatID)
	if src == nil {
		m.mu.Unlock()
		return nil, errors.New("Chat not found")
	}
	items := cloneItems(src.Items)
	root, title := src.ProjectRoot, src.Title
	m.mu.Unlock()

	var ask func(string) (string, string, error)
	if m.small != nil {
		ask = func(p string) (string, string, error) {
			type res struct {
				s, src string
				err    error
			}
			ch := make(chan res, 1)
			go func() {
				s, source, err := m.small.AskWith(p, small.AskOptions{Timeout: handoverTimeout, LocalTimeout: 10 * time.Second})
				ch <- res{s, source, err}
			}()
			select {
			case r := <-ch:
				return r.s, r.src, r.err
			case <-time.After(handoverTimeout + 2*time.Second):
				return "", "", errors.New("summarizer timed out")
			}
		}
	}
	var asked int
	if ask != nil {
		inner := ask
		ask = func(p string) (string, string, error) {
			s, src, err := inner(p)
			asked = len([]rune(p)) + len([]rune(s))
			return s, src, err
		}
	}
	brief, source := buildHandover(items, ask)

	m.mu.Lock()
	defer m.mu.Unlock()
	c := &Chat{ID: newID(), Title: title + " (continued)", ProjectRoot: root, UpdatedAt: now(), Status: "idle",
		Seed: "Handover briefing from the previous chat (replaces its history):\n" + brief}
	c.Items = append(c.Items, &Item{Kind: "system", ID: newID(), Level: "handover", Ts: now(), Text: brief,
		Name: fmt.Sprintf("from \"%s\" · %s · ≈%d tokens", clip(title, 60), source, int(estTokens(len([]rune(brief)))))})
	if source != "fallback" {
		n := estTokens(asked)
		m.noteLocal(c, "handover", source, n, n)
	}
	m.chats[c.ID] = c
	m.persist(c, true)
	return c, nil
}

// ---------- trimming the CLI session ----------

// TrimStats: what TrimHistory removed from the session transcript.
type TrimStats struct {
	Results int     `json:"results"`
	Chars   int     `json:"chars"`
	Tokens  float64 `json:"tokens"`
	Skipped bool    `json:"skipped,omitempty"` // the provider has no Claude CLI transcript to trim
}

// sessionFile finds <config>/projects/*/<sessionID>.jsonl for the chat's Claude account.
func (m *Manager) sessionFile(root, sessionID string) string {
	var dirs []string
	if env, err := workspaces.Env(m.workspace(root)); err == nil {
		if d := env["CLAUDE_CONFIG_DIR"]; d != "" {
			dirs = append(dirs, d)
		}
	}
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		dirs = append(dirs, d)
	}
	// Chats keep their CLI session ID when the workspace's Claude account changes.
	// Search the other saved accounts too, so maintenance still reaches the session
	// that originally created the chat.
	accountsDir := filepath.Join(store.AppDir(), "claude-accounts")
	if hits, _ := filepath.Glob(filepath.Join(accountsDir, "*", "projects", "*", sessionID+".jsonl")); len(hits) > 0 {
		return hits[0]
	}
	dirs = append(dirs, filepath.Join(store.Home(), ".claude"))
	for _, d := range dirs {
		if hits, _ := filepath.Glob(filepath.Join(d, "projects", "*", sessionID+".jsonl")); len(hits) > 0 {
			return hits[0]
		}
	}
	return ""
}

func resultText(c any) (string, bool) {
	switch v := c.(type) {
	case string:
		return v, true
	case []any:
		var b strings.Builder
		for _, x := range v {
			blk, _ := x.(map[string]any)
			if blk["type"] != "text" {
				return "", false // images and documents stay
			}
			s, _ := blk["text"].(string)
			b.WriteString(s)
		}
		return b.String(), true
	}
	return "", false
}

// trimStub replaces a bulky old tool result.
func trimStub(tool string, chars int, isErr bool) string {
	exit := "0"
	if isErr {
		exit = "error"
	}
	return fmt.Sprintf("[trimmed older tool output: ~%.1fk chars, tool=%s, exit=%s]", float64(chars)/1000, tool, exit)
}

// TrimTranscript rewrites a CLI session transcript (JSONL): tool results older than the last
// keep user turns and larger than minChars become stubs. Lines it does not understand stay as is.
func TrimTranscript(data []byte, keep, minChars int) ([]byte, TrimStats) {
	var st TrimStats
	out := rewriteToolResults(data, keep, func(tool, text string, isErr, old bool) (string, bool) {
		if !old || len(text) <= minChars || strings.HasPrefix(text, "[trimmed older tool output") {
			return "", false
		}
		st.Results++
		st.Chars += len(text)
		return trimStub(tool, len(text), isErr), true
	})
	if st.Results == 0 {
		return data, st
	}
	st.Tokens = estTokens(st.Chars)
	return out, st
}

// rewriteToolResults walks the main-chain tool results of a CLI session transcript (JSONL);
// fn may replace a result's text. old: the result is before the last keep user prompts
// (keep <= 0 or fewer prompts: nothing is old). Lines it does not understand stay as is.
func rewriteToolResults(data []byte, keep int, fn func(tool, text string, isErr, old bool) (string, bool)) []byte {
	lines := bytes.Split(data, []byte("\n"))
	type parsed struct {
		d    map[string]any
		user bool // a real user prompt (not tool results)
	}
	ps := make([]*parsed, len(lines))
	names := map[string]string{}
	for i, l := range lines {
		if len(bytes.TrimSpace(l)) == 0 {
			continue
		}
		var d map[string]any
		if json.Unmarshal(l, &d) != nil {
			continue
		}
		if side, _ := d["isSidechain"].(bool); side {
			continue
		}
		p := &parsed{d: d}
		ps[i] = p
		msg, _ := d["message"].(map[string]any)
		switch d["type"] {
		case "assistant":
			blocks, _ := msg["content"].([]any)
			for _, b := range blocks {
				blk, _ := b.(map[string]any)
				if blk["type"] == "tool_use" {
					id, _ := blk["id"].(string)
					n, _ := blk["name"].(string)
					names[id] = n
				}
			}
		case "user":
			switch c := msg["content"].(type) {
			case string:
				p.user = true
			case []any:
				p.user = true
				for _, b := range c {
					if blk, _ := b.(map[string]any); blk["type"] == "tool_result" {
						p.user = false
					}
				}
			}
		}
	}
	cut, users := -1, 0
	if keep > 0 {
		for i := len(ps) - 1; i >= 0; i-- {
			if ps[i] != nil && ps[i].user {
				if users++; users == keep {
					cut = i
					break
				}
			}
		}
	}
	changedAny := false
	for i, p := range ps {
		if p == nil || p.d["type"] != "user" {
			continue
		}
		msg, _ := p.d["message"].(map[string]any)
		blocks, _ := msg["content"].([]any)
		changed := false
		for _, b := range blocks {
			blk, _ := b.(map[string]any)
			if blk["type"] != "tool_result" {
				continue
			}
			text, ok := resultText(blk["content"])
			if !ok {
				continue
			}
			id, _ := blk["tool_use_id"].(string)
			tool := names[id]
			if tool == "" {
				tool = "unknown"
			}
			isErr, _ := blk["is_error"].(bool)
			if repl, ok := fn(tool, text, isErr, i < cut); ok {
				blk["content"] = repl
				changed = true
			}
		}
		if changed {
			delete(p.d, "toolUseResult") // the raw copy is not needed for the API either
			if out, err := json.Marshal(p.d); err == nil {
				lines[i] = out
				changedAny = true
			}
		}
	}
	if !changedAny {
		return data
	}
	return bytes.Join(lines, []byte("\n"))
}

// TrimHistory trims the chat's CLI session transcript and records the saving.
func (m *Manager) TrimHistory(chatID string) (TrimStats, error) {
	m.mu.Lock()
	c := m.load(chatID)
	if c == nil {
		m.mu.Unlock()
		return TrimStats{}, errors.New("Chat not found")
	}
	if m.running[chatID] != nil || m.starting[chatID] {
		m.mu.Unlock()
		return TrimStats{}, errors.New("The agent is still working in this chat")
	}
	sid, root, leadModel := sessionIDOf(c), c.ProjectRoot, c.LeadModel
	m.mu.Unlock()
	if sid == "" {
		return TrimStats{}, nil
	}
	// OpenCode keeps its own session storage: never touch a Claude CLI transcript for it.
	if backendOf(leadModel) == backendOpenCode {
		return TrimStats{Skipped: true}, nil
	}
	path := m.sessionFile(root, sid)
	if path == "" {
		return TrimStats{}, errors.New("The CLI session file was not found; nothing was trimmed")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return TrimStats{}, err
	}
	out, st := TrimTranscript(data, trimKeepTurns, trimMinChars)
	if st.Results == 0 {
		return st, nil
	}
	if err := CheckIntegrity(data, out); err != nil {
		return TrimStats{}, errors.New("Trimming skipped, the session would break: " + err.Error())
	}
	if err := store.WriteAtomic(path, out); err != nil {
		return TrimStats{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if c.Context != nil {
		c.Context.UsedTokens = math.Max(0, c.Context.UsedTokens-st.Tokens)
		if b := c.Context.Breakdown; b != nil {
			b.Trimmed += st.Tokens
			b.PendingTrim += st.Tokens
			b.LastCtx = math.Max(0, b.LastCtx-st.Tokens)
			b.Categories[CatToolResults] = math.Max(0, b.Categories[CatToolResults]-st.Tokens)
		}
		m.emit(Event{"type": "context", "chatId": c.ID, "context": c.Context.snapshot()})
	}
	m.sysItem(c, "info", fmt.Sprintf("Trimmed %d older tool outputs from the session: ~%.0fk chars (≈%.0fk tokens) will not be re-read.", st.Results, float64(st.Chars)/1000, st.Tokens/1000))
	return st, nil
}
