package agent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"selfide/internal/store"
)

func handoverItems() []*Item {
	res := func(s string) *string { return &s }
	t := true
	log := strings.Repeat("RAWLOG line with noise\n", 2000)
	return []*Item{
		{Kind: "user", Text: "Fix the failing router tests in internal/router/decide.go"},
		{Kind: "tool", Name: "Read", Input: map[string]any{"file_path": "/p/internal/router/decide.go"}, Result: res(log)},
		{Kind: "tool", Name: "Bash", Input: map[string]any{"command": "go test ./internal/router"}, Result: res(log), IsError: &t},
		{Kind: "assistant", Text: "The threshold in decide.go is off by one; also see src/shared/context.ts."},
		{Kind: "user", Text: "go on"},
		{Kind: "assistant", Text: "Next: adjust the threshold and rerun the tests."},
	}
}

func TestHandoverFallbackLimitsAndKeepsFiles(t *testing.T) {
	items := handoverItems()
	for i := 0; i < 50; i++ { // a long chat must still fit
		items = append(items, &Item{Kind: "assistant", Text: strings.Repeat("long answer ", 400)})
	}
	brief, src := buildHandover(items, func(string) (string, string, error) { return "", "", errors.New("ollama down") })
	if src != "fallback" {
		t.Fatal(src)
	}
	if len(brief) > handoverMax {
		t.Fatalf("brief too long: %d", len(brief))
	}
	for _, want := range []string{"## Goal", "## Done", "## Key files", "## Constraints & decisions", "## Next step", "/p/internal/router/decide.go", "src/shared/context.ts"} {
		if !strings.Contains(brief, want) {
			t.Fatalf("missing %q in:\n%s", want, brief)
		}
	}
	if strings.Count(brief, "RAWLOG") > 1 {
		t.Fatal("raw tool output leaked into the briefing")
	}
}

func TestHandoverUsesSummarizer(t *testing.T) {
	var prompt string
	ok := "## Goal\nfix\n## Done\nx\n## Key files\n- a\n## Constraints & decisions\n-\n## Next step\nrun tests"
	brief, src := buildHandover(handoverItems(), func(p string) (string, string, error) {
		prompt = p
		return ok + strings.Repeat("z", 9000), "ollama:qwen2.5:1.5b", nil
	})
	if src != "ollama:qwen2.5:1.5b" || len(brief) > handoverMax || !strings.HasPrefix(brief, "## Goal") {
		t.Fatalf("%s %d", src, len(brief))
	}
	if strings.Count(prompt, "RAWLOG") > 1 || !strings.Contains(prompt, "go test ./internal/router") {
		t.Fatal("the summarizer must get commands, not raw outputs")
	}
	// An answer without the sections is not trusted.
	if _, src := buildHandover(handoverItems(), func(string) (string, string, error) { return "sure!", "apple", nil }); src != "fallback" {
		t.Fatal(src)
	}
}

func jsonl(lines ...map[string]any) []byte {
	var out []string
	for _, l := range lines {
		b, _ := json.Marshal(l)
		out = append(out, string(b))
	}
	return []byte(strings.Join(out, "\n") + "\n")
}

func userText(s string) map[string]any {
	return map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": s}}
}
func toolUse(id, name string) map[string]any {
	return map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "id": id, "name": name}}}}
}
func toolRes(id, content string) map[string]any {
	return map[string]any{"type": "user", "toolUseResult": map[string]any{"stdout": content},
		"message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": content, "is_error": false}}}}
}

