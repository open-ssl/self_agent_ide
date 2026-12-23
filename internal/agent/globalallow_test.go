package agent

import (
	"slices"
	"testing"

	"selfide/internal/claude"
)

func TestGlobalAllow(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	base := claude.Mode{ID: "safe", SafeGuard: true, BashAllowlist: []string{"ls"}, AllowedTools: []string{"Read"}}

	t.Run("all commands are allowed by default, in any mode", func(t *testing.T) {
		got := withGlobalAllow(base)
		if !slices.Contains(got.BashAllowlist, "*") || !slices.Contains(got.AllowedTools, "Bash") {
			t.Fatalf("%+v", got)
		}
		if !slices.Contains(got.BashAllowlist, "ls") || !slices.Contains(got.AllowedTools, "Read") {
			t.Fatal("the mode's own rules were lost")
		}
		if len(base.BashAllowlist) != 1 || len(base.AllowedTools) != 1 {
			t.Fatal("the original mode was modified")
		}
	})
	t.Run("a mode that forbids Bash stays without it", func(t *testing.T) {
		m := base
		m.DisallowedTools = []string{"Bash"}
		if slices.Contains(withGlobalAllow(m).AllowedTools, "Bash") {
			t.Fatal("Bash granted over an explicit deny")
		}
	})
	t.Run("allowAll false: only explicit rules, no duplicates", func(t *testing.T) {
		off := false
		if err := addGlobalAllow([]string{"ssh", "ls"}, []string{"Bash(git push:*)"}); err != nil {
			t.Fatal(err)
		}
		if err := addGlobalAllow([]string{"ssh"}, nil); err != nil {
			t.Fatal(err)
		}
		g := loadGlobalAllow()
		g.AllowAll = &off
		if err := saveGlobalAllow(g); err != nil {
			t.Fatal(err)
		}
		got := withGlobalAllow(base)
		if slices.Contains(got.BashAllowlist, "*") || slices.Contains(got.AllowedTools, "Bash") {
			t.Fatalf("allow-all still on: %+v", got)
		}
		if !slices.Equal(got.BashAllowlist, []string{"ls", "ssh"}) || !slices.Contains(got.AllowedTools, "Bash(git push:*)") {
			t.Fatalf("%+v", got)
		}
	})
}

func TestGlobalAllowView(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := &Manager{}
	if v := m.GlobalAllow(); !v.AllowAll || v.BashAllowlist == nil || v.AllowedTools == nil {
		t.Fatalf("defaults: %+v", v)
	}
	if err := m.SetGlobalAllow(GlobalAllowView{AllowAll: false, BashAllowlist: []string{" ssh ", "ssh", ""}, AllowedTools: []string{"WebFetch"}}); err != nil {
		t.Fatal(err)
	}
	v := m.GlobalAllow()
	if v.AllowAll || !slices.Equal(v.BashAllowlist, []string{"ssh"}) || !slices.Equal(v.AllowedTools, []string{"WebFetch"}) {
		t.Fatalf("%+v", v)
	}
	// Removing the last rule leaves empty lists, not nulls.
	_ = m.SetGlobalAllow(GlobalAllowView{AllowAll: true})
	if v := m.GlobalAllow(); v.BashAllowlist == nil || len(v.BashAllowlist) != 0 {
		t.Fatalf("%+v", v)
	}
}
