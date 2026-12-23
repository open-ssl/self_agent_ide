package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"selfide/internal/agentcfg"
	"selfide/internal/claude"
	"selfide/internal/workspaces"
)

func TestPlanArtifacts(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs/spec.md"), []byte("# spec"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := "# Plan\n1. Build it\n\n## Artifacts\n- docs/spec.md\n- docs/missing.md\n- https://www.figma.com/design/abc/App?node-id=1-2.\n"
	urls, files := planArtifacts(root, src)
	if len(urls) != 1 || urls[0] != "https://www.figma.com/design/abc/App?node-id=1-2" {
		t.Fatalf("urls = %v", urls)
	}
	if len(files) != 2 || !strings.Contains(files[0], filepath.Join(root, "docs/spec.md")) || !strings.HasSuffix(files[1], "(not found)") {
		t.Fatalf("files = %v", files)
	}
}

func TestArtifactsSectionIsNotWork(t *testing.T) {
	_, items := parsePlanSource("# Plan\n\n## Steps\n1. Do A\n2. Do B\n\n## Artifacts\n- docs/spec.md\n")
	if len(items) != 2 {
		t.Fatalf("items = %+v", items)
	}
}

func TestPlanCheckInputDiffSincePlanBase(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q")
	git("config", "user.email", "t@t")
	git("config", "user.name", "t")
	_ = os.WriteFile(filepath.Join(root, "a.txt"), []byte("one\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "init")
	_ = os.WriteFile(filepath.Join(root, "a.txt"), []byte("before plan\n"), 0o644)
	base := planBaseOf(root)
	_ = os.WriteFile(filepath.Join(root, "a.txt"), []byte("by plan\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "new.go"), []byte("package x\n"), 0o644)

	in := planCheckInput(root, "T", "# T\n1. Change a", []PlanItem{{Num: "1", Text: "Change a", State: "done"}}, base, nil, nil)
	for _, want := range []string{"<plan title=\"T\">", "- [x] 1. Change a", "+by plan", "New files: new.go", "<artifacts>\n</artifacts>"} {
		if !strings.Contains(in, want) {
			t.Fatalf("input lacks %q:\n%s", want, in)
		}
	}
	if strings.Contains(in, "+before plan") {
		t.Fatalf("work from before the plan leaked into the diff:\n%s", in)
	}
}

func TestReviewFixes(t *testing.T) {
	got := reviewFixes("Items:\nFIX: add the empty state from the spec\n- **FIX:** validate the email field\nArtifacts: docs/spec.md met")
	if len(got) != 2 || got[0] != "add the empty state from the spec" || got[1] != "validate the email field" {
		t.Fatalf("fixes = %q", got)
	}
	if got := reviewFixes("the login screen is missing"); len(got) != 1 || got[0] != "the login screen is missing" {
		t.Fatalf("fallback = %q", got)
	}
}

func TestAddReviewItemsReopensPlan(t *testing.T) {
	p := &ChatPlan{Path: filepath.Join(t.TempDir(), "p.md"), Title: "T", Status: "done", Items: []PlanItem{
		{Num: "1", Text: "A", State: "done"}, {Num: "2", Text: "B", State: "done"}, {Num: "2.1", Text: "B1", Depth: 1, State: "done"}}}
	if err := p.write("# T\n1. A\n2. B\n"); err != nil {
		t.Fatal(err)
	}
	if err := p.addReviewItems(1, []string{"fix x", "fix y"}); err != nil {
		t.Fatal(err)
	}
	if p.Status != "active" || p.complete() {
		t.Fatalf("plan not reopened: %+v", p)
	}
	if _, err := p.sync(); err != nil {
		t.Fatal(err)
	}
	if n := p.next(); n == nil || n.Num != "3.1" || n.Text != "fix x" {
		t.Fatalf("next = %+v (items %+v)", n, p.Items)
	}
	if !strings.Contains(p.fullSource(), "1. A") {
		t.Fatal("full plan lost")
	}
}

// The review loop: auto completes the plan, the reviewer finds a gap, the gap becomes an item,
// auto fixes it, the next review passes; only then the feature is done.
func TestPlanReviewReopensPlanUntilPass(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "plan.md"), []byte("# Feature\n\n## Steps\n1. Build A\n2. Build B\n"), 0o644)
	order := [][]string{{"1", "2"}, {"3.1", "3"}}
	f.reply = func(n int, o claude.TurnOptions) []claude.Event {
		if n < len(order) {
			tick(o, order[n]...)
		}
		return []claude.Event{{Kind: "text", ID: "t" + itoa(n), Text: "worked"}}
	}
	var mu sync.Mutex
	var inputs []string
	runStageFunc = func(_ context.Context, _, stage string, a agentcfg.Agent, _ claude.Mode, input string) stageResult {
		mu.Lock()
		defer mu.Unlock()
		inputs = append(inputs, input)
		if len(inputs) == 1 {
			return stageResult{Stage: stage, Agent: a.ID, Status: "fail", Text: "FIX: B ignores the empty state from the spec\nSTATUS: fail"}
		}
		return stageResult{Stage: stage, Agent: a.ID, Status: "pass", Text: "STATUS: pass"}
	}
	c := m.NewChat(root)
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "use plan.md as the primary plan", ModeID: "deep"}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetPlanAuto(c.ID, true); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		waitIdle(t, m, c)
		m.mu.Lock()
		reviews := len(c.Plan.Reviews)
		m.mu.Unlock()
		if reviews >= 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	turns := f.all()
	if len(turns) != 2 || !strings.Contains(turns[1].Prompt, "B ignores the empty state") {
		t.Fatalf("auto must go on with the review's fix: %d turns", len(turns))
	}
	// each review runs two specialists in parallel: round 1 = inputs 0-1, round 2 = inputs 2-3
	if len(inputs) != 4 || !strings.Contains(inputs[2], "<review_history>") || !strings.Contains(inputs[3], "3.1. B ignores the empty state") ||
		!strings.Contains(inputs[2], "INCREMENTAL") {
		t.Fatalf("second review sees the history and the fix item: %d", len(inputs))
	}
	p := c.Plan
	if p.Status != "done" || p.Auto || len(p.Reviews) != 2 || p.Verify.Status != "pass" || c.Status != "idle" {
		t.Fatalf("plan = %+v status=%s", p, c.Status)
	}
}

// The plan card's file (edited or replaced by the user) is the plan, even with spaces in its path
// and an ExitPlanMode plan in the chat.
func TestSetPlanFromExactFile(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	root := filepath.Join(t.TempDir(), "my project")
	file := filepath.Join(root, ".self_ide", "plans", "plan-x.md")
	_ = os.MkdirAll(filepath.Dir(file), 0o755)
	_ = os.WriteFile(file, []byte("# Mine\n\n## Steps\n1. My own step\n"), 0o644)
	c := m.NewChat(root)
	m.mu.Lock()
	c.Items = append(c.Items, &Item{Kind: "tool", Name: "ExitPlanMode", Input: map[string]any{"plan": "# Agent\n1. Agent step\n"}})
	m.mu.Unlock()
	p, err := m.SetPlan(c.ID, root, file)
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "Mine" || len(p.Items) != 1 || p.Items[0].Text != "My own step" || p.Source != file {
		t.Fatalf("plan = %+v", p)
	}
}

// An armed rocket survives a stop: the agent waits for the user, the user answers, and auto goes
// on with the plan instead of leaving the chat in plain mode.
func TestArmedAutoResumesOnUserReply(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "plan.md"), []byte("# F\n\n## Steps\n1. Build A\n2. Build B\n"), 0o644)
	f.reply = func(n int, o claude.TurnOptions) []claude.Event {
		switch n {
		case 0:
			return []claude.Event{{Kind: "text", ID: "t0", Text: "Не могу продолжить: нужно от вас имя базы."}}
		case 1:
			tick(o, "1")
		case 2:
			tick(o, "2")
		}
		return []claude.Event{{Kind: "text", ID: "t" + itoa(n), Text: "worked"}}
	}
	c := m.NewChat(root)
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "use plan.md as the primary plan", ModeID: "deep"}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetPlanAuto(c.ID, true); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	m.mu.Lock()
	paused := !c.Plan.Auto && c.Plan.Armed && len(f.all()) == 1
	m.mu.Unlock()
	if !paused {
		t.Fatalf("auto must pause, staying armed: %+v turns=%d", c.Plan, len(f.all()))
	}
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "база проекта", ModeID: "deep"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		waitIdle(t, m, c)
		m.mu.Lock()
		done := c.Plan.Status == "done" && len(c.Plan.Reviews) > 0
		m.mu.Unlock()
		if done {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if n := len(f.all()); n != 3 || c.Plan.Status != "done" {
		t.Fatalf("the reply resumes auto to the end: turns=%d plan=%+v", n, c.Plan)
	}
	if c.Plan.Armed {
		t.Fatal("a passed review ends the dialog's rocket")
	}
}

