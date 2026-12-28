//go:build !windows

package ptyx

import (
	"os"
	"path/filepath"
	"strings"

	"selfide/internal/store"
)

// zsh integration (same trick as VS Code): ZDOTDIR points to our dir whose rc files source the
// user's own and then add one preexec hook. It re-enters $PWD when the directory was replaced on
// disk (another app pasted/re-created the folder), so `ls` sees the new contents instead of the
// stale, deleted inode the shell is still sitting in.
const zshHook = `
__selfide_fix_pwd() { [[ -d "$PWD" && ! . -ef "$PWD" ]] && builtin cd -- "$PWD" 2>/dev/null; }
autoload -Uz add-zsh-hook 2>/dev/null && { add-zsh-hook preexec __selfide_fix_pwd; add-zsh-hook precmd __selfide_fix_pwd; }
`

func zshDotDir() (string, bool) {
	dir := filepath.Join(store.Home(), ".self_ide", "zsh")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", false
	}
	// Each file restores the user's ZDOTDIR while sourcing their file, then points back to ours
	// so zsh picks up our next rc file.
	src := func(name, extra string) string {
		return `__selfide_zd="${SELFIDE_USER_ZDOTDIR:-$HOME}"
[[ -f "$__selfide_zd/` + name + `" ]] && { ZDOTDIR="$__selfide_zd"; source "$__selfide_zd/` + name + `"; }
ZDOTDIR="` + dir + `"
` + extra
	}
	files := map[string]string{
		".zshenv":   src(".zshenv", ""),
		".zprofile": src(".zprofile", ""),
		".zshrc":    src(".zshrc", zshHook+`[[ -o login ]] || { ZDOTDIR="$__selfide_zd"; unset __selfide_zd; }`+"\n"),
		".zlogin":   src(".zlogin", `ZDOTDIR="$__selfide_zd"; unset __selfide_zd`+"\n"),
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if b, err := os.ReadFile(p); err == nil && string(b) == body {
			continue
		}
		if err := store.WriteAtomic(p, []byte(body)); err != nil {
			return "", false
		}
	}
	return dir, true
}

// zshEnv returns extra env for a zsh terminal (nil for other shells or on failure).
func zshEnv(sh string, env []string) []string {
	if !strings.HasSuffix(filepath.Base(sh), "zsh") {
		return nil
	}
	dir, ok := zshDotDir()
	if !ok {
		return nil
	}
	user := os.Getenv("ZDOTDIR")
	for _, kv := range env {
		if strings.HasPrefix(kv, "ZDOTDIR=") {
			user = strings.TrimPrefix(kv, "ZDOTDIR=")
		}
	}
	if user == "" {
		user = store.Home()
	}
	return []string{"SELFIDE_USER_ZDOTDIR=" + user, "ZDOTDIR=" + dir}
}
