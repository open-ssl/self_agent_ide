package agent

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/open-ssl/harness_ade_core/supervisor"
)

func gitRepoWith(t *testing.T, dirs map[string]int, extra ...map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for d, n := range dirs {
		for i := 0; i < n; i++ {
			p := filepath.Join(root, d, fmt.Sprintf("f%d.go", i))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("package x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, files := range extra {
		for name, body := range files {
			p := filepath.Join(root, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return root
}

func TestReconPlanScoutsABigProjectInParallel(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	root := gitRepoWith(t, map[string]int{"internal/agent": 25, "internal/claude": 15, "src/ui": 20})
	p, ok := m.reconPlan(root, "give me an overview of how the whole lead and orchestrated turn architecture works end-to-end")
	if !ok || len(p.Tasks) < 2 {
		t.Fatalf("a project of 60 files in 3 units must be scouted: %v %+v", ok, p)
	}
	for _, tk := range p.Tasks {
		if !tk.ReadOnly || tk.TimeoutSec == 0 || len(tk.DependsOn) != 0 || !strings.Contains(tk.Prompt, "orchestrated turn") || tk.MaxToolCalls != 12 || tk.TimeoutSec != 60 || !tk.Scout {
			t.Fatalf("scouts are bounded, read-only and independent: %+v", tk)
		}
	}
}

func TestReconPlanSkipsShortMessagesAndSmallProjects(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	big := gitRepoWith(t, map[string]int{"internal/agent": 25, "src/ui": 20})
	if _, ok := m.reconPlan(big, "fix it"); ok {
		t.Fatal("a short message goes straight to the lead")
	}
	small := gitRepoWith(t, map[string]int{"a": 5, "b": 5})
	if _, ok := m.reconPlan(small, "explain how the whole thing works in detail please"); ok {
		t.Fatal("a small project needs no fan-out")
	}
	if _, ok := m.reconPlan(t.TempDir(), "explain how the whole thing works in detail please"); ok {
		t.Fatal("outside git there is no file list: no fan-out")
	}
}

const bigRepoSymbol = "func shapeLeadForScouts() { guardDenyList() }\n"

func bigRepo(t *testing.T) string {
	return gitRepoWith(t, map[string]int{"internal/agent": 25, "internal/claude": 15, "src/ui": 20}, map[string]string{
		"internal/agent/orchestrate.go": "package agent\n\n" + bigRepoSymbol,
		"internal/claude/args.go":       "package claude\n\nvar guardDenyList = 1\n// see shapeLeadForScouts\n",
	})
}

func TestNarrowRequestsGoStraightToTheLeadWideOnesGetScouts(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	root := bigRepo(t)
	for _, narrow := range []string{
		"why does shapeLeadForScouts in internal/agent/orchestrate.go return the deny list that way",
		"explain what the function `shapeLeadForScouts` does and who calls it please",
	} {
		if _, ok := m.reconPlan(root, narrow); ok {
			t.Errorf("a pointed request must not pay the scouts' overhead: %q", narrow)
		}
	}
	if _, ok := m.reconPlan(root, "describe the full path of a user message through the whole project, from the UI to the process"); !ok {
		t.Error("a wide request must be scouted")
	}
	// The switch: triage off scouts everything, recon off scouts nothing.
	_ = m.settings.Set(map[string]any{"supervisor": map[string]any{"reconTriage": false}})
	if _, ok := m.reconPlan(root, "why does shapeLeadForScouts in internal/agent/orchestrate.go return the deny list that way"); !ok {
		t.Error("reconTriage=false must scout even a narrow request")
	}
	_ = m.settings.Set(map[string]any{"supervisor": map[string]any{"recon": false}})
	if _, ok := m.reconPlan(root, "describe the full path of a user message through the whole project, from the UI to the process"); ok {
		t.Error("recon=false must switch the scouts off")
	}
}

func TestScoutLimitsComeFromSettingsAndThePrescanFindsTheTerms(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	root := bigRepo(t)
	_ = m.settings.Set(map[string]any{"supervisor": map[string]any{"scoutCalls": 6, "scoutTimeoutSec": 22}})
	p, ok := m.reconPlan(root, "overview of how `shapeLeadForScouts` and the deny list work across the whole project")
	if !ok {
		t.Fatal("wide wording must be scouted")
	}
	var scan string
	for _, tk := range p.Tasks {
		if tk.MaxToolCalls != 6 || tk.TimeoutSec != 22 {
			t.Fatalf("limits from settings: %+v", tk)
		}
		if strings.Contains(tk.Prompt, "func shapeLeadForScouts") {
			scan = tk.Prompt
		}
	}
	if scan == "" || !strings.Contains(scan, "internal/agent/orchestrate.go") || !strings.Contains(scan, "do not repeat these searches") {
		t.Fatalf("the scout of internal/agent must start from the harness's own grep:\n%s", scan)
	}
}

func TestPrescanRanksFilesByDistinctTermsAndIsCapped(t *testing.T) {
	files := map[string]string{"pkg/a/one.go": "alpha only\n", "pkg/a/two.go": "alpha and beta together\n"}
	for i := 0; i < 400; i++ {
		files[fmt.Sprintf("pkg/a/noise%d.go", i)] = strings.Repeat("alpha filler line\n", 8)
	}
	root := gitRepoWith(t, map[string]int{"pkg/b": 3}, files)
	got := prescan(root, supervisor.Area{Name: "pkg/a", Paths: []string{"pkg/a"}}, []string{"alpha", "beta"})
	if len(got) > prescanChars+200 {
		t.Fatalf("the prescan is capped: %d chars", len(got))
	}
	if !strings.HasPrefix(got, "pkg/a/two.go") {
		t.Fatalf("the file matching the most distinct terms comes first:\n%.200s", got)
	}
	if prescan(root, supervisor.Area{Paths: []string{"pkg/b"}}, []string{"nothing-like-this"}) != "" || prescan(root, supervisor.Area{Paths: []string{"pkg/a"}}, nil) != "" {
		t.Fatal("no matches or no terms: no prescan")
	}
}
