// Package format runs external formatters (everything but Prettier)
// and finds the project's Prettier config. Prettier itself runs in the renderer (standalone build).
package format

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type Result struct {
	Content *string `json:"content"`
	Tool    *string `json:"tool"`
	Error   string  `json:"error,omitempty"`
}

func sp(s string) *string { return &s }

type tool struct {
	cmd  string
	args []string
}

func pipe(t tool, input, cwd string) (out, errOut string, code int, installed bool) {
	if _, err := exec.LookPath(t.cmd); err != nil {
		return "", "", 0, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, t.cmd, t.args...)
	cmd.Dir = cwd
	cmd.Stdin = strings.NewReader(input)
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		code = ee.ExitCode()
	default:
		code = 1
	}
	return o.String(), e.String(), code, true
}

// External formats content with an installed CLI tool chosen by extension.
func External(path, content string) Result {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	name := filepath.Base(path)
	var tools []tool
	switch ext {
	case "py", "pyi":
		tools = []tool{{"ruff", []string{"format", "--stdin-filename", path, "-"}}, {"black", []string{"-q", "--stdin-filename", path, "-"}}}
	case "go":
		tools = []tool{{"gofmt", nil}}
	case "rs":
		tools = []tool{{"rustfmt", []string{"--emit", "stdout", "--edition", "2021"}}}
	case "sh", "bash", "zsh":
		tools = []tool{{"shfmt", []string{"-i", "2", "-filename", path}}}
	case "tf", "tfvars", "hcl":
		tools = []tool{{"terraform", []string{"fmt", "-"}}}
	case "sql":
		tools = []tool{{"sqlfluff", []string{"format", "-", "--dialect", "ansi"}}}
	default:
		return Result{Error: "No formatter for " + name}
	}
	var names []string
	for _, t := range tools {
		names = append(names, t.cmd)
		out, errOut, code, ok := pipe(t, content, filepath.Dir(path))
		if !ok {
			continue
		}
		if code == 0 {
			return Result{Content: &out, Tool: sp(t.cmd)}
		}
		lines := strings.Split(strings.TrimSpace(errOut), "\n")
		msg := strings.Join(lines[max(0, len(lines)-3):], " ")
		if strings.TrimSpace(msg) == "" {
			msg = fmt.Sprintf("%s exited %d", t.cmd, code)
		}
		return Result{Tool: sp(t.cmd), Error: msg}
	}
	if ext == "" {
		ext = name
	}
	return Result{Error: fmt.Sprintf("No formatter installed for .%s (%s)", ext, strings.Join(names, " / "))}
}

// PrettierConfig finds the nearest JSON Prettier config (.prettierrc, .prettierrc.json,
// package.json "prettier"). JS/YAML configs are not supported; returns {} then.
func PrettierConfig(path string) map[string]any {
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		for _, f := range []string{".prettierrc", ".prettierrc.json"} {
			if b, err := os.ReadFile(filepath.Join(dir, f)); err == nil {
				var cfg map[string]any
				if json.Unmarshal(b, &cfg) == nil {
					return cfg
				}
				return map[string]any{}
			}
		}
		if b, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
			var pkg struct {
				Prettier map[string]any `json:"prettier"`
			}
			if json.Unmarshal(b, &pkg) == nil && pkg.Prettier != nil {
				return pkg.Prettier
			}
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil || dir == "/" || dir == "." {
			return map[string]any{}
		}
	}
}
