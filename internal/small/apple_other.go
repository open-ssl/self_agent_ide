//go:build !darwin

package small

// AppleSupported is always false off macOS.
func AppleSupported() bool { return false }
