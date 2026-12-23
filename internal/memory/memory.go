// Package memory: Obsidian vaults as agent memory without plugins — the vault is a folder of
// Markdown notes the agent reads and writes directly.
package memory

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"selfide/internal/store"
)

type Vault struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Open bool   `json:"open"`
}

// Vaults lists Obsidian vaults from Obsidian's own config, the open / most recent first.
func Vaults() []Vault {
	b, err := os.ReadFile(filepath.Join(store.Home(), "Library", "Application Support", "obsidian", "obsidian.json"))
	if err != nil {
		return []Vault{}
	}
	var cfg struct {
		Vaults map[string]struct {
			Path string `json:"path"`
			Ts   int64  `json:"ts"`
			Open bool   `json:"open"`
		} `json:"vaults"`
	}
	if json.Unmarshal(b, &cfg) != nil {
		return []Vault{}
	}
	type row struct {
		v  Vault
		ts int64
	}
	var rows []row
	for _, v := range cfg.Vaults {
		if st, err := os.Stat(v.Path); err == nil && st.IsDir() {
			rows = append(rows, row{Vault{v.Path, filepath.Base(v.Path), v.Open}, v.Ts})
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].v.Open != rows[j].v.Open {
			return rows[i].v.Open
		}
		return rows[i].ts > rows[j].ts
	})
	out := make([]Vault, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.v)
	}
	return out
}

// Check: the vault exists and its memory folder is writable (creates the folder if needed).
func Check(vault, folder string) error {
	st, err := os.Stat(vault)
	if err != nil || !st.IsDir() {
		return fmt.Errorf("vault %s not found", vault)
	}
	dir := filepath.Join(vault, folder)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	probe := filepath.Join(dir, fmt.Sprintf(".selfide-check-%d", time.Now().UnixNano()))
	if err := os.WriteFile(probe, nil, 0o644); err != nil {
		return errors.New("memory folder is not writable: " + err.Error())
	}
	return os.Remove(probe)
}
