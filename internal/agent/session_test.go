package agent

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"selfide/internal/claude"
	"selfide/internal/settings"
	"selfide/internal/store"
	"selfide/internal/workspaces"
)

// Ported from the former TS SessionManager suite.

func TestFallbackTitle(t *testing.T) {
	if got := FallbackTitle("  Fix the\n tree  "); got != "Fix the tree" {
		t.Fatal(got)
	}
	got := FallbackTitle("Клавиатурная навигация в дереве файлов и контекстное меню по правой кнопке мыши")
	if !strings.HasSuffix(got, "…") || len([]rune(got)) > 51 || strings.HasSuffix(got, " …") {
		t.Fatal(got)
	}
}

func TestModePickedAtSendTime(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	c := m.NewChat("/tmp/proj-mode")
	for _, mode := range []string{"deep", "plan", "safe"} {
		if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/proj-mode", Text: "hello", ModeID: mode}); err != nil {
			t.Fatal(err)
		}
		waitIdle(t, m, c)
	}
	turns := f.all()
	if len(turns) != 3 || turns[0].Mode.ID != "deep" || turns[1].Mode.ID != "plan" || turns[2].Mode.ID != "safe" {
		t.Fatalf("%+v", turns)
	}
	if !strings.HasPrefix(turns[1].Prompt, turns[1].Mode.Prefix) || !strings.Contains(turns[0].Prompt, "hello") {
		t.Fatal(turns[1].Prompt)
	}
	if turns[1].SessionID != "sess-1" {
		t.Fatal("later turns resume the session")
	}
}

func TestCommandModeAndOverrides(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	_ = store.WriteJSON(store.AppDir()+"/commands.json", []map[string]any{
		{"id": "rv", "name": "review", "label": "Review", "prefix": "Review the diff.", "suffix": "", "modeId": "deep", "pinned": true},
	})
	c := m.NewChat("/tmp/proj-cmd")
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/proj-cmd", Text: "/review", ModeID: "code", Overrides: &Overrides{Model: "sonnet", Effort: "high"}}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	turn := f.all()[0]
	// The command runs in "analysis", not Auto: the chat's model/effort override is ignored, so the
	// pair sonnet+high can only come from the settings, not from the override.
	if turn.Mode.ID != "deep" || (turn.Model == "sonnet" && turn.Effort == "high") || !strings.Contains(turn.Prompt, "Review the diff.") {
		t.Fatalf("%+v", turn)
	}
	if c.Items[0].Kind != "user" || c.Items[0].Text != "Review the diff." {
		t.Fatalf("the chat shows the command's text: %+v", c.Items[0])
	}
}

func TestBranchSeedsOnce(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	root := "/tmp/proj-branch"
	c := m.NewChat(root)
	for _, q := range []string{"first question", "second question"} {
		_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: q, ModeID: "deep"})
		waitIdle(t, m, c)
	}
	var firstAnswer string
	for _, i := range c.Items {
		if i.Kind == "assistant" {
			firstAnswer = i.ID
			break
		}
	}
	b, err := m.BranchChat(c.ID, firstAnswer)
	if err != nil {
		t.Fatal(err)
	}
	if b.ID == c.ID || b.SessionID != nil || len(b.Items) != 2 || !strings.Contains(b.Seed, "User: first question") || strings.Contains(b.Seed, "second question") {
		t.Fatalf("%+v", b)
	}
	_ = m.Send(SendRequest{ChatID: b.ID, ProjectRoot: root, Text: "follow up", ModeID: "deep"})
	waitIdle(t, m, b)
	_ = m.Send(SendRequest{ChatID: b.ID, ProjectRoot: root, Text: "again", ModeID: "deep"})
	waitIdle(t, m, b)
	turns := f.all()
	p := turns[2].Prompt
	if !strings.HasPrefix(p, "Conversation so far:\nUser: first question") || !strings.Contains(p, "Continue from here. User: ") || turns[2].SessionID != "" {
		t.Fatal(p)
	}
	if strings.Contains(turns[3].Prompt, "Conversation so far") {
		t.Fatal("the seed is used once")
	}
	if _, err := m.BranchChat(c.ID, "nope"); err == nil {
		t.Fatal("unknown item must fail")
	}
}