// A message sent in Fast mode while the rocket is armed but paused is an aside, not an answer to
// the plan's blocker: it must not resume auto, even though any other mode does (above).
func TestArmedDoesNotResumeOnFastAside(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "plan.md"), []byte("# F\n\n## Steps\n1. Build A\n2. Build B\n"), 0o644)
	f.reply = func(n int, o claude.TurnOptions) []claude.Event {
		if n == 0 {
			return []claude.Event{{Kind: "text", ID: "t0", Text: "Не могу продолжить: нужно от вас имя базы."}}
		}
		return []claude.Event{{Kind: "text", ID: "t" + itoa(n), Text: "a fast aside answer"}}
	}
	c := m.NewChat(root)
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "use plan.md as the primary plan", ModeID: "deep"}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetPlanAuto(c.ID, true); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	m.mu.Lock()
	paused := !c.Plan.Auto && c.Plan.Armed && len(f.all()) == 1
	m.mu.Unlock()
	if !paused {
		t.Fatalf("auto must pause, staying armed: %+v turns=%d", c.Plan, len(f.all()))
	}
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "what time zone is the server in?", ModeID: "fast"}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	m.mu.Lock()
	defer m.mu.Unlock()
	if n := len(f.all()); n != 2 {
		t.Fatalf("a Fast aside must not chain further plan turns: turns=%d", n)
	}
	if c.Plan.Auto || !c.Plan.Armed {
		t.Fatalf("the plan stays paused (still armed) after a Fast aside: %+v", c.Plan)
	}
}

