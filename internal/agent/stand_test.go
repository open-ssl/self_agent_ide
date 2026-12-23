package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"selfide/internal/agentcfg"
	"selfide/internal/claude"
)

func writeStand(t *testing.T, root, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, ".self_ide"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(standPath(root), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadStand(t *testing.T) {
	root := t.TempDir()
	if s, err := loadStand(root); s != nil || err != nil {
		t.Fatalf("no file = no stand: %v %v", s, err)
	}
	writeStand(t, root, `{"url":"https://dev.example.com","login_secret":"L","password_secret":"P","accounts":[{"role":"admin","login_secret":"AL","password_secret":"AP"}],"notes":"n"}`)
	s, err := loadStand(root)
	if err != nil || s == nil {
		t.Fatal(err)
	}
	if len(s.Accounts) != 2 || s.Accounts[0].Role != "default" || s.Accounts[1].Role != "admin" {
		t.Fatalf("accounts: %+v", s.Accounts)
	}
	if !s.background() || s.target() != "https://dev.example.com" {
		t.Fatalf("defaults: %v %s", s.background(), s.target())
	}
	env := s.secretEnv(map[string]string{"L": "login", "P": "pass", "AP": "x", "OTHER": "must-not-leak"})
	if env["L"] != "login" || env["AP"] != "x" || env["OTHER"] != "" || env["AL"] != "" {
		t.Fatalf("env: %v", env)
	}
	d := s.describe()
	if !strings.Contains(d, "$AL") || strings.Contains(d, "login") && strings.Contains(d, "pass\n") {
		t.Fatalf("describe: %s", d)
	}
	writeStand(t, root, `{"notes":"no url"}`)
	if _, err := loadStand(root); err == nil {
		t.Fatal("a stand without url must be an error")
	}
	writeStand(t, root, `{"url":"https://dev","start":"pnpm dev","start_url":"http://localhost:5173"}`)
	if s, _ := loadStand(root); s.target() != "http://localhost:5173" {
		t.Fatalf("local start is the target: %s", s.target())
	}
}

func TestTouchesFrontend(t *testing.T) {
	cases := []struct {
		paths []string
		extra []string
		want  bool
	}{
		{[]string{"src/App.tsx"}, nil, true},
		{[]string{"web/styles/app.scss"}, nil, true},
		{[]string{"app/templates/index.j2"}, nil, true},
		{[]string{"internal/server/handler.go"}, nil, false},
		{[]string{"src/api/users.ts"}, nil, false},
		{[]string{"src/components/Table.ts"}, nil, true},
		{[]string{"lib/report.py"}, nil, false},
		{[]string{"lib/report.py"}, []string{"lib/"}, true},
		{nil, nil, false},
	}
	for _, c := range cases {
		if got := touchesFrontend(c.paths, c.extra); got != c.want {
			t.Errorf("%v %v = %v, want %v", c.paths, c.extra, got, c.want)
		}
	}
}

func TestGuiVerdict(t *testing.T) {
	m, c := newTestManager(t, &fakeProvider{}), &Chat{ID: "c1"}
	old, oldPaths := runStageFunc, postChangedPaths
	t.Cleanup(func() { runStageFunc, postChangedPaths = old, oldPaths })
	postChangedPaths = func(string, *treeSnap) []string { return []string{"src/Page.tsx"} }
	var gotStage, gotInput string
	var gotEnv map[string]string
	runStageFunc = func(ctx context.Context, root, stage string, a agentcfg.Agent, md claude.Mode, input string) stageResult {
		gotStage, gotInput, gotEnv = stage, input, stageEnv(ctx)
		return stageResult{Stage: stage, Agent: a.ID, Status: agentcfg.StatusFail, Text: "1. [fail] x\nFIX: the button is cut off\nSTATUS: fail"}
	}
	root := t.TempDir()
	md := claude.Mode{ID: "code", Pipeline: &agentcfg.Pipeline{GuiCheck: &agentcfg.Stage{Enabled: true, Agent: "gui-tester", OnFail: "report"}}}

	// No stand: nothing runs.
	if _, ran := m.guiVerdict(c, SendRequest{ProjectRoot: root}, md, "do it", nil); ran || gotStage != "" {
		t.Fatal("no stand = no GUI check")
	}
	writeStand(t, root, `{"url":"https://dev.example.com","login_secret":"APP_LOGIN","password_secret":"APP_PASS","deploy":"true"}`)
	g, ran := m.guiVerdict(c, SendRequest{ProjectRoot: root}, md, "add the filter", nil)
	if !ran || g.Status != agentcfg.StatusFail || !g.canRetest || gotStage != "gui_check" {
		t.Fatalf("ran=%v %+v stage=%q", ran, g, gotStage)
	}
	for _, want := range []string{"add the filter", "src/Page.tsx", "https://dev.example.com", "$APP_LOGIN", "$APP_PASS"} {
		if !strings.Contains(gotInput, want) {
			t.Errorf("input lacks %q:\n%s", want, gotInput)
		}
	}
	_ = gotEnv // the workspace env is empty in this test; the secret filter is covered by TestLoadStand

	// The stage is off in the mode: nothing runs.
	gotStage = ""
	if _, ran := m.guiVerdict(c, SendRequest{ProjectRoot: root}, claude.Mode{}, "x", nil); ran || gotStage != "" {
		t.Fatal("a mode without the stage must not run it")
	}
	// Backend-only change: nothing runs.
	postChangedPaths = func(string, *treeSnap) []string { return []string{"internal/x.go"} }
	if _, ran := m.guiVerdict(c, SendRequest{ProjectRoot: root}, md, "x", nil); ran || gotStage != "" {
		t.Fatal("no frontend change = no GUI check")
	}
}
