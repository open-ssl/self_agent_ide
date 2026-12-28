package workspaces

import (
	"errors"
	"testing"
)

type fakeSecretStore struct{ m map[string]string }

func (f *fakeSecretStore) Get(ws, n string) (string, error) {
	v, ok := f.m[account(ws, n)]
	if !ok {
		return "", errors.New("not found")
	}
	return v, nil
}
func (f *fakeSecretStore) Set(ws, n, v string) error { f.m[account(ws, n)] = v; return nil }
func (f *fakeSecretStore) Delete(ws, n string) error { delete(f.m, account(ws, n)); return nil }
func (f *fakeSecretStore) List(ws string) ([]string, error) {
	var a []string
	for k := range f.m {
		a = append(a, k)
	}
	return namesForWorkspace(a, ws), nil
}

func TestSecretStoreInterfaceFake(t *testing.T) {
	old := secretStore
	secretStore = &fakeSecretStore{m: map[string]string{}}
	defer func() { secretStore = old }()
	if err := SecretSet("w", "bad-name", "x"); err == nil {
		t.Fatal("invalid name accepted")
	}
	if err := SecretSet("w", "API_KEY", "v1"); err != nil {
		t.Fatal(err)
	}
	_ = SecretSet("other", "ZED", "z")
	if v, err := SecretGet("w", "API_KEY"); err != nil || v != "v1" {
		t.Fatalf("get = %q, %v", v, err)
	}
	if l, _ := SecretList("w"); len(l) != 1 || l[0] != "API_KEY" {
		t.Fatalf("list = %v", l)
	}
	if err := SecretDelete("w", "API_KEY"); err != nil {
		t.Fatal(err)
	}
	if _, err := SecretGet("w", "API_KEY"); err == nil {
		t.Fatal("secret still present")
	}
}
