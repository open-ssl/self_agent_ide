package configwatch

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"selfide/internal/defaults"
	_ "selfide/internal/settings" // registers the config validators
	"selfide/internal/store"
)

type rec struct {
	mu  sync.Mutex
	evs []Event
}

func (r *rec) add(e Event) { r.mu.Lock(); r.evs = append(r.evs, e); r.mu.Unlock() }
func (r *rec) wait(t *testing.T, n int) []Event {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		if len(r.evs) >= n {
			out := append([]Event(nil), r.evs...)
			r.mu.Unlock()
			return out
		}
		r.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t.Fatalf("want %d events, got %+v", n, r.evs)
	return nil
}

func TestLiveConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	_ = os.MkdirAll(store.AppDir(), 0o755)
	r := &rec{}
	w := New(r.add)
	defer w.Close()
	modes := filepath.Join(store.AppDir(), "modes.json")

	// A hand edit applies.
	_ = os.WriteFile(modes, []byte(`[{"id":"x","label":"X","permissionMode":"auto"}]`), 0o644)
	if e := r.wait(t, 1)[0]; !e.OK || e.File != "modes.json" || e.Scope != "global" {
		t.Fatalf("%+v", e)
	}
	// A broken edit is reported; readers keep the last valid version, nothing is copied aside.
	_ = os.WriteFile(modes, []byte(`[{"id":"x","label":"X",}]`), 0o644)
	if e := r.wait(t, 2)[1]; e.OK || !strings.Contains(e.Error, "line 1") {
		t.Fatalf("%+v", e)
	}
	var got []map[string]any
	if !store.ReadJSON(modes, &got) || got[0]["id"] != "x" {
		t.Fatalf("last valid version: %v", got)
	}
	// Valid JSON that breaks the rules is rejected too.
	_ = os.WriteFile(modes, []byte(`[{"id":"x","permissionMode":"yolo"}]`), 0o644)
	if e := r.wait(t, 3)[2]; e.OK || !strings.Contains(e.Error, "permissionMode") {
		t.Fatalf("%+v", e)
	}
	matches, _ := filepath.Glob(modes + ".corrupt-*")
	if len(matches) != 0 {
		t.Fatalf("config files are not copied aside: %v", matches)
	}
	// The IDE's own save is not announced.
	_ = store.WriteJSON(modes, []map[string]any{{"id": "y", "label": "Y", "permissionMode": "auto"}})
	time.Sleep(500 * time.Millisecond)
	r.mu.Lock()
	n := len(r.evs)
	r.mu.Unlock()
	if n != 3 {
		t.Fatalf("own save must not emit: %+v", r.evs)
	}
	// A project's .self_ide created later is picked up.
	root := t.TempDir()
	w.WatchProject(root)
	_ = os.MkdirAll(filepath.Join(root, ".self_ide"), 0o755)
	time.Sleep(200 * time.Millisecond)
	_ = os.WriteFile(filepath.Join(root, ".self_ide", "commands.json"), []byte(`[{"id":"c","name":"c"}]`), 0o644)
	if e := r.wait(t, 4)[3]; !e.OK || e.Scope != "project" || e.Root != root {
		t.Fatalf("%+v", e)
	}
}

func TestDefaultsOverride(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	builtin := len(defaults.Modes())
	_ = store.WriteJSON(defaults.OverridePath(), map[string]any{
		"settings": map[string]any{"uiFontSize": 15},
		"modes":    []map[string]any{{"id": "code", "label": "Ask"}, {"id": "new", "label": "New", "permissionMode": "default"}},
	})
	ms := defaults.Modes()
	var qa map[string]any
	for _, m := range ms {
		if m["id"] == "code" {
			qa = m
		}
	}
	if len(ms) != builtin+1 || qa["label"] != "Ask" || qa["permissionMode"] == nil || defaults.Settings()["uiFontSize"] != float64(15) {
		t.Fatalf("%d %v %v", len(ms), qa, defaults.Settings()["uiFontSize"])
	}
}
