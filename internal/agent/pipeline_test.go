package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-ssl/harness_ade_core/supervisor"

	"selfide/internal/agentcfg"
	"selfide/internal/claude"
	"selfide/internal/gitx"
	"selfide/internal/store"
)

// fakeStages replaces the check runs: the verdict per stage, and the stages that ran.
func fakeStages(t *testing.T, verdict map[string]string) *[]string {
	var mu sync.Mutex
	var ran []string
	old := runStageFunc
	runStageFunc = func(_ context.Context, _, stage string, a agentcfg.Agent, _ claude.Mode, input string) stageResult {
		mu.Lock()
		ran = append(ran, stage+":"+a.ID)
		mu.Unlock()
		return stageResult{Stage: stage, Agent: a.ID, Model: "fake", Status: stageStatus(verdict[stage]), Text: verdict[stage], Duration: time.Millisecond}
	}
	t.Cleanup(func() { runStageFunc = old })
	return &ran
}

// fakeStageInputs records the input each stage check receives, by stage.
func fakeStageInputs(t *testing.T, verdict map[string]string) (stages *[]string, inputs *map[string]string) {
	t.Helper()
	var mu sync.Mutex
	var ran []string
	seen := map[string]string{}
	old := runStageFunc
	runStageFunc = func(_ context.Context, _, stage string, a agentcfg.Agent, _ claude.Mode, input string) stageResult {
		mu.Lock()
		ran = append(ran, stage+":"+a.ID)
		seen[stage] = input
		mu.Unlock()
		return stageResult{Stage: stage, Agent: a.ID, Model: "fake", Status: stageStatus(verdict[stage]), Text: verdict[stage], Duration: time.Millisecond}
	}
	t.Cleanup(func() { runStageFunc = old })
	return &ran, &seen
}

// A custom mode assembled only from config: pre_check → execution → post_check, no mode-specific code.
func customPipelineMode(t *testing.T, onFail string) {
	t.Helper()
	_ = store.WriteJSON(store.AppDir()+"/modes.json", []map[string]any{{
		"id": "review-fix", "label": "Review & fix", "routing": "off", "supervisor": false, "permissionMode": "acceptEdits", "heavyModel": "opus",
		"pipeline": map[string]any{
			"pre_check":  map[string]any{"enabled": true, "agent": "analyst", "on_fail": "block"},
			"execution":  map[string]any{"agent": "bug"},
			"post_check": map[string]any{"enabled": true, "on_fail": onFail},
		},
	}})
}

func TestPipelineRunsStagesInOrder(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	customPipelineMode(t, "report")
	ran := fakeStages(t, map[string]string{"pre_check": "The test name differs.\nSTATUS: adjust"})
	c := m.NewChat("/tmp/pipe")
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/pipe", Text: "fix the failing parser test", ModeID: "review-fix"}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	time.Sleep(200 * time.Millisecond)
	waitIdle(t, m, c)
	turns := f.all()
	if len(turns) != 1 {
		t.Fatalf("one execution turn: %d", len(turns))
	}
	if !strings.Contains(turns[0].Prompt, "Pre-check by analyst") || !strings.Contains(turns[0].Prompt, "The test name differs.") || strings.Contains(turns[0].Prompt, "STATUS:") {
		t.Fatalf("the pre_check corrections reach the lead: %q", turns[0].Prompt)
	}
	if !strings.Contains(turns[0].Prompt, "Bug mode") {
		t.Fatal("execution.agent picks the lead (bug) for a custom mode")
	}
	if got := strings.Join(*ran, ","); got != "pre_check:analyst" {
		t.Fatalf("stages: %s", got)
	}
	users := 0
	for _, it := range c.Items {
		if it.Kind == "user" {
			users++
		}
	}
	if users != 1 || c.Status != "idle" {
		t.Fatalf("the message is shown once and the chat ends idle: users=%d status=%s", users, c.Status)
	}
}

