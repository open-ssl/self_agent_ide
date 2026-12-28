package shell

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// kind: normalized shell name ("powershell", "pwsh", "cmd" or the unix base name).
func kind(sh string) string {
	b := strings.ToLower(strings.ReplaceAll(sh, "\\", "/"))
	if i := strings.LastIndexByte(b, '/'); i >= 0 {
		b = b[i+1:]
	}
	return strings.TrimSuffix(b, ".exe")
}

// CommandArgs: the arguments that run one command line in shell sh.
func CommandArgs(sh string, command string) []string {
	switch kind(sh) {
	case "powershell", "pwsh":
		return []string{"-NoProfile", "-NonInteractive", "-Command", command}
	case "cmd":
		return []string{"/C", command}
	}
	return []string{"-c", command}
}

// commandShell: the shell used to run commands: /bin/sh on unix, the detected system shell on Windows.
func commandShell() string {
	if runtime.GOOS == "windows" {
		if sh := Detect(); sh != "" {
			return sh
		}
		return "powershell.exe"
	}
	return "/bin/sh"
}

// UserShell: $SHELL (or /bin/sh) on unix, the detected system shell on Windows.
func UserShell() string {
	if runtime.GOOS == "windows" {
		return commandShell()
	}
	if sh := os.Getenv("SHELL"); sh != "" {
		return sh
	}
	return "/bin/sh"
}

// Command builds an exec.Cmd running one command line in the system shell.
func Command(ctx context.Context, dir string, env []string, command string) *exec.Cmd {
	sh := commandShell()
	cmd := exec.CommandContext(ctx, sh, CommandArgs(sh, command)...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	return cmd
}

// RunCommand runs one command line in the system shell and returns combined output.
func RunCommand(ctx context.Context, dir string, env []string, command string) ([]byte, error) {
	return Command(ctx, dir, env, command).CombinedOutput()
}

// windowsShell: user's %SHELL% if it exists, else pwsh.exe, powershell.exe, %ComSpec%.
func windowsShell() string {
	if s := os.Getenv("SHELL"); s != "" && exists(s) {
		return s
	}
	for _, n := range []string{"pwsh.exe", "powershell.exe"} {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	if c := os.Getenv("ComSpec"); c != "" {
		return c
	}
	return filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
}
