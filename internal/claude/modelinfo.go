package claude

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"selfide/internal/store"
)

// ModelInfo: price (USD per 1M tokens) and context window of a model, from the public
// models.dev catalog (the one OpenCode uses). Missing = unknown.
type ModelInfo struct {
	Input   float64 `json:"input"`
	Output  float64 `json:"output"`
	Context float64 `json:"context"`
}

var modelInfoMu sync.Mutex

func modelInfoCache() string { return filepath.Join(store.AppDir(), "cache", "models-dev.json") }

// ModelInfos returns "provider/model" → info for the providers the IDE can run (Anthropic and
// every OpenCode provider). The catalog is fetched at most once a day; offline = last copy.
func ModelInfos() map[string]ModelInfo {
	modelInfoMu.Lock()
	defer modelInfoMu.Unlock()
	out := map[string]ModelInfo{}
	path := modelInfoCache()
	if st, err := os.Stat(path); err != nil || time.Since(st.ModTime()) > 24*time.Hour {
		if fresh := fetchModelsDev(); len(fresh) > 0 {
			_ = os.MkdirAll(filepath.Dir(path), 0o755)
			_ = store.WriteJSON(path, fresh)
			return fresh
		}
	}
	store.ReadJSON(path, &out)
	return out
}

func fetchModelsDev() map[string]ModelInfo {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://models.dev/api.json", nil)
	if err != nil {
		return nil
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != http.StatusOK {
		return nil
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return nil
	}
	var cat map[string]struct {
		Models map[string]struct {
			Cost *struct {
				Input  float64 `json:"input"`
				Output float64 `json:"output"`
			} `json:"cost"`
			Limit struct {
				Context float64 `json:"context"`
			} `json:"limit"`
		} `json:"models"`
	}
	if json.Unmarshal(b, &cat) != nil {
		return nil
	}
	out := map[string]ModelInfo{}
	for prov, p := range cat {
		for id, m := range p.Models {
			mi := ModelInfo{Context: m.Limit.Context, Input: -1, Output: -1}
			if m.Cost != nil {
				mi.Input, mi.Output = m.Cost.Input, m.Cost.Output
			}
			out[strings.ToLower(prov)+"/"+id] = mi
		}
	}
	return out
}
