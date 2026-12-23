package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"selfide/internal/store"
)

// projectWithChecks: a project whose only check is a shell line; changed files are faked.
func projectWithChecks(t *testing.T, cmd string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".self_ide"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{"commands":[` + jsonStr(cmd) + `]}`
	if err := os.WriteFile(filepath.Join(root, ".self_ide", "checks.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	old := postChangedPaths
	postChangedPaths = func(string, *treeSnap) []string { return []string{"a.go"} }
	t.Cleanup(func() { postChangedPaths = old })
	return root
}

func jsonStr(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

func postMode(t *testing.T, id, onFail string) {
	t.Helper()
	_ = store.WriteJSON(store.AppDir()+"/modes.json", []map[string]any{{
		"id": id, "label": id, "routing": "off", "supervisor": false, "permissionMode": "acceptEdits", "heavyModel": "opus",
		"pipeline": map[string]any{"post_check": map[string]any{"enabled": true, "on_fail": onFail}},
	}})
}

// postScenario: a manager (its own config dir), a mode with the post_check, a project whose check is
// cmd, one request; returns after the chat settles. changed = the files the request "changed".
func postScenario(t *testing.T, id, onFail, cmd string, changed []string) (*fakeProvider, *Chat) {
	t.Helper()
	f := &fakeProvider{}
	m := newTestManager(t, f)
	postMode(t, id, onFail)
	root := projectWithChecks(t, cmd)
	{
		postChangedPaths = func(string, *treeSnap) []string { return changed }
	}
	c := m.NewChat(root)
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "change the parser", ModeID: id}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		waitIdle(t, m, c)
		time.Sleep(200 * time.Millisecond)
	}
	return f, c
}

func systemTexts(c *Chat) string {
	var b strings.Builder
	for _, it := range c.Items {
		if it.Kind == "system" {
			b.WriteString(it.Text + "\n")
		}
	}
	return b.String()
}

const failOnceThenPass = `n=$(cat cnt 2>/dev/null || echo 0); n=$((n+1)); echo $n > cnt; if [ $n -lt 2 ]; then echo "parser.go:7: undefined: foo"; exit 1; fi`

// A failed check is not a verdict of a model: the lead just gets the output, fixes, and the checks re-run.
func TestPostCheckFailureReturnsToLeadAllCodingModes(t *testing.T) {
	for _, id := range []string{"code", "bug", "fast", "deep"} {
		t.Run(id, func(t *testing.T) {
			f, c := postScenario(t, id, "fix", failOnceThenPass, []string{"a.go"})
			turns := f.all()
			if len(turns) != 2 || !strings.Contains(turns[1].Prompt, "automatic checks failed") || !strings.Contains(turns[1].Prompt, "undefined: foo") {
				t.Fatalf("one fix turn with the output: %d turns, items: %s", len(turns), systemTexts(c))
			}
			if got := systemTexts(c); !strings.Contains(got, "Checks failed") || !strings.Contains(got, "Checks passed") {
				t.Fatalf("failed, then passed after the fix: %s", got)
			}
			if c.Status != "idle" {
				t.Fatalf("status %s", c.Status)
			}
		})
	}
}

// A check that never passes stops after the fix rounds, and the chat does not hang.
func TestPostCheckFixRoundsAreBounded(t *testing.T) {
	f, c := postScenario(t, "code", "fix", "echo broken; exit 1", []string{"a.go"})
	if n := len(f.all()); n != 1+maxPostFixRounds {
		t.Fatalf("original turn plus %d fix rounds, got %d turns", maxPostFixRounds, n)
	}
	if c.Status != "idle" || !strings.Contains(systemTexts(c), "Checks failed") {
		t.Fatalf("status %s: %s", c.Status, systemTexts(c))
	}
}

func TestPostCheckReportOnlyAndQuietWhenNothingChanged(t *testing.T) {
	f, c := postScenario(t, "code", "report", "echo broken; exit 1", []string{"a.go"})
	if len(f.all()) != 1 || !strings.Contains(systemTexts(c), "Checks failed") {
		t.Fatalf("report: no fix turn, failure shown: %d turns", len(f.all()))
	}
	f, c = postScenario(t, "code", "fix", "exit 1", []string{})
	if len(f.all()) != 1 || strings.Contains(systemTexts(c), "Checks") || c.Status != "idle" {
		t.Fatalf("no changes, no checks: %d turns, %q", len(f.all()), systemTexts(c))
	}
}

func TestProjectChecksDetection(t *testing.T) {
	root := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if len(projectChecks(root, []string{"a.go"})) != 0 {
		t.Fatal("no go.mod, no go check")
	}
	write("go.mod", "module x\n")
	write("package.json", `{"scripts":{"typecheck":"tsc --noEmit"}}`)
	write("pnpm-lock.yaml", "")
	names := func(files ...string) string {
		var n []string
		for _, c := range projectChecks(root, files) {
			n = append(n, c.Name)
		}
		return strings.Join(n, ",")
	}
	if got := names("main.go"); got != "go build" && got != "" { // go may be missing on the machine
		t.Fatalf("go change: %q", got)
	}
	if got := names("README.md"); got != "" {
		t.Fatalf("docs change runs nothing: %q", got)
	}
	if got := names(); got != "" {
		t.Fatalf("no changed files runs nothing: %q", got)
	}
	if got := names("a.ts"); got != "" && got != "pnpm typecheck" {
		t.Fatalf("ts change: %q", got)
	}
}

func hookRoot(t *testing.T, cfg string) string {
	t.Helper()
	root := t.TempDir()
	if cfg != "" {
		_ = os.MkdirAll(filepath.Join(root, ".self_ide"), 0o755)
		if err := os.WriteFile(filepath.Join(root, ".self_ide", "checks.json"), []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestPostCheckTestHookPass(t *testing.T) {
	root := hookRoot(t, `{"commands":["echo ok"]}`)
	if got := testHookMessage(context.Background(), root); !strings.HasPrefix(got, "TEST-HOOK: pass") || strings.Contains(got, "no tests") {
		t.Fatalf("got %q", got)
	}
}

func TestPostCheckTestHookFailTailsOutput(t *testing.T) {
	root := hookRoot(t, `{"commands":["yes noise | head -n 5000; echo real error at the end; exit 1"]}`)
	got := testHookMessage(context.Background(), root)
	if !strings.HasPrefix(got, "TEST-HOOK: fail") || !strings.Contains(got, "real error at the end") || len([]rune(got)) > testHookOutputMax+200 {
		t.Fatalf("got %d chars: %q", len([]rune(got)), got[:40])
	}
}

func TestPostCheckTestHookNoCommands(t *testing.T) {
	root := hookRoot(t, `{"commands":[]}`)
	if got := testHookMessage(context.Background(), root); got != "TEST-HOOK: pass (no tests found)" {
		t.Fatalf("got %q", got)
	}
}

func TestPostCheckTestHookTimeout(t *testing.T) {
	root := hookRoot(t, `{"commands":["sleep 10"],"timeoutSec":1}`)
	start := time.Now()
	got := testHookMessage(context.Background(), root)
	if !strings.HasPrefix(got, "TEST-HOOK: fail") || !strings.Contains(got, "timed out") || time.Since(start) > 8*time.Second {
		t.Fatalf("got %q after %s", got, time.Since(start))
	}
}

func TestChecksFixPromptTailsTheOutput(t *testing.T) {
	long := strings.Repeat("noise line\n", 2000) + "real error at the end"
	p := checksFixPrompt([]checkOutcome{{Name: "go build", Output: long}}, 1)
	if !strings.Contains(p, "real error at the end") || len([]rune(p)) > postOutputMax+600 || strings.Contains(p, "STATUS:") {
		t.Fatalf("the end of the output, bounded: %d chars", len([]rune(p)))
	}
}
