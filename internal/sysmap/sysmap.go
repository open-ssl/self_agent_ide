// Package sysmap: a light map of a project's product sections ("system map"), kept in the repo
// at <unit>/.self_ide/map/ and checked without a model.
//
// A map is a tree of nodes. Every node is one folder with a _node.md: a business-level title, the
// code paths that implement the section (paths may span several services), the dimensions that
// cross it (e.g. "direction"), links, and invariants with their tests. Code stays the source of
// detail; the node keeps what code cannot show: what the section is for and what crosses it.
//
// Freshness is mechanical: each node stores a hash of its source files. Whoever changes the code
// makes the node stale; the IDE finds it by comparing hashes (no model, no git needed), a light
// agent rewrites only the stale nodes, and the IDE seals the new hash.
//
// The opened folder can hold several units: nested git repos of one product, or independent
// projects declared in <root>/.self_ide/map/map.json. Every unit has its own map next to its code.
package sysmap

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Dir: the map folder inside a unit (and, for a folder with several units, inside the opened root).
const Dir = ".self_ide/map"

const (
	NodeFile   = "_node.md"
	IndexFile  = "_index.md"
	ConfigFile = "map.json"
)

// Dimension crosses many sections: a change for one of its values touches all of them.
type Dimension struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
	// Terms: words of a task that mean this dimension (values, synonyms), matched case-insensitively.
	Terms []string `json:"terms,omitempty"`
	Note  string   `json:"note,omitempty"`
}

// UnitDecl: a unit declared by hand (independent projects inside one repo or folder).
type UnitDecl struct {
	ID    string `json:"id,omitempty"`
	Path  string `json:"path"`
	Title string `json:"title,omitempty"`
}

// Link: units that belong to one product (frontend repo → api repo).
type Link struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind,omitempty"`
	Note string `json:"note,omitempty"`
}

// Config is <unit>/.self_ide/map/map.json. Units and Links matter only in the opened folder.
type Config struct {
	Title      string      `json:"title,omitempty"`
	Dimensions []Dimension `json:"dimensions,omitempty"`
	// Exclude: path prefixes that need no node (generated code, vendored, scripts).
	Exclude []string   `json:"exclude,omitempty"`
	Units   []UnitDecl `json:"units,omitempty"`
	Links   []Link     `json:"links,omitempty"`
	// AutoUpdate: false = the IDE only reports stale nodes and never has an agent rewrite them. Default true.
	AutoUpdate *bool `json:"autoUpdate,omitempty"`
}

// Auto: stale nodes of this unit are rewritten by the updater agent.
func (c Config) Auto() bool { return c.AutoUpdate == nil || *c.AutoUpdate }

// Unit: one independent map (a project, or a repo of a multi-repo product).
type Unit struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
	Path  string `json:"path"` // absolute
	Rel   string `json:"rel"`  // relative to the opened folder ("." for the folder itself)
}

func (u Unit) MapDir() string { return filepath.Join(u.Path, filepath.FromSlash(Dir)) }

var skipDirs = map[string]bool{".git": true, "node_modules": true, "vendor": true, "dist": true, "build": true,
	"__pycache__": true, ".venv": true, "venv": true, "bin": true, "dist-web": true, "dist-wails": true,
	".idea": true, ".ruff_cache": true, ".mypy_cache": true, ".pytest_cache": true, "site-packages": true, ".next": true, "target": true}

func readConfig(dir string) Config {
	var c Config
	if b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(Dir), ConfigFile)); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	return c
}

// Config of a unit.
func (u Unit) Config() Config { return readConfig(u.Path) }

func isRepo(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

func unitID(rel string, root string) string {
	if rel == "." || rel == "" {
		return filepath.Base(root)
	}
	return strings.ReplaceAll(rel, "/", "-")
}

func mkUnit(root, p, id, title string) Unit {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		rel = "."
	}
	rel = filepath.ToSlash(rel)
	if id == "" {
		id = unitID(rel, root)
	}
	return Unit{ID: id, Title: title, Path: p, Rel: rel}
}

// Discover finds the units of an opened folder:
//   - units declared in <root>/.self_ide/map/map.json (independent projects of a monorepo);
//   - else, when the folder is not a repo itself, every git repo nested up to 3 levels (a multi-repo
//     product, or unrelated repos side by side);
//   - else the folder itself: one repo is one product, even when it holds several services,
//     because a section usually spans them (a screen in the frontend, its API in the backend).
func Discover(root string) []Unit {
	root = filepath.Clean(root)
	var units []Unit
	for _, d := range readConfig(root).Units {
		p := filepath.Join(root, filepath.FromSlash(d.Path))
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			units = append(units, mkUnit(root, p, d.ID, d.Title))
		}
	}
	if len(units) > 0 {
		return units
	}
	if !isRepo(root) {
		for _, p := range nestedRepos(root, 3) {
			units = append(units, mkUnit(root, p, "", ""))
		}
		if len(units) > 0 {
			return units
		}
	}
	return []Unit{mkUnit(root, root, "", "")}
}

var (
	nestMu    sync.Mutex
	nestCache = map[string]nestEntry{}
)

type nestEntry struct {
	at    time.Time
	repos []string
}

// nestedRepos walks a few levels, so the answer is kept for a few seconds (it is asked every request).
func nestedRepos(root string, depth int) []string {
	nestMu.Lock()
	e, ok := nestCache[root]
	nestMu.Unlock()
	if ok && time.Since(e.at) < 10*time.Second {
		return e.repos
	}
	repos := walkRepos(root, depth)
	nestMu.Lock()
	nestCache[root] = nestEntry{time.Now(), repos}
	nestMu.Unlock()
	return repos
}

func walkRepos(root string, depth int) []string {
	var out []string
	var walk func(dir string, d int)
	walk = func(dir string, d int) {
		ents, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range ents {
			name := e.Name()
			if !e.IsDir() || skipDirs[name] || strings.HasPrefix(name, ".") {
				continue
			}
			p := filepath.Join(dir, name)
			if isRepo(p) {
				out = append(out, p)
				continue
			}
			if d < depth {
				walk(p, d+1)
			}
		}
	}
	walk(root, 1)
	sort.Strings(out)
	return out
}

// HasMap: the unit already has a map (a config or at least one node).
func HasMap(u Unit) bool {
	if _, err := os.Stat(filepath.Join(u.MapDir(), ConfigFile)); err == nil {
		return true
	}
	found := false
	_ = filepath.WalkDir(u.MapDir(), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() == NodeFile {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// Exists: any unit of the folder has a map.
func Exists(root string) bool {
	for _, u := range Discover(root) {
		if HasMap(u) {
			return true
		}
	}
	return false
}

// IndexPath: the file an agent reads first, relative to the opened folder.
func IndexPath(root string) string {
	us := Discover(root)
	if len(us) == 1 {
		return path.Join(us[0].Rel, Dir, IndexFile)
	}
	return path.Join(Dir, IndexFile)
}

// UnitOf: the unit that holds a path of the opened folder (the deepest one).
func UnitOf(units []Unit, abs string) (Unit, bool) {
	best, ok := Unit{}, false
	for _, u := range units {
		if abs == u.Path || strings.HasPrefix(abs, u.Path+string(filepath.Separator)) {
			if !ok || len(u.Path) > len(best.Path) {
				best, ok = u, true
			}
		}
	}
	return best, ok
}
