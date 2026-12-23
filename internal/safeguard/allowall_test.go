package safeguard

import "testing"

// "Allow ssh once" must cover every host, not just the one that was blocked.
func TestAllowSuggestionHostFirst(t *testing.T) {
	for cmd, want := range map[string]string{
		"ssh raf 'cd ~/x && ls'":         "ssh",
		"ssh dev2 uptime":                "ssh",
		"scp a.txt raf:/tmp":             "scp",
		"curl https://example.com":       "curl",
		"git push origin main":           "git push",
		"docker exec app ls":             "docker exec",
		"FOO=1 ssh -p 2222 raf hostname": "ssh",
	} {
		if got := AllowSuggestion(cmd); got != want {
			t.Errorf("%q → %q, want %q", cmd, got, want)
		}
	}
}

// The "*" entry (all commands allowed) lets any command through, but the hard blocks stay.
func TestAllowAllKeepsHardBlocks(t *testing.T) {
	allow := []string{"*"}
	for _, c := range []string{
		`ssh myhost 'cd ~/app-staging && grep -rIn "x" . | head -5'`,
		"ssh other-host uptime",
		"kubectl get pods",
	} {
		if r := Classify(c, allow); !r.Allow {
			t.Errorf("%q blocked: %s", c, r.Reason)
		}
	}
	for _, c := range []string{"rm -rf /tmp/x", "echo hi > /tmp/f"} {
		if r := Classify(c, allow); r.Allow {
			t.Errorf("%q must stay blocked", c)
		}
	}
}
