package agent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"selfide/internal/gitx"
	"selfide/internal/small"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"selfide/internal/claude"
	"selfide/internal/store"
)

const samplePlan = `# Editor dev plan

## 1. Draft sync
- One draft per chat
  - Store in the app state
- Clear on send

## 2. Rocket
1. Button next to the brain
2. Auto continue

## Risks
- The model forgets to tick items

## Verification
- typecheck
`

func TestParsePlanSource(t *testing.T) {
	title, items := parsePlanSource(samplePlan)
	var got []string
	for _, it := range items {
		got = append(got, it.Num+" "+it.Text)
	}
	want := []string{"1 Draft sync", "1.1 One draft per chat", "1.1.1 Store in the app state", "1.2 Clear on send", "2 Rocket", "2.1 Button next to the brain", "2.2 Auto continue"}
	if title != "Editor dev plan" || strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("%q\n%v", title, got)
	}
}

func TestPlanTrigger(t *testing.T) {
	for _, s := range []string{"используй план как основной", "Используй этот план как основной", "сделай docs/plan.md основным планом", "use the plan as primary", "main plan: docs/a.md", "основной план — docs/x.md"} {
		if !isPlanTrigger(s) {
			t.Errorf("should trigger: %q", s)
		}
	}
	for _, s := range []string{"составь план", "what is the plan?", "используй основной цвет"} {
		if isPlanTrigger(s) {
			t.Errorf("should not trigger: %q", s)
		}
	}
}

var progressFile = regexp.MustCompile(`progress file is (\S+?\.md)`)

// tick marks items [x] in the plan file named in the system prompt, like the agent would.
func tick(o claude.TurnOptions, nums ...string) {
	m := progressFile.FindStringSubmatch(o.ExtraSystem)
	if m == nil {
		return
	}
	b, _ := os.ReadFile(m[1])
	s := string(b)
	for _, n := range nums {
		s = strings.Replace(s, "[ ] "+n+". ", "[x] "+n+". ", 1)
	}
	_ = os.WriteFile(m[1], []byte(s), 0o644)
}

