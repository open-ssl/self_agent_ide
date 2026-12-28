//go:build darwin

package macos

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework ApplicationServices -framework CoreGraphics -framework Foundation
#import <ApplicationServices/ApplicationServices.h>
#import <CoreGraphics/CoreGraphics.h>

static int screenGranted(void) { return CGPreflightScreenCaptureAccess() ? 1 : 0; }
static int screenRequest(void) { return CGRequestScreenCaptureAccess() ? 1 : 0; }
static int axGranted(void) { return AXIsProcessTrusted() ? 1 : 0; }
static int axRequest(void) {
	NSDictionary *o = @{(__bridge id)kAXTrustedCheckOptionPrompt: @YES};
	return AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)o) ? 1 : 0;
}
*/
import "C"

import "os/exec"

// Privacy: the macOS permissions GUI mode (DeskDive, a child of this app) needs. The grant belongs
// to the app that launched the process, so it is asked here, not in DeskDive.
type Privacy struct {
	ScreenRecording bool `json:"screenRecording"`
	Accessibility   bool `json:"accessibility"`
}

// Complete: everything GUI mode needs is granted.
func (p Privacy) Complete() bool { return p.ScreenRecording && p.Accessibility }

// PrivacyStatus reads the current grants without showing any dialog.
func PrivacyStatus() Privacy {
	return Privacy{ScreenRecording: C.screenGranted() == 1, Accessibility: C.axGranted() == 1}
}

// RequestPrivacy shows the system permission dialogs for what is not granted yet. The dialogs are
// answered by the user; Screen Recording takes effect after the app restarts.
func RequestPrivacy() Privacy {
	cur := PrivacyStatus()
	if !cur.ScreenRecording {
		cur.ScreenRecording = C.screenRequest() == 1
	}
	if !cur.Accessibility {
		cur.Accessibility = C.axRequest() == 1
	}
	return cur
}

// OpenPrivacySettings opens System Settings at the Screen Recording or Accessibility pane.
func OpenPrivacySettings(screen bool) error {
	pane := "Privacy_Accessibility"
	if screen {
		pane = "Privacy_ScreenCapture"
	}
	return exec.Command("open", "x-apple.systempreferences:com.apple.preference.security?"+pane).Start()
}
