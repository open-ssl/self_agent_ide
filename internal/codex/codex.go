// Package codex: the Codex CLI backend of an agent turn (`codex exec --json`, ChatGPT subscription).
// Its events are translated into claude.Event so the chat, context stats and usage work unchanged.
package codex

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"selfide/internal/claude"
)

// Prefix marks a model served by Codex ("codex:gpt-5-codex").
const Prefix = "codex:"

// IsModel: the id is a Codex model.
func IsModel(id string) bool { return strings.HasPrefix(id, Prefix) }

// ModelID strips the prefix; "codex:" and "codex:default" mean the CLI default ("").
func ModelID(id string) string {
	id = strings.TrimPrefix(id, Prefix)
	if id == "default" {
		return ""
	}
	return id
}

// LeadModel: the override if set, else the mode's session model.
func LeadModel(m claude.Mode, override string) string {
	if override != "" {
		return override
	}
	return claude.SessionModel(m)
}

// Installed finds the codex binary.
func Installed() (string, bool) {
	if p, err := exec.LookPath("codex"); err == nil {
		return p, true
	}
	cands := []string{"/opt/homebrew/bin/codex", "/usr/local/bin/codex"}
	if home, err := os.UserHomeDir(); err == nil {
		cands = append([]string{filepath.Join(home, ".codex", "bin", "codex")}, cands...)
	}
	for _, c := range cands {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, true
		}
	}
	return "", false
}

// LoggedIn: `codex login status` succeeds (covers auth.json and the OS keyring), or CODEX_API_KEY is
// set. Falls back to the presence of ~/.codex/auth.json (its content is never read).
func LoggedIn() bool {
	if os.Getenv("CODEX_API_KEY") != "" {
		return true
	}
	if bin, ok := Installed(); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err := exec.CommandContext(ctx, bin, "login", "status").Run(); err == nil {
			return true
		} else if _, isExit := err.(*exec.ExitError); isExit {
			return false
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(home, ".codex", "auth.json"))
	return err == nil
}

// ModelInfo is a selectable Codex model.
type ModelInfo struct{ ID, Name string }

// Models: the models offered in the UI.
func Models() []ModelInfo {
	return []ModelInfo{
		{"codex:gpt-5-codex", "GPT-5 Codex"},
		{"codex:gpt-5", "GPT-5"},
		{"codex:o4-mini", "o4-mini"},
		{"codex:default", "CLI default"},
	}
}
