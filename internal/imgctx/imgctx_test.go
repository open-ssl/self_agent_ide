package imgctx

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// noisyPNG: a w×h opaque image that compresses badly as PNG (like a photo/screenshot).
func noisyPNG(t *testing.T, w, h int, alpha bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewSource(1))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a := uint8(255)
			if alpha && x < w/2 {
				a = 128
			}
			img.Set(x, y, color.NRGBA{uint8(x + r.Intn(40)), uint8(y + r.Intn(40)), uint8(r.Intn(255)), a})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestShrinkResizesAndRecompresses(t *testing.T) {
	in := noisyPNG(t, 2400, 1200, false)
	r, err := Shrink(in, "image/png", Options{Enabled: true, MaxSide: 1024, Quality: 75})
	if err != nil || !r.Changed {
		t.Fatalf("err=%v changed=%v", err, r.Changed)
	}
	if r.W != 2400 || r.NewW != 1024 || r.NewH != 512 || r.MediaType != "image/jpeg" {
		t.Fatalf("%+v", r)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(r.Data))
	if err != nil || cfg.Width != 1024 || cfg.Height != 512 {
		t.Fatalf("output %v %+v", err, cfg)
	}
	if len(r.Data) >= len(in)/4 {
		t.Fatalf("not much smaller: %d → %d", len(in), len(r.Data))
	}
}

func TestShrinkKeepsAlphaAsPNG(t *testing.T) {
	r, err := Shrink(noisyPNG(t, 1600, 400, true), "image/png", Options{MaxSide: 800})
	if err != nil || r.MediaType != "image/png" || r.NewW != 800 || r.NewH != 200 {
		t.Fatalf("%v %+v", err, r)
	}
}

func TestShrinkLeavesSmallCompactImages(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 50, 50)) // flat: PNG beats JPEG
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	r, err := Shrink(b.Bytes(), "image/png", Defaults())
	if err != nil || r.Changed || !bytes.Equal(r.Data, b.Bytes()) {
		t.Fatalf("%v %+v", err, r.Changed)
	}
}

func TestShrinkFallbacks(t *testing.T) {
	old := Native
	defer func() { Native = old }()
	junk := []byte(strings.Repeat("not an image", 100))

	Native = nil // no tool at all
	if r, err := Shrink(junk, "image/webp", Defaults()); !errors.Is(err, ErrUnsupported) || !bytes.Equal(r.Data, junk) {
		t.Fatalf("no native: %v", err)
	}
	Native = func([]byte, Options) ([]byte, int, int, error) { return nil, 0, 0, errors.New("sips crashed") }
	if r, err := Shrink(junk, "image/webp", Defaults()); !errors.Is(err, ErrUnsupported) || r.Changed {
		t.Fatalf("failing native: %v", err)
	}
	Native = func([]byte, Options) ([]byte, int, int, error) { return []byte("small"), 10, 5, nil }
	if r, err := Shrink(junk, "image/webp", Defaults()); err != nil || !r.Changed || r.Via != "sips" || string(r.Data) != "small" {
		t.Fatalf("native: %v %+v", err, r)
	}
}

func TestNormalize(t *testing.T) {
	if o := (Options{Quality: 500, MaxSide: 3}).Normalize(); o.Quality != 80 || o.MaxSide != 1280 || o.MaxBase64Chars != 400_000 {
		t.Fatalf("%+v", o)
	}
}

func hookInput(session, transcript, path string) HookInput {
	in := HookInput{SessionID: session, TranscriptPath: transcript, ToolName: "Read"}
	in.ToolInput.FilePath = path
	return in
}

// The hook redirects an oversized image to a shrunk copy, then blocks a second Read of the same
// unchanged image once it is in the transcript; a changed file is served again.
func TestHookShrinksAndDeduplicates(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	img := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(img, noisyPNG(t, 2000, 1000, false), 0o644); err != nil {
		t.Fatal(err)
	}
	tr := filepath.Join(dir, "s.jsonl")
	_ = os.WriteFile(tr, []byte(`{"type":"user"}`), 0o644)
	o := Options{Enabled: true, MaxSide: 1000}

	d := Decide(hookInput("s1", tr, img), o)
	if d.Block != "" || d.Path == "" || !strings.HasPrefix(d.Path, CacheDir()) {
		t.Fatalf("first read: %+v", d)
	}
	shrunk, _ := os.ReadFile(d.Path)
	// the CLI writes the served image into the transcript
	_ = os.WriteFile(tr, []byte(`{"type":"user","message":{"content":[{"type":"tool_result","content":[{"type":"image","source":{"type":"base64","data":"`+base64.StdEncoding.EncodeToString(shrunk)+`"}}]}]}}`), 0o644)

	d2 := Decide(hookInput("s1", tr, img), o)
	if d2.Block == "" || !strings.Contains(d2.Block, "already loaded") {
		t.Fatalf("second read must be blocked: %+v", d2)
	}
	st := SessionStats("s1")
	if st.Shrunk != 1 || st.Duplicates != 1 || st.SavedChars <= 0 || st.DupChars != B64Len(len(shrunk)) {
		t.Fatalf("stats %+v", st)
	}

	// another session (another transcript) loads it again
	tr2 := filepath.Join(dir, "s2.jsonl")
	if d3 := Decide(hookInput("s2", tr2, img), o); d3.Block != "" || d3.Path == "" {
		t.Fatalf("other session: %+v", d3)
	}
	// the file changes → a new image, not a duplicate
	_ = os.WriteFile(img, noisyPNG(t, 1800, 900, false), 0o644)
	if d4 := Decide(hookInput("s1", tr, img), o); d4.Block != "" || d4.Path == "" {
		t.Fatalf("changed file: %+v", d4)
	}
}

func TestHookPassesThrough(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	_ = os.WriteFile(src, []byte("package main"), 0o644)
	if d := Decide(hookInput("s", "", src), Defaults()); d != (HookDecision{}) {
		t.Fatalf("non-image: %+v", d)
	}
	if d := Decide(hookInput("s", "", filepath.Join(dir, "missing.png")), Defaults()); d != (HookDecision{}) {
		t.Fatalf("missing: %+v", d)
	}
	img := filepath.Join(dir, "big.png")
	_ = os.WriteFile(img, noisyPNG(t, 2000, 1000, false), 0o644)
	if d := Decide(hookInput("s", "", img), Options{Enabled: false}); d != (HookDecision{}) {
		t.Fatalf("disabled: %+v", d)
	}
	// an undecodable "image" with no native tool: read as is, with a warning when it is huge
	old := Native
	Native = nil
	defer func() { Native = old }()
	bad := filepath.Join(dir, "x.webp")
	_ = os.WriteFile(bad, bytes.Repeat([]byte{1, 2, 3}, 200_000), 0o644)
	d := Decide(hookInput("s", "", bad), Options{Enabled: true, MaxBase64Chars: 100_000})
	if d.Block != "" || d.Path != "" || !strings.Contains(d.Context, "could not be shrunk") {
		t.Fatalf("unsupported: %+v", d)
	}
	if st := SessionStats("s"); st.Warnings != 1 || st.Unsupported != 1 {
		t.Fatalf("stats %+v", st)
	}
}
