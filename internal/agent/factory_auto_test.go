package agent

import "testing"

// Factory runs like Code in auto mode: corrections, the plan rocket and lead-plan conversion apply to it too.
func TestFactoryIsACodingModeLikeCode(t *testing.T) {
	for _, id := range []string{"code", "bug", "factory"} {
		if !isCodingMode(id) {
			t.Errorf("isCodingMode(%q) = false", id)
		}
	}
	if isCodingMode("deep") || isCodingMode("plan") {
		t.Error("read-only modes must not be coding modes")
	}
}

func TestRocketKeepsFactory(t *testing.T) {
	cases := map[string]string{"factory": "factory", "fast": "code", "plan": "code", "": "code", "code": "code", "deep": "deep"}
	for in, want := range cases {
		if got := liftAutoMode(in); got != want {
			t.Errorf("liftAutoMode(%q) = %q, want %q", in, got, want)
		}
	}
}
