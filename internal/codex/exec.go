package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

// RunLimited runs one non-interactive `codex exec` (a pipeline stage or an executor) and returns
// the agent's final text, whether it failed, and whether the timeout stopped it.
func RunLimited(ctx context.Context, root, model, prompt string, readOnly bool, timeout time.Duration) (string, bool, bool) {
	bin, ok := Installed()
	if !ok {
		return "codex CLI is not installed (npm i -g @openai/codex)", true, false
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	sandbox := "workspace-write"
	if readOnly {
		sandbox = "read-only"
	}
	a := []string{"exec", "--json", "--skip-git-repo-check", "-s", sandbox}
	if m := ModelID(model); m != "" {
		a = append(a, "-m", m)
	}
	if root != "" {
		a = append(a, "-C", root)
	}
	a = append(a, "-")
	cmd := exec.CommandContext(ctx, bin, a...)
	cmd.Dir = root
	cmd.Env = os.Environ()
	cmd.Stdin = strings.NewReader(prompt)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err.Error(), true, false
	}
	var errBuf strings.Builder
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		return err.Error(), true, false
	}
	var texts []string
	var failMsg string
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var o obj
		if json.Unmarshal([]byte(sc.Text()), &o) != nil {
			continue
		}
		switch str(o["type"]) {
		case "item.completed":
			if it, _ := o["item"].(obj); str(it["type"]) == "agent_message" {
				texts = append(texts, str(it["text"]))
			}
		case "turn.failed", "error":
			if e, _ := o["error"].(obj); e != nil {
				failMsg = str(e["message"])
			} else {
				failMsg = str(o["message"])
			}
		}
	}
	werr := cmd.Wait()
	limited := errors.Is(ctx.Err(), context.DeadlineExceeded)
	text := strings.TrimSpace(strings.Join(texts, "\n\n"))
	if text == "" {
		text = failMsg
		if text == "" {
			text = strings.TrimSpace(errBuf.String())
		}
	}
	return text, werr != nil || failMsg != "", limited
}
