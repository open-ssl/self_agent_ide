package workspaces

import (
	"errors"
	"strings"
)

// Secrets are kept in the OS credential store (macOS Keychain, Windows Credential Manager).
// The service is "self_ide" and the account "<workspace>/<NAME>"; platform code lives in
// secrets_darwin.go, secrets_windows.go and secrets_other.go.

const keychainService = "self_ide"

func account(ws, name string) string { return ws + "/" + name }

// SecretStore is the platform credential store.
type SecretStore interface {
	Get(ws, name string) (string, error)
	Set(ws, name, value string) error
	// Delete of a missing secret is not an error.
	Delete(ws, name string) error
	// List returns the secret names stored for ws.
	List(ws string) ([]string, error)
}

// secretStore is the active store; tests may replace it.
var secretStore SecretStore = newPlatformSecretStore()

func SecretGet(ws, name string) (string, error) { return secretStore.Get(ws, name) }

func SecretSet(ws, name, value string) error {
	if !validEnvName(name) {
		return errors.New("secret name must be an env variable name (A-Z, 0-9, _)")
	}
	return secretStore.Set(ws, name, value)
}

func SecretDelete(ws, name string) error { return secretStore.Delete(ws, name) }

func SecretList(ws string) ([]string, error) { return secretStore.List(ws) }

// namesForWorkspace extracts NAME from accounts "<ws>/<NAME>".
func namesForWorkspace(accounts []string, ws string) []string {
	var out []string
	for _, a := range accounts {
		if n, ok := strings.CutPrefix(a, ws+"/"); ok && n != "" {
			out = append(out, n)
		}
	}
	return out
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
