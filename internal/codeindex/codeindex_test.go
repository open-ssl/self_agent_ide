package codeindex

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindAndOutline(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a/x.go", "package a\n\nfunc Decide() {}\n\ntype Mode struct{}\n\nfunc (m Mode) Run() {}\n")
	write("web/y.ts", "export function decideRoute() {}\nexport interface Props {}\n")
	write("node_modules/z.ts", "export function Decide() {}\n")
	write("p.py", "class Router:\n    def decide(self):\n        pass\n")

	got, err := FindSymbol(root, "Decide", 10)
	if err != nil || len(got) != 1 || got[0].File != filepath.Join("a", "x.go") || got[0].Line != 3 {
		t.Fatalf("find: %+v %v", got, err)
	}
	if got, _ := FindSymbol(root, "deci", 10); len(got) != 2 {
		t.Fatalf("prefix: %+v", got)
	}
	out, err := Outline(root, "a/x.go")
	if err != nil || len(out) != 3 || out[2].Kind != "method" {
		t.Fatalf("outline: %+v %v", out, err)
	}
	if _, err := Outline(root, "../etc/passwd"); err == nil {
		t.Fatal("must refuse paths outside the root")
	}
}
