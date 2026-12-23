package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/open-ssl/harness_ade_core/supervisor"
)

// A whole parallel round through orchRun: many tasks, a small limit, fake CLIs whose children keep
// the pipes open. Every task ends as a finished agent card with its steps nested, the round
// returns, and no process stays behind. Run with -race (make test does not; make race-test does).
func TestParallelRoundThroughOrchRun(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/bash
cat >/dev/null
sleep 7321 &
echo '{"type":"assistant","message":{"content":[{"type":"text","text":"on it"},{"type":"tool_use","name":"Edit","input":{"file_path":"a.go"}}]}}'
sleep 0.15
echo '{"type":"result","result":"done","is_error":false}'
`
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	m := newTestManager(t, &fakeProvider{})
	_ = m.settings.Set(map[string]any{"supervisor": map[string]any{"parallel": float64(4)}})
	root := t.TempDir()
	c := m.NewChat(root)
	o := &orchestration{Mid: orchTier{Model: "sonnet"}, Light: orchTier{Model: "haiku"}, Tiers: supervisor.Tiers{Mid: "sonnet", Light: "haiku", CanEdit: true}}
	var tasks []supervisor.Task
	for i := 0; i < 10; i++ {
		tasks = append(tasks, supervisor.Task{ID: "t" + strconv.Itoa(i), Tier: "mid", Title: "task " + strconv.Itoa(i), Scope: []string{"pkg/" + strconv.Itoa(i) + ".go"}, Acceptance: "go build ./pkg",
			Prompt: "pkg/" + strconv.Itoa(i) + ".go: in the function Foo replace the call X(a) with Y(a, ctx) and update both callers in the same file so that the package builds"})
	}
	t0 := time.Now()
	next := m.orchRun(c, SendRequest{ChatID: c.ID, ProjectRoot: root, ModeID: "code"}, o, supervisor.Plan{Tasks: tasks})
	if next == nil || !strings.Contains(next.planContinue, "Executor report") {
		t.Fatalf("no report for the lead: %+v", next)
	}
	if d := time.Since(t0); d > 8*time.Second {
		t.Errorf("the round took %v", d)
	}
	m.mu.Lock()
	cards, steps, running := 0, 0, 0
	ids := map[string]bool{}
	for _, it := range c.Items {
		if it.Kind == "tool" && it.Agent != nil {
			cards++
			ids[it.ID] = true
			if it.Agent.Status == "running" {
				running++
			}
			if it.Agent.Status != "done" {
				t.Errorf("card %q ended as %s", it.Agent.Description, it.Agent.Status)
			}
		}
	}
	for _, it := range c.Items {
		if it.ParentID != "" && ids[it.ParentID] {
			steps++
		}
	}
	m.mu.Unlock()
	if cards != 10 || running != 0 || steps < 20 {
		t.Errorf("cards=%d running=%d nested steps=%d", cards, running, steps)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if out, _ := exec.Command("pgrep", "-fx", "sleep 7321").Output(); len(strings.Fields(string(out))) == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	out, _ := exec.Command("ps", "-eo", "pid,ppid,pgid,stat,command").Output()
	po, _ := exec.Command("pgrep", "-flx", "sleep 7321").Output()
	t.Errorf("executor child processes were left behind:\n%s\npgrep: %q", grepLines(string(out), "7321"), po)
}

func grepLines(s, sub string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, sub) {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}
