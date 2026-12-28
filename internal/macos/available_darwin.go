//go:build darwin

package macos

// DictationAvailable reports whether dictation works on this platform.
func DictationAvailable() bool { return true }
