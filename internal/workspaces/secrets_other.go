//go:build !darwin && !windows

package workspaces

import "errors"

// No OS credential store is wired up on this platform.

var errNoSecretStore = errors.New("secret storage is not supported on this platform (macOS Keychain and Windows Credential Manager only)")

type unsupportedStore struct{}

func newPlatformSecretStore() SecretStore { return unsupportedStore{} }

func (unsupportedStore) Get(ws, name string) (string, error) { return "", errNoSecretStore }
func (unsupportedStore) Set(ws, name, value string) error    { return errNoSecretStore }
func (unsupportedStore) Delete(ws, name string) error        { return errNoSecretStore }
func (unsupportedStore) List(ws string) ([]string, error)    { return nil, errNoSecretStore }
