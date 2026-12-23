package agent

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"strings"
	"testing"

	"selfide/internal/imgctx"
)

func b64PNG(t *testing.T, w, h int, seed int64) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewSource(seed))
	for i := range img.Pix {
		img.Pix[i] = uint8(r.Intn(256))
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	img.Set(0, 0, color.White)
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

func imageTurn(prompt, id, path, b64 string) []string {
	var l []string
	if prompt != "" {
		l = append(l, transcriptLine(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": prompt}}))
	}
	img := map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png", "data": b64}}
	return append(l,
		transcriptLine(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "id": id, "name": "Read", "input": map[string]any{"file_path": path}}}}}),
		transcriptLine(map[string]any{"type": "user", "toolUseResult": map[string]any{"file": map[string]any{"base64": b64}}, "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": []any{img}}}}}))
}

// A big screenshot is shrunk; reading it again (raw or already shrunk) leaves one copy;
// a different image stays.
func TestProcessObjectsImages(t *testing.T) {
	big := b64PNG(t, 1600, 900, 1)
	other := b64PNG(t, 100, 60, 2)
	var lines []string
	lines = append(lines, imageTurn("look", "r1", "/p/shot.png", big)...)
	lines = append(lines, imageTurn("again", "r2", "/p/shot.png", big)...)
	lines = append(lines, imageTurn("", "r3", "/p/icon.png", other)...)
	lines = append(lines, imageTurn("", "r4", "/p/icon.png", other)...)
	data := []byte(strings.Join(lines, "\n"))

	out, st := ProcessObjects(data, imgctx.Options{Enabled: true, MaxSide: 800, Quality: 70})
	s := string(out)
	if st.Shrunk != 1 || st.Duplicates != 2 || st.SavedChars <= len(big)/2 {
		t.Fatalf("stats %+v", st)
	}
	if strings.Contains(s, big) || strings.Count(s, other) != 2 { // the kept icon: block + its raw toolUseResult
		t.Fatal("the raw screenshot must be gone and the icon kept once")
	}
	if strings.Count(s, "already loaded earlier in this session: /p/shot.png") != 1 || strings.Count(s, "/p/icon.png (sha") != 1 {
		t.Fatalf("notes: %.600s", s)
	}
	if strings.Count(s, "toolUseResult") != 1 { // only the untouched first icon line keeps its raw copy
		t.Fatalf("raw copies: %d", strings.Count(s, "toolUseResult"))
	}
	if !strings.Contains(s, `"media_type":"image/jpeg"`) {
		t.Fatal("shrunk image must be JPEG")
	}

	// a second pass changes nothing; a later re-read of the raw screenshot is caught after shrinking
	again, st2 := ProcessObjects(out, imgctx.Options{Enabled: true, MaxSide: 800, Quality: 70})
	if st2.Shrunk+st2.Duplicates != 0 || !bytes.Equal(again, out) {
		t.Fatalf("second pass: %+v", st2)
	}
	more := append(bytes.Clone(out), []byte("\n"+strings.Join(imageTurn("third", "r5", "/p/shot.png", big), "\n"))...)
	_, st3 := ProcessObjects(more, imgctx.Options{Enabled: true, MaxSide: 800, Quality: 70})
	if st3.Duplicates != 1 || st3.Shrunk != 0 {
		t.Fatalf("re-read after shrink: %+v", st3)
	}

	if same, st4 := ProcessObjects(data, imgctx.Options{Enabled: false}); st4.Shrunk+st4.Duplicates != 0 || !bytes.Equal(same, data) {
		t.Fatal("disabled must not touch the transcript")
	}
}

// Identical bulky text results: the latest copy stays (with its raw toolUseResult), older ones become notes.
func TestProcessObjectsTextDuplicates(t *testing.T) {
	big := strings.Repeat("line of output\n", 300)
	var lines []string
	lines = append(lines, toolTurn("one", "b1", "Bash", big)...)
	lines = append(lines, toolTurn("two", "b2", "Bash", big)...)
	lines = append(lines, toolTurn("", "s1", "Bash", "short")...)
	lines = append(lines, toolTurn("", "s2", "Bash", "short")...)
	out, st := ProcessObjects([]byte(strings.Join(lines, "\n")), imgctx.Defaults())
	s := string(out)
	if st.Duplicates != 1 || st.DupChars != len(big) || strings.Count(s, "line of output") != 600 {
		t.Fatalf("stats %+v", st)
	}
	if i, j := strings.Index(s, "older copy removed"), strings.Index(s, "line of output"); i < 0 || i > j {
		t.Fatal("the older copy must be the one replaced")
	}
	if strings.Count(s, `"short"`) != 4 {
		t.Fatal("short results stay")
	}
}

// Pasted images and documents are deduplicated too.
func TestProcessObjectsPastedDuplicates(t *testing.T) {
	doc := strings.Repeat("JVBERi0xLjQK", 100)
	pasted := func() string {
		return transcriptLine(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "text", "text": "see"},
			map[string]any{"type": "document", "source": map[string]any{"type": "base64", "media_type": "application/pdf", "data": doc}},
		}}})
	}
	out, st := ProcessObjects([]byte(pasted()+"\n"+pasted()), imgctx.Defaults())
	if st.Duplicates != 1 || strings.Count(string(out), doc) != 1 || !strings.Contains(string(out), "[document already loaded") {
		t.Fatalf("%+v %.300s", st, out)
	}
}
