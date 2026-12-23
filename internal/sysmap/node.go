package sysmap

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"selfide/internal/store"
)

// Invariant: a business rule of a section and the test that proves it ("" = no test yet).
type Invariant struct {
	Text string `json:"text"`
	Test string `json:"test,omitempty"`
}

// Node: one section of the product. Its id is the folder path inside the map ("shipments/kenya").
type Node struct {
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Paths []string `json:"paths,omitempty"` // code of the section, relative to the unit: files, folders, globs
	Dims  []string `json:"dims,omitempty"`  // dimensions that cross the section
	Links []string `json:"links,omitempty"` // related nodes ("id" or "unit:id")
	// Status: "confirmed" (a human agreed) or "inferred" (written from code, not yet confirmed).
	Status     string      `json:"status,omitempty"`
	Hash       string      `json:"hash,omitempty"` // hash of Paths' sources when the node was last written
	Body       string      `json:"body,omitempty"`
	Invariants []Invariant `json:"invariants,omitempty"`
}

// Parent: the id of the enclosing node ("" for a top-level one).
func (n Node) Parent() string {
	if i := strings.LastIndex(n.ID, "/"); i >= 0 {
		return n.ID[:i]
	}
	return ""
}

var (
	testRe       = regexp.MustCompile(`\s*\[(?:test|тест):\s*([^\]]*)\]\s*$`)
	invHeadRe    = regexp.MustCompile(`(?im)^##\s*(invariants|инварианты)\s*$`)
	validNodeRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(/[A-Za-z0-9][A-Za-z0-9._-]*)*$`)
	headingAfter = regexp.MustCompile(`(?m)^##\s`)
)

// ValidID: a node id is a relative path of plain segments.
func ValidID(id string) bool { return validNodeRe.MatchString(id) }

func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(strings.Trim(strings.TrimSpace(p), "`\"'")); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Parse reads a _node.md: a "---" header of "key: value" lines (a list may be comma-separated or
// "- item" lines below its key), a short body, and an optional "## Invariants" list.
func Parse(id, text string) Node {
	n := Node{ID: id}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	body := text
	if strings.HasPrefix(text, "---\n") {
		if i := strings.Index(text[4:], "\n---"); i >= 0 {
			fm := text[4 : 4+i]
			body = strings.TrimLeft(text[4+i+4:], "\n")
			key := ""
			for _, line := range strings.Split(fm, "\n") {
				t := strings.TrimSpace(line)
				if strings.HasPrefix(t, "- ") && key != "" {
					setField(&n, key, strings.TrimSpace(t[2:]), true)
					continue
				}
				k, v, ok := strings.Cut(line, ":")
				if !ok {
					continue
				}
				key = strings.ToLower(strings.TrimSpace(k))
				setField(&n, key, strings.TrimSpace(v), false)
			}
		}
	}
	main, inv := body, ""
	if loc := invHeadRe.FindStringIndex(body); loc != nil {
		main, inv = body[:loc[0]], body[loc[1]:]
		if m := headingAfter.FindStringIndex(inv); m != nil {
			inv = inv[:m[0]]
		}
	}
	n.Body = strings.TrimSpace(main)
	for _, line := range strings.Split(inv, "\n") {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, "- ") && !strings.HasPrefix(t, "* ") {
			continue
		}
		t = strings.TrimSpace(t[2:])
		in := Invariant{Text: t}
		if m := testRe.FindStringSubmatch(t); m != nil {
			in.Text = strings.TrimSpace(strings.TrimSuffix(t, m[0]))
			if tv := strings.TrimSpace(m[1]); tv != "" && tv != "-" && !strings.EqualFold(tv, "none") && !strings.EqualFold(tv, "нет") {
				in.Test = tv
			}
		}
		if in.Text != "" {
			n.Invariants = append(n.Invariants, in)
		}
	}
	return n
}

