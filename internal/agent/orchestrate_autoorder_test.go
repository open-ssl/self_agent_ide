package agent

import (
	"slices"
	"testing"

	"github.com/open-ssl/harness_ade_core/supervisor"
)

func TestAutoOrderTasksChainsSharedFiles(t *testing.T) {
	plan := supervisor.Plan{Tasks: []supervisor.Task{
		{ID: "t1", Scope: []string{"a.go", "b.go"}},
		{ID: "t2", Scope: []string{"c.go"}},
		{ID: "t3", Scope: []string{"b.go"}},
	}}
	autoOrderTasks(&plan)
	if !slices.Equal(plan.Tasks[2].DependsOn, []string{"t1"}) || len(plan.Tasks[1].DependsOn) != 0 {
		t.Fatalf("deps: %+v", plan.Tasks)
	}
	if why := sharedScopeFree(plan); why != "" {
		t.Fatal(why)
	}
}

func sharedScopeFree(p supervisor.Plan) string {
	for i, a := range p.Tasks {
		for _, b := range p.Tasks[i+1:] {
			if sharedScope(a.Scope, b.Scope) != "" && !slices.Contains(b.DependsOn, a.ID) {
				return "unordered " + a.ID + " " + b.ID
			}
		}
	}
	return ""
}
