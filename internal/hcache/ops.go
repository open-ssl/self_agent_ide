package hcache

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Asker is a local model rung: returns the answer and its source ("ollama:…", "apple").
type Asker func(ctx context.Context, prompt string) (string, string, error)

// Op is one independent operation of a batch.
type Op struct {
	Op      string `json:"op"` // read | grep | symbol
	Path    string `json:"path,omitempty"`
	Offset  int    `json:"offset,omitempty"` // read: first line, 1-based
	Limit   int    `json:"limit,omitempty"`  // read: lines (default 400)
	Pattern string `json:"pattern,omitempty"`
	Glob    string `json:"glob,omitempty"` // grep: file name glob, e.g. *.go
	Name    string `json:"name,omitempty"` // symbol
}

// Engine runs ops against one project root.
type Engine struct {
	Root    string
	Store   Store
	Session *Session
	Symbols func(root, name string) string // optional: codeindex lookup
	Ask     Asker                          // optional local model
	st      Stats
}

// Stats so far.
func (e *Engine) Stats() Stats { return e.st }

const (
	defaultLimit  = 400
	maxFileBytes  = 2 << 20
	grepMaxLines  = 120
	prepareInline = 4000 // inputs up to this size are returned raw, no model
	prepareMaxIn  = 40000
	prepareMaxOut = 8000
)

func (e *Engine) abs(p string) (string, error) {
	full := p
	if !filepath.IsAbs(p) {
		full = filepath.Join(e.Root, p)
	}
	full = filepath.Clean(full)
	rel, err := filepath.Rel(e.Root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path outside the project: %s", p)
	}
	return full, nil
}

// lookup serves key from disk when the stamp matches; keeps the counters.
func (e *Engine) lookup(key, stamp string) (string, bool) {
	if b, ok := e.Store.Get(key, stamp); ok {
		e.st.Hits++
		return b, true
	}
	e.st.Misses++
	if e.Store.Dir != "" {
		if _, err := os.Stat(e.Store.path(key)); err == nil {
			e.st.Invalidated++ // an entry was there, built from other state
		}
	}
	return "", false
}

// shown wraps a body: the first time in this turn it is returned in full, later only a pointer.
func (e *Engine) shown(key, stamp, head, body string) string {
	tag := Short(key)
	if e.Session != nil && e.Session.Shown(key, stamp) {
		e.st.Repeats++
		return fmt.Sprintf("%s key=%s unchanged, already given above in this turn", head, tag)
	}
	return fmt.Sprintf("%s key=%s\n%s", head, tag, body)
}

// Read returns numbered lines of a file range.
func (e *Engine) Read(path string, offset, limit int) string {
	full, err := e.abs(path)
	if err != nil {
		return "error: " + err.Error()
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return "error: " + err.Error()
	}
	if len(data) > maxFileBytes {
		return fmt.Sprintf("error: %s is %d bytes; read a narrower range with Read", path, len(data))
	}
	if offset < 1 {
		offset = 1
	}
	if limit < 1 {
		limit = defaultLimit
	}
	key := Sum("read", path, fmt.Sprint(offset), fmt.Sprint(limit))
	stamp := Sum(string(data)) // content hash: any edit invalidates every range of the file
	head := fmt.Sprintf("read %s:%d+%d", path, offset, limit)
	if body, ok := e.lookup(key, stamp); ok {
		return e.shown(key, stamp, head+" (cached)", body)
	}
	lines := strings.Split(string(data), "\n")
	if offset > len(lines) {
		return fmt.Sprintf("error: %s has %d lines", path, len(lines))
	}
	end := min(offset-1+limit, len(lines))
	var b strings.Builder
	for i := offset - 1; i < end; i++ {
		fmt.Fprintf(&b, "%d\t%s\n", i+1, lines[i])
	}
	if end < len(lines) {
		fmt.Fprintf(&b, "… %d more lines (offset %d)\n", len(lines)-end, end+1)
	}
	e.Store.Put(key, stamp, b.String())
	e.st.RawChars += len(data)
	return e.shown(key, stamp, head, b.String())
}

var skipDirs = map[string]bool{".git": true, "node_modules": true, "dist": true, "build": true, "vendor": true, "dist-wails": true, ".self_ide": true}