// While the review runs the plan says so and shows the reviewer's current step; after it the
// state is cleared and the verdict with its summary stays.
func TestPlanReviewShowsProgress(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "plan.md"), []byte("# F\n\n## Steps\n1. Build A\n"), 0o644)
	f.reply = func(n int, o claude.TurnOptions) []claude.Event {
		tick(o, "1")
		return []claude.Event{{Kind: "text", ID: "t" + itoa(n), Text: "done"}}
	}
	c := m.NewChat(root)
	var seenReviewing bool
	var seenStep string
	runStageFunc = func(ctx context.Context, _, stage string, a agentcfg.Agent, _ claude.Mode, _ string) stageResult {
		stageProgress(ctx)(workspaces.Step{Tool: "Read", Input: map[string]any{"file_path": "docs/spec.md"}})
		m.mu.Lock()
		seenReviewing, seenStep = c.Plan.Reviewing, c.Plan.ReviewStep
		m.mu.Unlock()
		return stageResult{Stage: stage, Agent: a.ID, Status: "pass", Text: "Artifacts: docs/spec.md met\nSTATUS: pass"}
	}
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "use plan.md as the primary plan", ModeID: "deep"}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetPlanAuto(c.ID, true); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		waitIdle(t, m, c)
		m.mu.Lock()
		done := len(c.Plan.Reviews) > 0
		m.mu.Unlock()
		if done {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !seenReviewing || seenStep != "Read: docs/spec.md" {
		t.Fatalf("during the review: reviewing=%v step=%q", seenReviewing, seenStep)
	}
	if c.Plan.Reviewing || c.Plan.ReviewStep != "" || c.Plan.Verify == nil || !strings.Contains(c.Plan.Verify.Text, "docs/spec.md met") {
		t.Fatalf("after the review: %+v", c.Plan)
	}
}
