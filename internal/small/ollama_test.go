package small

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// fakeOllama serves /api/tags with qwen2.5:1.5b and answers /api/chat after delay.
func fakeOllama(t *testing.T, answer string, delay time.Duration) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_, _ = w.Write([]byte(`{"models":[{"name":"qwen2.5:1.5b"}]}`))
		case "/api/chat":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["stream"] != false || body["format"] != "json" || body["keep_alive"] != "10m" {
				t.Errorf("bad request: %v", body)
			}
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"role": "assistant", "content": answer}})
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func testModel(url string) (*Model, *int) {
	calls := 0
	m := &Model{cfg: func() Config {
		return Config{Model: "haiku", PreferOllama: true, Ollama: Ollama{URL: url, Model: "qwen2.5:1.5b"}}
	}}
	m.cloud = func(string, string, time.Duration) (string, error) { calls++; return `{"complexity":"low"}`, nil }
	return m, &calls
}

func TestOllamaAnswersJSON(t *testing.T) {
	ResetHealth()
	srv := fakeOllama(t, `{"complexity":"high","confidence":0.9}`, 0)
	m, calls := testModel(srv.URL)
	out, src, err := m.AskRouter("classify", time.Second)
	if err != nil || src != "ollama:qwen2.5:1.5b" || out != `{"complexity":"high","confidence":0.9}` || *calls != 0 {
		t.Fatalf("out=%q src=%q err=%v cloud=%d", out, src, err, *calls)
	}
}

func TestOllamaOffFallsBackFast(t *testing.T) {
	ResetHealth()
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	url := "http://" + l.Addr().String()
	l.Close() // connection refused
	m, calls := testModel(url)
	start := time.Now()
	// The router is local only: no cloud call, a fast error (it falls back to heuristics).
	_, _, err := m.AskRouter("classify", time.Second)
	if err == nil || *calls != 0 {
		t.Fatalf("router must not call the cloud: err=%v cloud=%d", err, *calls)
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("fallback too slow: %s", d)
	}
	// Other helpers still fall back to the cloud; the health check is cached.
	start = time.Now()
	_, src, _ := m.AskWith("classify", AskOptions{Timeout: time.Second})
	if src != "claude:haiku" || *calls != 1 || time.Since(start) > 50*time.Millisecond {
		t.Fatalf("health-check not cached or no cloud fallback: %s", src)
	}
}

func TestOllamaColdStartTimeoutFallsBack(t *testing.T) {
	ResetHealth()
	srv := fakeOllama(t, `{"complexity":"high"}`, 3*time.Second)
	m, calls := testModel(srv.URL)
	start := time.Now()
	out, src, err := m.AskWith("classify", AskOptions{Timeout: time.Second, LocalTimeout: 200 * time.Millisecond, JSON: true})
	if err != nil || src != "claude:haiku" || out == "" || *calls != 1 {
		t.Fatalf("out=%q src=%q err=%v", out, src, err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("timeout not honoured: %s", d)
	}
}

func TestOllamaModelNotPulled(t *testing.T) {
	ResetHealth()
	srv := fakeOllama(t, "x", 0)
	m, _ := testModel(srv.URL)
	c := m.cfg()
	c.Ollama.Model = "llama3:8b"
	m.cfg = func() Config { return c }
	if _, src, _ := m.AskWith("x", AskOptions{Timeout: time.Second}); src != "claude:haiku" {
		t.Fatalf("missing model must fall back, got %s", src)
	}
	if _, _, err := m.AskRouter("x", time.Second); err == nil {
		t.Fatalf("router must stay local")
	}
}
