//go:build darwin

package macos

import "testing"

// Reading the status never shows a dialog and never panics (CI has no grants).
func TestPrivacyStatusDoesNotPrompt(t *testing.T) {
	p := PrivacyStatus()
	if p.Complete() != (p.ScreenRecording && p.Accessibility) {
		t.Fatalf("inconsistent: %+v", p)
	}
}
