// Package projects: recent projects (own list plus JetBrains ones).
package projects

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"selfide/internal/store"
)

type Recent struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	OpenedAt int64  `json:"openedAt"`
	Source   string `json:"source"`
	Exists   bool   `json:"exists"`
}

var (
	entryRe   = regexp.MustCompile(`(?s)<entry key="([^"]+)">(.*?)</entry>`)
	tsRe      = regexp.MustCompile(`name="(?:activationTimestamp|projectOpenTimestamp)" value="(\d+)"`)
	productRe = regexp.MustCompile(`\d.*$`)
)

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// JetBrains reads recent projects of all installed JetBrains IDEs.
func JetBrains() []Recent {
	dir := filepath.Join(store.Home(), "Library", "Application Support", "JetBrains")
	products, _ := os.ReadDir(dir)
	out := []Recent{}
	for _, p := range products {
		xml, err := os.ReadFile(filepath.Join(dir, p.Name(), "options", "recentProjects.xml"))
		if err != nil {
			continue
		}
		for _, m := range entryRe.FindAllStringSubmatch(string(xml), -1) {
			path := strings.ReplaceAll(m[1], "$USER_HOME$", store.Home())
			var ts int64
			if t := tsRe.FindStringSubmatch(m[2]); t != nil {
				ts, _ = strconv.ParseInt(t[1], 10, 64)
			}
			out = append(out, Recent{path, filepath.Base(path), ts, productRe.ReplaceAllString(p.Name(), ""), exists(path)})
		}
	}
	return out
}

// Merge: own recents first (order = recency), then JetBrains ones, de-duplicated by path.
func Merge(own []string, jb []Recent, hidden []string) []Recent {
	seen := map[string]bool{}
	for _, h := range hidden {
		seen[h] = true
	}
	res := []Recent{}
	now := time.Now().UnixMilli()
	for i, p := range own {
		if seen[p] {
			continue
		}
		seen[p] = true
		at := now - int64(i)
		for _, j := range jb {
			if j.Path == p && j.OpenedAt > at {
				at = j.OpenedAt
			}
		}
		res = append(res, Recent{p, filepath.Base(p), at, "self_ide", exists(p)})
	}
	sorted := append([]Recent(nil), jb...)
	sort.SliceStable(sorted, func(a, b int) bool { return sorted[a].OpenedAt > sorted[b].OpenedAt })
	for _, j := range sorted {
		if !seen[j.Path] {
			seen[j.Path] = true
			res = append(res, j)
		}
	}
	return res
}
