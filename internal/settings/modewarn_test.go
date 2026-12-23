package settings

import "testing"

func TestModeWarnings(t *testing.T) {
	sup := M{"id": "code", "supervisor": true, "permissionMode": "auto"}
	if len(ModeWarnings(sup, "opus", "opus")) != 1 {
		t.Fatal("mid == heavy must warn")
	}
	if len(ModeWarnings(sup, "opus", "sonnet")) != 0 {
		t.Fatal("distinct mid must not warn")
	}
	if len(ModeWarnings(M{"id": "plan", "supervisor": true, "permissionMode": "plan"}, "opus", "opus")) != 0 {
		t.Fatal("plan never has implementer")
	}
}

func TestCheckModesTierConflict(t *testing.T) {
	m := M{"id": "x", "permissionMode": "auto", "label": "", "prefix": "", "suffix": "", "heavyModel": "", "lightModel": "", "midModel": "", "routing": "", "minTier": "heavy", "maxTier": "light"}
	if checkModes([]M{m}) == nil {
		t.Fatal("minTier above maxTier must fail")
	}
}

func TestMigrateOllama(t *testing.T) {
	stock := M{"providers": map[string]any{"preferOllama": true, "ollamaModel": "qwen2.5:1.5b"}}
	if !migrateOllama(stock) || stock["providers"].(map[string]any)["preferOllama"] != false {
		t.Fatal("stock Ollama setup must be reset")
	}
	if migrateOllama(stock) {
		t.Fatal("migration must run once")
	}
	custom := M{"providers": map[string]any{"preferOllama": true, "ollamaModel": "qwen3:1.7b"}}
	migrateOllama(custom)
	if custom["providers"].(map[string]any)["preferOllama"] != true {
		t.Fatal("a custom model is the user's choice and must stay")
	}
}
