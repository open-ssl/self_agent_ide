//go:build darwin

package macos

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>

static void startDictation(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		[NSApp sendAction:NSSelectorFromString(@"startDictation:") to:nil from:nil];
	});
}
*/
import "C"

// StartDictation starts macOS system Dictation in the focused text field.
func StartDictation() { C.startDictation() }
