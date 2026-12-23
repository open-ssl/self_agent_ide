package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitRepo(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	for _, a := range [][]string{{"init", "-q"}, {"config", "user.email", "t@t"}, {"config", "user.name", "t"}, {"commit", "-q", "--allow-empty", "-m", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", d}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", a, out)
		}
	}
	return d
}

func TestTickEvidence(t *testing.T) {
	root := gitRepo(t)
	p := &ChatPlan{Items: []PlanItem{{Num: "1", State: "done"}, {Num: "2", State: "done"}, {Num: "3", State: "done"}, {Num: "4", State: "done"}, {Num: "5", State: "todo"}}}
	p.recordAgentTicks(root, []string{"1"}) // first tick: no baseline
	_ = os.WriteFile(filepath.Join(root, "a.txt"), []byte("x"), 0o644)
	p.recordAgentTicks(root, []string{"2"}) // the tree changed since
	p.recordAgentTicks(root, []string{"3"}) // nothing changed since
	p.recordUserTick("4", "done")
	want := map[string]string{"1": evUnknown, "2": evChanges, "3": evNone}
	for n, ev := range want {
		if p.Ticks[n].By != "agent" || p.Ticks[n].Evidence != ev {
			t.Fatalf("item %s: %+v, want %s", n, p.Ticks[n], ev)
		}
	}
	note := p.claimsNote()
	for _, s := range []string{"3 closed items", "1 were closed by the user", "1 (no record", "2 (ticked with changes", "3 (ticked with no change"} {
		if !strings.Contains(note, s) {
			t.Fatalf("note lacks %q: %s", s, note)
		}
	}
	if strings.Contains(note, "4 (") || strings.Contains(note, "5 (") {
		t.Fatalf("user-closed and open items are not listed: %s", note)
	}
	p.recordUserTick("1", "todo")
	if _, ok := p.Ticks["1"]; ok {
		t.Fatal("reopening clears the record")
	}
	if (&ChatPlan{Items: []PlanItem{{Num: "1", State: "todo"}}}).claimsNote() != "" {
		t.Fatal("no note without closed items")
	}
}

// Every mode's pre_check sees that ticks are claims, and the analyst prompt says so.
func TestPreCheckContextMarksTicksAsClaimsInAllModes(t *testing.T) {
	c := &Chat{Plan: &ChatPlan{Status: "active", Title: "P", Path: "/tmp/none.md", Items: []PlanItem{{Num: "20", State: "done"}}}}
	c.Plan.Ticks = map[string]PlanTick{"20": {By: "agent", Evidence: evNone}}
	for _, mode := range []string{"Fast", "Code", "Deep", "Bug", "Plan", "Custom"} {
		ctx := preCheckContext(c, "/tmp/none", mode)
		if !strings.Contains(ctx, "Plan status is not evidence") || !strings.Contains(ctx, "20 (ticked with no change") {
			t.Fatalf("%s: %q", mode, ctx)
		}
	}
}
