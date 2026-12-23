package claude

import (
	"strings"
	"testing"
)

// The image Read hook rides in the single --settings value next to the edit-only hook.
func TestBuildArgsImageHook(t *testing.T) {
	args, env, err := BuildArgs(Mode{}, ArgsContext{ImageHook: "'/x/Self IDE' --image-hook", ImageOptions: `{"enabled":true}`, EditOnly: "/p/plan.md", EditOnlyHook: "'/x' --edit-only"})
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(args, " ")
	if strings.Count(all, "--settings") != 1 || !strings.Contains(all, `"matcher":"Read|Grep|Glob"`) || !strings.Contains(all, "--image-hook") || !strings.Contains(all, "--edit-only") {
		t.Fatalf("args: %s", all)
	}
	if env["SELF_IDE_IMAGES"] != `{"enabled":true}` {
		t.Fatalf("env: %v", env)
	}
	if args, _, _ := BuildArgs(Mode{}, ArgsContext{}); strings.Contains(strings.Join(args, " "), "image-hook") {
		t.Fatal("no hook when off")
	}
}
