package workspaces

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"selfide/internal/store"
)

// Claude accounts: the shared login (~/.claude) plus extra logins, each in its own
// CLAUDE_CONFIG_DIR under ~/.self_ide/claude-accounts/<id>.

type ClaudeAccount struct {
	ID        string `json:"id"` // "" = shared login
	Label     string `json:"label"`
	ConfigDir string `json:"configDir"`
	Email     string `json:"email,omitempty"`
	Plan      string `json:"plan,omitempty"`
	LoggedIn  bool   `json:"loggedIn"`
}

func accountsRoot() string { return filepath.Join(store.AppDir(), "claude-accounts") }

func AccountDir(id string) string { return filepath.Join(accountsRoot(), id) }

type accountMeta struct {
	Label string `json:"label"`
}

// ClaudeAccounts lists the shared login and every added one with its login status.
func ClaudeAccounts(bin string) []ClaudeAccount {
	out := []ClaudeAccount{status(bin, ClaudeAccount{ID: "", Label: "Shared login", ConfigDir: filepath.Join(store.Home(), ".claude")})}
	entries, _ := os.ReadDir(accountsRoot())
	var extra []ClaudeAccount
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		var m accountMeta
		store.ReadJSON(filepath.Join(accountsRoot(), e.Name(), "self_ide_account.json"), &m)
		if m.Label == "" {
			m.Label = e.Name()
		}
		extra = append(extra, status(bin, ClaudeAccount{ID: e.Name(), Label: m.Label, ConfigDir: AccountDir(e.Name())}))
	}
	sort.Slice(extra, func(i, j int) bool { return extra[i].Label < extra[j].Label })
	return append(out, extra...)
}

func status(bin string, a ClaudeAccount) ClaudeAccount {
	if bin == "" {
		return a
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "auth", "status", "--json")
	cmd.Env = os.Environ()
	if a.ID != "" {
		cmd.Env = append(cmd.Env, "CLAUDE_CONFIG_DIR="+a.ConfigDir)
	}
	out, _ := cmd.Output()
	var st map[string]any
	if json.Unmarshal(out, &st) != nil {
		return a
	}
	a.Email, _ = st["email"].(string)
	a.Plan, _ = st["subscriptionType"].(string)
	li, ok := st["loggedIn"].(bool)
	a.LoggedIn = (ok && li) || (!ok && a.Email != "")
	return a
}

// AddClaudeAccount creates a config dir; the user logs in with LoginCommand in a terminal.
func AddClaudeAccount(label string) (ClaudeAccount, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return ClaudeAccount{}, errors.New("account name is empty")
	}
	id := slug(label)
	if id == "" {
		id = "account"
	}
	base := id
	for i := 2; ; i++ {
		if _, err := os.Stat(AccountDir(id)); os.IsNotExist(err) {
			break
		}
		id = base + "-" + itoa(i)
	}
	if err := os.MkdirAll(AccountDir(id), 0o700); err != nil {
		return ClaudeAccount{}, err
	}
	if err := store.WriteJSON(filepath.Join(AccountDir(id), "self_ide_account.json"), accountMeta{label}); err != nil {
		return ClaudeAccount{}, err
	}
	return ClaudeAccount{ID: id, Label: label, ConfigDir: AccountDir(id)}, nil
}

// LoginCommand is what the user runs in a terminal to log the account in.
func LoginCommand(id string) string {
	if id == "" {
		return "claude /login"
	}
	return "CLAUDE_CONFIG_DIR=" + shellQuote(AccountDir(id)) + " claude /login"
}

func slug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '_' || r == '.' || r == '@':
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var d []byte
	for i > 0 {
		d = append([]byte{byte('0' + i%10)}, d...)
		i /= 10
	}
	return string(d)
}
