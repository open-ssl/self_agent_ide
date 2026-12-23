package sysmap

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"selfide/internal/store"
)

var codeExt = map[string]bool{".go": true, ".py": true, ".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true,
	".rs": true, ".java": true, ".kt": true, ".rb": true, ".php": true, ".cs": true, ".sql": true, ".vue": true,
	".svelte": true, ".html": true, ".swift": true}

// Segments that mark code a section map does not need to cover.
var (
	testSegs = map[string]bool{"tests": true, "test": true, "__tests__": true, "e2e": true, "fixtures": true, "testdata": true}
	skipSegs = map[string]bool{"migrations": true, "alembic": true, "node_modules": true, "vendor": true, "__pycache__": true,
		".venv": true, "venv": true, "dist": true, "build": true, "site-packages": true}
)

func isTestFile(rel string) bool {
	segs := strings.Split(rel, "/")
	for _, s := range segs[:len(segs)-1] {
		if testSegs[s] {
			return true
		}
	}
	b := segs[len(segs)-1]
	return strings.HasPrefix(b, "test_") || strings.HasSuffix(b, "_test.go") || strings.Contains(b, ".test.") || strings.Contains(b, ".spec.") || b == "conftest.py"
}

func inSkipped(rel string) bool {
	for _, s := range strings.Split(rel, "/") {
		if skipSegs[s] || skipDirs[s] {
			return true
		}
	}
	return false
}

// isCode: a file whose change can change what a section does (tests, generated and vendored code excluded).
func isCode(rel string) bool {
	return codeExt[strings.ToLower(path.Ext(rel))] && !isTestFile(rel) && !inSkipped(rel)
}

const maxFiles = 60000

// listFiles: the unit's files, relative with "/", respecting .gitignore when git is there.
func listFiles(root string) []string {
	var out []string
	if isRepo(root) {
		cmd := exec.Command("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard")
		cmd.Dir = root
		if b, err := cmd.Output(); err == nil {
			for _, f := range bytes.Split(b, []byte{0}) {
				if len(f) == 0 {
					continue
				}
				rel := string(f)
				if st, err := os.Lstat(filepath.Join(root, rel)); err == nil && !st.IsDir() {
					out = append(out, rel)
				}
				if len(out) >= maxFiles {
					break
				}
			}
			return uniqSorted(out)
		}
	}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if rel, e := filepath.Rel(root, p); e == nil {
			out = append(out, filepath.ToSlash(rel))
		}
		if len(out) >= maxFiles {
			return filepath.SkipAll
		}
		return nil
	})
	return uniqSorted(out)
}

func uniqSorted(in []string) []string {
	sort.Strings(in)
	out := in[:0]
	for i, s := range in {
		if i == 0 || s != in[i-1] {
			out = append(out, s)
		}
	}
	return out
}

func globRe(p string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case c == '*' && i+1 < len(p) && p[i+1] == '*':
			b.WriteString(".*")
			i++
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}

// Expand: the files a node's paths stand for. A file path counts as it is; a folder or a glob
// counts its code files (no tests). missing: patterns that match nothing.
func Expand(files []string, pats []string) (cov, missing []string) {
	set := map[string]bool{}
	for _, p := range pats {
		p = strings.TrimSuffix(strings.TrimPrefix(path.Clean(strings.TrimSpace(p)), "./"), "/")
		if p == "" || p == "." {
			continue
		}
		n := 0
		switch {
		case strings.ContainsAny(p, "*?"):
			re := globRe(p)
			for _, f := range files {
				if re.MatchString(f) && (isCode(f) || !codeExt[strings.ToLower(path.Ext(f))]) {
					set[f] = true
					n++
				}
			}
		default:
			i := sort.SearchStrings(files, p)
			if i < len(files) && files[i] == p {
				set[p] = true
				n++
				break
			}
			for _, f := range files[sort.SearchStrings(files, p+"/"):] {
				if !strings.HasPrefix(f, p+"/") {
					break
				}
				if isCode(f) {
					set[f] = true
					n++
				}
			}
		}
		if n == 0 {
			missing = append(missing, p)
		}
	}
	cov = make([]string, 0, len(set))
	for f := range set {
		cov = append(cov, f)
	}
	sort.Strings(cov)
	return cov, missing
}

type fileSum struct {
	size int64
	mod  time.Time
	sum  string
}

var (
	sumMu    sync.Mutex
	sumCache = map[string]fileSum{}
)

