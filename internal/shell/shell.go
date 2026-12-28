// Package shell: shell detection (no hardcoded zsh),
// login environment, rc-file access for the alias editor (parsing lives in src/shared/aliasParser.ts).
package shell

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"selfide/internal/store"
)

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// List: shells from /etc/shells that exist on disk.
func List() []string {
	b, err := os.ReadFile("/etc/shells")
	if err != nil {
		return []string{"/bin/sh"}
	}
	out := []string{}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") && exists(l) {
			out = append(out, l)
		}
	}
	return out
}

var (
	detectOnce sync.Once
	detected   string
	userShell  = regexp.MustCompile(`UserShell:\s*(\S+)`)
)

// Detect: $SHELL → dscl login shell → /etc/shells (zsh, bash, fish first) → /bin/sh.
func Detect() string {
	detectOnce.Do(func() {
		if runtime.GOOS == "windows" {
			detected = windowsShell()
			return
		}
		cands := []string{os.Getenv("SHELL")}
		if u, err := user.Current(); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			out, _ := exec.CommandContext(ctx, "dscl", ".", "-read", "/Users/"+u.Username, "UserShell").Output()
			cancel()
			if m := userShell.FindStringSubmatch(string(out)); m != nil {
				cands = append(cands, m[1])
			}
		}
		pref := map[string]int{"zsh": 0, "bash": 1, "fish": 2}
		rank := func(s string) int {
			if r, ok := pref[filepath.Base(s)]; ok {
				return r
			}
			return 99
		}
		listed := List()
		sort.SliceStable(listed, func(i, j int) bool { return rank(listed[i]) < rank(listed[j]) })
		cands = append(append(cands, listed...), "/bin/sh")
		for _, c := range cands {
			if c != "" && exists(c) {
				detected = c
				return
			}
		}
	})
	return detected
}

func DefaultRcFile(sh string) string {
	switch filepath.Base(sh) {
	case "zsh":
		return "~/.zshrc"
	case "bash":
		if exists(filepath.Join(store.Home(), ".bashrc")) {
			return "~/.bashrc"
		}
		return "~/.bash_profile"
	case "fish":
		return "~/.config/fish/config.fish"
	case "ksh":
		return "~/.kshrc"
	}
	return "~/.profile"
}

var envKey = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// LoadLoginEnv: GUI apps start with a minimal PATH; merge the login shell's environment in.
func LoadLoginEnv() {
	sh := Detect()
	args := []string{"-ilc", "env"}
	if filepath.Base(sh) == "fish" {
		args = []string{"-l", "-c", "env"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sh, args...)
	cmd.Stdin = nil
	out, _ := cmd.Output()
	for _, line := range strings.Split(string(out), "\n") {
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		k, v := line[:eq], line[eq+1:]
		if _, has := os.LookupEnv(k); k == "PATH" || (!has && envKey.MatchString(k) && !strings.HasPrefix(k, "npm_")) {
			os.Setenv(k, v)
		}
	}
	if os.Getenv("SHELL") == "" {
		os.Setenv("SHELL", sh)
	}
}

// ResolveFile: alias file from settings, or the shell's default rc file.
func ResolveFile(file, sh string) string {
	if file == "" {
		if sh == "" {
			sh = Detect()
		}
		file = DefaultRcFile(sh)
	}
	return store.ExpandHome(file)
}

// ReadRc returns the resolved path and its content ("" if missing).
func ReadRc(file, sh string) (string, string) {
	p := ResolveFile(file, sh)
	b, _ := os.ReadFile(p)
	return p, string(b)
}

// WriteRc writes the symlink target (dotfiles are often links), keeping a .bak of the old content.
func WriteRc(file, sh, content string) error {
	link := ResolveFile(file, sh)
	p, err := filepath.EvalSymlinks(link)
	if err != nil {
		p = link
	}
	if old, err := os.ReadFile(p); err == nil && len(old) > 0 {
		_ = os.WriteFile(p+".bak", old, 0o644)
	}
	return store.WriteAtomic(p, []byte(content))
}
