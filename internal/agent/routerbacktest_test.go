package agent

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"selfide/internal/claude"
	"selfide/internal/settings"
)

// Router backtest (make router-test): the routing and effort of every mode, from the CONFIG ON DISK
// (~/.self_ide: settings.json, modes.json, workspaces.json), on a fixed set of prompts. The light
// model classifier is off (heuristics only), so the result is deterministic. Skipped in a plain
// `go test` because it depends on the user's configuration.

var backtestPrompts = []struct{ name, text string }{
	{"light", "rename variable foo to bar in utils.go"},
	{"mid", "add a unit test for the parser"},
	{"heavy", "migrate the storage layer and fix the data race in the scheduler"},
	{"unsure", "why is the build so slow"},
	{"nosignal", "ok"},
}

type backtestRow struct {
	mode, routing, prompt, tier, model, backend, effort, executors string
	direct                                                         bool
	problems                                                       []string
}

func TestRouterBacktest(t *testing.T) {
	if os.Getenv("ROUTER_BACKTEST") == "" {
		t.Skip("set ROUTER_BACKTEST=1 (make router-test)")
	}
	root := os.Getenv("ROUTER_BACKTEST_ROOT")
	if root == "" {
		out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
		if err != nil {
			t.Fatal(err)
		}
		root = strings.TrimSpace(string(out))
	}
	st := settings.New() // the real ~/.self_ide
	m := New(&fakeProvider{}, st, nil, func(Event) {})
	gHeavy, gMid, gLight := st.DefaultModels()
	modes := m.modes(root)
	if len(modes) == 0 {
		t.Fatal("no modes in the config")
	}
	t.Logf("config: heavy=%q mid=%q light=%q, %d modes, project %s", gHeavy, gMid, gLight, len(modes), root)

	var rows []backtestRow
	for _, md := range modes {
		for _, p := range backtestPrompts {
			a := runBacktest(m, md, p.text)
			b := runBacktest(m, md, p.text) // determinism
			a.prompt = p.name
			if *a.key() != *b.key() {
				a.problems = append(a.problems, "not deterministic")
			}
			a.problems = append(a.problems, checkBacktest(md, a, gHeavy, gMid, gLight)...)
			rows = append(rows, a)
		}
	}
	printBacktest(rows, gHeavy, gMid, gLight)
	failed := 0
	for _, r := range rows {
		for _, p := range r.problems {
			failed++
			t.Errorf("%s / %s: %s", r.mode, r.prompt, p)
		}
	}
	if failed > 0 {
		t.Fatalf("router backtest: %d problem(s)", failed)
	}
}

type rowKey struct{ tier, model, backend, effort string }

func (r backtestRow) key() *rowKey { return &rowKey{r.tier, r.model, r.backend, r.effort} }