func TestPlanTriggerAndAutoToCompletion(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "docs"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "docs", "plan.md"), []byte(samplePlan), 0o644)
	// Each auto turn closes the next leaf (and its parent when it was the last child).
	order := [][]string{{"1.1.1", "1.1"}, {"1.2", "1"}, {"2.1"}, {"2.2", "2"}}
	f.reply = func(n int, o claude.TurnOptions) []claude.Event {
		if n < len(order) {
			tick(o, order[n]...)
		}
		return []claude.Event{{Kind: "text", ID: "t" + itoa(n), Text: "worked"}}
	}
	c := m.NewChat(root)
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "используй docs/plan.md как основной план", ModeID: "deep"}); err != nil {
		t.Fatal(err)
	}
	if len(f.all()) != 0 || c.Plan == nil || len(c.Plan.Items) != 7 || !strings.HasPrefix(c.Plan.Path, store.AppDir()) {
		t.Fatalf("trigger must pin the plan without a turn: %+v", c.Plan)
	}
	if err := m.SetPlanAuto(c.ID, true); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	turns := f.all()
	if len(turns) != 4 {
		t.Fatalf("auto must run until the plan is complete: %d turns", len(turns))
	}
	if !strings.Contains(turns[0].Prompt, "item 1.1.1") || !strings.Contains(turns[2].Prompt, "item 2.1") || !strings.Contains(turns[0].Prompt, c.Plan.Path) {
		t.Fatalf("prompts: %q / %q", turns[0].Prompt, turns[2].Prompt)
	}
	// Read-only mode, yet the plan file is editable (and only it).
	if !contains(turns[0].ExtraTools, "Edit") || !contains(turns[0].ExtraAllowedTools, "Edit(/"+c.Plan.Path+")") || turns[0].Mode.ID != "deep" {
		t.Fatalf("%+v", turns[0])
	}
	if c.Plan.Status != "done" || c.Plan.Auto || c.Status != "idle" {
		t.Fatalf("%+v status=%s", c.Plan, c.Status)
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func TestPlanAutoStops(t *testing.T) {
	t.Run("no progress", func(t *testing.T) {
		f := &fakeProvider{}
		m := newTestManager(t, f)
		root := t.TempDir()
		c := m.NewChat(root)
		m.mu.Lock()
		_, _ = m.setPlan(c, samplePlan, "test")
		m.mu.Unlock()
		if err := m.SetPlanAuto(c.ID, true); err != nil {
			t.Fatal(err)
		}
		waitIdle(t, m, c)
		if n := len(f.all()); n != 3 || c.Plan.Auto || !strings.Contains(c.Plan.Note, "3 turns") {
			t.Fatalf("turns=%d %+v", n, c.Plan)
		}
	})
	t.Run("plan change proposed in auto mode is accepted and logged", func(t *testing.T) {
		f := &fakeProvider{}
		f.reply = func(n int, o claude.TurnOptions) []claude.Event {
			if n == 0 {
				mm := progressFile.FindStringSubmatch(o.ExtraSystem)
				b, _ := os.ReadFile(mm[1])
				_ = os.WriteFile(mm[1], []byte(strings.Replace(string(b), "## Proposed changes\n(none)", "## Proposed changes\nAdd item 2.3: docs", 1)), 0o644)
			}
			return []claude.Event{{Kind: "text", ID: "p" + itoa(n), Text: "ok"}}
		}
		m := newTestManager(t, f)
		root := t.TempDir()
		c := m.NewChat(root)
		m.mu.Lock()
		_, _ = m.setPlan(c, samplePlan, "test")
		m.mu.Unlock()
		_ = m.SetPlanAuto(c.ID, true)
		waitIdle(t, m, c)
		turns := f.all()
		if len(turns) < 2 || !strings.Contains(turns[1].Prompt, "Add item 2.3: docs") || c.Plan.Proposal != "" {
			t.Fatalf("%d %+v", len(turns), c.Plan)
		}
		if len(c.Plan.Decisions) != 1 || !strings.Contains(c.Plan.Decisions[0].Answer, "Add item 2.3: docs") {
			t.Fatalf("the accepted change is logged as a decision: %+v", c.Plan.Decisions)
		}
	})
	t.Run("user skips stay skipped", func(t *testing.T) {
		m := newTestManager(t, &fakeProvider{})
		c := m.NewChat(t.TempDir())
		m.mu.Lock()
		p, _ := m.setPlan(c, samplePlan, "test")
		m.mu.Unlock()
		if err := m.SetPlanItem(c.ID, "2.1", "skipped"); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(p.Path)
		_ = os.WriteFile(p.Path, []byte(strings.Replace(string(b), "[-] 2.1.", "[x] 2.1.", 1)), 0o644)
		m.mu.Lock()
		defer m.mu.Unlock()
		_, _ = p.sync()
		for _, it := range p.Items {
			if it.Num == "2.1" && it.State != "skipped" {
				t.Fatal("the agent cannot un-skip an item")
			}
		}
	})
}

// An approved plan's text (Plans window / "Yes, switch to Code Mode") becomes the chat's primary
// plan with a progress file, and the rocket can follow it.
func TestSetPlanTextEnablesRocket(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	c := m.NewChat("/tmp/proj-plantext")
	if err := m.SetPlanAuto(c.ID, true); err == nil {
		t.Fatal("no plan yet: the rocket must refuse")
	}
	p, err := m.SetPlanText(c.ID, samplePlan)
	if err != nil || len(p.Items) == 0 || p.Path == "" {
		t.Fatalf("%v %+v", err, p)
	}
	if _, err := os.Stat(p.Path); err != nil {
		t.Fatal("progress file must exist:", err)
	}
	if err := m.SetPlanAuto(c.ID, true); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	turns := f.all()
	if len(turns) == 0 || !strings.Contains(turns[0].ExtraSystem, p.Path) {
		t.Fatalf("the auto turn must carry the plan instructions: %+v", turns)
	}
	if _, err := m.SetPlanText(c.ID, "  "); err == nil {
		t.Fatal("empty plan must be rejected")
	}
}

func TestParsePlanSourceLanguagesAndEmpty(t *testing.T) {
	_, ru := parsePlanSource("# План\n\n1. Добавить поле\n   - Тест\n2. Запустить сборку\n")
	if len(ru) != 3 || ru[1].Depth != 1 || ru[1].Num != "1.1" {
		t.Fatalf("%+v", ru)
	}
	_, en := parsePlanSource("# Plan\n\n1. Add field\n2. Run build\n")
	if len(en) != 2 {
		t.Fatalf("%+v", en)
	}
	if _, none := parsePlanSource("Just some thoughts about the task."); len(none) != 1 || none[0].Text != "Complete the plan" {
		t.Fatalf("%+v", none)
	}
}

func TestPlanSyncAndProgressIgnoreSkipped(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	c := m.NewChat("/tmp/proj-plansync")
	p, err := m.SetPlanText(c.ID, samplePlan)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(p.Path)
	lines := strings.Split(string(raw), "\n")
	ticked := false
	for i, l := range lines {
		if !ticked && strings.Contains(l, "- [ ] 1.1.") {
			lines[i] = strings.Replace(l, "[ ]", "[x]", 1)
			ticked = true
		}
	}
	if !ticked {
		t.Fatal("item 1.1 not found in the progress file")
	}
	if err := os.WriteFile(p.Path, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	newly, err := p.sync()
	if err != nil || len(newly) != 1 || newly[0] != "1.1" {
		t.Fatalf("%v %v", newly, err)
	}
	_, total := p.progress()
	p.Items[len(p.Items)-1].State = "skipped"
	if _, total2 := p.progress(); total2 != total-1 {
		t.Fatalf("skipped must leave the denominator: %d -> %d", total, total2)
	}
}

func TestPlanAutoStopsOnQuestionAndStuckItem(t *testing.T) {
	busy := func(text string) func(n int, o claude.TurnOptions) []claude.Event {
		return func(n int, o claude.TurnOptions) []claude.Event {
			return []claude.Event{
				{Kind: "toolUse", ID: "t" + itoa(n), Name: "Bash", Input: map[string]any{"command": "grep -rn opencode ."}},
				{Kind: "text", ID: "a" + itoa(n), Text: text},
			}
		}
	}
	run := func(t *testing.T, text string) (*Chat, int) {
		f := &fakeProvider{reply: busy(text)}
		m := newTestManager(t, f)
		c := m.NewChat(t.TempDir())
		m.mu.Lock()
		_, _ = m.setPlan(c, samplePlan, "test")
		m.mu.Unlock()
		if err := m.SetPlanAuto(c.ID, true); err != nil {
			t.Fatal(err)
		}
		waitIdle(t, m, c)
		return c, len(f.all())
	}
	t.Run("the agent asks the user", func(t *testing.T) {
		c, n := run(t, "Пункт 1.1 нужно отложить. Нужно от вас:\n1. Имя переменной токена.\n\nПродолжить с остальными?")
		if n != 1 || c.Plan.Auto || !strings.Contains(c.Plan.Note, "waiting for your answer") {
			t.Fatalf("turns=%d %+v", n, c.Plan)
		}
	})
	t.Run("busy but the same item never closes", func(t *testing.T) {
		c, n := run(t, "Still looking into it.")
		if n != 3 || c.Plan.Auto || !strings.Contains(c.Plan.Note, "made no progress") {
			t.Fatalf("turns=%d %+v", n, c.Plan)
		}
	})
}

func TestLooksBlocked(t *testing.T) {
	for text, want := range map[string]bool{
		"Done. All tests pass.": false,
		"Сделал 2.1. Продолжить с остальными?":           false, // courtesy question: go on
		"Shall I continue with the rest?":                false,
		"Нужно от вас: имя переменной с токеном.":        true,
		"opencode не установлен, без этого не проверить": true,
		"Какой вариант выбрать: A или B?":                true,
		"I need from you the token name.":                true,
	} {
		if got := looksBlocked(text); got != want {
			t.Errorf("%q: got %v", text, got)
		}
	}
}

func TestPlanAutoGoesOnAfterCourtesyQuestion(t *testing.T) {
	f := &fakeProvider{reply: func(n int, o claude.TurnOptions) []claude.Event {
		return []claude.Event{{Kind: "text", ID: "a" + itoa(n), Text: "Сделал часть работы. Продолжить?"}}
	}}
	m := newTestManager(t, f)
	c := m.NewChat(t.TempDir())
	m.mu.Lock()
	_, _ = m.setPlan(c, samplePlan, "test")
	m.mu.Unlock()
	_ = m.SetPlanAuto(c.ID, true)
	waitIdle(t, m, c)
	if n := len(f.all()); n < 2 || strings.Contains(c.Plan.Note, "waiting") {
		t.Fatalf("a courtesy question must not stop the rocket: turns=%d note=%q", n, c.Plan.Note)
	}
}

func TestPlanNoticesFollowPlanLanguage(t *testing.T) {
	f := &fakeProvider{reply: func(n int, o claude.TurnOptions) []claude.Event {
		return []claude.Event{{Kind: "text", ID: "a" + itoa(n), Text: "Какой вариант выбрать: A или B?"}}
	}}
	m := newTestManager(t, f)
	c := m.NewChat(t.TempDir())
	m.mu.Lock()
	_, _ = m.setPlan(c, "# План редактора\n\n## 1. Черновики\n- Один черновик на чат\n- Очистка при отправке\n", "test")
	m.mu.Unlock()
	if err := m.SetPlanAuto(c.ID, true); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	if c.Plan.Auto || c.Plan.Note != "агент ждёт вашего ответа" {
		t.Fatalf("%+v", c.Plan)
	}
	if !strings.Contains(planSystem(c.Plan), "in the plan's own language") {
		t.Fatal("proposals must be written in the plan's language")
	}
}

func TestParsePlanTakesOnlyActionSteps(t *testing.T) {
	src := "# План: настройка режимов\n\n## Контекст\nТри связанные задачи.\n\n## 1. Расхождения с вашей целью\n- Light-субагент — это всегда Claude.\n\n## Шаги\n1. Добавить настройку mid-модели в спейс\n   1. Сохранить её в workspaces.json\n2. Включить Apple по умолчанию\n3. Как называется переменная с токеном?\n\n## Открытые вопросы\n- Устраивает вариант A или нужен B?\n"
	title, items := parsePlanSource(src)
	var got []string
	for _, it := range items {
		got = append(got, it.Num+" "+it.Text)
	}
	want := []string{"1 Добавить настройку mid-модели в спейс", "1.1 Сохранить её в workspaces.json", "2 Включить Apple по умолчанию"}
	if title != "План: настройка режимов" || strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("%q\n%q", title, got)
	}
}

func TestCancelPlanRollsBack(t *testing.T) {
	root := t.TempDir()
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@e", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@e"} {
		t.Setenv(k, v)
	}
	git := func(args ...string) string {
		out, err := gitx.Run(root, 30*time.Second, args...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(out)
	}
	git("init", "-q")
	_ = os.WriteFile(filepath.Join(root, "a.txt"), []byte("start\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "start")
	base := git("rev-parse", "HEAD")

	m := newTestManager(t, &fakeProvider{})
	c := m.NewChat(root)
	m.mu.Lock()
	p, _ := m.setPlan(c, samplePlan, "test")
	m.mu.Unlock()
	if p.BaseHead != base {
		t.Fatalf("base %q", p.BaseHead)
	}
	// The plan's work: one commit, one uncommitted edit, one new file.
	_ = os.WriteFile(filepath.Join(root, "a.txt"), []byte("committed\n"), 0o644)
	git("commit", "-qam", "plan work")
	_ = os.WriteFile(filepath.Join(root, "a.txt"), []byte("uncommitted\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "new.txt"), []byte("new\n"), 0o644)

	summary, err := m.CancelPlan(c.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if git("rev-parse", "HEAD") != base || git("status", "--porcelain") != "" {
		t.Fatalf("not rolled back: %s", summary)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "start\n" {
		t.Fatalf("a.txt = %q", b)
	}
	if !strings.Contains(git("stash", "list"), "before rolling back plan") || c.Plan.Status != "cancelled" {
		t.Fatalf("stash %q status %q", git("stash", "list"), c.Plan.Status)
	}
	if err := m.FinishPlan(c.ID); err != nil || c.Plan.Status != "done" {
		t.Fatal(err, c.Plan.Status)
	}
}

func TestHasExplicitPlanMarker(t *testing.T) {
	for _, s := range []string{
		"Plan:\n1. Add field\n2. Run tests",
		"  План:\n- Сделать A",
		"## Plan\n1. Do A",
		"# План\n1. Сделать A",
		"**Plan:** do it",
		"### Plan: title\n1. A",
	} {
		if !hasExplicitPlanMarker(s) {
			t.Errorf("should recognize plan marker: %q", s)
		}
	}
	for _, s := range []string{
		"",
		"Here is the plan:\n1. A",
		"The plan is ready.",
		"Sure.\nPlan:\n1. A",
		"Planning:\n1. A",
		"## Planning\n1. A",
	} {
		if hasExplicitPlanMarker(s) {
			t.Errorf("should not recognize plan marker: %q", s)
		}
	}
}

func TestParseLeadPlanOutput(t *testing.T) {
	title, steps, _, ok := parseLeadPlanOutput("```json\n{\"is_plan\":true,\"title\":\"Add tests\",\"steps\":[\" Add unit tests \",\"\",\"Run tests\"]}\n```")
	if !ok || title != "Add tests" || strings.Join(steps, "|") != "Add unit tests|Run tests" {
		t.Fatalf("%q %v %v", title, steps, ok)
	}
	for _, out := range []string{
		"",
		"not json",
		`{"is_plan":false,"title":"x","steps":["a"]}`,
		`{"is_plan":true,"title":"x","steps":["", "  "]}`,
		`{"is_plan":true,"title":"x","steps":"a"}`,
	} {
		if title, steps, _, ok := parseLeadPlanOutput(out); ok || title != "" || len(steps) != 0 {
			t.Errorf("invalid output must be skipped: %q -> %q %v", out, title, steps)
		}
	}
	many := make([]string, maxPlanItems+5)
	for i := range many {
		many[i] = "Step"
	}
	b, _ := json.Marshal(leadPlanJSON{IsPlan: true, Title: "Many", Steps: many})
	if _, steps, _, ok := parseLeadPlanOutput(string(b)); !ok || len(steps) != maxPlanItems {
		t.Fatalf("steps must be capped at %d: %d", maxPlanItems, len(steps))
	}
}

func TestConvertedLeadPlanPassesParsePlanSource(t *testing.T) {
	md := renderLeadPlanMarkdown("Add tests", []string{"Add unit tests", "Run go test"}, nil)
	title, items := parsePlanSource(md)
	if title != "Add tests" || len(items) != 2 || items[0].Num != "1" || items[0].Text != "Add unit tests" || items[1].Num != "2" || items[1].Text != "Run go test" {
		t.Fatalf("%q %+v", title, items)
	}
}

func runCodeReply(t *testing.T, reply string, ask func(string, small.AskOptions) (string, string, error)) (*Manager, *Chat) {
	f := &fakeProvider{reply: func(n int, o claude.TurnOptions) []claude.Event {
		return []claude.Event{{Kind: "text", ID: "a" + itoa(n), Text: reply}}
	}}
	m := newTestManager(t, f)
	m.planAsk = ask
	c := m.NewChat(t.TempDir())
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: c.ProjectRoot, Text: "do the task", ModeID: "code"}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	return m, c
}

func TestLeadPlanAutoConverted(t *testing.T) {
	var called atomic.Int32
	var gotPrompt string
	var gotOpts small.AskOptions
	_, c := runCodeReply(t, "Plan:\n1. Add field\n2. Run tests", func(prompt string, opts small.AskOptions) (string, string, error) {
		called.Add(1)
		gotPrompt, gotOpts = prompt, opts
		return `{"is_plan":true,"title":"Implement field","steps":["Add field to model","Run tests"]}`, "claude", nil
	})
	if called.Load() != 1 {
		t.Fatalf("converter calls = %d", called.Load())
	}
	if c.Plan == nil || c.Plan.Source != leadPlanOrigin || c.Plan.Title != "Implement field" || len(c.Plan.Items) != 2 {
		t.Fatalf("%+v", c.Plan)
	}
	if c.Plan.Items[0].Text != "Add field to model" || c.Plan.Items[1].Text != "Run tests" {
		t.Fatalf("%+v", c.Plan.Items)
	}
	if !gotOpts.JSON || gotOpts.Chain != "claude" || gotOpts.Timeout <= 0 || gotOpts.Timeout > 30*time.Second {
		t.Fatalf("opts: %+v", gotOpts)
	}
	if !strings.Contains(gotPrompt, "Plan:\n1. Add field") {
		t.Fatalf("prompt: %q", gotPrompt)
	}
	if c.Status != "idle" {
		t.Fatalf("status = %q", c.Status)
	}
}

func TestLeadPlanNotConvertedInBugMode(t *testing.T) {
	var called atomic.Int32
	f := &fakeProvider{reply: func(n int, o claude.TurnOptions) []claude.Event {
		return []claude.Event{{Kind: "text", ID: "a" + itoa(n), Text: "Plan:\n1. Add field\n2. Run tests"}}
	}}
	m := newTestManager(t, f)
	m.planAsk = func(prompt string, opts small.AskOptions) (string, string, error) {
		called.Add(1)
		return `{"is_plan":true,"title":"Implement field","steps":["Add field to model","Run tests"]}`, "", nil
	}
	c := m.NewChat(t.TempDir())
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: c.ProjectRoot, Text: "do the task", ModeID: "bug"}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	if called.Load() != 0 || c.Plan != nil {
		t.Fatalf("bug mode must skip auto conversion: calls=%d plan=%+v", called.Load(), c.Plan)
	}
}

func TestLeadPlanSkipsOrdinaryReply(t *testing.T) {
	var called atomic.Int32
	_, c := runCodeReply(t, "Here is the plan:\n1. Do A\n2. Do B", func(prompt string, opts small.AskOptions) (string, string, error) {
		called.Add(1)
		return `{"is_plan":true,"title":"Wrong","steps":["Do A"]}`, "", nil
	})
	if called.Load() != 0 || c.Plan != nil {
		t.Fatalf("ordinary reply must not be converted: calls=%d plan=%+v", called.Load(), c.Plan)
	}
}

func TestLeadPlanKeepsActivePlan(t *testing.T) {
	var called atomic.Int32
	f := &fakeProvider{reply: func(n int, o claude.TurnOptions) []claude.Event {
		return []claude.Event{{Kind: "text", ID: "a" + itoa(n), Text: "Plan:\n1. New work"}}
	}}
	m := newTestManager(t, f)
	m.planAsk = func(prompt string, opts small.AskOptions) (string, string, error) {
		called.Add(1)
		return `{"is_plan":true,"title":"New plan","steps":["New work"]}`, "", nil
	}
	c := m.NewChat(t.TempDir())
	original, err := m.SetPlanText(c.ID, samplePlan)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: c.ProjectRoot, Text: "do the task", ModeID: "code"}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	if called.Load() != 0 || c.Plan == nil || c.Plan.Path != original.Path || c.Plan.Title != "Editor dev plan" {
		t.Fatalf("active plan must stay: calls=%d plan=%+v", called.Load(), c.Plan)
	}
}

func TestLeadPlanRechecksActivePlanAfterConversion(t *testing.T) {
	var called atomic.Int32
	f := &fakeProvider{reply: func(n int, o claude.TurnOptions) []claude.Event {
		return []claude.Event{{Kind: "text", ID: "a" + itoa(n), Text: "Plan:\n1. New work"}}
	}}
	m := newTestManager(t, f)
	c := m.NewChat(t.TempDir())
	m.planAsk = func(prompt string, opts small.AskOptions) (string, string, error) {
		called.Add(1)
		if _, err := m.SetPlanText(c.ID, samplePlan); err != nil {
			return "", "", err
		}
		return `{"is_plan":true,"title":"New plan","steps":["New work"]}`, "", nil
	}
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: c.ProjectRoot, Text: "do the task", ModeID: "code"}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	if called.Load() != 1 || c.Plan == nil || c.Plan.Title != "Editor dev plan" || c.Status != "idle" {
		t.Fatalf("active plan created during conversion must stay: calls=%d status=%q plan=%+v", called.Load(), c.Status, c.Plan)
	}
}

func TestLeadPlanConversionFailureSkipsWithoutBreakingTurn(t *testing.T) {
	for name, run := range map[string]func(string, small.AskOptions) (string, string, error){
		"error": func(string, small.AskOptions) (string, string, error) {
			return "", "", errors.New("boom")
		},
		"invalid json": func(string, small.AskOptions) (string, string, error) {
			return "not json", "", nil
		},
		"not a plan": func(string, small.AskOptions) (string, string, error) {
			return `{"is_plan":false,"title":"x","steps":["a"]}`, "", nil
		},
		"empty steps": func(string, small.AskOptions) (string, string, error) {
			return `{"is_plan":true,"title":"x","steps":[]}`, "", nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, c := runCodeReply(t, "Plan:\n1. Add field", run)
			if c.Plan != nil || c.Status != "idle" {
				t.Fatalf("bad conversion must skip without leaving running: status=%q plan=%+v", c.Status, c.Plan)
			}
		})
	}
}

func TestParsePlanSourceKeepsDottedSubSteps(t *testing.T) {
	src := "# T\n\n## Steps\n\n1. First.\n2. Second.\n   2.1. Part one.\n   2.2. Part two.\n   2.3 Part three.\n3. Third.\n"
	_, items := parsePlanSource(src)
	var got []string
	for _, it := range items {
		got = append(got, it.Num+" "+it.Text)
	}
	want := []string{"1 First.", "2 Second.", "2.1 Part one.", "2.2 Part two.", "2.3 Part three.", "3 Third."}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestParseReplyJudgment(t *testing.T) {
	j := parseReplyJudgment(`{"blocked": false, "questions": [{"question":"Переносить строки?","answer":"да"},{"question":"","answer":"x"}]}`)
	if j.Blocked || len(j.Decisions) != 1 || j.Decisions[0].Answer != "да" {
		t.Fatalf("got %+v", j)
	}
	j = parseReplyJudgment(`{"blocked": true, "questions": [{"question":"q","answer":"a"}]}`)
	if !j.Blocked || len(j.Decisions) != 0 {
		t.Fatalf("a blocked reply must stop and decide nothing: %+v", j)
	}
}

func TestDecisionsNoteAndSummary(t *testing.T) {
	p := &ChatPlan{Title: "План", Items: []PlanItem{{Num: "9.2", Text: "Маржа", State: "todo"}}}
	if p.decisionsNote() != "" || p.decisionsSummary() != "" {
		t.Fatal("no decisions, no text")
	}
	p.Decisions = []PlanDecision{{Item: "9.2", Question: "Q", Answer: "A"}}
	if !strings.Contains(p.decisionsNote(), "[9.2] Q → A") || !strings.Contains(p.decisionsSummary(), "[9.2] Q → A") {
		t.Fatalf("%q / %q", p.decisionsNote(), p.decisionsSummary())
	}
}

func TestDeferredItemsBlockCompletionUntilApproved(t *testing.T) {
	p := &ChatPlan{Items: []PlanItem{{Num: "1", State: "done"}, {Num: "2", State: "deferred"}, {Num: "3", State: "done"}}}
	if p.complete() || !p.awaitingCheck() || p.deferredNums() != "2" {
		t.Fatal("a deferred item must hold the plan open and the plan waits for the user")
	}
	p.Items[1].State = "done"
	if !p.complete() || p.awaitingCheck() {
		t.Fatal("approved: the plan is complete")
	}
	// a parent whose children are deferred is not next either
	q := &ChatPlan{Items: []PlanItem{{Num: "1", State: "todo"}, {Num: "1.1", Depth: 1, State: "deferred"}}}
	if q.next() != nil || !q.awaitingCheck() {
		t.Fatal("parent with deferred children waits")
	}
}
