package agent

import (
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"selfide/internal/claude"
	"selfide/internal/store"
)

// Rules the user allowed "in all modes" (~/.self_ide/permissions.json). Unlike a mode's own
// lists they apply to every mode of every workspace.
type globalAllow struct {
	BashAllowlist []string `json:"bashAllowlist"`
	AllowedTools  []string `json:"allowedTools"`
	// AllowAll: every shell command runs without asking in any mode (default on; false = off).
	// The Safe hook's hard blocks (rm, system changes, writes to files) still apply.
	AllowAll *bool `json:"allowAll,omitempty"`
}

var globalAllowMu sync.Mutex

func globalAllowFile() string { return filepath.Join(store.AppDir(), "permissions.json") }

func loadGlobalAllow() globalAllow {
	var g globalAllow
	store.ReadJSON(globalAllowFile(), &g)
	return g
}

func saveGlobalAllow(g globalAllow) error {
	globalAllowMu.Lock()
	defer globalAllowMu.Unlock()
	return store.WriteJSON(globalAllowFile(), g)
}

func addGlobalAllow(bash, tools []string) error {
	globalAllowMu.Lock()
	defer globalAllowMu.Unlock()
	g := loadGlobalAllow()
	for _, v := range bash {
		if !slices.Contains(g.BashAllowlist, v) {
			g.BashAllowlist = append(g.BashAllowlist, v)
		}
	}
	for _, v := range tools {
		if !slices.Contains(g.AllowedTools, v) {
			g.AllowedTools = append(g.AllowedTools, v)
		}
	}
	return store.WriteJSON(globalAllowFile(), g)
}

// withGlobalAllow adds the all-modes rules to a mode (no duplicates, mode's own lists untouched).
func withGlobalAllow(mode claude.Mode) claude.Mode {
	g := loadGlobalAllow()
	add := func(own, extra []string) []string {
		out := slices.Clone(own)
		for _, v := range extra {
			if !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
		return out
	}
	mode.BashAllowlist = add(mode.BashAllowlist, g.BashAllowlist)
	mode.AllowedTools = add(mode.AllowedTools, g.AllowedTools)
	if g.AllowAll == nil || *g.AllowAll {
		mode.BashAllowlist = add(mode.BashAllowlist, []string{"*"})
		if !slices.Contains(mode.DisallowedTools, "Bash") {
			mode.AllowedTools = add(mode.AllowedTools, []string{"Bash"})
		}
	}
	return mode
}

// GlobalAllowView: the all-modes rules as the settings screen shows and edits them.
type GlobalAllowView struct {
	AllowAll      bool     `json:"allowAll"`
	BashAllowlist []string `json:"bashAllowlist"`
	AllowedTools  []string `json:"allowedTools"`
}

func (m *Manager) GlobalAllow() GlobalAllowView {
	g := loadGlobalAllow()
	return GlobalAllowView{AllowAll: g.AllowAll == nil || *g.AllowAll, BashAllowlist: nonNil(g.BashAllowlist), AllowedTools: nonNil(g.AllowedTools)}
}

func (m *Manager) SetGlobalAllow(v GlobalAllowView) error {
	clean := func(l []string) []string {
		var out []string
		for _, s := range l {
			if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
		return out
	}
	all := v.AllowAll
	return saveGlobalAllow(globalAllow{BashAllowlist: clean(v.BashAllowlist), AllowedTools: clean(v.AllowedTools), AllowAll: &all})
}

func nonNil(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}
