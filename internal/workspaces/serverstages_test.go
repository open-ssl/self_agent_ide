package workspaces

import "testing"

// smart_bash's summarizer: local rungs only, whatever cloud models the env names.
func TestServerStagesLocalOnly(t *testing.T) {
	env := map[string]string{"SELF_IDE_OLLAMA_MODEL": "qwen2.5:1.5b", "SELF_IDE_LIGHT_MODEL": "haiku", "SELF_IDE_MID_MODEL": "sonnet"}
	st := serverStages(func(k string) string { return env[k] })
	if len(st) != 1 || st[0].Level != "ollama" {
		t.Fatalf("%v", st)
	}
	if st := serverStages(func(string) string { return "" }); len(st) != 0 {
		t.Fatal("no local model: rules only")
	}
}

func TestMCPConfigNoCloudRungs(t *testing.T) {
	cfg, _ := MCPConfig(Workspace{}, nil, nil, "/bin/selfide", SelfOptions{SmartBashRoot: "/p", PreferOllama: true, OllamaModel: "q", Apple: true})
	for _, bad := range []string{"SELF_IDE_LIGHT_MODEL", "SELF_IDE_MID_MODEL"} {
		if contains(cfg, bad) {
			t.Fatalf("%s in %s", bad, cfg)
		}
	}
	if !contains(cfg, `"SELF_IDE_APPLE":"1"`) {
		t.Fatal(cfg)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
