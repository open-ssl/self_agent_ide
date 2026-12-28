//go:build !darwin && !windows

package macos

// StartDictation is a no-op on this platform.
func StartDictation() {}

// DictationStart is not supported on this platform.
func DictationStart(locale string) error { return errUnsupported }

// DictationActive is always false on this platform.
func DictationActive() bool { return false }

// DictationStop is not supported on this platform.
func DictationStop(locale string) (string, error) { return "", errUnsupported }

// DictationCancel is a no-op on this platform.
func DictationCancel() {}

// DictationPartial is always empty on this platform.
func DictationPartial() string { return "" }

// DictationAvailable reports whether dictation works on this platform.
func DictationAvailable() bool { return false }
