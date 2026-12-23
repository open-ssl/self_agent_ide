package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Config files are edited by hand and applied live. Each is validated before use; when an edit
// is broken, readers keep getting the last valid version (lastGood) and the error is reported.

var configNames = map[string]bool{
	"settings.json": true, "modes.json": true, "modes-removed.json": true, "commands.json": true,
	"keymap.json": true, "workspaces.json": true, "rules.json": true, "project.json": true, "defaults.json": true,
}

// IsConfig: a config file of ~/.self_ide or <project>/.self_ide (not chats, plans, attachments).
func IsConfig(path string) bool {
	if !configNames[filepath.Base(path)] {
		return false
	}
	return filepath.Base(filepath.Dir(path)) == ".self_ide"
}

var (
	cfgMu      sync.Mutex
	lastGood   = map[string][]byte{}
	validators = map[string]func(b []byte) error{}
)

// RegisterValidator checks the content of a config file by its name (e.g. "modes.json").
func RegisterValidator(name string, f func(b []byte) error) {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	validators[name] = f
}

// ValidateConfig: valid JSON and, if registered, the file's own rules.
func ValidateConfig(path string, b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		if se, ok := err.(*json.SyntaxError); ok {
			line := bytes.Count(b[:min(int(se.Offset), len(b))], []byte("\n")) + 1
			return fmt.Errorf("line %d: %s", line, se.Error())
		}
		return err
	}
	cfgMu.Lock()
	f := validators[filepath.Base(path)]
	cfgMu.Unlock()
	if f != nil {
		return f(b)
	}
	return nil
}

// ConfigBytes returns the file's content if valid, else its last valid content (nil if none,
// or if the file does not exist).
func ConfigBytes(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if err != nil {
		if IsNotExist(err) {
			delete(lastGood, path)
			return nil, nil
		}
		return lastGood[path], err
	}
	cfgMu.Unlock()
	verr := ValidateConfig(path, b)
	cfgMu.Lock()
	if verr != nil {
		return lastGood[path], verr
	}
	lastGood[path] = b
	return b, nil
}

// CheckConfig re-reads a config after a change: changed=false when the valid content is the same
// as before (e.g. the IDE's own save). A broken file keeps the last valid version.
func CheckConfig(path string) (changed bool, err error) {
	cfgMu.Lock()
	prev := lastGood[path]
	cfgMu.Unlock()
	b, err := ConfigBytes(path)
	if err != nil {
		return false, err
	}
	return !bytes.Equal(prev, b), nil
}

func rememberConfig(path string, b []byte) {
	if ValidateConfig(path, b) != nil {
		return
	}
	cfgMu.Lock()
	defer cfgMu.Unlock()
	lastGood[path] = append([]byte(nil), b...)
}
