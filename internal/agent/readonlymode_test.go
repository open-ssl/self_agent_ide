package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"selfide/internal/claude"
)

// A development mode whose only allowed entry is the smart-Bash rule is not read-only: its executors must edit.
func TestReadOnlyModeIgnoresBashRules(t *testing.T) {
	if readOnlyMode(claude.Mode{AllowedTools: []string{"Bash"}}) {
		t.Fatal("Bash allow rule made the mode read-only")
	}
	if readOnlyMode(claude.Mode{AllowedTools: []string{"Bash(git status:*)", "Bash"}}) {
		t.Fatal("Bash rules made the mode read-only")
	}
	if !readOnlyMode(claude.Mode{AllowedTools: []string{"Read", "Grep", "Bash"}}) {
		t.Fatal("a Read/Grep-only list must stay read-only")
	}
	if readOnlyMode(claude.Mode{AllowedTools: []string{"Read", "Edit"}}) {
		t.Fatal("a list with Edit is not read-only")
	}
}

func TestPlanBreadthCountsDistinctFiles(t *testing.T) {
	p := &ChatPlan{Items: []PlanItem{{Text: "Write export.py and server.py"}, {Text: "Then index.html, README.md and export.py again"}}}
	if got := planBreadth(p); got != 4 {
		t.Fatalf("want 4 distinct files, got %d", got)
	}
	if planBreadth(nil) != 0 {
		t.Fatal("no plan, no breadth")
	}
}

func TestMergeReviewsFailsOnAnyAndDedupes(t *testing.T) {
	pass := stageResult{Status: "pass", Text: "ok\nSTATUS: pass"}
	fail := stageResult{Status: "fail", Text: "- FIX: wrong total\nSTATUS: fail"}
	fail2 := stageResult{Status: "fail", Text: "- FIX: wrong total\n- FIX: no empty state\nSTATUS: fail"}
	if r := mergeReviews([]stageResult{pass, pass}); r.Status != "pass" {
		t.Fatal(r.Status)
	}
	r := mergeReviews([]stageResult{pass, fail})
	if r.Status != "fail" || len(reviewFixes(r.Text)) != 1 {
		t.Fatalf("%s %v", r.Status, reviewFixes(r.Text))
	}
	if fx := reviewFixes(mergeReviews([]stageResult{fail, fail2}).Text); len(fx) != 2 {
		t.Fatalf("duplicate FIX not merged: %v", fx)
	}
	if r := mergeReviews([]stageResult{pass, {Status: "error"}}); r.Status == "pass" || r.Status == "fail" {
		t.Fatalf("an unfinished specialist must not pass the review: %s", r.Status)
	}
}

func TestOpenReviewFixes(t *testing.T) {
	p := &ChatPlan{Items: []PlanItem{{Num: "1", Text: "Build", State: "done"}, {Num: "2", Text: "Review fixes (round 1)", State: "todo"},
		{Num: "2.1", Text: "a", Depth: 1, State: "todo"}, {Num: "2.2", Text: "b", Depth: 1, State: "todo"}, {Num: "2.3", Text: "c", Depth: 1, State: "done"}}}
	if n := openReviewFixes(p); n != 2 {
		t.Fatalf("want 2, got %d", n)
	}
}

