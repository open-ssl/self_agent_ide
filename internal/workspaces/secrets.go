package workspaces

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// Secrets live in the macOS Keychain (service "self_ide", account "<workspace>/<NAME>").
// Values go through `security -i` on stdin so they never appear in the process list.

const keychainService = "self_ide"

func account(ws, name string) string { return ws + "/" + name }

func keychainQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func security(stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/security", args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	return strings.TrimRight(string(out), "\n"), nil
}

func SecretGet(ws, name string) (string, error) {
	return security("", "find-generic-password", "-s", keychainService, "-a", account(ws, name), "-w")
}

func SecretSet(ws, name, value string) error {
	if !validEnvName(name) {
		return errors.New("secret name must be an env variable name (A-Z, 0-9, _)")
	}
	line := "add-generic-password -U -s " + keychainQuote(keychainService) + " -a " + keychainQuote(account(ws, name)) + " -w " + keychainQuote(value) + "\n"
	_, err := security(line, "-i")
	return err
}

func SecretDelete(ws, name string) error {
	_, err := security("", "delete-generic-password", "-s", keychainService, "-a", account(ws, name))
	if err != nil && strings.Contains(err.Error(), "could not be found") {
		return nil
	}
	return err
}

func validEnvName(n string) bool {
	if n == "" || n[0] >= '0' && n[0] <= '9' {
		return false
	}
	for _, r := range n {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}