// candidates: files under root (or under sub) matching the glob, with a stamp of path+size+mtime.
func (e *Engine) candidates(sub, glob string) (files []string, stamp string) {
	start := e.Root
	if sub != "" {
		if p, err := e.abs(sub); err == nil {
			start = p
		}
	}
	var meta []string
	_ = filepath.WalkDir(start, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] && p != start {
				return filepath.SkipDir
			}
			return nil
		}
		if glob != "" {
			if ok, _ := filepath.Match(glob, d.Name()); !ok {
				return nil
			}
		}
		info, err := d.Info()
		if err != nil || info.Size() > maxFileBytes {
			return nil
		}
		rel, _ := filepath.Rel(e.Root, p)
		files = append(files, rel)
		meta = append(meta, fmt.Sprintf("%s|%d|%d", rel, info.Size(), info.ModTime().UnixNano()))
		return nil
	})
	sort.Strings(files)
	sort.Strings(meta)
	return files, Sum(meta...)
}

// Grep searches files for a regexp; matches are file:line:text, capped.
func (e *Engine) Grep(pattern, sub, glob string) string {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "error: bad pattern: " + err.Error()
	}
	files, stamp := e.candidates(sub, glob)
	key := Sum("grep", pattern, sub, glob)
	head := fmt.Sprintf("grep %q %s %s", pattern, sub, glob)
	if body, ok := e.lookup(key, stamp); ok {
		return e.shown(key, stamp, head+" (cached)", body)
	}
	var b strings.Builder
	n := 0
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(e.Root, f))
		if err != nil || strings.IndexByte(string(data[:min(len(data), 512)]), 0) >= 0 {
			continue
		}
		for i, ln := range strings.Split(string(data), "\n") {
			if re.MatchString(ln) {
				if n++; n <= grepMaxLines {
					t := strings.TrimSpace(ln)
					if len(t) > 200 {
						t = t[:200] + "…"
					}
					fmt.Fprintf(&b, "%s:%d: %s\n", f, i+1, t)
				}
			}
		}
	}
	if n > grepMaxLines {
		fmt.Fprintf(&b, "… %d more matches; narrow the pattern or path\n", n-grepMaxLines)
	}
	if n == 0 {
		b.WriteString("no matches\n")
	}
	e.Store.Put(key, stamp, b.String())
	return e.shown(key, stamp, head, b.String())
}

// Batch runs independent ops in one call. Ops are never chained: the result of one is not an
// input of another (the agent issues a second batch for dependent steps).
func (e *Engine) Batch(ops []Op) string {
	var parts []string
	for i, op := range ops {
		var r string
		switch op.Op {
		case "read":
			r = e.Read(op.Path, op.Offset, op.Limit)
		case "grep":
			r = e.Grep(op.Pattern, op.Path, op.Glob)
		case "symbol":
			if e.Symbols == nil {
				r = "error: symbol lookup is off"
			} else {
				r = "symbol " + op.Name + "\n" + e.Symbols(e.Root, op.Name)
			}
		default:
			r = fmt.Sprintf("error: unknown op %q (read|grep|symbol)", op.Op)
		}
		e.st.Calls++
		parts = append(parts, fmt.Sprintf("## %d. %s", i+1, r))
	}
	out := strings.Join(parts, "\n")
	e.st.OutChars = len(out)
	return out + "\n" + e.st.Footer()
}

