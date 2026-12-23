package settings

import "testing"

func TestFillPipelineStages(t *testing.T) {
	def := M{"pipeline": map[string]any{"execution": map[string]any{}, "gui_check": map[string]any{"enabled": true, "agent": "gui-tester"}}}

	old := M{"pipeline": map[string]any{"execution": map[string]any{"agent": "code"}}}
	fillPipelineStages(old, def)
	p := old["pipeline"].(map[string]any)
	if g, ok := p["gui_check"].(map[string]any); !ok || g["agent"] != "gui-tester" || p["execution"] == nil {
		t.Fatalf("a stored mode that never saw the stage takes the default: %v", p)
	}

	off := M{"pipeline": map[string]any{"gui_check": map[string]any{"enabled": false}}}
	fillPipelineStages(off, def)
	if off["pipeline"].(map[string]any)["gui_check"].(map[string]any)["enabled"] != false {
		t.Fatal("a stage the user turned off stays off")
	}

	none := M{}
	fillPipelineStages(none, def)
	if _, ok := none["pipeline"]; ok {
		t.Fatal("a mode without a pipeline is left alone")
	}
	// The default itself is not modified.
	if len(def["pipeline"].(map[string]any)) != 2 {
		t.Fatal("default changed")
	}
}
