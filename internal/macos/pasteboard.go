//go:build darwin

package macos

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>
#include <stdlib.h>

// Newline-separated paths of files on the general pasteboard (copied in Finder or another app).
static char* pasteboardFiles(void) {
	@autoreleasepool {
		NSArray *urls = [[NSPasteboard generalPasteboard] readObjectsForClasses:@[[NSURL class]]
			options:@{NSPasteboardURLReadingFileURLsOnlyKey: @YES}];
		NSMutableArray *paths = [NSMutableArray array];
		for (NSURL *u in urls) if (u.isFileURL && u.path) [paths addObject:u.path];
		return strdup([[paths componentsJoinedByString:@"\n"] UTF8String]);
	}
}

// Replaces the pasteboard with an image decoded from data (any format NSImage reads).
static int pasteboardSetImage(const void *bytes, long n) {
	@autoreleasepool {
		NSData *d = [NSData dataWithBytes:bytes length:(NSUInteger)n];
		NSImage *img = [[NSImage alloc] initWithData:d];
		if (!img) return 0;
		NSPasteboard *pb = [NSPasteboard generalPasteboard];
		[pb clearContents];
		return [pb writeObjects:@[img]] ? 1 : 0;
	}
}

// PNG bytes of the image on the pasteboard (NULL when none); *n is the length.
static void* pasteboardImagePNG(long *n) {
	@autoreleasepool {
		NSData *d = [[NSPasteboard generalPasteboard] dataForType:NSPasteboardTypePNG];
		if (!d) {
			NSData *t = [[NSPasteboard generalPasteboard] dataForType:NSPasteboardTypeTIFF];
			NSBitmapImageRep *rep = t ? [NSBitmapImageRep imageRepWithData:t] : nil;
			d = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
		}
		if (!d) return NULL;
		*n = (long)d.length;
		void *out = malloc(d.length);
		memcpy(out, d.bytes, d.length);
		return out;
	}
}

static long pasteboardChange(void) { return (long)[[NSPasteboard generalPasteboard] changeCount]; }
*/
import "C"

import (
	"errors"
	"strings"
	"unsafe"
)

// PasteboardFiles returns file paths on the system clipboard (empty when it holds no files).
func PasteboardFiles() []string {
	cs := C.pasteboardFiles()
	defer C.free(unsafe.Pointer(cs))
	s := C.GoString(cs)
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// PasteboardChangeCount changes whenever anything (this app or another) writes the clipboard.
func PasteboardChangeCount() int { return int(C.pasteboardChange()) }

// CopyImage puts an image (PNG, JPEG, GIF, TIFF, …) on the system clipboard.
func CopyImage(data []byte) error {
	if len(data) == 0 {
		return errors.New("empty image")
	}
	if C.pasteboardSetImage(unsafe.Pointer(&data[0]), C.long(len(data))) == 0 {
		return errors.New("could not copy the image to the clipboard")
	}
	return nil
}

// PasteboardImagePNG returns the clipboard image as PNG (nil when it holds none).
func PasteboardImagePNG() []byte {
	var n C.long
	p := C.pasteboardImagePNG(&n)
	if p == nil {
		return nil
	}
	defer C.free(p)
	return C.GoBytes(p, C.int(n))
}
