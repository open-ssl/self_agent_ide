package agent

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-ssl/harness_ade_core/supervisor"

	"selfide/internal/agentcfg"
	"selfide/internal/claude"
	"selfide/internal/store"
)

func TestTaskStatsStopsAnExecutorThatOnlyExplores(t *testing.T) {
	o := &orchestration{}
	s := o.stat("t1", "mid", "m")
	for i := 0; i < execExploreLimit-1; i++ {
		if s.add("read", map[string]any{"filePath": "a"}, true) {
			t.Fatalf("stopped early at %d", i)
		}
	}
	if !s.add("grep", nil, true) || !s.Stalled {
		t.Fatal("the limit must stop the task")
	}
	if s.add("grep", nil, true) {
		t.Fatal("reported twice")
	}
	// A change (or a build) resets the count; read-only tasks have no limit.
	s2 := o.stat("t2", "mid", "m")
	for i := 0; i < 100; i++ {
		name, in := "read", map[string]any{}
		if i%5 == 4 {
			name, in = "shell", map[string]any{"command": "go test ./internal/agent"}
		}
		if s2.add(name, in, true) {
			t.Fatal("progress must reset the count")
		}
	}
	s3 := o.stat("t3", "light", "m")
	for i := 0; i < 100; i++ {
		if s3.add("read", nil, false) {
			t.Fatal("read-only tasks may explore")
		}
	}
	if s2.Edits != 0 || s.Tools["Read"] != execExploreLimit-1 {
		t.Fatalf("counts: %+v %+v", s, s2)
	}
	s.add("edit", map[string]any{"filePath": "a"}, true)
	if s.Edits != 1 {
		t.Fatal("edit not counted")
	}
}

func TestTaskStatsAllowsTenExploratoryStepsBeforeAChange(t *testing.T) {
	o := &orchestration{}
	s := o.stat("t1", "mid", "m")
	for i := 0; i < 10; i++ {
		if s.add("read", map[string]any{"filePath": "a"}, true) {
			t.Fatalf("stopped early at %d", i)
		}
	}
	if s.add("shell", map[string]any{"command": "go test ./internal/agent"}, true) {
		t.Fatal("a build/test step must not stop the task")
	}
	if s.Stalled || s.idle != 0 {
		t.Fatalf("a build/test step must reset the idle count: %+v", s)
	}
}

func TestDirectSimpleOnlyForSmallRequestsInSupervisorModes(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	sup := claude.Mode{ID: "code", Supervisor: true}
	for text, want := range map[string]bool{
		"rename variable foo to bar in utils.go":          true,
		"add a unit test for the parser":                  true, // one indivisible change: the lead does it
		"migrate the storage layer and fix the data race": true,
		"migrate the storage layer, also fix the race":    false, // several parts: a plan may run them in parallel
		"1. migrate storage\n2. fix the race":             false,
	} {
		if got := m.directSimple(sup, text, 0); got != want {
			t.Errorf("%q → %v, want %v", text, got, want)
		}
	}
	if m.directSimple(claude.Mode{ID: "auto"}, "rename foo to bar", 0) {
		t.Error("only supervisor modes go direct: others have no plan to skip")
	}
	_ = m.settings.Set(map[string]any{"routing": map[string]any{"directSimple": false}})
	if m.directSimple(sup, "rename foo to bar", 0) {
		t.Error("the setting must switch it off")
	}
}

// A small request in a supervisor mode runs as one ordinary turn: the lead keeps its edit tools and
// no plan is expected; a big one stays orchestrated.
func TestSupervisorTurnGoesDirectForSmallRequest(t *testing.T) {
	f := &fakeProvider{reply: func(n int, o claude.TurnOptions) []claude.Event {
		return []claude.Event{{Kind: "text", ID: "t" + itoa(n), Text: "done"}}
	}}
	m := newTestManager(t, f)
	_ = m.settings.Set(map[string]any{"routing": map[string]any{"directSimple": true}})
	_ = store.WriteJSON(store.AppDir()+"/modes.json", []map[string]any{
		{"id": "sup", "label": "Sup", "routing": "auto", "supervisor": true, "permissionMode": "acceptEdits", "heavyModel": "opus", "midModel": "sonnet"},
	})
	c := m.NewChat("/tmp/direct")
	_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/direct", Text: "rename variable foo to bar in utils.go", ModeID: "sup"})
	waitIdle(t, m, c)
	turns := f.all()
	if len(turns) != 1 || turns[0].Mode.Supervisor || strings.Contains(turns[0].Prompt, "delegate to them") {
		t.Fatalf("a simple request must run as a plain turn: %+v", turns)
	}
	if !strings.Contains(turns[0].Prompt, "Direct implementation turn: implement the requested change yourself now.") || !strings.Contains(turns[0].Prompt, "Do not return a JSON/task delegation plan") || !strings.Contains(turns[0].Prompt, "Do not claim completion until the requested work is done and checked.") {
		t.Fatalf("a direct turn must tell the lead to implement the change itself: %q", turns[0].Prompt)
	}
	if g := turns[0].ModeGuard; g != nil {
		for _, d := range g.Deny {
			if d == "Edit" || d == "Write" {
				t.Fatalf("the lead of a direct turn must keep its tools, denied: %v", g.Deny)
			}
		}
	}
}

