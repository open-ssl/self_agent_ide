//go:build darwin

package macos

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestCopyImagePutsImageOnPasteboard(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 7, 5))
	for x := 0; x < 7; x++ {
		for y := 0; y < 5; y++ {
			im.Set(x, y, color.RGBA{200, 10, 10, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	before := PasteboardChangeCount()
	if err := CopyImage(buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	if PasteboardChangeCount() == before {
		t.Fatal("pasteboard was not written")
	}
	got, err := png.Decode(bytes.NewReader(PasteboardImagePNG()))
	if err != nil {
		t.Fatal("no image on the pasteboard: ", err)
	}
	if b := got.Bounds(); b.Dx() != 7 || b.Dy() != 5 {
		t.Fatalf("size %v", b)
	}
	if CopyImage([]byte("not an image")) == nil {
		t.Fatal("garbage must be rejected")
	}
}
