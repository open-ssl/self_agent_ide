package workspaces

import "testing"

func TestOpenCodeProgress(t *testing.T) {
	st, ok := openCodeProgress([]byte(`{"type":"text","part":{"text":"Looking at the hook"}}`))
	if !ok || st.Text != "Looking at the hook" || st.Tool != "" {
		t.Errorf("text: %+v %v", st, ok)
	}
	st, ok = openCodeProgress([]byte(`{"type":"tool_use","part":{"tool":"read","state":{"input":{"filePath":"a.go"}}}}`))
	if !ok || st.Tool != "read" || st.Input["filePath"] != "a.go" {
		t.Errorf("tool: %+v %v", st, ok)
	}
	for _, in := range []string{`{"type":"step_start","part":{}}`, `garbage`} {
		if _, ok := openCodeProgress([]byte(in)); ok {
			t.Errorf("%s must be skipped", in)
		}
	}
}