// Changing the workspace's Claude account starts a new CLI session: the old session id is not
// resumed, the chat warns that history is not carried over, and later turns resume the new session.
func TestClaudeAccountChangeStartsNewSession(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	tmp := t.TempDir()
	root := filepath.Join(tmp, "project")
	ws := workspaces.NewAt(filepath.Join(tmp, "workspaces.json"))
	save := func(account string) {
		t.Helper()
		if err := ws.Save([]workspaces.Workspace{
			{ID: workspaces.DefaultID, Name: "Default"},
			{ID: "w", Name: "W", Projects: []string{root}, ClaudeAccount: account},
		}); err != nil {
			t.Fatal(err)
		}
	}
	save("work")
	m.Workspaces = ws
	c := m.NewChat(root)
	send := func(text string) {
		t.Helper()
		if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: text, ModeID: "deep"}); err != nil {
			t.Fatal(err)
		}
		waitIdle(t, m, c)
	}
	send("first")
	send("second")
	save("personal")
	send("third")
	send("fourth")
	turns := f.all()
	if len(turns) != 4 {
		t.Fatalf("got %d turns, want 4", len(turns))
	}
	if turns[0].SessionID != "" || turns[1].SessionID != "sess-1" {
		t.Fatalf("same account must resume its session: %+v", turns[:2])
	}
	if turns[2].SessionID != "" {
		t.Fatalf("account change must start a new session, got session %q", turns[2].SessionID)
	}
	if turns[3].SessionID != "sess-1" {
		t.Fatalf("turn after account change must resume the new session, got %q", turns[3].SessionID)
	}
	found := false
	m.mu.Lock()
	for _, it := range c.Items {
		if it.Kind == "system" && it.Level == "warning" && strings.Contains(it.Text, "Claude account changed") {
			found = true
		}
	}
	m.mu.Unlock()
	if !found {
		t.Fatal("expected a warning that the account change started a new session")
	}
}

func hasChat(list []Summary, id string) bool {
	for _, s := range list {
		if s.ID == id {
			return true
		}
	}
	return false
}

// TEST-CHANGE: logic changed on purpose: a chat not closed by hand must not disappear, so an empty chat is saved and listed at once.
func TestEmptyChatListed(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	root := t.TempDir()
	c := m.NewChat(root)
	if m.GetChat(c.ID) != c {
		t.Fatal("the new chat must stay in memory")
	}
	m.FlushAll()
	if !hasChat(m.ListChats(root), c.ID) {
		t.Fatal("an empty chat must stay in the list until it is closed by hand")
	}
	// A legacy empty file left on disk by an older version is hidden too.
	old := m.NewChat(root)
	old.Title = "Old empty"
	if err := store.WriteJSON(file(old), old); err != nil {
		t.Fatal(err)
	}
	delete(m.chats, old.ID)
	if !hasChat(m.ListChats(root), old.ID) {
		t.Fatal("an empty chat file on disk must be listed")
	}
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "hello", ModeID: "deep"}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	m.FlushAll()
	if !hasChat(m.ListChats(root), c.ID) {
		t.Fatal("a chat with a message must appear in history")
	}
}

// gatedProvider emits a final result and keeps the turn (and its process) alive until release.
type gatedProvider struct {
	resultSent chan struct{}
	release    <-chan struct{}
}

func (p *gatedProvider) RunTurn(o claude.TurnOptions) *claude.Turn {
	return claude.StartTurn(func() int {
		o.OnEvent(claude.Event{Kind: "init", SessionID: "sess-1"})
		o.OnEvent(claude.Event{Kind: "text", ID: "a", Text: "final answer"})
		o.OnEvent(claude.Event{Kind: "result", SessionID: "sess-1"})
		close(p.resultSent)
		<-p.release
		return 0
	})
}

