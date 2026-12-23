package gui

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// sandboxes remembers which processes this server started and the temp dir each one lives in.
var sandboxes = struct {
	sync.Mutex
	m map[int]string
}{m: map[int]string{}}

// configFiles are copied into the sandbox. Secrets, accounts and tokens are never copied.
var configFiles = []string{"settings.json", "modes.json", "commands.json", "keymap.json", "workspaces.json"}

// newCommand builds a command in its own process group, so closing a sandboxed IDE kills only that
// IDE and its helpers, never the MCP server's own group.
func newCommand(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

// userHome is the real home directory (HOME env wins, as on any Unix).
func userHome() (string, error) {
	if h := os.Getenv("HOME"); h != "" {
		return h, nil
	}
	return os.UserHomeDir()
}

// writeAtomic writes through a temp file + rename so a crash never leaves a half-written file.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// cleanAbs returns an absolute, cleaned path. Symlinks are resolved when the path exists.
func cleanAbs(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	return filepath.Clean(abs), nil
}

// withinTemp reports whether p is a real location strictly under os.TempDir().
func withinTemp(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	root, err := cleanAbs(os.TempDir())
	if err != nil {
		return false
	}
	target, err := cleanAbs(p)
	if err != nil {
		return false
	}
	if target == root {
		return false
	}
	return strings.HasPrefix(target, strings.TrimSuffix(root, string(filepath.Separator))+string(filepath.Separator))
}

// actionLaunchIDE opens a sandboxed copy of the IDE: a temp HOME with a private ~/.self_ide made of
// the current config files (never secrets) and the WebKit/Application Support state that holds the
// UI layout and open tabs, and the current executable started with HOME=<tmp> and
// SELF_IDE_SANDBOX=1. Returns "pid=<n> sandbox=<dir> config=[...] ui=[...]".
// profile=="clean" copies nothing (the IDE starts empty); any other profile copies.
func actionLaunchIDE(profile string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("cannot locate the IDE executable: %v", err)
	}
	if real, err := filepath.EvalSymlinks(self); err == nil {
		self = real
	}
	tmp, err := os.MkdirTemp("", "selfide-gui-sandbox-")
	if err != nil {
		return "", err
	}
	// Kill and remove the sandbox even if the next steps fail: no half-made sandbox is left behind.
	fail := func(stepErr error) (string, error) {
		_ = os.RemoveAll(tmp)
		return "", stepErr
	}
	app := filepath.Join(tmp, ".self_ide")
	if err := os.MkdirAll(app, 0o700); err != nil {
		return fail(err)
	}
	var copied, skipped, uiCopied []string
	if !strings.EqualFold(strings.TrimSpace(profile), "clean") {
		copied, skipped = copyConfigs(app)
		if realHome, err := userHome(); err == nil {
			uiCopied = copyUIState(realHome, tmp) // a failure only means an empty UI, never a broken launch
		}
	}
	cmd := newCommand(self)
	cmd.Env = sandboxEnv(os.Environ(), tmp)
	var log strings.Builder
	cmd.Stdout = &log
	cmd.Stderr = &log
	if err := cmd.Start(); err != nil {
		return fail(fmt.Errorf("cannot start the IDE: %v", err))
	}
	pid := cmd.Process.Pid
	sandboxes.Lock()
	sandboxes.m[pid] = tmp
	sandboxes.Unlock()
	go func() { _ = cmd.Wait() }() // reap without blocking the server
	msg := fmt.Sprintf("pid=%d sandbox=%s config=%v ui=%v", pid, tmp, copied, uiCopied)
	if len(skipped) > 0 {
		msg += fmt.Sprintf(" skipped=%v", skipped)
	}
	if s := strings.TrimSpace(log.String()); s != "" {
		msg += "\noutput: " + firstLines(s, 8)
	}
	return msg, nil
}

// sandboxEnv is the IDE's environment: HOME moves into the sandbox and SELF_IDE_SANDBOX=1 marks
// the run; any previous HOME / SELF_IDE_SANDBOX values are replaced.
func sandboxEnv(base []string, home string) []string {
	env := make([]string, 0, len(base)+2)
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if k == "HOME" || k == "SELF_IDE_SANDBOX" {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "HOME="+home, "SELF_IDE_SANDBOX=1")
}

