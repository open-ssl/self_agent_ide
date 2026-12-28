package macos

import "testing"

func TestDictationState(t *testing.T) {
	var d dictationState
	if d.partial() != "" {
		t.Fatal("empty state must give empty text")
	}
	d.feed("HYP:hello wor\r\n")
	if d.partial() != "hello wor" {
		t.Fatalf("got %q", d.partial())
	}
	d.feed("TEXT:hello world")
	d.feed("HYP:again")
	if d.partial() != "hello world again" {
		t.Fatalf("got %q", d.partial())
	}
	d.feed("TEXT:   ")
	d.feed("ERR:no microphone")
	if d.err != "no microphone" {
		t.Fatalf("err %q", d.err)
	}
}
