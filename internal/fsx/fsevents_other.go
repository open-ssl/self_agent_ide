//go:build !darwin

package fsx

import "errors"

type nativeCB func(path string, flags uint32)

func startNative(string, nativeCB) (func(), error) { return nil, errors.New("no native watcher") }
