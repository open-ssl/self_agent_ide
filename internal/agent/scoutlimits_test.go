package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/open-ssl/harness_ade_core/supervisor"

	"selfide/internal/claude"
	"selfide/internal/workspaces"
)

// A scripted `opencode`: a scout that never stops searching; a --session run is the forced report.
const searchingOpenCode = `#!/bin/bash
cat >/dev/null
if [[ "$*" == *"--session"* ]]; then
  echo '{"type":"text","sessionID":"s","part":{"text":"x.go:9 — what the scout had found"}}'; exit 0
fi
for i in $(seq 1 40); do
  echo '{"type":"tool_use","sessionID":"s","part":{"callID":"c'$i'","tool":"grep","state":{"input":{"pattern":"t'$i'"}}}}'
  echo '{"type":"text","sessionID":"s","part":{"text":"thinking out loud '$i'"}}'
  sleep 0.3
done
`

func scoutExecutor(t *testing.T) *orchestration {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "opencode"), []byte(searchingOpenCode), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv(workspaces.OpenCodeKeyEnv, "test-key")
	md := claude.Mode{Supervisor: true, HeavyModel: "opus", OpenCodeModel: "opencode-go/deepseek-v4.1-flash"}
	o := orchFor(md, backendClaude)
	if o == nil {
		t.Fatal("not orchestrated")
	}
	return o
}

func TestExecutorStopsAScoutAtItsCallCapAndKeepsItsReport(t *testing.T) {
	o := scoutExecutor(t)
	var tools int
	run := o.executor(t.TempDir(), func(_ supervisor.Task, st workspaces.Step) {
		if st.Tool != "" {
			tools++
		}
	})
	out, err := run(context.Background(), supervisor.Task{ID: "s1", Tier: "mid", Prompt: "scout", ReadOnly: true, Scout: true, MaxToolCalls: 4, TimeoutSec: 20})
	if err != nil || out.Partial || !strings.Contains(out.Text, "x.go:9 — what the scout had found") {
		t.Fatalf("the cap ends in the forced report: err=%v partial=%v %q", err, out.Partial, out.Text)
	}
	if tools != 4 {
		t.Fatalf("the scout was stopped at its 4th call, saw %d", tools)
	}
}

func TestExecutorTimeoutKeepsTheFindingsAsAPartialOutcome(t *testing.T) {
	o := scoutExecutor(t)
	run := o.executor(t.TempDir(), func(supervisor.Task, workspaces.Step) {})
	out, err := run(context.Background(), supervisor.Task{ID: "s1", Tier: "mid", Prompt: "scout", ReadOnly: true, Scout: true, TimeoutSec: 2})
	if err != nil || !out.Partial || !strings.Contains(out.Text, "thinking out loud") || !strings.Contains(out.Text, "grep t1") {
		t.Fatalf("a timeout hands over what the scout had: err=%v partial=%v %q", err, out.Partial, out.Text)
	}
	res := []supervisor.Result{{Task: supervisor.Task{Title: "Scout: a"}, Outcome: out}}
	if supervisor.ReconAllOK(res) {
		t.Fatal("a partial scout keeps the lead's reads on")
	}
}

func TestExecutorCapForTasksThatSetNone(t *testing.T) {
	o := scoutExecutor(t)
	o.execCalls = 3 // settings supervisor.execMaxToolCalls
	run := o.executor(t.TempDir(), func(supervisor.Task, workspaces.Step) {})
	out, err := run(context.Background(), supervisor.Task{ID: "t1", Tier: "mid", Prompt: "edit", ReadOnly: true, TimeoutSec: 20})
	if err != nil || out.Partial || !strings.Contains(out.Text, "what the scout had found") {
		t.Fatalf("an executor with no cap of its own gets the settings' cap: err=%v %+v", err, out)
	}
}
