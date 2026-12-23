// Package gui: the IDE-specific part of GUI mode (mcp__selfide-gui__*): a sandboxed copy of the
// IDE for replaying user scenarios and opening URLs. Screen observation and input (screenshot,
// click, typing, keys, scroll) are NOT here: they belong to the bundled DeskDive connector
// (workspaces.DeskDiveServer), which the agent drives step by step.
package gui

import (
	"fmt"
	"strings"
)

// run executes one external command and returns its combined output. Tests replace it with a fake.
var run = func(name string, args ...string) (string, error) {
	cmd := newCommand(name, args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// errText formats a command failure into a readable tool error.
func errText(name string, err error, out string) string {
	msg := strings.TrimSpace(out)
	if msg == "" {
		return fmt.Sprintf("%s failed: %v", name, err)
	}
	return fmt.Sprintf("%s failed: %v: %s", name, err, msg)
}

// actionOpenURL opens an http(s)/file URL, optionally in a named browser.
func actionOpenURL(url, browser string) error {
	u := strings.ToLower(strings.TrimSpace(url))
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "file://") {
		return fmt.Errorf("url must start with http://, https:// or file://, got %q", url)
	}
	args := []string{}
	if b := strings.TrimSpace(browser); b != "" {
		args = append(args, "-a", b)
	}
	args = append(args, url)
	if out, err := run("open", args...); err != nil {
		return fmt.Errorf("%s", errText("open", err, out))
	}
	return nil
}
