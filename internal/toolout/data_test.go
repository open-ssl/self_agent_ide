package toolout

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestIsDataLike(t *testing.T) {
	var csv, logs strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&csv, "WINUSDT,%d,0.0000%d,0.0000%d,%d\n", 1796715180000+i*60000, 5265+i, 4760+i, i%7)
		fmt.Fprintf(&logs, "building package number %d of the project\n", i)
	}
	if !IsDataLike(csv.String()) || !IsDataLike("| k | n | pnl |\n|1|2|3.5|\n|2|3|4.1|\n|3|4|-1.2|\n|4|5|0.3|\n|5|6|2.2|") {
		t.Fatal("csv/table must be data")
	}
	if IsDataLike(logs.String()) || IsDataLike("ok") {
		t.Fatal("prose logs are not data")
	}
}

// Data is clipped deterministically, never sent to a model; other summaries carry the lossy note.
func TestProcessDataNeverSummarized(t *testing.T) {
	var csv strings.Builder
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&csv, "%d,%d.%d,%d\n", 1796715180000+i, i, i%97, i%5)
	}
	asked := 0
	st := []Stage{{Level: "ollama", Ask: func(context.Context, string) (string, error) { asked++; return "short", nil }}}
	r := Process(context.Background(), "Bash", csv.String(), false, st)
	if asked != 0 || r.Level != LevelDeterministic || !strings.Contains(r.Text, "1796715180000,0.0,0") {
		t.Fatalf("asked %d level %s", asked, r.Level)
	}
	var pb strings.Builder
	for i := 0; i < 600; i++ {
		fmt.Fprintf(&pb, "compiling module %c%c with warnings about style\n", 'a'+i%26, 'a'+i/26%26)
	}
	prose := pb.String()
	r = Process(context.Background(), "Bash", prose, false, st)
	if asked != 1 || !strings.Contains(r.Text, "NOT preserved") {
		t.Fatalf("prose: asked %d %q", asked, r.Text)
	}
}
