package fsx

import (
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// ChangeEvent mirrors FsChangeEvent in src/shared/types.ts.
type ChangeEvent struct {
	Root string `json:"root"`
	Kind string `json:"kind"` // add | change | unlink | addDir | unlinkDir
	Path string `json:"path"`
}

type watcher struct {
	fw   *fsnotify.Watcher // nil with the native (FSEvents) backend
	stop func()            // ends the native stream
	// entries: paths the fsnotify fallback registered (capped: kqueue holds a descriptor per file).
	entries int
	capped  bool
	dirs    map[string]bool
	// pending coalesces bursts per path (like chokidar's awaitWriteFinish).
	pending map[string]*time.Timer
	mu      sync.Mutex
}

type watchers struct {
	mu   sync.Mutex
	m    map[string]*watcher
	emit func(ChangeEvent)
}

func newWatchers(emit func(ChangeEvent)) *watchers {
	return &watchers{m: map[string]*watcher{}, emit: emit}
}

func ignored(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return true
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if IgnoredDirs[part] {
			return true
		}
	}
	return false
}

// addTree registers p and all non-ignored subdirectories (fsnotify is not recursive on macOS).
func (w *watcher) addTree(root, p string, depth int, onFile func(string, bool)) {
	_ = filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if q != p && ignored(root, q) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		w.mu.Lock()
		w.entries++
		over := w.entries > maxFallbackEntries
		if over && !w.capped {
			w.capped = true
			log.Printf("[fs] %s: over %d files, live updates stop for the rest of the tree", root, maxFallbackEntries)
		}
		w.mu.Unlock()
		if over {
			return filepath.SkipAll
		}
		if d.IsDir() {
			if strings.Count(strings.TrimPrefix(q, root), string(filepath.Separator)) > depth {
				return filepath.SkipDir
			}
			w.mu.Lock()
			w.dirs[q] = true
			w.mu.Unlock()
			_ = w.fw.Add(q)
		}
		if onFile != nil && q != p {
			onFile(q, d.IsDir())
		}
		return nil
	})
}

func (ws *watchers) watch(root string) error {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	if _, ok := ws.m[root]; ok {
		return nil
	}
	if w, err := ws.watchNative(root); err == nil {
		ws.m[root] = w
		return nil
	}
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	w := &watcher{fw: fw, dirs: map[string]bool{}, pending: map[string]*time.Timer{}}
	ws.m[root] = w
	go w.addTree(root, root, 20, nil)
	go func() {
		for {
			select {
			case ev, ok := <-fw.Events:
				if !ok {
					return
				}
				if ignored(root, ev.Name) {
					continue
				}
				w.schedule(ev.Name, func() { ws.resolve(root, w, ev) })
			case _, ok := <-fw.Errors:
				if !ok {
					return
				}
			}
		}
	}()
	return nil
}

func (w *watcher) schedule(p string, fn func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if t, ok := w.pending[p]; ok {
		t.Stop()
	}
	w.pending[p] = time.AfterFunc(150*time.Millisecond, func() {
		w.mu.Lock()
		delete(w.pending, p)
		w.mu.Unlock()
		fn()
	})
}

// resolve turns a raw fsnotify op into a chokidar-style event based on the path's current state.
func (ws *watchers) resolve(root string, w *watcher, ev fsnotify.Event) {
	st, err := os.Stat(ev.Name)
	w.mu.Lock()
	wasDir := w.dirs[ev.Name]
	w.mu.Unlock()
	emit := func(kind, p string) { ws.emit(ChangeEvent{Root: root, Kind: kind, Path: p}) }
	switch {
	case err != nil: // gone (remove or rename away)
		if wasDir {
			w.mu.Lock()
			for d := range w.dirs {
				if d == ev.Name || strings.HasPrefix(d, ev.Name+string(filepath.Separator)) {
					delete(w.dirs, d)
				}
			}
			w.mu.Unlock()
			_ = w.fw.Remove(ev.Name)
			emit("unlinkDir", ev.Name)
		} else {
			emit("unlink", ev.Name)
		}
	case st.IsDir():
		if !wasDir {
			emit("addDir", ev.Name)
			// Files created together with the directory (e.g. mkdir -p + write, git checkout).
			w.addTree(root, ev.Name, 20, func(p string, isDir bool) {
				if isDir {
					emit("addDir", p)
				} else {
					emit("add", p)
				}
			})
		}
	default:
		if ev.Has(fsnotify.Create) || ev.Has(fsnotify.Rename) {
			emit("add", ev.Name)
		} else {
			emit("change", ev.Name)
		}
	}
}

func (w *watcher) close() {
	if w.stop != nil {
		w.stop()
	}
	if w.fw != nil {
		_ = w.fw.Close()
	}
}

func (ws *watchers) unwatch(root string) {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	if w, ok := ws.m[root]; ok {
		w.close()
		delete(ws.m, root)
	}
}

func (ws *watchers) closeAll() {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	for r, w := range ws.m {
		w.close()
		delete(ws.m, r)
	}
}

// maxFallbackEntries: the most files and dirs the fsnotify fallback registers per project.
const maxFallbackEntries = 20_000

// FSEvents item flags.
const (
	fseCreated  = 0x100
	fseRemoved  = 0x200
	fseRenamed  = 0x800
	fseIsDir    = 0x20000
	fseRootGone = 0x20
)

// watchNative: one FSEvents stream for the whole tree (macOS).
func (ws *watchers) watchNative(root string) (*watcher, error) {
	real := root
	if r, err := filepath.EvalSymlinks(root); err == nil {
		real = r
	}
	w := &watcher{pending: map[string]*time.Timer{}}
	stop, err := startNative(root, func(p string, flags uint32) {
		if flags&fseRootGone != 0 {
			return
		}
		if real != root && (p == real || strings.HasPrefix(p, real+string(filepath.Separator))) {
			p = root + strings.TrimPrefix(p, real) // report paths under the root the UI opened
		}
		if p == root || ignored(root, p) {
			return
		}
		w.schedule(p, func() { ws.emitNative(root, p, flags) })
	})
	if err != nil {
		return nil, err
	}
	w.stop = stop
	return w, nil
}

// nativeKind maps an FSEvents item to a chokidar-style event kind; exists: the path is there now.
func nativeKind(flags uint32, exists bool) string {
	dir := flags&fseIsDir != 0
	switch {
	case !exists && dir:
		return "unlinkDir"
	case !exists:
		return "unlink"
	case dir && flags&(fseCreated|fseRenamed) != 0:
		return "addDir"
	case dir:
		return ""
	case flags&(fseCreated|fseRenamed) != 0 && flags&fseRemoved == 0:
		return "add"
	default:
		return "change"
	}
}

func (ws *watchers) emitNative(root, p string, flags uint32) {
	_, err := os.Lstat(p)
	if k := nativeKind(flags, err == nil); k != "" {
		ws.emit(ChangeEvent{Root: root, Kind: k, Path: p})
	}
}
