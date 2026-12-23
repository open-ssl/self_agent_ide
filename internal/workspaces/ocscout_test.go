package workspaces

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A scripted `opencode`: the first run narrates and makes tool calls (like a scout that keeps
// searching); a run with --session is the forced final-report turn and logs its argv and config.
const scriptedOpenCode = `#!/bin/bash
cat >/dev/null
if [[ "$*" == *"--session"* ]]; then
  echo "$*" > "$FAKE_LOG"
  [ -n "$OPENCODE_CONFIG" ] && cp "$OPENCODE_CONFIG" "$FAKE_LOG.cfg"
  echo '{"type":"text","sessionID":"ses_1","part":{"text":"a.go:1 — final report from the stopped session"}}'
  exit 0
fi
echo '{"type":"text","sessionID":"ses_1","part":{"text":"I will grep the slice first."}}'
for i in 1 2 3 4 5 6 7 8 9 10; do
  echo '{"type":"tool_use","sessionID":"ses_1","part":{"id":"p'$i'","callID":"c'$i'","tool":"grep","state":{"input":{"pattern":"term'$i'"}}}}'
  echo '{"type":"tool_use","sessionID":"ses_1","part":{"id":"p'$i'","callID":"c'$i'","tool":"grep","state":{"status":"completed","input":{"pattern":"term'$i'"}}}}'
  echo '{"type":"text","sessionID":"ses_1","part":{"text":"narration after call '$i'"}}'
  sleep ${FAKE_STEP:-0.2}
done
echo '{"type":"text","sessionID":"ses_1","part":{"text":"unreachable final"}}'
`

func scriptedCLI(t *testing.T, step string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "opencode"), []byte(scriptedOpenCode), 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "second.log")
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("FAKE_STEP", step)
	t.Setenv("FAKE_LOG", log)
	t.Setenv(OpenCodeKeyEnv, "test-key")
	return log
}

func TestToolCallCapStopsTheRunAndAsksForTheReportWithToolsOff(t *testing.T) {
	log := scriptedCLI(t, "0.2")
	var steps []Step
	start := time.Now()
	text, failed, partial := RunOpenCodeLimited(context.Background(), t.TempDir(), "opencode-go/deepseek-v4.1-flash", "scout task", true, 30*time.Second,
		func(s Step) { steps = append(steps, s) }, "", 3)
	if failed || partial || !strings.Contains(text, "final report from the stopped session") {
		t.Fatalf("the cap must end in the forced report: failed=%v partial=%v %q", failed, partial, text)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("the run was not stopped at the cap (took %s)", time.Since(start))
	}
	calls := 0
	for _, s := range steps {
		if s.Tool != "" {
			calls++
		}
	}
	if calls != 3 {
		t.Fatalf("a tool call counts once however many events it emits: %d steps reported", calls)
	}
	argv, _ := os.ReadFile(log)
	if !strings.Contains(string(argv), "--session ses_1") || !strings.Contains(string(argv), "--agent plan") {
		t.Fatalf("the report turn continues the same session: %s", argv)
	}
	cfg, _ := os.ReadFile(log + ".cfg")
	for _, k := range []string{`"read":"deny"`, `"grep":"deny"`, `"shell":"deny"`, `"edit":"deny"`, `"reasoningEffort":"none"`} {
		if !strings.Contains(string(cfg), k) {
			t.Errorf("the report turn runs with tools off and thinking off, config lacks %s: %s", k, cfg)
		}
	}
}

func TestTimeoutReturnsWhatTheRunHadFoundNotNothing(t *testing.T) {
	scriptedCLI(t, "0.6")
	start := time.Now()
	text, failed, partial := RunOpenCodeLimited(context.Background(), t.TempDir(), "opencode-go/deepseek-v4.1-flash", "scout task", true, 2*time.Second, nil, "", 0)
	if failed || !partial {
		t.Fatalf("a timeout with findings is a partial result, not a failure: failed=%v partial=%v %q", failed, partial, text)
	}
	if time.Since(start) > 6*time.Second {
		t.Fatalf("the run was not stopped at its budget (took %s)", time.Since(start))
	}
	for _, want := range []string{"partial result", "time budget", "narration after call", "Calls made before the stop", "grep term1"} {
		if !strings.Contains(text, want) {
			t.Errorf("partial text lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "unreachable final") {
		t.Fatal("the run was cut before its end")
	}
}

func TestFinalReplyIsWhatFollowsTheLastToolCallEvenThroughTheStreamingPath(t *testing.T) {
	scriptedCLI(t, "0.01")
	// No cap and a long budget: the script runs to its end; its narration between calls must not leak.
	text, failed, partial := RunOpenCodeLimited(context.Background(), t.TempDir(), "opencode-go/deepseek-v4.1-flash", "task", true, 30*time.Second, func(Step) {}, "", 0)
	if failed || partial || text != "narration after call 10\n\nunreachable final" {
		t.Fatalf("only the text after the last tool call is the reply: failed=%v partial=%v %q", failed, partial, text)
	}
}

func TestPartialReportNeedsSomethingToReport(t *testing.T) {
	if partialReport("", "", nil, "x") != "" {
		t.Fatal("no text and no calls: nothing to hand over")
	}
	if got := partialReport("", "", []string{"grep a"}, "x"); !strings.Contains(got, "grep a") {
		t.Fatal(got)
	}
}