func TestExecutorIsTrimmedWhenItKeepsVerifyingAfterItsEdits(t *testing.T) {
	o := &orchestration{}
	s := o.stat("t1", "mid", "m")
	s.add("read", nil, true)
	s.add("edit", map[string]any{"filePath": "a.ts"}, true)
	for i := 0; i < execVerifyLimit; i++ {
		if s.add("shell", map[string]any{"command": "make typecheck"}, true) {
			t.Fatalf("stopped early at %d", i)
		}
	}
	if !s.add("shell", map[string]any{"command": "make test"}, true) || !s.Trimmed || s.Stalled {
		t.Fatal("verifying past the budget must stop the task as trimmed")
	}
	// Another edit (fixing what the check found) restarts the budget; text is not a step to verify.
	s2 := o.stat("t2", "mid", "m")
	s2.add("edit", nil, true)
	for i := 0; i < 5; i++ {
		s2.add("shell", map[string]any{"command": "make typecheck"}, true)
		s2.add("", nil, true)
	}
	s2.add("edit", nil, true)
	for i := 0; i < execVerifyLimit; i++ {
		if s2.add("shell", map[string]any{"command": "make typecheck"}, true) {
			t.Fatal("an edit must restart the verification budget")
		}
	}
}

func TestExecutorRulesKeepVerificationSmall(t *testing.T) {
	for _, want := range []string{"single fastest relevant check", "Never run the full test suite", "git diff"} {
		if !strings.Contains(agentcfg.ExecutorPrompt, want) {
			t.Errorf("executor rules lack %q", want)
		}
	}
	if !strings.Contains((&orchestration{}).note(), "ONE fast, scoped check") {
		t.Error("the lead must ask for one scoped check")
	}
}

func TestLeadIsToldToPlanParallelTasks(t *testing.T) {
	n := (&orchestration{}).note()
	for _, want := range []string{"exactly as many as make the job finish soonest", "non-empty \"scope\"", "readOnly", "write the exact contract into EVERY task", "None:", "One:", "never pad a plan"} {
		if !strings.Contains(n, want) {
			t.Errorf("the lead's instructions lack %q", want)
		}
	}
}

func TestOrchParallelFromSettings(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	if m.orchParallel() != 4 {
		t.Fatalf("default %d", m.orchParallel())
	}
	for in, want := range map[float64]int{1: 1, 6: 6, 0: 1, 50: 8} {
		_ = m.settings.Set(map[string]any{"supervisor": map[string]any{"parallel": in}})
		if got := m.orchParallel(); got != want {
			t.Errorf("parallel %v → %d, want %d", in, got, want)
		}
	}
}

// What the parallel plan relies on: disjoint scopes run together, an empty or overlapping scope
// waits, dependsOn orders, and the executor sees at most Parallel tasks at once.
func TestDispatchRunsDisjointTasksTogether(t *testing.T) {
	var mu sync.Mutex
	cur, peak := 0, 0
	exec := func(_ context.Context, _ supervisor.Task) (supervisor.Outcome, error) {
		mu.Lock()
		cur++
		peak = max(peak, cur)
		mu.Unlock()
		time.Sleep(60 * time.Millisecond)
		mu.Lock()
		cur--
		mu.Unlock()
		return supervisor.Outcome{}, nil
	}
	run := func(tasks []supervisor.Task, par int) (int, time.Duration) {
		peak = 0
		t0 := time.Now()
		supervisor.Dispatch(context.Background(), supervisor.Plan{Tasks: tasks}, exec, supervisor.Options{Parallel: par})
		return peak, time.Since(t0)
	}
	disjoint := []supervisor.Task{
		{ID: "a", Scope: []string{"internal/a"}}, {ID: "b", Scope: []string{"internal/b"}},
		{ID: "c", Scope: []string{"src/c"}}, {ID: "d", Scope: []string{"src/d"}}, {ID: "e", Scope: []string{"docs"}},
	}
	if p, d := run(disjoint, 4); p != 4 || d > 200*time.Millisecond {
		t.Errorf("disjoint tasks: peak %d in %v, want 4 at once", p, d)
	}
	if p, _ := run(disjoint, 2); p != 2 {
		t.Errorf("the limit must hold: peak %d", p)
	}
	noScope := []supervisor.Task{{ID: "a"}, {ID: "b", Scope: []string{"x"}}}
	if p, _ := run(noScope, 4); p != 1 {
		t.Errorf("a task without a scope must run alone, peak %d", p)
	}
	if p, _ := run([]supervisor.Task{{ID: "a", ReadOnly: true}, {ID: "b", ReadOnly: true}, {ID: "c", Scope: []string{"x"}}}, 4); p != 3 {
		t.Errorf("read-only tasks run beside edits, peak %d", p)
	}
	if p, _ := run([]supervisor.Task{{ID: "a", Scope: []string{"x"}}, {ID: "b", Scope: []string{"y"}, DependsOn: []string{"a"}}}, 4); p != 1 {
		t.Errorf("dependsOn must order, peak %d", p)
	}
}

