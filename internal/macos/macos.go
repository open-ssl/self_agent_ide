//go:build darwin

// Package macos: small native helpers (Trash, Finder) for macOS.
package macos

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation
#import <Foundation/Foundation.h>
#include <stdlib.h>

static char* trashItem(const char* path, char** where) {
	@autoreleasepool {
		NSURL *url = [NSURL fileURLWithPath:[NSString stringWithUTF8String:path]];
		NSError *err = nil;
		NSURL *res = nil;
		if (![[NSFileManager defaultManager] trashItemAtURL:url resultingItemURL:&res error:&err]) {
			return strdup(err.localizedDescription.UTF8String);
		}
		if (res != nil && where != NULL) *where = strdup(res.path.UTF8String);
		return NULL;
	}
}
*/
import "C"

import (
	"errors"
	"os/exec"
	"unsafe"
)

// Trash moves a file or directory to the macOS Trash.
func Trash(path string) error {
	_, err := TrashTo(path)
	return err
}

// TrashTo moves path to the Trash and returns where it landed (for undo).
func TrashTo(path string) (string, error) {
	cs := C.CString(path)
	defer C.free(unsafe.Pointer(cs))
	var where *C.char
	if msg := C.trashItem(cs, &where); msg != nil {
		defer C.free(unsafe.Pointer(msg))
		return "", errors.New(C.GoString(msg))
	}
	if where == nil {
		return "", nil
	}
	defer C.free(unsafe.Pointer(where))
	return C.GoString(where), nil
}

// Open opens the path with the default app, like a double click in Finder.
func Open(path string) error { return exec.Command("open", path).Run() }

// Reveal selects the path in Finder.
func Reveal(path string) error { return exec.Command("open", "-R", path).Run() }
