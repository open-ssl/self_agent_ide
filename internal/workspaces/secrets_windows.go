//go:build windows

package workspaces

import (
	"errors"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows Credential Manager store. Target name: "self_ide/<workspace>/<NAME>".

const (
	credTypeGeneric         = 1
	credPersistLocalMachine = 2
	errNotFound             = syscall.Errno(1168) // ERROR_NOT_FOUND
)

var (
	advapi32       = windows.NewLazySystemDLL("advapi32.dll")
	procCredReadW  = advapi32.NewProc("CredReadW")
	procCredWriteW = advapi32.NewProc("CredWriteW")
	procCredDelete = advapi32.NewProc("CredDeleteW")
	procCredEnum   = advapi32.NewProc("CredEnumerateW")
	procCredFree   = advapi32.NewProc("CredFree")
)

type credential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        windows.Filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

type credStore struct{}

func newPlatformSecretStore() SecretStore { return credStore{} }

func target(ws, name string) string { return keychainService + "/" + account(ws, name) }

func (credStore) Get(ws, name string) (string, error) {
	t, err := windows.UTF16PtrFromString(target(ws, name))
	if err != nil {
		return "", err
	}
	var pc *credential
	r, _, e := procCredReadW.Call(uintptr(unsafe.Pointer(t)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&pc)))
	if r == 0 {
		return "", errors.New("credential not found: " + e.Error())
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(pc)))
	if pc.CredentialBlobSize == 0 || pc.CredentialBlob == nil {
		return "", nil
	}
	return string(unsafe.Slice(pc.CredentialBlob, pc.CredentialBlobSize)), nil
}

func (credStore) Set(ws, name, value string) error {
	t, err := windows.UTF16PtrFromString(target(ws, name))
	if err != nil {
		return err
	}
	u, _ := windows.UTF16PtrFromString(account(ws, name))
	b := []byte(value)
	c := credential{Type: credTypeGeneric, TargetName: t, Persist: credPersistLocalMachine, UserName: u}
	if len(b) > 0 {
		c.CredentialBlobSize = uint32(len(b))
		c.CredentialBlob = &b[0]
	}
	r, _, e := procCredWriteW.Call(uintptr(unsafe.Pointer(&c)), 0)
	if r == 0 {
		return errors.New("cannot write credential: " + e.Error())
	}
	return nil
}

func (credStore) Delete(ws, name string) error {
	t, err := windows.UTF16PtrFromString(target(ws, name))
	if err != nil {
		return err
	}
	r, _, e := procCredDelete.Call(uintptr(unsafe.Pointer(t)), credTypeGeneric, 0)
	if r == 0 {
		if errno, ok := e.(syscall.Errno); ok && errno == errNotFound {
			return nil
		}
		return errors.New("cannot delete credential: " + e.Error())
	}
	return nil
}

func (credStore) List(ws string) ([]string, error) {
	prefix := target(ws, "")
	filter, err := windows.UTF16PtrFromString(prefix + "*")
	if err != nil {
		return nil, err
	}
	var count uint32
	var items **credential
	r, _, e := procCredEnum.Call(uintptr(unsafe.Pointer(filter)), 0, uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&items)))
	if r == 0 {
		if errno, ok := e.(syscall.Errno); ok && errno == errNotFound {
			return nil, nil
		}
		return nil, errors.New("cannot list credentials: " + e.Error())
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(items)))
	var names []string
	for _, c := range unsafe.Slice(items, count) {
		full := windows.UTF16PtrToString(c.TargetName)
		if len(full) > len(prefix) && full[:len(prefix)] == prefix {
			names = append(names, full[len(prefix):])
		}
	}
	return names, nil
}
