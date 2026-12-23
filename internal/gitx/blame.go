package gitx

import (
	"strconv"
	"strings"
)

// BlameLine: who last changed a line (Hash all zeros = not committed yet).
type BlameLine struct {
	Line    int    `json:"line"`
	Hash    string `json:"hash"`
	Author  string `json:"author"`
	Date    int64  `json:"date"` // unix seconds
	Summary string `json:"summary"`
}

// Blame annotates the working-tree file (the IDE "Annotate with Git Blame").
func (s *Service) Blame(root, rel string) ([]BlameLine, error) {
	out, err := git(root, "blame", "--porcelain", "--", rel)
	if err != nil {
		return nil, err
	}
	return parseBlame(out), nil
}

func parseBlame(out string) []BlameLine {
	type meta struct {
		author, summary string
		date            int64
	}
	metas := map[string]*meta{}
	var res []BlameLine
	var cur *BlameLine
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "\t") {
			if cur != nil {
				if m := metas[cur.Hash]; m != nil {
					cur.Author, cur.Date, cur.Summary = m.author, m.date, m.summary
				}
				res = append(res, *cur)
				cur = nil
			}
			continue
		}
		f := strings.Fields(l)
		if len(f) >= 3 && len(f[0]) == 40 {
			n, _ := strconv.Atoi(f[2])
			cur = &BlameLine{Line: n, Hash: f[0]}
			if metas[f[0]] == nil {
				metas[f[0]] = &meta{}
			}
			continue
		}
		if cur == nil {
			continue
		}
		m := metas[cur.Hash]
		switch {
		case strings.HasPrefix(l, "author "):
			m.author = strings.TrimPrefix(l, "author ")
		case strings.HasPrefix(l, "author-time "):
			m.date, _ = strconv.ParseInt(strings.TrimPrefix(l, "author-time "), 10, 64)
		case strings.HasPrefix(l, "summary "):
			m.summary = strings.TrimPrefix(l, "summary ")
		}
	}
	return res
}

// CommitFile: one file changed by a commit.
type CommitFile struct {
	Status string `json:"status"` // A M D R…
	Path   string `json:"path"`
	From   string `json:"from,omitempty"` // renames
}

type CommitInfo struct {
	Hash    string       `json:"hash"`
	Author  string       `json:"author"`
	Email   string       `json:"email"`
	Refs    []string     `json:"refs"` // branches and tags pointing at it ("HEAD -> main" → "HEAD", "main")
	Date    string       `json:"date"`
	Message string       `json:"message"`
	Parent  string       `json:"parent"`
	Files   []CommitFile `json:"files"`
}

// CommitDetails: message and changed files of a commit.
func (s *Service) CommitDetails(root, hash string) (CommitInfo, error) {
	out, err := git(root, "show", "--no-color", "--name-status", "--format=%H%x00%an%x00%aI%x00%P%x00%ae%x00%D%x00%B%x01", hash)
	if err != nil {
		return CommitInfo{}, err
	}
	head, files, _ := strings.Cut(out, "\x01")
	f := strings.SplitN(head, "\x00", 7)
	if len(f) < 7 {
		return CommitInfo{}, nil
	}
	ci := CommitInfo{Hash: f[0], Author: f[1], Date: f[2], Email: f[4], Message: strings.TrimSpace(f[6]), Files: []CommitFile{}, Refs: []string{}}
	for _, r := range strings.Split(f[5], ",") {
		for _, x := range strings.Split(strings.TrimSpace(r), " -> ") {
			if x = strings.TrimPrefix(strings.TrimSpace(x), "tag: "); x != "" {
				ci.Refs = append(ci.Refs, x)
			}
		}
	}
	if p := strings.Fields(f[3]); len(p) > 0 {
		ci.Parent = p[0]
	}
	for _, l := range strings.Split(files, "\n") {
		p := strings.Split(strings.TrimSpace(l), "\t")
		if len(p) < 2 {
			continue
		}
		cf := CommitFile{Status: p[0][:1], Path: p[len(p)-1]}
		if len(p) == 3 {
			cf.From = p[1]
		}
		ci.Files = append(ci.Files, cf)
	}
	return ci, nil
}

// FileAt: a file's content at a revision ("" when it did not exist there).
func (s *Service) FileAt(root, rev, rel string) string {
	if rev == "" {
		return ""
	}
	out, err := git(root, "show", rev+":"+rel)
	if err != nil {
		return ""
	}
	return out
}
