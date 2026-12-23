// Package defaults embeds src/shared/defaults.ts exported as JSON (scripts/gen-defaults.mjs).
package defaults

import (
	_ "embed"
	"encoding/json"
	"path/filepath"

	"selfide/internal/store"
)

//go:embed defaults.json
var raw []byte

type all struct {
	Settings              map[string]any   `json:"settings"`
	Modes                 []map[string]any `json:"modes"`
	Commands              []map[string]any `json:"commands"`
	BashAllowlist         []string         `json:"bashAllowlist"`
	FallbackContextWindow float64          `json:"fallbackContextWindow"`
}

var d all

func init() {
	if err := json.Unmarshal(raw, &d); err != nil {
		panic("defaults.json: " + err.Error())
	}
}

// Each accessor returns a fresh deep copy so callers may mutate it.
func clone[T any](v T) T {
	b, _ := json.Marshal(v)
	var out T
	_ = json.Unmarshal(b, &out)
	return out
}

// Settings, Modes and Commands: the built-in values with ~/.self_ide/defaults.json on top, so the
// defaults can change without rebuilding the app (read on every call: applied live).
func Settings() map[string]any {
	o := override()
	return merge(clone(d.Settings), o.Settings)
}
func Modes() []map[string]any    { return mergeByID(clone(d.Modes), override().Modes) }
func Commands() []map[string]any { return mergeByID(clone(d.Commands), override().Commands) }

type overrides struct {
	Settings map[string]any   `json:"settings"`
	Modes    []map[string]any `json:"modes"`
	Commands []map[string]any `json:"commands"`
}

// OverridePath is the user's defaults override.
func OverridePath() string { return filepath.Join(store.AppDir(), "defaults.json") }

func override() overrides {
	var o overrides
	store.ReadJSON(OverridePath(), &o)
	return o
}

// merge: objects recursively, everything else replaced.
func merge(base, over map[string]any) map[string]any {
	for k, v := range over {
		if bm, ok := base[k].(map[string]any); ok {
			if om, ok := v.(map[string]any); ok {
				base[k] = merge(bm, om)
				continue
			}
		}
		base[k] = v
	}
	return base
}

// mergeByID: an override with a known id changes that item's fields; a new id is appended.
func mergeByID(base, over []map[string]any) []map[string]any {
	for _, o := range over {
		found := false
		for _, b := range base {
			if b["id"] == o["id"] {
				for k, v := range o {
					b[k] = v
				}
				found = true
			}
		}
		if !found {
			base = append(base, o)
		}
	}
	return base
}
func BashAllowlist() []string        { return clone(d.BashAllowlist) }
func FallbackContextWindow() float64 { return d.FallbackContextWindow }