// A message with only an attached image (no text) still runs the pre_check, and the analyst sees
// that an image is attached with its path and name.
func TestPipelinePreCheckRunsForPhotoOnlyMessage(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	customPipelineMode(t, "report")
	ran, inputs := fakeStageInputs(t, map[string]string{"pre_check": "STATUS: ok"})
	c := m.NewChat("/tmp/pipe-photo")
	att := Attachment{Path: "/tmp/pipe-photo/shot.png", Name: "shot.png", Kind: "image"}
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/pipe-photo", ModeID: "review-fix", Attachments: []Attachment{att}}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	time.Sleep(200 * time.Millisecond)
	waitIdle(t, m, c)
	if len(*ran) == 0 || (*ran)[0] != "pre_check:analyst" {
		t.Fatalf("a photo-only message must run the pre_check: %v", *ran)
	}
	in := (*inputs)["pre_check"]
	if !strings.Contains(in, "Image attached") || !strings.Contains(in, att.Path) || !strings.Contains(in, att.Name) {
		t.Fatalf("the analyst must see the image note with its path and name: %q", in)
	}
}

func TestPipelinePreCheckBlocks(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	customPipelineMode(t, "report")
	ran := fakeStages(t, map[string]string{"pre_check": "The function does not exist.\nSTATUS: block"})
	c := m.NewChat("/tmp/pipe-block")
	_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/pipe-block", Text: "rename the function frobnicate", ModeID: "review-fix"})
	waitIdle(t, m, c)
	time.Sleep(100 * time.Millisecond)
	if len(f.all()) != 0 || len(*ran) != 1 || c.Status != "idle" {
		t.Fatalf("a blocked request runs no execution: turns=%d stages=%v status=%s", len(f.all()), *ran, c.Status)
	}
}

func TestPreCheckInputIncludesHistory(t *testing.T) {
	items := []*Item{
		{Kind: "user", Text: "review the plan"},
		{Kind: "assistant", Text: "Plan:\n1. alpha\n2. beta\n3. gamma"},
		{Kind: "tool", Name: "Read", Text: "TOOL OUTPUT MUST NOT APPEAR"},
		{Kind: "system", Text: "SYSTEM NOTE MUST NOT APPEAR"},
		{Kind: "user", Text: "apply items 2-4"},
	}
	history := preCheckHistory(items)
	if !strings.Contains(history, "1. alpha") || !strings.Contains(history, "Assistant: Plan:") {
		t.Fatalf("prior assistant answer is missing from the history: %q", history)
	}
	if strings.Contains(history, "apply items 2-4") {
		t.Fatalf("the current request leaked into the history: %q", history)
	}
	input := preCheckInput("", "apply items 2-4", "", history, 0)
	if strings.Contains(input, "TOOL OUTPUT") || strings.Contains(input, "SYSTEM NOTE") {
		t.Fatalf("tool/system items reached the pre-check input: %q", input)
	}
	if !strings.Contains(input, "1. alpha") {
		t.Fatalf("numbered items reach the pre-check input: %q", input)
	}

	reqBlock := "<request>\napply items 2-4\n</request>"
	if strings.Count(input, "apply items 2-4") != 1 || !strings.HasSuffix(input, reqBlock) {
		t.Fatalf("the current request must appear once, as the request: %q", input)
	}

	// An earlier user message with only an attachment keeps its attachment in the history.
	history = preCheckHistory([]*Item{
		{Kind: "user", Attachments: []Attachment{{Path: "/tmp/pipe/old.png", Name: "old.png", Kind: "image"}}},
		{Kind: "user", Text: "apply items 2-4"},
	})
	if !strings.Contains(history, "Image attached") || !strings.Contains(history, "/tmp/pipe/old.png") || !strings.Contains(history, "old.png") {
		t.Fatalf("historical attachment is missing from the history: %q", history)
	}

	// A short limit trims the oldest history first; the newest part and the whole request stay.
	history = "User: earlier\n\nAssistant: Plan:\n1. alpha\n2. beta\n3. LATEST"
	max := len([]rune(reqBlock)) + len([]rune("<history>\n\n</history>\n")) + len("3. LATEST")
	clipped := preCheckInput("", "apply items 2-4", "", history, max)
	if len([]rune(clipped)) > max {
		t.Fatalf("pre-check input exceeds the limit: %d > %d", len([]rune(clipped)), max)
	}
	if !strings.Contains(clipped, "3. LATEST") || strings.Contains(clipped, "1. alpha") {
		t.Fatalf("the newest history is kept and the oldest cut: %q", clipped)
	}
	if !strings.HasSuffix(clipped, reqBlock) || strings.Count(clipped, "apply items 2-4") != 1 {
		t.Fatalf("the request stays whole at the end: %q", clipped)
	}
}