func TestFixPlanGroupsBySharedFile(t *testing.T) {
	dir := t.TempDir()
	for _, a := range [][]string{{"init", "-q"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	for _, f := range []string{"app/stats.py", "app/server.py", "app/index.html"} {
		_ = os.MkdirAll(filepath.Join(dir, filepath.Dir(f)), 0o755)
		_ = os.WriteFile(filepath.Join(dir, f), []byte("x\n"), 0o644)
	}
	p := &ChatPlan{Items: []PlanItem{
		{Num: "1", Text: "Build", State: "done"},
		{Num: "2", Text: "Review fixes (round 1)", State: "todo"},
		{Num: "2.1", Text: "stats.py divides by zero on an empty month", Depth: 1, State: "todo"},
		{Num: "2.2", Text: "stats.py sums unapproved invoices; server.py returns it", Depth: 1, State: "todo"},
		{Num: "2.3", Text: "index.html has no empty state", Depth: 1, State: "todo"},
		{Num: "2.4", Text: "month is not kept in the URL", Depth: 1, State: "todo"},
	}}
	plan, nums, ok := fixPlanFromItems(dir, p)
	if !ok || len(plan.Tasks) != 2 {
		t.Fatalf("want 2 tasks (stats+server, index), got ok=%v %+v", ok, plan.Tasks)
	}
	if !slices.Contains(nums, "2") || !slices.Contains(nums, "2.4") || len(nums) != 5 {
		t.Fatalf("every open fix and the parent are ticked: %v", nums)
	}
	for _, tk := range plan.Tasks {
		if len(tk.Scope) == 0 || !promptNamesScope(tk) || len([]rune(tk.Prompt)) < minTaskPrompt {
			t.Fatalf("task would be rejected by the harness checks: %+v", tk)
		}
	}
	if sharedScope(plan.Tasks[0].Scope, plan.Tasks[1].Scope) != "" {
		t.Fatal("tasks must not share files")
	}
	// Fixes naming no file of this repo (other repos, servers) cannot clash: one parallel task each.
	if lp, _, ok := fixPlanFromItems(dir, &ChatPlan{Items: []PlanItem{{Num: "2", Text: "Review fixes (round 1)"}, {Num: "2.1", Text: "no file named", Depth: 1, State: "todo"}, {Num: "2.2", Text: "nor here", Depth: 1, State: "todo"}}}); !ok || len(lp.Tasks) != 2 {
		t.Fatalf("fixes naming no resolvable file run as separate tasks: ok=%v %d", ok, len(lp.Tasks))
	}
}

func TestReviewStuckStopsNonConvergingLoop(t *testing.T) {
	r := func(fx ...string) PlanVerdict {
		txt := ""
		for _, f := range fx {
			txt += "FIX: " + f + "\n"
		}
		return PlanVerdict{Status: "fail", Text: txt}
	}
	if reviewStuck([]PlanVerdict{r("a one", "b two")}, []string{"a one", "b two"}) {
		t.Fatal("the first round never stops the loop")
	}
	if reviewStuck([]PlanVerdict{r("alpha fix one", "beta fix two", "gamma fix three"), r("delta new thing")}, []string{"delta new thing"}) {
		t.Fatal("fewer and new fixes: the loop is converging")
	}
	if reviewStuck([]PlanVerdict{r("browser check not done"), r("browser check not done")}, []string{"browser check not done"}) {
		t.Fatal("two identical rounds: every finding must still be fixed, keep going")
	}
	same := []PlanVerdict{r("browser check not done"), r("browser check not done"), r("browser check not done")}
	if !reviewStuck(same, []string{"browser check not done"}) {
		t.Fatal("the same set of fixes three rounds in a row: stop")
	}
	if reviewStuck(same, []string{"browser check not done", "a new gap"}) {
		t.Fatal("a new gap is progress")
	}
	if got := reviewFixes("FIX: нет блокирующих замечаний\nFIX: real gap here"); len(got) != 1 || got[0] != "real gap here" {
		t.Fatalf("a no-problem line is not a fix: %v", got)
	}
	if !planNeedsUI([]PlanItem{{Text: "Дашборд по менеджерам"}}, nil) || planNeedsUI([]PlanItem{{Text: "Refactor the parser"}}, []string{"a.go"}) {
		t.Fatal("UI is decided from the plan words and the changed files")
	}
}

func TestReviewClassesOnlyFixReopens(t *testing.T) {
	rep := "FIX: real defect\nASK: owner must confirm the draft rule\nNOTE: Makefile default"
	if got := reviewFixes(rep); len(got) != 1 || got[0] != "real defect" {
		t.Fatalf("only FIX lines are plan items: %v", got)
	}
	if got := reviewFixes("ASK: owner decision\nNOTE: hygiene"); len(got) != 0 {
		t.Fatalf("ASK/NOTE only: no fixes, no fallback item: %v", got)
	}
	if a := reviewLines(askLineRe, rep); len(a) != 1 {
		t.Fatalf("ask: %v", a)
	}
}

func TestEditableModeNoteOverridesProjectResearchPolicy(t *testing.T) {
	n := modeAuthorityNote("fast", "Fast", false)
	if !strings.Contains(n, "AGENTS.md") || !strings.Contains(n, "explicit command") {
		t.Fatal(n)
	}
}

func TestLightReadsForClaudeSupervisorLead(t *testing.T) {
	md := claude.Mode{Supervisor: true, LightModel: "haiku", HeavyModel: "opus"}
	if !LightReads(md) || !strings.Contains(SystemBlocks(md, "", false), "claude_ask") {
		t.Fatal("a supervisor lead reads through claude_ask")
	}
	md.Supervisor = false
	if LightReads(md) {
		t.Fatal("a non-supervisor mode keeps its own reads")
	}
}
