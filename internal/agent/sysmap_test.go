package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"selfide/internal/agentcfg"
	"selfide/internal/claude"
	"selfide/internal/store"
	"selfide/internal/sysmap"
)

// mapProject: a repo with two sealed map nodes; "api/prices.py" is changed afterwards (the node is stale).
func mapProject(t *testing.T) (root string, unit sysmap.Unit) {
	t.Helper()
	root = t.TempDir()
	put := func(rel, text string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(".git/HEAD", "ref: refs/heads/main\n")
	put("api/prices.py", "def prices():\n    return 1\n")
	put("web/Match.tsx", "export const Match = () => 1\n")
	put(".self_ide/map/map.json", `{"dimensions":[{"id":"direction","terms":["Голландия"]}]}`)
	unit = sysmap.Discover(root)[0]
	for _, n := range []sysmap.Node{
		{ID: "prices", Title: "Prices", Paths: []string{"api/prices.py"}, Dims: []string{"direction"}, Status: "confirmed"},
		{ID: "matching", Title: "Matching", Paths: []string{"web/Match.tsx"}, Dims: []string{"direction"}, Status: "confirmed"},
	} {
		if err := sysmap.Write(unit, n); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sysmap.Seal(unit, nil); err != nil {
		t.Fatal(err)
	}
	put("api/prices.py", "def prices(direction):\n    return direction\n")
	return root, unit
}

func mapMode(t *testing.T, id, permission string) {
	t.Helper()
	_ = store.WriteJSON(store.AppDir()+"/modes.json", []map[string]any{{
		"id": id, "label": id, "routing": "off", "supervisor": false, "permissionMode": permission, "heavyModel": "opus",
		"allowedTools": []string{"Read", "Edit", "Write", "Bash"},
	}})
}

type mapStage struct {
	mu     sync.Mutex
	inputs []string
}

func (s *mapStage) install(t *testing.T, answer string) {
	t.Helper()
	prev := runStageFunc
	runStageFunc = func(ctx context.Context, root, stage string, a agentcfg.Agent, md claude.Mode, input string) stageResult {
		if stage != "map_update" {
			return prev(ctx, root, stage, a, md, input)
		}
		s.mu.Lock()
		s.inputs = append(s.inputs, input)
		s.mu.Unlock()
		return stageResult{Stage: stage, Agent: a.ID, Model: "fake", Status: "none", Text: answer}
	}
	t.Cleanup(func() { runStageFunc = prev })
}

// Any mode that can edit checks the map after the request, with no post_check configured: the stale
// node is rewritten by the updater and sealed, and the first turn of the session carries the map note.
func TestMapUpdatedAfterRequestInAnEditingMode(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	mapMode(t, "mapcode", "acceptEdits")
	root, unit := mapProject(t)
	id := unit.ID + ":prices"
	st := &mapStage{}
	st.install(t, "NODE "+id+"\n```md\n---\ntitle: Prices\npaths: api/prices.py\ndims: direction\nstatus: confirmed\n---\nPrices per direction.\n```\n")

	c := m.NewChat(root)
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "prices per direction", ModeID: "mapcode"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		waitIdle(t, m, c)
		time.Sleep(150 * time.Millisecond)
	}
	if turns := f.all(); len(turns) != 1 || !strings.Contains(turns[0].Prompt, "System map: this project keeps a map") ||
		!strings.Contains(turns[0].Prompt, ".self_ide/map/_index.md") {
		t.Fatalf("the first turn carries the note: %d turns", len(turns))
	}
	if len(st.inputs) != 1 || !strings.Contains(st.inputs[0], "<node id=\""+id+"\"") || strings.Contains(st.inputs[0], "matching") && strings.Contains(st.inputs[0], "<node id=\""+unit.ID+":matching") {
		t.Fatalf("only the stale node goes to the updater: %v", st.inputs)
	}
	if got := systemTexts(c); !strings.Contains(got, "System map updated") || !strings.Contains(got, "1 rewritten") {
		t.Fatalf("%s", got)
	}
	if r := sysmap.CheckUnit(unit); !r.Fresh() {
		t.Fatalf("the written node is sealed: %+v", r)
	}
	for _, n := range sysmap.Load(unit) {
		if n.ID == "prices" && (n.Body != "Prices per direction." || n.Status != "inferred") {
			t.Fatalf("a model's rewrite is no longer 'confirmed': %+v", n)
		}
	}
	if c.Status != "idle" {
		t.Fatalf("status %s", c.Status)
	}
}

// A read-only mode changes no code, so the updater never runs there; a project without a map is untouched.
func TestMapSkippedInReadOnlyModeAndWithoutMap(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	mapMode(t, "maplook", "plan")
	root, _ := mapProject(t)
	st := &mapStage{}
	st.install(t, "")
	c := m.NewChat(root)
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "explain", ModeID: "maplook"}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	if len(st.inputs) != 0 {
		t.Fatal("the updater ran in a read-only mode")
	}
	if got := mapTurnNote("", t.TempDir()); got != "" {
		t.Fatalf("no map, no note: %q", got)
	}
}

