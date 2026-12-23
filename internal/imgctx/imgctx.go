// Package imgctx keeps images small and unique in the agent's context. Everything runs locally
// (Go image codecs, macOS sips as a fallback); no model is called to shrink an image.
//
//   - Shrink: downscales an image over MaxSide (aspect kept) and re-encodes it (JPEG for opaque
//     images, best-compression PNG with alpha) when that is clearly smaller.
//   - Hash: content identity used to spot the same image loaded twice in a session.
package imgctx

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // registers the GIF decoder
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Options: the thresholds (settings.images).
type Options struct {
	Enabled bool `json:"enabled"`
	// MaxSide: longest side in pixels; larger images are downscaled.
	MaxSide int `json:"maxSide"`
	// Quality: JPEG quality 1..100.
	Quality int `json:"quality"`
	// MaxBase64Chars: an image whose base64 is still larger after shrinking gets a warning
	// (in the transcript pass: it is replaced by a note).
	MaxBase64Chars int `json:"maxBase64Chars"`
	// LightReads: the lead does not read images itself; the Read is blocked and the light model
	// reads them through claude_ask.
	LightReads bool `json:"lightReads,omitempty"`
}

// Defaults: 1280 px, quality 80, 400k base64 chars.
func Defaults() Options {
	return Options{Enabled: true, MaxSide: 1280, Quality: 80, MaxBase64Chars: 400_000}
}

// Normalize fills zero/invalid values from Defaults.
func (o Options) Normalize() Options {
	d := Defaults()
	if o.MaxSide < 64 {
		o.MaxSide = d.MaxSide
	}
	if o.Quality < 1 || o.Quality > 100 {
		o.Quality = d.Quality
	}
	if o.MaxBase64Chars <= 0 {
		o.MaxBase64Chars = d.MaxBase64Chars
	}
	return o
}

// B64Len: base64 length of n bytes.
func B64Len(n int) int { return (n + 2) / 3 * 4 }

// Hash: short content id (sha256 prefix) of raw bytes or of a base64 string.
func Hash(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:8])
}

// Result of Shrink.
type Result struct {
	Data      []byte
	MediaType string
	W, H      int // original size (0 when unknown)
	NewW      int
	NewH      int
	Changed   bool   // Data differs from the input
	Via       string // "go", "sips" or ""
}

// ErrUnsupported: the image could not be decoded by any available tool.
var ErrUnsupported = errors.New("image format not supported")

// Native shrinks with an OS tool when Go cannot decode the format (e.g. WebP, HEIC). It is a
// variable so tests can make it fail or disappear.
var Native = sipsShrink

// Shrink returns a smaller version of data when the image is over MaxSide or re-encoding saves
// at least 10%; otherwise the input unchanged (Changed=false). An error means nothing could be
// done (the caller decides whether to keep the original or drop it).
func Shrink(data []byte, mediaType string, o Options) (Result, error) {
	o = o.Normalize()
	r := Result{Data: data, MediaType: mediaType}
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		if Native == nil {
			return r, ErrUnsupported
		}
		out, w, h, nerr := Native(data, o)
		if nerr != nil {
			return r, fmt.Errorf("%w: %v", ErrUnsupported, nerr)
		}
		if len(out) >= len(data) {
			return r, nil
		}
		r.Data, r.MediaType, r.NewW, r.NewH, r.Changed, r.Via = out, "image/jpeg", w, h, true, "sips"
		return r, nil
	}
	b := img.Bounds()
	r.W, r.H, r.NewW, r.NewH = b.Dx(), b.Dy(), b.Dx(), b.Dy()
	resized := false
	if nw, nh := fit(b.Dx(), b.Dy(), o.MaxSide); nw != b.Dx() || nh != b.Dy() {
		img = downscale(img, nw, nh)
		r.NewW, r.NewH, resized = nw, nh, true
	}
	if format == "gif" && !resized {
		return r, nil // animated GIFs would lose frames; small ones stay
	}
	var buf bytes.Buffer
	outType := "image/jpeg"
	if hasAlpha(img) {
		outType = "image/png"
		enc := png.Encoder{CompressionLevel: png.BestCompression}
		err = enc.Encode(&buf, img)
	} else {
		err = jpeg.Encode(&buf, flatten(img), &jpeg.Options{Quality: o.Quality})
	}
	if err != nil {
		return r, err
	}
	if !resized && buf.Len() > len(data)*9/10 {
		return r, nil // not worth it
	}
	r.Data, r.MediaType, r.Changed, r.Via = buf.Bytes(), outType, true, "go"
	return r, nil
}

