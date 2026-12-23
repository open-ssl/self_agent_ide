// Package codeindex: deterministic code navigation (tier 0, no LLM): declarations found by
// per-language patterns, so the agent can jump to a symbol instead of reading whole files.
package codeindex

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Symbol is one declaration.
type Symbol struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	File string `json:"file"` // relative to the root
	Line int    `json:"line"`
	Text string `json:"text"` // the declaration line, trimmed
}

type rule struct {
	re   *regexp.Regexp
	kind string
}

var (
	goRules = []rule{
		{regexp.MustCompile(`^func\s+\([^)]*\)\s*([A-Za-z_]\w*)`), "method"},
		{regexp.MustCompile(`^func\s+([A-Za-z_]\w*)`), "func"},
		{regexp.MustCompile(`^type\s+([A-Za-z_]\w*)`), "type"},
		{regexp.MustCompile(`^(?:var|const)\s+([A-Za-z_]\w*)`), "var"},
	}
	tsRules = []rule{
		{regexp.MustCompile(`^\s*(?:export\s+)?(?:default\s+)?(?:async\s+)?function\*?\s+([A-Za-z_$][\w$]*)`), "func"},
		{regexp.MustCompile(`^\s*(?:export\s+)?(?:default\s+)?(?:abstract\s+)?class\s+([A-Za-z_$][\w$]*)`), "class"},
		{regexp.MustCompile(`^\s*(?:export\s+)?(?:interface|type|enum)\s+([A-Za-z_$][\w$]*)`), "type"},
		{regexp.MustCompile(`^(?:export\s+)?(?:const|let|var)\s+([A-Za-z_$][\w$]*)`), "var"},
	}
	pyRules = []rule{
		{regexp.MustCompile(`^\s*(?:async\s+)?def\s+([A-Za-z_]\w*)`), "func"},
		{regexp.MustCompile(`^\s*class\s+([A-Za-z_]\w*)`), "class"},
	}
	byExt = map[string][]rule{
		".go": goRules, ".ts": tsRules, ".tsx": tsRules, ".js": tsRules, ".jsx": tsRules, ".mjs": tsRules,
		".py": pyRules,
	}
	skipDirs = map[string]bool{".git": true, "node_modules": true, "vendor": true, "dist": true, "build": true,
		"__pycache__": true, ".venv": true, "venv": true, "bin": true, "dist-web": true, "dist-wails": true}
)

const maxFileSize = 1 << 20

func fileSymbols(path, rel string) []Symbol {
	rules := byExt[strings.ToLower(filepath.Ext(path))]
	if rules == nil {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []Symbol
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), maxFileSize)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		for _, r := range rules {
			if m := r.re.FindStringSubmatch(line); m != nil {
				t := strings.TrimSpace(line)
				if len(t) > 160 {
					t = t[:160]
				}
				out = append(out, Symbol{Name: m[1], Kind: r.kind, File: rel, Line: n, Text: t})
				break
			}
		}
	}
	return out
}

// inside resolves p against root and refuses paths outside it.
func inside(root, p string) (string, error) {
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	p = filepath.Clean(p)
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("path is outside the project")
	}
	return p, nil
}

// Outline lists the declarations of one file.
func Outline(root, file string) ([]Symbol, error) {
	p, err := inside(root, file)
	if err != nil {
		return nil, err
	}
	if st, err := os.Stat(p); err != nil || st.IsDir() || st.Size() > maxFileSize {
		return nil, fmt.Errorf("cannot outline %s", file)
	}
	rel, _ := filepath.Rel(root, p)
	return fileSymbols(p, rel), nil
}

// FindSymbol finds declarations named name (exact, or prefix when exact finds nothing).
func FindSymbol(root, name string, limit int) ([]Symbol, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("name is required")
	}
	var exact, prefix []Symbol
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if byExt[strings.ToLower(filepath.Ext(p))] == nil {
			return nil
		}
		if info, err := d.Info(); err != nil || info.Size() > maxFileSize {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		for _, s := range fileSymbols(p, rel) {
			if s.Name == name {
				exact = append(exact, s)
			} else if strings.HasPrefix(s.Name, name) {
				prefix = append(prefix, s)
			}
		}
		if len(exact) >= limit {
			return filepath.SkipAll
		}
		return nil
	})
	out := exact
	if len(out) == 0 {
		out = prefix
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, err
}

// Format renders symbols as compact text lines for the agent.
func Format(list []Symbol) string {
	if len(list) == 0 {
		return "No declarations found."
	}
	var b strings.Builder
	for _, s := range list {
		fmt.Fprintf(&b, "%s:%d %s %s — %s\n", s.File, s.Line, s.Kind, s.Name, s.Text)
	}
	return b.String()
}