// runBacktest: the same decisions as Manager.Send makes for a turn, without starting the CLI.
func runBacktest(m *Manager, md claude.Mode, text string) backtestRow {
	row := backtestRow{mode: md.Label, routing: md.Routing}
	if md.Routing == "" {
		row.routing = "off"
	}
	var override string
	if md.Routing == "auto" {
		c := &Chat{ID: "backtest"}
		r := m.route(c, md, text, 0, "")
		row.tier, row.model = r.Tier, r.Model
		row.effort = routeEffort(md, r)
		row.direct = r.Direct
		override = r.Model
	} else {
		// routing off: the mode's own session model and its tier's effort (fixedRoute, Source "none")
		row.tier, row.model = claude.SessionTier(md), claude.SessionModel(md)
		row.effort = modeEffort(md)
	}
	row.backend, _ = turnBackend(md, override)
	if o := orchFor(md, row.backend); o != nil {
		row.executors = "light=" + orDash(o.Light.label()) + " mid=" + orDash(o.Mid.label())
	}
	return row
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

var validEfforts = []string{"low", "medium", "high", "xhigh", "max"}

func checkBacktest(md claude.Mode, r backtestRow, gHeavy, gMid, gLight string) (bad []string) {
	if r.model == "" {
		bad = append(bad, "no model: the CLI would run on its default model")
	}
	// Routing off with no effort set for the tier: the CLI's own default effort (shown as "—").
	if !slices.Contains(validEfforts, r.effort) {
		bad = append(bad, fmt.Sprintf("bad effort %q", r.effort))
	}
	// The effort is the mode's effective role effort (the lead role's binding after the legacy mapping,
	// the global role defaults and the mode's own layer), whatever tier the router chose; "low" only
	// when the resolved binding carries no effort.
	wantEffort := ModeRoles(md)[routeRole(md)].Effort
	if wantEffort == "" {
		wantEffort = "low"
	}
	if r.effort != wantEffort {
		bad = append(bad, fmt.Sprintf("effort %s, the mode is set to %s", r.effort, wantEffort))
	}
	if md.Routing != "auto" {
		return bad
	}
	// Every backtest prompt is one short, single-topic request: a supervisor mode handles it directly.
	if r.direct != md.Supervisor {
		bad = append(bad, "direct must be on exactly in supervisor modes for a single-topic request")
	}
	lo, hi := claude.TierBounds(md)
	if md.Supervisor {
		lo, hi = "heavy", "heavy"
	}
	rank := map[string]int{"light": 0, "mid": 1, "heavy": 2}
	if rank[r.tier] < rank[lo] || rank[r.tier] > rank[hi] {
		bad = append(bad, fmt.Sprintf("tier %s outside the mode's %s..%s", r.tier, lo, hi))
	}
	// The model must be the one Settings gives the tier: the mode's own, else the global default.
	want := map[string]string{"heavy": md.HeavyModel, "mid": md.MidModel, "light": md.LightModel}[r.tier]
	if want == "" {
		switch r.tier {
		case "light":
			if md.OpenCodeLightModel != "" {
				want = OpenCodePrefix + md.OpenCodeLightModel
			}
		case "mid":
			if md.OpenCodeModel != "" {
				want = OpenCodePrefix + md.OpenCodeModel
			} else {
				want = md.HeavyModel
			}
		}
	}
	if want != "" && r.model != want {
		bad = append(bad, fmt.Sprintf("%s tier runs on %q, Settings say %q", r.tier, r.model, want))
	}
	if backendOf(r.model) != r.backend && !(r.backend == backendOpenCode && backendOf(md.HeavyModel) == backendOpenCode) {
		bad = append(bad, fmt.Sprintf("backend %s does not match model %s", r.backend, r.model))
	}
	// A tier left unset in the mode must come from the global defaults, never be invented.
	g := map[string]string{"heavy": gHeavy, "mid": gMid, "light": gLight}[r.tier]
	if md.Routing == "auto" && g == "" && md.HeavyModel == "" && r.tier == "heavy" {
		bad = append(bad, "heavy model is not set in Settings")
	}
	return bad
}

func printBacktest(rows []backtestRow, gHeavy, gMid, gLight string) {
	fmt.Printf("\nRouter backtest (heuristics only, config from ~/.self_ide)\nlead tier = the tier the turn starts on; supervisor modes always lead on heavy and delegate to the executors\nGlobal models: heavy=%s · mid=%s · light=%s\n\n", gHeavy, gMid, gLight)
	fmt.Println("| mode | routing | prompt | lead tier | model | backend | effort | executors | direct | status |")
	fmt.Println("|---|---|---|---|---|---|---|---|---|---|")
	for _, r := range rows {
		status := "ok"
		if len(r.problems) > 0 {
			status = "FAIL: " + strings.Join(r.problems, "; ")
		}
		fmt.Printf("| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |\n", r.mode, r.routing, r.prompt, r.tier, orDash(r.model), r.backend, r.effort, orDash(r.executors), map[bool]string{true: "yes", false: "—"}[r.direct], status)
	}
	fmt.Println()
}