// A node the updater keeps failing on is handed to the lead after mapFailLimit tries.
func TestMapRefreshStopsOfferingFailedNodes(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	root, unit := mapProject(t)
	st := &mapStage{}
	st.install(t, "no node blocks at all")
	c := m.NewChat(root)
	md := claude.Mode{ID: "code", PermissionMode: "acceptEdits"}
	for i := 0; i < mapFailLimit+2; i++ {
		m.mapRefresh(c, SendRequest{ProjectRoot: root}, md)
	}
	if len(st.inputs) != mapFailLimit {
		t.Fatalf("offered %d times, want %d", len(st.inputs), mapFailLimit)
	}
	if got := systemTexts(c); !strings.Contains(got, "could not be updated automatically") || !strings.Contains(got, "left stale") {
		t.Fatalf("%s", got)
	}
	if sysmap.CheckUnit(unit).Fresh() {
		t.Fatal("an unanswered node stays stale")
	}
}

// autoUpdate:false in map.json: stale nodes are reported, never rewritten.
func TestMapAutoUpdateOff(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	root, _ := mapProject(t)
	if err := os.WriteFile(filepath.Join(root, ".self_ide/map/map.json"), []byte(`{"autoUpdate": false}`), 0o644); err != nil {
		t.Fatal(err)
	}
	st := &mapStage{}
	st.install(t, "")
	c := m.NewChat(root)
	m.mapRefresh(c, SendRequest{ProjectRoot: root}, claude.Mode{ID: "code", PermissionMode: "acceptEdits"})
	if len(st.inputs) != 0 || !strings.Contains(systemTexts(c), "auto-update is off") {
		t.Fatalf("%v / %s", st.inputs, systemTexts(c))
	}
}

// The plan review gets the map and the nodes the plan probably forgot.
func TestPlanCheckInputCarriesTheMap(t *testing.T) {
	root, unit := mapProject(t)
	in := planCheckInput(root, "Plan for Голландия", "Add the Голландия direction to shipments", nil, nil, nil, nil)
	if !strings.Contains(in, "<system_map") || !strings.Contains(in, unit.ID+":matching") || !strings.Contains(in, "dimension direction") {
		t.Fatalf("%s", in)
	}
	if got := planCheckInput(t.TempDir(), "p", "s", nil, nil, nil, nil); strings.Contains(got, "system_map") {
		t.Fatal("no map, no section")
	}
}

// With a post_check the map follows the checks: updated after a pass, left alone while a check fails
// (the lead is about to edit code again).
func TestMapFollowsPostCheck(t *testing.T) {
	for _, tc := range []struct {
		name, cmd string
		runs      int
	}{{"pass", "true", 1}, {"fail", "echo broken; exit 1", 0}} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeProvider{}
			m := newTestManager(t, f)
			_ = store.WriteJSON(store.AppDir()+"/modes.json", []map[string]any{{
				"id": "mappost", "label": "mappost", "routing": "off", "supervisor": false, "permissionMode": "acceptEdits", "heavyModel": "opus",
				"allowedTools": []string{"Read", "Edit", "Write", "Bash"},
				"pipeline":     map[string]any{"post_check": map[string]any{"enabled": true, "on_fail": "report"}},
			}})
			root, unit := mapProject(t)
			if err := os.WriteFile(filepath.Join(root, ".self_ide", "checks.json"), []byte(`{"commands":[`+jsonStr(tc.cmd)+`]}`), 0o644); err != nil {
				t.Fatal(err)
			}
			old := postChangedPaths
			postChangedPaths = func(string, *treeSnap) []string { return []string{"api/prices.py"} }
			t.Cleanup(func() { postChangedPaths = old })
			st := &mapStage{}
			st.install(t, "NODE "+unit.ID+":prices\nUNCHANGED\n")
			c := m.NewChat(root)
			if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "change prices", ModeID: "mappost"}); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 4; i++ {
				waitIdle(t, m, c)
				time.Sleep(150 * time.Millisecond)
			}
			if len(st.inputs) != tc.runs || c.Status != "idle" {
				t.Fatalf("updater runs %d (want %d), status %s: %s", len(st.inputs), tc.runs, c.Status, systemTexts(c))
			}
			if fresh := sysmap.CheckUnit(unit).Fresh(); fresh != (tc.runs == 1) {
				t.Fatalf("fresh=%v", fresh)
			}
		})
	}
}
