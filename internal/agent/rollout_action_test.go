package agent

import "testing"

func TestRolloutActionRefusals(t *testing.T) {
	root := t.TempDir()
	r := DoRollout(RolloutRequest{Root: root, WorktreePath: root, TargetOverride: "main", TestsGreen: false})
	if r.Merged || r.Error == "" {
		t.Fatalf("red tests must refuse the rollout: %+v", r)
	}
	r = DoRollout(RolloutRequest{Root: root, WorktreePath: root, TargetOverride: "main", TestsGreen: true, RequireAcceptance: true})
	if r.Merged || r.Error == "" {
		t.Fatalf("missing acceptance must refuse the rollout: %+v", r)
	}
	if p := DoRolloutPush(root, "main", false); p.Merged || p.Error == "" {
		t.Fatalf("push without confirmation must be refused: %+v", p)
	}
}
