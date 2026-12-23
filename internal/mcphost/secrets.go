package mcphost

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
)

// Credential placeholders for GUI mode. The agent types {{env:NAME}} in a browser/desktop tool call
// (browser_type, browser_fill_form, desktop_act text); the proxy, which runs inside the agent's
// environment, swaps in the real value before the call reaches the connector, and masks the value
// in everything that comes back. So the agent logs in with the workspace's secrets without ever
// reading them: the value is not in the dialog, the tool log or the report.

var placeholderRe = regexp.MustCompile(`\{\{env:([A-Z][A-Z0-9_]*)\}\}`)

// credentialName: only login/password-like variables can be substituted, never tokens or API keys.
func credentialName(n string) bool {
	for _, suf := range []string{"_LOGIN", "_USER", "_USERNAME", "_EMAIL", "_PASSWORD", "_PASS"} {
		if strings.HasSuffix(n, suf) {
			return true
		}
	}
	return false
}

// jsonInner: v escaped for the inside of a JSON string.
func jsonInner(v string) string {
	b, _ := json.Marshal(v)
	return string(b[1 : len(b)-1])
}

// substitute replaces placeholders in one JSON-RPC line and returns the values it inserted.
func substitute(line string, env func(string) string) (string, []string) {
	if !strings.Contains(line, "{{env:") || !strings.Contains(line, `"tools/call"`) {
		return line, nil
	}
	var used []string
	out := placeholderRe.ReplaceAllStringFunc(line, func(m string) string {
		name := placeholderRe.FindStringSubmatch(m)[1]
		v := env(name)
		if !credentialName(name) || v == "" {
			return m
		}
		used = append(used, v)
		return jsonInner(v)
	})
	return out, used
}

// mask hides every known secret value (plain and JSON-escaped) in a line coming back.
func mask(line string, secrets []string) string {
	for _, s := range secrets {
		if len(s) < 3 {
			continue
		}
		line = strings.ReplaceAll(line, jsonInner(s), "***")
		line = strings.ReplaceAll(line, s, "***")
	}
	return line
}

// copyAgentToHost forwards the agent's lines, filling placeholders, and records the secrets used.
func copyAgentToHost(dst io.Writer, src io.Reader, add func([]string)) error {
	r := bufio.NewReaderSize(src, 64<<10)
	for {
		line, err := r.ReadString('\n')
		if line != "" {
			out, used := substitute(line, os.Getenv)
			if len(used) > 0 {
				add(used)
			}
			if _, werr := io.WriteString(dst, out); werr != nil {
				return werr
			}
		}
		if err != nil {
			return err
		}
	}
}

// copyHostToAgent forwards the host's lines with the secrets used so far masked.
func copyHostToAgent(dst io.Writer, src io.Reader, get func() []string) error {
	r := bufio.NewReaderSize(src, 64<<10)
	for {
		line, err := r.ReadString('\n')
		if line != "" {
			if _, werr := io.WriteString(dst, mask(line, get())); werr != nil {
				return werr
			}
		}
		if err != nil {
			return err
		}
	}
}