func TestTrimTranscript(t *testing.T) {
	big := strings.Repeat("x", 5000)
	data := jsonl(
		userText("u1"), toolUse("a", "Bash"), toolRes("a", big), toolUse("b", "Read"), toolRes("b", "small"),
		userText("u2"), userText("u3"),
		userText("u4"), toolUse("c", "Bash"), toolRes("c", big), // within the last 3 turns: kept
	)
	out, st := TrimTranscript(data, 3, 2000)
	if st.Results != 1 || st.Chars != 5000 || st.Tokens <= 0 {
		t.Fatalf("%+v", st)
	}
	s := string(out)
	if !strings.Contains(s, "[trimmed older tool output: ~5.0k chars, tool=Bash, exit=0]") || strings.Count(s, big) != 2 {
		// the recent result keeps its content (and its toolUseResult copy)
		t.Fatalf("unexpected:\n%s", s[:300])
	}
	if !strings.Contains(s, `"content":"small"`) {
		t.Fatal("small results stay")
	}
	// Idempotent: a second pass changes nothing.
	if _, st2 := TrimTranscript(out, 3, 2000); st2.Results != 0 {
		t.Fatal("trimmed twice")
	}
}

// OpenCode sessions are not Claude CLI transcripts: trimming is skipped (a success, no file is touched).
func TestTrimHistorySkipsOpenCodeSession(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	c := m.NewChat("/tmp/proj-trim-opencode")
	sid := "ses_opencode-trim"
	c.SessionID = &sid
	c.LeadModel = "opencode:opencode/big-pickle"
	// A same-named Claude CLI session under the chat's config dir: it must stay untouched.
	session := jsonl(userText("u1"), toolUse("a", "Grep"), toolRes("a", strings.Repeat("z", 7000)), userText("u2"), userText("u3"), userText("u4"))
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	dir := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "projects", "-tmp-proj-trim-opencode")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, sid+".jsonl")
	if err := os.WriteFile(path, session, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := m.TrimHistory(c.ID)
	if err != nil || !st.Skipped || st.Results != 0 || st.Chars != 0 {
		t.Fatalf("OpenCode trim: %+v, %v", st, err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(session) {
		t.Fatal("the Claude CLI session file was modified for an OpenCode chat")
	}
	if c.Context != nil {
		t.Fatal("a skipped trim must not change the context metrics")
	}
}

func TestTrimHistoryRewritesSession(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	c := m.NewChat("/tmp/proj-trim")
	sid := "sess-trim"
	c.SessionID = &sid
	c.Context = &ContextUsage{UsedTokens: 50000, Breakdown: &ContextBreakdown{Categories: map[string]float64{CatToolResults: 30000}, LastCtx: 50000}}
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	dir := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "projects", "-tmp-proj-trim")
	_ = os.MkdirAll(dir, 0o755)
	big := strings.Repeat("y", 7000)
	path := filepath.Join(dir, sid+".jsonl")
	_ = store.WriteAtomic(path, jsonl(userText("u1"), toolUse("a", "Grep"), toolRes("a", big), userText("u2"), userText("u3"), userText("u4")))
	st, err := m.TrimHistory(c.ID)
	if err != nil || st.Results != 1 {
		t.Fatal(st, err)
	}
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), big) || !strings.Contains(string(b), "tool=Grep") {
		t.Fatal("session file not trimmed")
	}
	if c.Context.UsedTokens >= 50000 || c.Context.Breakdown.Trimmed != st.Tokens {
		t.Fatalf("metrics: %+v", c.Context.Breakdown)
	}
	// The next turn shows the trim.
	tr := newCtxTracker(c, "next", "next", nil, true)
	if tr.turn.Trimmed != st.Tokens || c.Context.Breakdown.PendingTrim != 0 {
		t.Fatal("turn trim metric")
	}
}

func TestSessionFileFindsPreviousClaudeAccount(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	m := newTestManager(t, &fakeProvider{})

	const sid = "session-from-previous-account"
	accountsDir := filepath.Join(store.AppDir(), "claude-accounts")
	if err := os.MkdirAll(accountsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	accountDir, err := os.MkdirTemp(accountsDir, "test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(accountDir) })
	path := filepath.Join(accountDir, "projects", "project", sid+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := m.sessionFile("/tmp/project", sid); got != path {
		t.Fatalf("sessionFile() = %q, want %q", got, path)
	}
}