func (p *gatedProvider) ProbeMCP(string) []claude.MCPServer { return nil }
func (p *gatedProvider) ProbeCommands(string) []string      { return nil }
func (p *gatedProvider) ArgsPreviewCtx(claude.Mode, claude.ArgsContext) []string {
	return nil
}

func TestFinalResultClearsStatusBeforeProcessExit(t *testing.T) {
	release := make(chan struct{})
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	p := &gatedProvider{resultSent: make(chan struct{}), release: release}
	t.Setenv("HOME", t.TempDir())
	m := New(p, settings.New(), nil, func(Event) {})
	t.Cleanup(m.FlushAll)
	c := m.NewChat("/tmp/proj-result-idle")
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/proj-result-idle", Text: "hello", ModeID: "deep"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.resultSent:
	case <-time.After(5 * time.Second):
		t.Fatal("result event not delivered")
	}
	m.mu.Lock()
	status, running := c.Status, m.running[c.ID] != nil
	m.mu.Unlock()
	if status != "idle" {
		t.Fatalf("status after result = %q, want idle before process exit", status)
	}
	if !running {
		t.Fatal("turn must still be running before release")
	}
	released = true
	close(release)
	waitIdle(t, m, c)
}

func TestShouldHoldStatusAfterResult(t *testing.T) {
	mode, req := claude.Mode{}, SendRequest{}
	c := &Chat{}
	if shouldHoldStatusAfterResult(c, req, mode, nil, "", "plain final answer") {
		t.Fatal("simple answer must not hold status")
	}
	plan := "```json\n{\"summary\":\"work\",\"tasks\":[{\"id\":\"t1\",\"prompt\":\"Edit a.go\"}]}\n```"
	if !shouldHoldStatusAfterResult(c, req, mode, &orchestration{}, "", plan) {
		t.Fatal("valid supervisor plan must hold status for executors")
	}
	sub := &Chat{Items: []*Item{{Kind: "tool", Agent: &SubAgent{Status: "running"}}}}
	if !shouldHoldStatusAfterResult(sub, req, mode, nil, "", "answer") {
		t.Fatal("running subagent must hold status")
	}
}

// A running in-memory chat keeps its runtime status while no CLI process is registered (pre-check,
// post-check, Auto Plan, checklist, background steps); the same file read from disk is idle.
func TestListChatsRunningStatusFromMemoryVsDisk(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	root := t.TempDir()
	c := m.NewChat(root)
	c.Status = "running"
	c.Items = []*Item{{Kind: "user", ID: newID(), Text: "hello", SentPrompt: "hello", Ts: now()}}
	if err := store.WriteJSON(file(c), c); err != nil {
		t.Fatal(err)
	}
	statusOf := func(list []Summary, id string) string {
		for _, s := range list {
			if s.ID == id {
				return s.Status
			}
		}
		return ""
	}
	if m.running[c.ID] != nil {
		t.Fatal("no CLI process expected in running")
	}
	if got := statusOf(m.ListChats(root), c.ID); got != "running" {
		t.Fatalf("in-memory running chat listed as %q, want running", got)
	}
	m.mu.Lock()
	delete(m.chats, c.ID)
	m.mu.Unlock()
	if got := statusOf(m.ListChats(root), c.ID); got != "idle" {
		t.Fatalf("stale running chat read from disk listed as %q, want idle", got)
	}
}

// A user item is pushed to the UI before the prompt is built; the UI calls sentPrompt.trim() on it,
// so it must never be empty (JSON omitempty would drop it → "undefined is not an object").
func TestUserItemAlwaysHasSentPrompt(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	c := m.NewChat("/tmp/proj-sent")
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/proj-sent", Text: "hello", ModeID: "deep"}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	n := 0
	for _, it := range m.GetChat(c.ID).Items {
		if it.Kind == "user" {
			n++
			if it.SentPrompt == "" {
				t.Fatalf("user item without SentPrompt: %+v", it)
			}
		}
	}
	if n == 0 {
		t.Fatal("no user item")
	}
}