func TestStageHelpers(t *testing.T) {
	if stageStatus("a\nSTATUS: adjust\nmore\nstatus: Block") != "block" || stageStatus("nothing") != "" {
		t.Fatal("the last STATUS line wins")
	}
	if r := clipInput(strings.Repeat("ж", 20), 5); !strings.HasPrefix(r, "жжжжж\n[input cut") {
		t.Fatal(r)
	}
	if checkModel(agentcfg.Agent{}, claude.Mode{MidModel: "sonnet"}) != "sonnet" || checkModel(agentcfg.Agent{Model: "haiku"}, claude.Mode{}) != "haiku" {
		t.Fatal("check model: the agent's, else a lower tier")
	}
}

func TestParallelOnlyWherePipelineAllows(t *testing.T) {
	m := &Manager{}
	plan := planOf(3)
	o := &orchestration{}
	if m.orchParallelFor(o, plan) != 1 {
		t.Fatal("no pipeline: one task at a time")
	}
	o.exec = agentcfg.Execution{Parallel: true, MaxParallel: 2}
	if m.orchParallelFor(o, plan) != 2 {
		t.Fatal("parallel bounded by max_parallel")
	}
}

func planOf(n int) supervisor.Plan {
	var p supervisor.Plan
	for i := 0; i < n; i++ {
		p.Tasks = append(p.Tasks, supervisor.Task{ID: "t" + itoa(i), Prompt: "x"})
	}
	return p
}

// Live run: the post_check saw the user's earlier uncommitted edits as part of this request and the
// fix turn reverted them. The diff is now taken against a snapshot made when the request began.
func TestRequestDiffExcludesEarlierWork(t *testing.T) {
	root := t.TempDir()
	run := func(args ...string) {
		if out, err := gitx.Run(root, 10*time.Second, args...); err != nil {
			t.Fatal(args, err, out)
		}
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q")
	write("a.txt", "a\n")
	write("b.txt", "b\n")
	run("add", ".")
	run("-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "init")
	write("a.txt", "a earlier uncommitted\n") // the user's work before the request
	write("old.txt", "untracked before\n")
	base := takeSnapshot(root)
	write("b.txt", "b changed by the request\n")
	write("new.txt", "created by the request\n")
	d := requestDiff(root, base)
	if strings.Contains(d, "a.txt") || strings.Contains(d, "old.txt") {
		t.Fatalf("earlier work leaked into the request diff:\n%s", d)
	}
	if !strings.Contains(d, "b.txt") || !strings.Contains(d, "New files: new.txt") {
		t.Fatalf("the request's changes are missing:\n%s", d)
	}
	if git := filepath.Join(root, ".git"); !strings.Contains(requestDiff(root, nil), "a.txt") || git == "" {
		t.Fatal("no snapshot: the whole tree")
	}
	if out, _ := gitx.Run(root, 5*time.Second, "stash", "list"); strings.TrimSpace(out) != "" {
		t.Fatal("the snapshot must not touch the stash list")
	}
}

func TestVerdictCacheKeepsOnlyDefinitiveVerdicts(t *testing.T) {
	c := &verdictCache{m: map[string]stageResult{}}
	for _, st := range []string{"none", "error", "skipped"} {
		c.put("k"+st, stageResult{Status: st})
		if _, ok := c.get("k" + st); ok {
			t.Errorf("%s must not be cached", st)
		}
	}
	c.put("a", stageResult{Status: "adjust", Text: "x"})
	if r, ok := c.get("a"); !ok || r.Text != "x" {
		t.Fatal("an adjust verdict must be cached")
	}
	for i := 0; i < stageCacheMax+5; i++ {
		c.put(fmt.Sprint("n", i), stageResult{Status: "pass"})
	}
	if len(c.m) > stageCacheMax {
		t.Fatalf("cache grew to %d", len(c.m))
	}
	if stageCacheKey("pre_check", "a", "m", "p1") == stageCacheKey("pre_check", "a", "m", "p2") {
		t.Fatal("different prompts must have different keys")
	}
}
