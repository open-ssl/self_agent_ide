package agent

import (
	"selfide/internal/imgctx"
	"strings"
	"testing"
)

func callTurn(prompt, id, tool string, input map[string]any, result string) []string {
	var l []string
	if prompt != "" {
		l = append(l, transcriptLine(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": prompt}}))
	}
	return append(l,
		transcriptLine(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "id": id, "name": tool, "input": input}}}}),
		transcriptLine(map[string]any{"type": "user", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": result}}}}))
}

// Old bulky Write/Edit/Bash arguments are folded; recent turns, small arguments and the
// tool_use/tool_result pairs stay intact.
func TestFoldInputs(t *testing.T) {
	body := strings.Repeat("func x() {}\n", 300)
	script := "python3 - <<'EOF'\n" + strings.Repeat("print('step')\n", 200) + "EOF"
	var lines []string
	lines = append(lines, callTurn("write it", "w1", "Write", map[string]any{"file_path": "/p/a.go", "content": body}, "File created")...)
	lines = append(lines, callTurn("", "b1", "Bash", map[string]any{"command": script, "description": "run"}, "ok")...)
	lines = append(lines, callTurn("", "b2", "Bash", map[string]any{"command": "go test ./..."}, "ok")...)
	lines = append(lines, callTurn("fix", "e1", "Edit", map[string]any{"file_path": "/p/a.go", "old_string": body, "new_string": body + "// x\n"}, "ok")...)
	lines = append(lines, callTurn("last", "w2", "Write", map[string]any{"file_path": "/p/b.go", "content": body}, "ok")...)
	data := []byte(strings.Join(lines, "\n"))

	out, st := FoldInputs(data, 2)
	s := string(out)
	if st.Calls != 2 || st.Chars < len(body)+len(script)-1000 {
		t.Fatalf("stats %+v", st)
	}
	if strings.Count(s, FoldMarker) != 2 || !strings.Contains(s, `content, 301 lines`) || !strings.Contains(s, `"file_path":"/p/a.go"`) || !strings.Contains(s, `"description":"run"`) {
		t.Fatalf("folded: %.800s", s)
	}
	if !strings.Contains(s, "go test ./...") || strings.Count(s, "func x() {}") < 900 {
		t.Fatal("small arguments and the last two turns stay")
	}
	if err := CheckIntegrity(data, out); err != nil {
		t.Fatal(err)
	}
	if again, st2 := FoldInputs(out, 2); st2.Calls != 0 || string(again) != s {
		t.Fatal("folding twice must not change anything")
	}
	if same, st3 := FoldInputs(data, 10); st3.Calls != 0 || string(same) != string(data) {
		t.Fatal("fewer prompts than keep: nothing is old")
	}
}

func TestCheckIntegrity(t *testing.T) {
	lines := callTurn("p", "t1", "Bash", map[string]any{"command": "ls"}, "a")
	lines = append(lines, "not json at all")
	before := []byte(strings.Join(lines, "\n"))

	if err := CheckIntegrity(before, before); err != nil {
		t.Fatalf("unchanged: %v (a foreign non-JSON line is not our problem)", err)
	}
	dropped := []byte(strings.Join(append(lines[:2], lines[3]), "\n"))
	if CheckIntegrity(before, dropped) == nil {
		t.Fatal("a dropped line must fail")
	}
	broken := strings.Replace(string(before), `"tool_use_id":"t1"`, `"tool_use_id":"t2"`, 1)
	if CheckIntegrity(before, []byte(broken)) == nil {
		t.Fatal("a re-pointed tool_result must fail")
	}
	badJSON := strings.Replace(string(before), `{"message":{"content":[{"content":"a"`, `{"message":{"content":[{"content":"a`, 1)
	if badJSON != string(before) && CheckIntegrity(before, []byte(badJSON)) == nil {
		t.Fatal("invalid JSON must fail")
	}
	removed := strings.Replace(string(before), `{"id":"t1","input":{"command":"ls"},"name":"Bash","type":"tool_use"}`, `{"type":"text","text":"x"}`, 1)
	if removed == string(before) {
		t.Fatal("test setup: tool_use not found")
	}
	if CheckIntegrity(before, []byte(removed)) == nil {
		t.Fatal("a removed tool_use must fail")
	}
}

// The whole post-turn rewrite keeps every pair.
func TestPostTurnRewriteKeepsPairs(t *testing.T) {
	big := strings.Repeat("warning: x\n", 3000)
	var lines []string
	lines = append(lines, callTurn("one", "b1", "Bash", map[string]any{"command": strings.Repeat("echo hi; ", 300)}, big)...)
	lines = append(lines, callTurn("two", "b2", "Bash", map[string]any{"command": "make"}, big)...)
	lines = append(lines, callTurn("three", "b3", "Bash", map[string]any{"command": "make"}, "ok")...)
	data := []byte(strings.Join(lines, "\n"))
	objs, _ := ProcessObjects(data, defaultImageOpts())
	out, _ := ProcessTranscript(t.Context(), objs, nil)
	out, _ = FoldInputs(out, foldKeepTurns)
	if string(out) == string(data) {
		t.Fatal("expected changes")
	}
	if err := CheckIntegrity(data, out); err != nil {
		t.Fatal(err)
	}
}

func TestBudget(t *testing.T) {
	b := budgetFrom(map[string]any{"handoverAtToolCalls": float64(10), "newChatAtK": float64(50)})
	if b.ToolCalls != 10 || b.ContextK != 50 {
		t.Fatalf("%+v", b)
	}
	if d := budgetFrom(map[string]any{}); d.ToolCalls != defaultHandoverToolCalls || d.ContextK != defaultNewChatAtK {
		t.Fatalf("defaults %+v", d)
	}
	c := &Chat{SessionToolCalls: 9}
	if overBudget(c, b) != "" {
		t.Fatal("under")
	}
	c.SessionToolCalls = 10
	if r := overBudget(c, b); !strings.Contains(r, "10 tool calls") {
		t.Fatal(r)
	}
	c.SessionToolCalls = 0
	c.Context = &ContextUsage{UsedTokens: 60_000}
	if r := overBudget(c, b); !strings.Contains(r, "60k") {
		t.Fatal(r)
	}
	if overBudget(c, Budget{}) != "" {
		t.Fatal("0 = off")
	}
}

// The tool-call counter counts main-agent calls only and warns once past the limit.
func TestSessionToolCallsAndWarning(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	c := m.NewChat("/tmp/budget")
	m.mu.Lock()
	defer m.mu.Unlock()
	c.SessionToolCalls = defaultHandoverToolCalls
	m.checkBudget(c)
	m.checkBudget(c)
	n := 0
	for _, it := range c.Items {
		if it.Kind == "system" && it.Level == "warning" && strings.Contains(it.Text, "Handover") {
			n++
		}
	}
	if n != 1 || !c.ToolCallsWarned {
		t.Fatalf("warnings: %d", n)
	}
}

func TestChangedFilesInHandover(t *testing.T) {
	fail := true
	items := []*Item{
		{Kind: "user", Text: "Add the parser"},
		{Kind: "tool", Name: "Read", Input: map[string]any{"file_path": "/p/read.go"}},
		{Kind: "tool", Name: "Edit", Input: map[string]any{"file_path": "/p/a.go"}},
		{Kind: "tool", Name: "Write", Input: map[string]any{"file_path": "/p/b.go"}},
		{Kind: "tool", Name: "Edit", Input: map[string]any{"file_path": "/p/a.go"}},
		{Kind: "tool", Name: "Edit", Input: map[string]any{"file_path": "/p/failed.go"}, IsError: &fail},
		{Kind: "assistant", Text: "Done; next: tests"},
	}
	if got := strings.Join(changedFiles(items, 10), ","); got != "/p/a.go,/p/b.go" {
		t.Fatal(got)
	}
	brief := fallbackBrief(items)
	i := strings.Index(brief, "## Changed files")
	if i < 0 || !strings.Contains(brief[i:], "- /p/a.go") || strings.Contains(brief[i:strings.Index(brief, "## Key files")], "read.go") {
		t.Fatal(brief)
	}
}

func defaultImageOpts() imgctx.Options { return imgctx.Defaults() }