// fit scales w×h so the longest side is at most max.
func fit(w, h, max int) (int, int) {
	if w <= max && h <= max || w <= 0 || h <= 0 {
		return w, h
	}
	if w >= h {
		return max, maxInt(1, h*max/w)
	}
	return maxInt(1, w*max/h), max
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// downscale: area averaging (box filter), good for screenshots and text.
func downscale(src image.Image, w, h int) *image.NRGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	in := image.NewNRGBA(image.Rect(0, 0, sw, sh))
	draw.Draw(in, in.Bounds(), src, b.Min, draw.Src)
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		y0, y1 := y*sh/h, (y+1)*sh/h
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := 0; x < w; x++ {
			x0, x1 := x*sw/w, (x+1)*sw/w
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var r, g, bl, a, n uint64
			for yy := y0; yy < y1; yy++ {
				i := in.PixOffset(x0, yy)
				for xx := x0; xx < x1; xx++ {
					p := in.Pix[i : i+4 : i+4]
					al := uint64(p[3])
					r += uint64(p[0]) * al
					g += uint64(p[1]) * al
					bl += uint64(p[2]) * al
					a += al
					n++
					i += 4
				}
			}
			o := out.PixOffset(x, y)
			if a > 0 {
				out.Pix[o], out.Pix[o+1], out.Pix[o+2] = uint8(r/a), uint8(g/a), uint8(bl/a)
			}
			out.Pix[o+3] = uint8(a / n)
		}
	}
	return out
}

func hasAlpha(img image.Image) bool {
	if o, ok := img.(interface{ Opaque() bool }); ok {
		return !o.Opaque()
	}
	return true
}

// flatten draws img over white (JPEG has no alpha).
func flatten(img image.Image) image.Image {
	if o, ok := img.(interface{ Opaque() bool }); ok && o.Opaque() {
		return img
	}
	b := img.Bounds()
	out := image.NewRGBA(b)
	draw.Draw(out, b, &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(out, b, img, b.Min, draw.Over)
	return out
}

// sipsShrink uses macOS sips: downscale to MaxSide and convert to JPEG.
func sipsShrink(data []byte, o Options) ([]byte, int, int, error) {
	bin, err := exec.LookPath("sips")
	if err != nil {
		return nil, 0, 0, errors.New("sips not available")
	}
	dir, err := os.MkdirTemp("", "selfide-img-")
	if err != nil {
		return nil, 0, 0, err
	}
	defer os.RemoveAll(dir)
	in, out := filepath.Join(dir, "in"), filepath.Join(dir, "out.jpg")
	if err := os.WriteFile(in, data, 0o600); err != nil {
		return nil, 0, 0, err
	}
	cmd := exec.Command(bin, "-Z", fmt.Sprint(o.MaxSide), "-s", "format", "jpeg", "-s", "formatOptions", fmt.Sprint(o.Quality), in, "--out", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		return nil, 0, 0, fmt.Errorf("sips: %v: %s", err, strings.TrimSpace(string(b)))
	}
	res, err := os.ReadFile(out)
	if err != nil {
		return nil, 0, 0, err
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(res))
	if err != nil {
		return nil, 0, 0, err
	}
	return res, cfg.Width, cfg.Height, nil
}

// IsImagePath: extensions the CLI's Read returns as image blocks.
func IsImagePath(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	}
	return false
}

func decodeConfig(data []byte) (image.Config, string, error) {
	return image.DecodeConfig(bytes.NewReader(data))
}