// copyConfigs copies the config files from the real ~/.self_ide into the sandbox app dir. Missing
// files and non-JSON content are skipped and listed; nothing else (accounts, secrets, tokens) is
// ever copied.
func copyConfigs(dst string) (copied, skipped []string) {
	home, err := userHome()
	if err != nil {
		return nil, append([]string(nil), configFiles...)
	}
	for _, name := range configFiles {
		b, err := os.ReadFile(filepath.Join(home, ".self_ide", name))
		if err != nil || !json.Valid(b) {
			skipped = append(skipped, name)
			continue
		}
		if err := writeAtomic(filepath.Join(dst, name), b); err != nil {
			skipped = append(skipped, name)
			continue
		}
		copied = append(copied, name)
	}
	return copied, skipped
}

// uiStateDirs are the per-home macOS locations where the WebKit webview keeps the renderer's
// localStorage (UI layout, open tabs, chat drafts).
var uiStateDirs = []string{"Library/WebKit", "Library/Application Support", "Library/Preferences"}

// uiStateNameMarkers select the app's own state dirs inside uiStateDirs.
var uiStateNameMarkers = []string{"self ide", "self_ide", "selfide", "selfagentide"}

// uiStateDenyMarkers drop anything that could hold secrets or throwaway caches.
var uiStateDenyMarkers = []string{"cache", "keychain", "cookies", "credentials", "token", "secret"}

// copyUIState copies the app's webview state (localStorage: layout, open files, drafts) from the
// real home into the sandbox home, so the sandboxed IDE opens in the user's state. Only direct
// children of Library/WebKit, Library/Application Support and Library/Preferences whose name is
// ours are taken; symlinks and cache/secret-like names are skipped. Returns the copied relative
// paths.
func copyUIState(realHome, tmpHome string) []string {
	if realHome == "" || tmpHome == "" {
		return nil
	}
	var copied []string
	for _, sub := range uiStateDirs {
		srcDir := filepath.Join(realHome, filepath.FromSlash(sub))
		entries, err := os.ReadDir(srcDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			lower := strings.ToLower(name)
			if !e.IsDir() || !containsAny(lower, uiStateNameMarkers) || containsAny(lower, uiStateDenyMarkers) {
				continue
			}
			if !copyTree(filepath.Join(srcDir, name), filepath.Join(tmpHome, filepath.FromSlash(sub), name)) {
				continue
			}
			copied = append(copied, sub+"/"+name)
		}
	}
	return copied
}

// copyTree recursively copies dir into dst; symlinks and secret-like names are skipped. It reports
// false when nothing at all could be copied.
func copyTree(src, dst string) bool {
	copied := false
	_ = filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil {
			return nil // unreadable entries are skipped, never fatal
		}
		if containsAny(strings.ToLower(info.Name()), uiStateDenyMarkers) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return nil
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			if err := os.MkdirAll(target, 0o700); err != nil {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if err := writeAtomic(target, b); err != nil {
			return nil
		}
		copied = true
		return nil
	})
	return copied
}

// containsAny reports whether s contains one of the substrings in subs.
func containsAny(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// actionCloseIDE kills a sandboxed IDE and removes its temp dir, but only if that dir is under
// os.TempDir(). A pid this server did not start is still killed; nothing is removed for it.
func actionCloseIDE(pid int) (string, error) {
	if pid <= 0 {
		return "", fmt.Errorf("pid must be a positive number")
	}
	killProcess(pid)
	sandboxes.Lock()
	dir, known := sandboxes.m[pid]
	delete(sandboxes.m, pid)
	sandboxes.Unlock()
	if !known {
		return fmt.Sprintf("pid=%d closed; no sandbox recorded for it, nothing removed", pid), nil
	}
	if !withinTemp(dir) {
		return "", fmt.Errorf("refusing to remove %s: not under %s (the IDE itself was closed)", dir, os.TempDir())
	}
	if err := os.RemoveAll(dir); err != nil {
		return "", fmt.Errorf("cannot remove %s: %v", dir, err)
	}
	return fmt.Sprintf("pid=%d closed, sandbox %s removed", pid, dir), nil
}

// killProcess terminates the process and its group, waiting up to two seconds before SIGKILL.
func killProcess(pid int) {
	p, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGTERM) // the group: helpers die with the IDE
	_ = p.Signal(syscall.SIGTERM)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = p.Signal(syscall.SIGKILL)
}

// firstLines keeps the first n lines of command output.
func firstLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}
