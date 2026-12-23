package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"selfide/internal/store"
	"strings"
	"testing"

	"selfide/internal/claude"
)

func routeLog(t *testing.T) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(store.AppDir(), "routing-log.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var r map[string]any
		_ = json.Unmarshal([]byte(l), &r)
		out = append(out, r)
	}
	return out
}

// A model picked in the composer pins the turn's model but still goes through the router and
// lands in the routing log (no route: null).
func TestManualModelKeepsPipeline(t *testing.T) {
	f := &fakeProvider{reply: func(n int, o claude.TurnOptions) []claude.Event {
		return []claude.Event{{Kind: "text", ID: "t" + itoa(n), Text: "ok"}}
	}}
	m := newTestManager(t, f)
	s := m.settings.Get()
	s["routing"] = map[string]any{"logDecisions": true}
	if err := m.settings.Set(s); err != nil {
		t.Fatal(err)
	}
	c := m.NewChat("/tmp/route")
	_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/route", Text: "rename x to y", ModeID: "fast", Overrides: &Overrides{Model: "my-model"}})
	waitIdle(t, m, c)
	_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/route", Text: "rename y to z", ModeID: "fast"})
	waitIdle(t, m, c)

	turns := f.all()
	if len(turns) != 2 || turns[0].Model != "my-model" {
		t.Fatalf("manual model must be used: %+v", turns)
	}
	log := routeLog(t)
	if len(log) != 2 {
		t.Fatalf("log lines: %d %v", len(log), log)
	}
	r, _ := log[0]["route"].(map[string]any)
	if r == nil || r["source"] != "manual_override" || r["override"] != "my-model" || r["model"] != "my-model" || r["tier"] != "custom" {
		t.Fatalf("manual route: %+v", log[0])
	}
	if r2, _ := log[1]["route"].(map[string]any); r2 == nil || r2["source"] == "manual_override" {
		t.Fatalf("auto route after manual: %+v", log[1])
	}
}

// Local model calls are counted per chat with the tokens they saved; cloud ones are not.
func TestLocalModelUsage(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	c := m.NewChat("/tmp/local")
	m.mu.Lock()
	m.noteLocal(c, "router", "ollama:qwen", 100, 100)
	m.noteLocal(c, "router", "ollama:qwen", 50, 50)
	m.noteLocal(c, "title", "claude:haiku", 30, 30)
	noteSmartBash(m, c, `{"status":"ok","summary":"built","source":"ollama:qwen","rawChars":35000}`)
	noteSmartBash(m, c, `plain raw output`)
	m.mu.Unlock()
	if u := c.LocalModels["router · ollama:qwen"]; u == nil || u.Calls != 2 || u.Saved != 150 {
		t.Fatalf("router: %+v", c.LocalModels)
	}
	if len(c.LocalModels) != 2 {
		t.Fatalf("cloud and raw calls must not count: %+v", c.LocalModels)
	}
	if u := c.LocalModels["smart_bash · ollama:qwen"]; u == nil || u.Saved < 9000 {
		t.Fatalf("smart_bash: %+v", u)
	}
}

// A mode other than Auto ignores the chat's model/effort and runs at its own per-tier effort.
func TestModeEffortsAndNoOverrides(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	_ = store.WriteJSON(store.AppDir()+"/modes.json", []map[string]any{
		{"id": "code", "routing": "off", "efforts": map[string]any{"heavy": "max", "light": "low"}},
	})
	c := m.NewChat("/tmp/efforts")
	_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/efforts", Text: "do it", ModeID: "code", Overrides: &Overrides{Model: "haiku", Effort: "low"}})
	waitIdle(t, m, c)
	turn := f.all()[0]
	if turn.Model == "haiku" || turn.Effort == "low" {
		t.Fatalf("override must be ignored outside Auto: model %q effort %q", turn.Model, turn.Effort)
	}
	if turn.Mode.Efforts["heavy"] != "max" || claude.TierEffort(turn.Mode, claude.SessionTier(turn.Mode)) != "max" {
		t.Fatalf("mode efforts: %+v", turn.Mode.Efforts)
	}
}
