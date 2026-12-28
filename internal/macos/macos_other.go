//go:build !darwin

package macos

import (
	"errors"
	"os/exec"
	"runtime"
)

var errUnsupported = errors.New("not supported on this platform")

// Trash is not available off macOS.
func Trash(path string) error { return errUnsupported }

// TrashTo is not available off macOS.
func TrashTo(path string) (string, error) { return "", errUnsupported }

// Open opens a path with the default application.
func Open(path string) error {
	if runtime.GOOS == "windows" {
		return exec.Command("explorer", path).Start()
	}
	return errUnsupported
}

// Reveal shows a path in the file manager.
func Reveal(path string) error {
	if runtime.GOOS == "windows" {
		// explorer returns exit status 1 even on success, so only the start is checked.
		return exec.Command("explorer", "/select,"+path).Start()
	}
	return errUnsupported
}

// PasteboardFiles returns no files off macOS.
func PasteboardFiles() []string { return nil }

// PasteboardChangeCount is always 0 off macOS.
func PasteboardChangeCount() int { return 0 }

// CopyImage is not available off macOS.
func CopyImage(data []byte) error { return errUnsupported }

// PasteboardImagePNG returns nil off macOS.
func PasteboardImagePNG() []byte { return nil }

// Privacy mirrors the macOS permission set; off macOS nothing is required.
type Privacy struct {
	ScreenRecording bool `json:"screenRecording"`
	Accessibility   bool `json:"accessibility"`
}

// Complete reports whether everything GUI mode needs is granted.
func (p Privacy) Complete() bool { return p.ScreenRecording && p.Accessibility }

// PrivacyStatus reports no grants off macOS.
func PrivacyStatus() Privacy { return Privacy{} }

// RequestPrivacy reports no grants off macOS.
func RequestPrivacy() Privacy { return Privacy{} }

// OpenPrivacySettings is not available off macOS.
func OpenPrivacySettings(screen bool) error { return errUnsupported }
