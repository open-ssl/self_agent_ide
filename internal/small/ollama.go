package small

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Ollama defaults (Settings → providers.ollamaUrl / ollamaModel).
const (
	DefaultOllamaURL   = "http://localhost:11434"
	DefaultOllamaModel = "qwen2.5:1.5b"
)

// Health-check limits: an Ollama that is off must cost ~nothing per call.
var (
	ollamaProbeTimeout = 150 * time.Millisecond
	ollamaCacheTTL     = 30 * time.Second
)

// Ollama is a client of a local Ollama server.
type Ollama struct {
	URL   string
	Model string
}

func (o Ollama) base() string {
	u := strings.TrimRight(o.URL, "/")
	if u == "" {
		u = DefaultOllamaURL
	}
	return u
}

func (o Ollama) model() string {
	if o.Model == "" {
		return DefaultOllamaModel
	}
	return o.Model
}

// Source names the backend in route reasons and the routing log.
func (o Ollama) Source() string { return "ollama:" + o.model() }

type health struct {
	at     time.Time
	up     bool
	models []string
}

var (
	healthMu sync.Mutex
	healthBy = map[string]health{}
	client   = &http.Client{}
)

// ResetHealth drops the cached health-checks (tests, settings changes).
func ResetHealth() {
	healthMu.Lock()
	healthBy = map[string]health{}
	healthMu.Unlock()
}

// Ready: the server answers GET /api/tags (150ms) and has the model pulled. Cached 30s.
func (o Ollama) Ready() bool {
	h := o.health()
	if !h.up {
		return false
	}
	want := o.model()
	for _, m := range h.models {
		if m == want || m == want+":latest" || (!strings.Contains(want, ":") && strings.HasPrefix(m, want+":")) {
			return true
		}
	}
	return false
}

func (o Ollama) health() health {
	key := o.base()
	healthMu.Lock()
	h, ok := healthBy[key]
	healthMu.Unlock()
	if ok && time.Since(h.at) < ollamaCacheTTL {
		return h
	}
	h = health{at: time.Now()}
	ctx, cancel := context.WithTimeout(context.Background(), ollamaProbeTimeout)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, key+"/api/tags", nil)
	if resp, err := client.Do(req); err == nil {
		var tags struct {
			Models []struct {
				Name string `json:"name"`
			} `json:"models"`
		}
		if resp.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tags) == nil {
			h.up = true
			for _, m := range tags.Models {
				h.models = append(h.models, m.Name)
			}
		}
		resp.Body.Close()
	}
	healthMu.Lock()
	healthBy[key] = h
	healthMu.Unlock()
	return h
}

// markDown makes the next calls skip Ollama until the cache expires (after a refused call).
func (o Ollama) markDown() {
	healthMu.Lock()
	healthBy[o.base()] = health{at: time.Now()}
	healthMu.Unlock()
}

// Chat sends one user message via POST /api/chat (no streaming, temperature 0, model kept
// loaded 10m). jsonOut asks for format "json".
func (o Ollama) Chat(ctx context.Context, prompt string, jsonOut bool, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	body := map[string]any{
		"model":      o.model(),
		"messages":   []map[string]string{{"role": "user", "content": prompt}},
		"stream":     false,
		"keep_alive": "10m",
		"options":    map[string]any{"temperature": 0},
		// Thinking models (qwen3, deepseek-r1) would reason first and miss the router's 2s budget;
		// models without thinking ignore the flag.
		"think": false,
	}
	if jsonOut {
		body["format"] = "json"
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.base()+"/api/chat", bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("ollama: timeout after %s", timeout)
		}
		o.markDown()
		return "", fmt.Errorf("ollama: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("ollama: HTTP %d", resp.StatusCode)
	}
	var r struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		Error string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r); err != nil {
		return "", fmt.Errorf("ollama: %w", err)
	}
	if r.Error != "" {
		return "", errors.New("ollama: " + r.Error)
	}
	out := strings.TrimSpace(r.Message.Content)
	if out == "" {
		return "", errors.New("ollama: empty answer")
	}
	return out, nil
}
