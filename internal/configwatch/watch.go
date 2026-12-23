// Package configwatch applies hand edits of config files live: it watches ~/.self_ide and every
// open project's .self_ide folder, validates a changed file and tells the UI to reload it. A
// broken file is reported and the last valid version stays in use (store.ConfigBytes).
package configwatch

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"selfide/internal/store"
)

type Event struct {
	File  string `json:"file"`  // base name, e.g. modes.json
	Path  string `json:"path"`  // absolute path
	Scope string `json:"scope"` // global | project
	Root  string `json:"root,omitempty"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type Watcher struct {
	mu      sync.Mutex
	fw      *fsnotify.Watcher
	emit    func(Event)
	dirs    map[string]string // watched dir → project root ("" = global)
	pending map[string]*time.Timer
}

const debounce = 200 * time.Millisecond

// New starts watching ~/.self_ide. Errors (no fsnotify) leave live reload off; nothing fails.
func New(emit func(Event)) *Watcher {
	w := &Watcher{emit: emit, dirs: map[string]string{}, pending: map[string]*time.Timer{}}
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return w
	}
	w.fw = fw
	go w.loop()
	w.add(store.AppDir(), "")
	return w
}

// WatchProject adds <root>/.self_ide (or waits for it to be created).
func (w *Watcher) WatchProject(root string) {
	if root == "" {
		return
	}
	w.add(filepath.Join(root, ".self_ide"), root)
	// .self_ide may not exist yet: watch the root for its creation.
	w.add(root, root)
}

func (w *Watcher) add(dir, root string) {
	if w.fw == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.dirs[dir]; ok {
		return
	}
	if err := w.fw.Add(dir); err == nil {
		w.dirs[dir] = root
	}
}

func (w *Watcher) loop() {
	for {
		select {
		case ev, ok := <-w.fw.Events:
			if !ok {
				return
			}
			w.onEvent(ev)
		case _, ok := <-w.fw.Errors:
			if !ok {
				return
			}
		}
	}
}

func (w *Watcher) onEvent(ev fsnotify.Event) {
	dir, base := filepath.Dir(ev.Name), filepath.Base(ev.Name)
	w.mu.Lock()
	root, known := w.dirs[dir]
	w.mu.Unlock()
	if !known {
		return
	}
	// A project's .self_ide appeared: start watching it.
	if base == ".self_ide" && root != "" && dir == root && ev.Has(fsnotify.Create) {
		w.add(ev.Name, root)
		return
	}
	if !store.IsConfig(ev.Name) || strings.HasSuffix(base, ".tmp") {
		return
	}
	// Editors save via temp file + rename: settle first, then check once.
	w.mu.Lock()
	if t := w.pending[ev.Name]; t != nil {
		t.Stop()
	}
	path := ev.Name
	w.pending[path] = time.AfterFunc(debounce, func() {
		w.mu.Lock()
		delete(w.pending, path)
		w.mu.Unlock()
		w.check(path, root)
	})
	w.mu.Unlock()
}

func (w *Watcher) check(path, root string) {
	changed, err := store.CheckConfig(path)
	e := Event{File: filepath.Base(path), Path: path, Scope: "global", Root: root, OK: err == nil}
	if root != "" {
		e.Scope = "project"
	}
	if err != nil {
		e.Error = err.Error()
		w.emit(e)
		return
	}
	if changed {
		w.emit(e)
	}
}

func (w *Watcher) Close() {
	if w.fw != nil {
		_ = w.fw.Close()
	}
}

// Problems lists config files of ~/.self_ide and the given projects that are currently invalid
// (shown at startup: a file broken before the IDE started has no valid version in memory).
func Problems(roots []string) []Event {
	out := []Event{}
	check := func(dir, root string) {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			p := filepath.Join(dir, e.Name())
			if e.IsDir() || !store.IsConfig(p) {
				continue
			}
			if _, err := store.ConfigBytes(p); err != nil {
				ev := Event{File: e.Name(), Path: p, Scope: "global", Root: root, Error: err.Error()}
				if root != "" {
					ev.Scope = "project"
				}
				out = append(out, ev)
			}
		}
	}
	check(store.AppDir(), "")
	for _, r := range roots {
		check(filepath.Join(r, ".self_ide"), r)
	}
	return out
}