type span struct {
	File  string `json:"file"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

// Prepare gathers what a task needs from the listed files. A local model only chooses line
// ranges; the returned text is always the real lines of the files (with sources and hashes), so
// nothing is paraphrased or invented. Small inputs are returned whole without a model. When no
// model is available or its answer is unusable, a deterministic keyword selection is returned
// and Fallback is set: the agent should then verify with Read/Grep.
func (e *Engine) Prepare(task string, files []string) string {
	var srcs []fileView
	var hashes []string
	total := 0
	for _, f := range files {
		full, err := e.abs(f)
		if err != nil {
			continue
		}
		data, err := os.ReadFile(full)
		if err != nil || len(data) > maxFileBytes {
			continue
		}
		s := fileView{f, strings.Split(string(data), "\n"), Short(Sum(string(data)))}
		srcs = append(srcs, s)
		hashes = append(hashes, f+"@"+s.Hash)
		total += len(data)
	}
	if len(srcs) == 0 {
		return "error: no readable files\n" + e.st.Footer()
	}
	e.st.Calls += len(srcs) // the reads the agent did not have to make
	model := ""
	if e.Ask != nil {
		model = "ask"
	}
	key := Sum("prepare", task, model)
	stamp := Sum(hashes...)
	head := fmt.Sprintf("prepare %q from %d files", task, len(srcs))
	if body, ok := e.lookup(key, stamp); ok {
		e.st.OutChars = len(body)
		out := e.shown(key, stamp, head+" (cached)", body)
		return out + "\n" + e.st.Footer()
	}
	e.st.RawChars = total
	var picked []span
	source := "raw"
	if total <= prepareInline {
		for _, s := range srcs {
			picked = append(picked, span{s.Path, 1, len(s.Lines)})
		}
	} else {
		if e.Ask != nil {
			picked, source = e.askSpans(task, srcs)
		}
		if len(picked) == 0 {
			e.st.Fallback = true
			picked, source = keywordSpans(task, srcs), "rules"
		}
	}
	var b strings.Builder
	for _, sp := range picked {
		for _, s := range srcs {
			if s.Path != sp.File {
				continue
			}
			fmt.Fprintf(&b, "--- %s:%d-%d (file@%s)\n", s.Path, sp.Start, sp.End, s.Hash)
			for i := sp.Start - 1; i < sp.End && i < len(s.Lines); i++ {
				fmt.Fprintf(&b, "%d\t%s\n", i+1, s.Lines[i])
			}
		}
	}
	body := b.String()
	if len(body) > prepareMaxOut*2 {
		body = body[:prepareMaxOut*2] + "\n…[cut]\n"
	}
	if e.st.Fallback {
		body = "NOTE: local selection unavailable or unreliable; keyword-based lines only. Verify with Read/Grep before relying on completeness.\n" + body
	}
	if source != "raw" && source != "rules" {
		e.st.Local = source
	}
	if !e.st.Fallback { // a fallback answer is not cached: a model may be up next time
		e.Store.Put(key, stamp, body)
	}
	e.st.OutChars = len(body)
	out := e.shown(key, stamp, head+" via "+source, body)
	return out + "\n" + e.st.Footer()
}

type fileView struct {
	Path  string
	Lines []string
	Hash  string
}

var wordRe = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]{3,}`)

// keywordSpans: ±3 lines around lines containing a task word (deterministic, no model).
func keywordSpans(task string, files []fileView) []span {
	words := map[string]bool{}
	for _, w := range wordRe.FindAllString(strings.ToLower(task), -1) {
		words[w] = true
	}
	var out []span
	for _, f := range files {
		var cur *span
		for i, ln := range f.Lines {
			l := strings.ToLower(ln)
			hit := false
			for w := range words {
				if strings.Contains(l, w) {
					hit = true
					break
				}
			}
			if !hit {
				continue
			}
			a, z := max(1, i+1-3), min(len(f.Lines), i+1+3)
			if cur != nil && a <= cur.End+1 {
				cur.End = z
				continue
			}
			out = append(out, span{f.Path, a, z})
			cur = &out[len(out)-1]
		}
	}
	return out
}

// askSpans: the local model picks line ranges. Out-of-range, unknown-file or empty answers are
// rejected (nil), which sends the caller to the deterministic fallback.
func (e *Engine) askSpans(task string, files []fileView) ([]span, string) {
	var in strings.Builder
	for _, f := range files {
		fmt.Fprintf(&in, "### %s\n", f.Path)
		for i, ln := range f.Lines {
			if in.Len() > prepareMaxIn {
				break
			}
			fmt.Fprintf(&in, "%d\t%s\n", i+1, ln)
		}
	}
	prompt := "Task: " + task + "\nChoose the line ranges of the files below that are needed for the task. " +
		`Reply with JSON only: {"spans":[{"file":"path","start":1,"end":20}]}. Max 12 spans, each at most 80 lines.` + "\n" + in.String()
	ans, src, err := e.Ask(context.Background(), prompt)
	if err != nil {
		return nil, ""
	}
	i, j := strings.Index(ans, "{"), strings.LastIndex(ans, "}")
	if i < 0 || j < i {
		return nil, ""
	}
	var p struct {
		Spans []span `json:"spans"`
	}
	if json.Unmarshal([]byte(ans[i:j+1]), &p) != nil {
		return nil, ""
	}
	size := map[string]int{}
	for _, f := range files {
		size[f.Path] = len(f.Lines)
	}
	var out []span
	for _, sp := range p.Spans {
		n, ok := size[sp.File]
		if !ok || sp.Start < 1 || sp.End < sp.Start || sp.End > n {
			return nil, "" // one bad span makes the whole answer unreliable
		}
		out = append(out, sp)
	}
	if len(out) == 0 || len(out) > 12 {
		return nil, ""
	}
	return out, src
}
