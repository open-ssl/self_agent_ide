//go:build darwin

package fsx

/*
#cgo LDFLAGS: -framework CoreServices
#include <stdlib.h>
#include "fsevents_darwin.h"
*/
import "C"

import (
	"errors"
	"runtime/cgo"
	"unsafe"
)

// macOS: FSEvents watches a whole tree with one stream and no descriptor per file (fsnotify's
// kqueue backend opens one per file and ran out of descriptors on data-heavy projects).

type nativeCB func(path string, flags uint32)

//export fsxCallback
func fsxCallback(id C.uintptr_t, n C.int, paths **C.char, flags *C.uint32_t) {
	cb, ok := cgo.Handle(id).Value().(nativeCB)
	if !ok {
		return
	}
	ps := unsafe.Slice(paths, int(n))
	fs := unsafe.Slice(flags, int(n))
	for i := range ps {
		cb(C.GoString(ps[i]), uint32(fs[i]))
	}
}

// startNative starts an FSEvents stream for root; stop ends it.
func startNative(root string, cb nativeCB) (stop func(), err error) {
	h := cgo.NewHandle(cb)
	cs := C.CString(root)
	defer C.free(unsafe.Pointer(cs))
	s := C.fsxStart(C.uintptr_t(h), cs)
	if s == nil {
		h.Delete()
		return nil, errors.New("FSEvents stream could not be started")
	}
	return func() { C.fsxStop(s); h.Delete() }, nil
}
