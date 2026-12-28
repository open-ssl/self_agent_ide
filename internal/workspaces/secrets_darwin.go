//go:build darwin

package workspaces

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// macOS Keychain store. Values go through `security -i` on stdin so they never appear in the
// process list.

type keychainStore struct{}

func newPlatformSecretStore() SecretStore { return keychainStore{} }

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

func (keychainStore) Get(ws, name string) (string, error) {
	return security("", "find-generic-password", "-s", keychainService, "-a", account(ws, name), "-w")
}

func (keychainStore) Set(ws, name, value string) error {
	line := "add-generic-password -U -s " + keychainQuote(keychainService) + " -a " + keychainQuote(account(ws, name)) + " -w " + keychainQuote(value) + "\n"
	_, err := security(line, "-i")
	return err
}

func (keychainStore) Delete(ws, name string) error {
	_, err := security("", "delete-generic-password", "-s", keychainService, "-a", account(ws, name))
	if err != nil && strings.Contains(err.Error(), "could not be found") {
		return nil
	}
	return err
}

// List parses `security dump-keychain` (attributes only, no secret values).
func (keychainStore) List(ws string) ([]string, error) {
	out, err := security("", "dump-keychain")
	if err != nil {
		return nil, err
	}
	var accounts []string
	acct, svc := "", ""
	flush := func() {
		if svc == keychainService && acct != "" {
			accounts = append(accounts, acct)
		}
		acct, svc = "", ""
	}
	for _, ln := range strings.Split(out, "\n") {
		if strings.HasPrefix(ln, "keychain:") {
			flush()
			continue
		}
		if _, v, ok := strings.Cut(ln, `"acct"<blob>="`); ok {
			acct = strings.TrimSuffix(v, `"`)
		} else if _, v, ok := strings.Cut(ln, `"svce"<blob>="`); ok {
			svc = strings.TrimSuffix(v, `"`)
		}
	}
	flush()
	return namesForWorkspace(accounts, ws), nil
}
