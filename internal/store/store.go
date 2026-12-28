// Package store: app dir, atomic JSON files, per-key write serialization.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func Home() string {
	h, _ := os.UserHomeDir()
	return h
}

// AppDir is ~/.self_ide.
func AppDir() string { return filepath.Join(Home(), ".self_ide") }

func ExpandHome(p string) string {
	if p == "~" {
		return Home()
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(Home(), p[2:])
	}
	return p
}

// WriteAtomic writes via temp file + rename so a crash never leaves a half-written file.
func WriteAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.%d.tmp", path, os.Getpid(), time.Now().UnixNano())
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := replaceFile(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if IsConfig(path) {
		rememberConfig(path, data) // the IDE's own save is not a hand edit to announce
	}
	return nil
}

// ReadJSON decodes path into out. Missing file → ok=false. Corrupt file → copied aside, ok=false.
// Config files (see IsConfig) instead keep their last valid version: a broken hand edit never
// silently turns into defaults.
func ReadJSON(path string, out any) (ok bool) {
	if IsConfig(path) {
		b, _ := ConfigBytes(path) // a broken file gives its last valid version
		if b == nil {
			return false
		}
		return json.Unmarshal(b, out) == nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	if err := json.Unmarshal(b, out); err != nil {
		_ = os.WriteFile(fmt.Sprintf("%s.corrupt-%d", path, time.Now().UnixMilli()), b, 0o644)
		return false
	}
	return true
}

func IsNotExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }

func WriteJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteAtomic(path, append(b, '\n'))
}

var locks sync.Map

// Lock serializes writers of one file.
func Lock(key string) func() {
	m, _ := locks.LoadOrStore(key, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// WriteJSONLocked = Lock + WriteJSON.
func WriteJSONLocked(path string, v any) error {
	defer Lock(path)()
	return WriteJSON(path, v)
}