// normalize: formatting and comments do not change what code does, so they do not stale a node.
func normalize(b []byte) []byte {
	var out bytes.Buffer
	for _, l := range bytes.Split(b, []byte{'\n'}) {
		l = bytes.TrimRight(l, " \t\r")
		t := bytes.TrimLeft(l, " \t")
		if len(t) == 0 || bytes.HasPrefix(t, []byte("//")) || bytes.HasPrefix(t, []byte("#")) ||
			bytes.HasPrefix(t, []byte("/*")) || bytes.HasPrefix(t, []byte("*")) {
			continue
		}
		out.Write(l)
		out.WriteByte('\n')
	}
	return out.Bytes()
}

func sumOf(abs string, code bool) string {
	st, err := os.Stat(abs)
	if err != nil {
		return "-"
	}
	key := abs
	if code {
		key += "|c"
	}
	sumMu.Lock()
	c, ok := sumCache[key]
	sumMu.Unlock()
	if ok && c.size == st.Size() && c.mod.Equal(st.ModTime()) {
		return c.sum
	}
	var sum string
	if st.Size() > 2<<20 {
		sum = fmt.Sprintf("big:%d", st.Size())
	} else if b, err := os.ReadFile(abs); err != nil {
		sum = "-"
	} else {
		if code && !bytes.Contains(b[:min(len(b), 512)], []byte{0}) {
			b = normalize(b)
		}
		h := sha256.Sum256(b)
		sum = hex.EncodeToString(h[:8])
	}
	sumMu.Lock()
	sumCache[key] = fileSum{st.Size(), st.ModTime(), sum}
	sumMu.Unlock()
	return sum
}