func TestJunkShellStepsStopAnExecutor(t *testing.T) {
	o := &orchestration{}
	s := o.stat("t1", "light", "m")
	if s.add("shell", map[string]any{"command": "git status --porcelain && git log --oneline -12"}, true) || s.junk != 0 {
		t.Fatal("git status/log are not junk")
	}
	for i, cmd := range []string{"make test", "go test ./...", "pnpm install"} {
		if s.add("shell", map[string]any{"command": cmd}, true) {
			t.Fatalf("junk step %d (%s) is tolerated", i+1, cmd)
		}
	}
	if !s.add("shell", map[string]any{"command": "ls -la ~/.self_ide"}, true) || !s.Junk {
		t.Fatal("the fourth junk step must stop the task")
	}
}

func TestCheckPlanRejectsUnclearTasks(t *testing.T) {
	o := &orchestration{Tiers: supervisor.Tiers{Mid: "m", CanEdit: true}}
	bad := []supervisor.Plan{
		{},
		{Tasks: []supervisor.Task{{ID: "t1", Prompt: "fix it"}}},                                                   // edit without scope
		{Tasks: []supervisor.Task{{ID: "t1", Prompt: "investigate why x fails and fix", Scope: []string{"a.go"}}}}, // asks to explore
		{Tasks: []supervisor.Task{{ID: "t1", Prompt: "list the callers of foo", ReadOnly: true}}},                  // lone lookup
	}
	for i, p := range bad {
		if checkPlan(p, o) == "" {
			t.Errorf("plan %d must be rejected", i)
		}
	}
	long := " in the function Foo replace the call X(a) with Y(a, ctx) and update both callers in the same file so that the package still builds"
	bad = []supervisor.Plan{
		{Tasks: []supervisor.Task{{ID: "t1", Prompt: "in a.go replace X with Y", Scope: []string{"a.go"}, Acceptance: "go build"}}},        // prompt too short
		{Tasks: []supervisor.Task{{ID: "t1", Prompt: "a.go" + long, Scope: []string{"a.go"}}}},                                             // no acceptance
		{Tasks: []supervisor.Task{{ID: "t1", Prompt: "a.go" + long, Scope: []string{"."}, Acceptance: "go build"}}},                        // whole project
		{Tasks: []supervisor.Task{{ID: "t1", Prompt: "b.go" + long, Scope: []string{"a.go"}, Acceptance: "go build"}}},                     // prompt names no scope file
		{Tasks: []supervisor.Task{{ID: "t1", Prompt: "a.go" + long, Scope: []string{"a.go"}, Acceptance: "x", DependsOn: []string{"zz"}}}}, // unknown dependency
		{Tasks: []supervisor.Task{
			{ID: "t1", Prompt: "pkg/a.go" + long, Scope: []string{"pkg/a.go"}, Acceptance: "go build"},
			{ID: "t2", Prompt: "pkg/a.go" + long, Scope: []string{"pkg"}, Acceptance: "go build"},
		}}, // overlapping scopes without dependsOn
	}
	for i, p := range bad {
		if checkPlan(p, o) == "" {
			t.Errorf("strict plan %d must be rejected", i)
		}
	}
	ok := supervisor.Plan{Tasks: []supervisor.Task{
		{ID: "t1", Prompt: "pkg/a.go" + long, Scope: []string{"pkg/a.go"}, Acceptance: "go build ./pkg"},
		{ID: "t2", Prompt: "pkg/b.go" + long, Scope: []string{"pkg/b.go"}, Acceptance: "go build ./pkg"},
		{ID: "t3", Prompt: "pkg/a.go" + long, Scope: []string{"pkg/a.go"}, Acceptance: "go build ./pkg", DependsOn: []string{"t1"}},
	}}
	if why := checkPlan(ok, o); why != "" {
		t.Errorf("clear plan rejected: %s", why)
	}
}
