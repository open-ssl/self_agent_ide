package claude

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Models available to the signed-in subscription, as the CLI reports them in its
// stream-json "initialize" handshake (the same list the VS Code extension shows).
// Cached for modelCacheTTL (a new model shows up soon after the subscription gets it); falls back to the built-in list when the CLI cannot be asked.
var modelCache struct {
	sync.Mutex
	at   time.Time
	list []map[string]any
}

type cliModel struct {
	Value         string `json:"value"`
	ResolvedModel string `json:"resolvedModel"`
	DisplayName   string `json:"displayName"`
	Description   string `json:"description"`
}

const modelCacheTTL = 5 * time.Minute

// ResetModels drops the cached list: the next Models call asks the CLI again (Providers → Check Again).
func ResetModels() {
	modelCache.Lock()
	modelCache.list = nil
	modelCache.Unlock()
}

func weightOf(id string) string {
	switch {
	case strings.Contains(id, "haiku"):
		return "light"
	case strings.Contains(id, "opus"), strings.Contains(id, "fable"):
		return "heavy"
	}
	return "any"
}

// toOptions maps the CLI list to ModelOption ({id,label,weight,description}).
func toOptions(ms []cliModel) []map[string]any {
	out := []map[string]any{}
	seen := map[string]bool{}
	for _, m := range ms {
		if m.Value == "" || m.Value == "default" || seen[m.Value] {
			continue
		}
		seen[m.Value] = true
		label := m.DisplayName
		if label == "" {
			label = m.Value
		}
		out = append(out, map[string]any{"id": m.Value, "label": label, "weight": weightOf(m.Value), "description": m.Description})
	}
	return out
}

func (a *Adapter) fetchModels() ([]map[string]any, error) {
	bin, err := a.Binary()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--strict-mcp-config", "--disable-slash-commands")
	cmd.Env = os.Environ()
	cmd.Dir = os.TempDir()
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer func() { _ = in.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	if _, err := in.Write([]byte(`{"type":"control_request","request_id":"selfide-models","request":{"subtype":"initialize"}}` + "\n")); err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
	for sc.Scan() {
		var msg struct {
			Type     string `json:"type"`
			Response struct {
				RequestID string `json:"request_id"`
				Response  struct {
					Models []cliModel `json:"models"`
				} `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal(sc.Bytes(), &msg) != nil || msg.Type != "control_response" || msg.Response.RequestID != "selfide-models" {
			continue
		}
		if l := toOptions(msg.Response.Response.Models); len(l) > 0 {
			return l, nil
		}
		break
	}
	return nil, ctx.Err()
}

func (a *Adapter) Models() []map[string]any {
	modelCache.Lock()
	defer modelCache.Unlock()
	if modelCache.list != nil && time.Since(modelCache.at) < modelCacheTTL {
		return modelCache.list
	}
	if l, err := a.fetchModels(); err == nil && len(l) > 0 {
		modelCache.list, modelCache.at = l, time.Now()
		return l
	}
	if modelCache.list != nil {
		return modelCache.list
	}
	return []map[string]any{}
}

// HasModel: whether the CLI still lists the model (alias or id). An unknown list counts as yes.
func (a *Adapter) HasModel(model string) bool {
	l := a.Models()
	if len(l) == 0 {
		return true
	}
	for _, m := range l {
		id, _ := m["id"].(string)
		if id == model || strings.Contains(id, model) || strings.Contains(model, id) && id != "" {
			return true
		}
	}
	return false
}