// HashOf: the hash of a set of files of a unit; a missing pattern is part of it, so a deleted or
// renamed section changes the hash too.
func HashOf(root string, cov, missing []string) string {
	h := sha256.New()
	for _, f := range cov {
		h.Write([]byte(f + "\x00" + sumOf(filepath.Join(root, filepath.FromSlash(f)), codeExt[strings.ToLower(path.Ext(f))]) + "\n"))
	}
	for _, m := range missing {
		h.Write([]byte("?" + m + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// UnitReport: what the check found in one unit.
type UnitReport struct {
	Unit  Unit     `json:"unit"`
	Nodes int      `json:"nodes"`
	Stale []string `json:"stale,omitempty"` // the sources changed since the node was written
	// Unsealed: nodes without a hash yet (new, or written by hand).
	Unsealed    []string `json:"unsealed,omitempty"`
	Missing     []string `json:"missing,omitempty"`     // "node: path" - a path that matches nothing
	Uncovered   []string `json:"uncovered,omitempty"`   // code no node covers (collapsed to folders)
	NoTest      []string `json:"noTest,omitempty"`      // "node: invariant" without a test
	Unconfirmed []string `json:"unconfirmed,omitempty"` // nodes written from code, not confirmed by a human
	Partial     bool     `json:"partial,omitempty"`
	hashes      map[string]string
	files       []string
}

// Need: nodes whose text must be rewritten (or confirmed unchanged) before the map can be trusted.
func (r UnitReport) Need() []string { return append(append([]string{}, r.Stale...), r.Unsealed...) }

// Fresh: no node waits for a rewrite.
func (r UnitReport) Fresh() bool { return len(r.Stale) == 0 && len(r.Unsealed) == 0 }

// Hashes of the nodes at the time of the check.
func (r UnitReport) Hash(id string) string { return r.hashes[id] }

// Files of the unit seen by the check (for callers that look at coverage).
func (r UnitReport) Files() []string { return r.files }

// CheckUnit compares every node with its sources. No model, no git commands except the file list.
func CheckUnit(u Unit) UnitReport {
	rep := UnitReport{Unit: u, hashes: map[string]string{}}
	nodes := Load(u)
	rep.Nodes = len(nodes)
	files := listFiles(u.Path)
	rep.files = files
	rep.Partial = len(files) >= maxFiles
	cfg := u.Config()
	covered := map[string]bool{}
	for _, n := range nodes {
		if n.Status != "confirmed" {
			rep.Unconfirmed = append(rep.Unconfirmed, n.ID)
		}
		for _, in := range n.Invariants {
			if in.Test == "" {
				rep.NoTest = append(rep.NoTest, n.ID+": "+in.Text)
			}
		}
		if len(n.Paths) == 0 {
			continue
		}
		cov, miss := Expand(files, n.Paths)
		for _, f := range cov {
			covered[f] = true
		}
		for _, m := range miss {
			rep.Missing = append(rep.Missing, n.ID+": "+m)
		}
		cur := HashOf(u.Path, cov, miss)
		rep.hashes[n.ID] = cur
		switch {
		case n.Hash == "":
			rep.Unsealed = append(rep.Unsealed, n.ID)
		case n.Hash != cur:
			rep.Stale = append(rep.Stale, n.ID)
		}
	}
	if len(nodes) > 0 {
		rep.Uncovered = uncovered(u.Path, files, covered, cfg.Exclude)
	}
	return rep
}

// Check: every unit of the opened folder that has a map.
func Check(root string) []UnitReport {
	var out []UnitReport
	for _, u := range Discover(root) {
		if HasMap(u) {
			out = append(out, CheckUnit(u))
		}
	}
	return out
}

// uncovered: code files no node covers, collapsed to the highest folder that is uncovered entirely.
func uncovered(root string, files []string, covered map[string]bool, exclude []string) []string {
	total, unc := map[string]int{}, map[string]int{}
	var list []string
	for _, f := range files {
		if !isCode(f) || excluded(f, exclude) || tinyInit(root, f) {
			continue
		}
		list = append(list, f)
		for d := path.Dir(f); ; d = path.Dir(d) {
			total[d]++
			if !covered[f] {
				unc[d]++
			}
			if d == "." {
				break
			}
		}
	}
	set := map[string]bool{}
	for _, f := range list {
		if covered[f] {
			continue
		}
		top := f
		for d := path.Dir(f); ; d = path.Dir(d) {
			if unc[d] != total[d] {
				break
			}
			top = d
			if d == "." {
				break
			}
		}
		set[top] = true
	}
	out := make([]string, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	sort.Strings(out)
	if len(out) > 30 {
		out = append(out[:30], fmt.Sprintf("... and %d more", len(out)-30))
	}
	return out
}

// tinyInit: a package marker (__init__.py of a few lines) is plumbing, not a section.
func tinyInit(root, f string) bool {
	if path.Base(f) != "__init__.py" {
		return false
	}
	st, err := os.Stat(filepath.Join(root, filepath.FromSlash(f)))
	return err == nil && st.Size() < 600
}

func excluded(f string, exclude []string) bool {
	for _, e := range exclude {
		e = strings.TrimSuffix(strings.TrimSpace(e), "/")
		if e != "" && (f == e || strings.HasPrefix(f, e+"/")) {
			return true
		}
	}
	return false
}

// Touched: the nodes whose paths cover any of the changed files (relative to the unit).
func Touched(nodes []Node, changed []string) []string {
	var out []string
	for _, n := range nodes {
		if len(n.Paths) == 0 {
			continue
		}
		hit := false
		for _, p := range n.Paths {
			p = strings.TrimSuffix(strings.TrimPrefix(path.Clean(p), "./"), "/")
			for _, f := range changed {
				if f == p || strings.HasPrefix(f, p+"/") || (strings.ContainsAny(p, "*?") && globRe(p).MatchString(f)) {
					hit = true
				}
			}
		}
		if hit {
			out = append(out, n.ID)
		}
	}
	return out
}

// Seal stores the current hash in the given nodes (their text is up to date with the code).
// Returns the ids sealed. ids == nil seals every node that needs it.
func Seal(u Unit, ids []string) ([]string, error) {
	rep := CheckUnit(u)
	if ids == nil {
		ids = rep.Need()
	}
	var done []string
	for _, id := range ids {
		cur, ok := rep.hashes[id]
		if !ok {
			continue
		}
		p := u.NodePath(id)
		b, err := os.ReadFile(p)
		if err != nil {
			return done, err
		}
		if err := store.WriteAtomic(p, []byte(SetHash(string(b), cur))); err != nil {
			return done, err
		}
		done = append(done, id)
	}
	return done, nil
}

// Summary: one line per unit for chat and CLI.
func Summary(reps []UnitReport) string {
	var parts []string
	for _, r := range reps {
		s := fmt.Sprintf("%s: %d nodes", r.Unit.ID, r.Nodes)
		var bad []string
		if n := len(r.Stale) + len(r.Unsealed); n > 0 {
			bad = append(bad, fmt.Sprintf("%d stale", n))
		}
		if n := len(r.Missing); n > 0 {
			bad = append(bad, fmt.Sprintf("%d broken paths", n))
		}
		if n := len(r.Uncovered); n > 0 {
			bad = append(bad, fmt.Sprintf("%d uncovered areas", n))
		}
		if n := len(r.NoTest); n > 0 {
			bad = append(bad, fmt.Sprintf("%d invariants without a test", n))
		}
		if len(bad) == 0 {
			s += ", fresh"
		} else {
			s += ", " + strings.Join(bad, ", ")
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "; ")
}