func setField(n *Node, key, v string, item bool) {
	add := func(dst *[]string) {
		if item {
			if v = strings.TrimSpace(strings.Trim(v, "`\"'")); v != "" {
				*dst = append(*dst, v)
			}
			return
		}
		*dst = append(*dst, splitList(v)...)
	}
	switch key {
	case "title", "название":
		n.Title = strings.Trim(v, "\"'")
	case "paths", "path", "код":
		add(&n.Paths)
	case "dims", "dimensions", "измерения":
		add(&n.Dims)
	case "links", "связи":
		add(&n.Links)
	case "status":
		n.Status = strings.ToLower(v)
	case "hash":
		n.Hash = v
	}
}

// Render writes a node in the canonical form.
func Render(n Node) string {
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("title: " + n.Title + "\n")
	if len(n.Paths) > 0 {
		b.WriteString("paths: " + strings.Join(n.Paths, ", ") + "\n")
	}
	if len(n.Dims) > 0 {
		b.WriteString("dims: " + strings.Join(n.Dims, ", ") + "\n")
	}
	if len(n.Links) > 0 {
		b.WriteString("links: " + strings.Join(n.Links, ", ") + "\n")
	}
	st := n.Status
	if st == "" {
		st = "inferred"
	}
	b.WriteString("status: " + st + "\n")
	if n.Hash != "" {
		b.WriteString("hash: " + n.Hash + "\n")
	}
	b.WriteString("---\n")
	if n.Body != "" {
		b.WriteString(n.Body + "\n")
	}
	if len(n.Invariants) > 0 {
		b.WriteString("\n## Invariants\n")
		for _, in := range n.Invariants {
			line := "- " + in.Text
			if in.Test != "" {
				line += " [test: " + in.Test + "]"
			}
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

// SetKey rewrites one header line of a node file (or adds it), leaving the rest byte for byte.
func SetKey(text, key, val string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	line := key + ": " + val
	if strings.HasPrefix(text, "---\n") {
		if i := strings.Index(text[4:], "\n---"); i >= 0 {
			fm := strings.Split(text[4:4+i], "\n")
			done := false
			for j, l := range fm {
				if k, _, ok := strings.Cut(l, ":"); ok && strings.EqualFold(strings.TrimSpace(k), key) {
					fm[j], done = line, true
				}
			}
			if !done {
				fm = append(fm, line)
			}
			return "---\n" + strings.Join(fm, "\n") + text[4+i:]
		}
	}
	return "---\n" + line + "\n---\n" + text
}

// SetHash: the hash line of a node file.
func SetHash(text, hash string) string { return SetKey(text, "hash", hash) }

// NodePath: the file of a node.
func (u Unit) NodePath(id string) string {
	return filepath.Join(u.MapDir(), filepath.FromSlash(id), NodeFile)
}

// Load reads every node of the unit, sorted by id.
func Load(u Unit) []Node {
	var out []Node
	base := u.MapDir()
	_ = filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != NodeFile {
			return nil
		}
		rel, e := filepath.Rel(base, filepath.Dir(p))
		if e != nil || rel == "." {
			return nil
		}
		b, e := os.ReadFile(p)
		if e != nil {
			return nil
		}
		out = append(out, Parse(filepath.ToSlash(rel), string(b)))
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Write saves one node atomically.
func Write(u Unit, n Node) error {
	if !ValidID(n.ID) {
		return os.ErrInvalid
	}
	p := u.NodePath(n.ID)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return store.WriteAtomic(p, []byte(Render(n)))
}

// WriteText saves a node file as it is (an updater's output), after checking it parses.
func WriteText(u Unit, id, text string) error {
	if !ValidID(id) || strings.TrimSpace(Parse(id, text).Title) == "" {
		return os.ErrInvalid
	}
	p := u.NodePath(id)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return store.WriteAtomic(p, []byte(strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n")+"\n"))
}

func baseOf(id string) string { return path.Base(id) }

func readFile(p string) (string, error) {
	b, err := os.ReadFile(p)
	return string(b), err
}
