package workspaces

import (
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

// UsagePeriod: what a provider spent in a period (OpenCode reports it; it has no quota).
type UsagePeriod struct {
	Prompts   int     `json:"prompts"`
	TokensIn  float64 `json:"tokensIn"`
	TokensOut float64 `json:"tokensOut"`
	CostUSD   float64 `json:"costUSD"`
}

// ModelUsage: one model's share of a period; Provider is who serves it ("opencode", "ollama").
type ModelUsage struct {
	Provider string  `json:"provider"`
	Model    string  `json:"model"`
	Tokens   float64 `json:"tokens"`
	CostUSD  float64 `json:"costUSD"`
}

// OpenCodeUsage: today and the last 30 days, from `opencode stats --json`.
type OpenCodeUsage struct {
	Today  UsagePeriod  `json:"today"`
	Month  UsagePeriod  `json:"month"`
	Models []ModelUsage `json:"models"`
}

type ocStats struct {
	Prompts int `json:"prompts"`
	Tokens  struct {
		Input  float64 `json:"input"`
		Output float64 `json:"output"`
	} `json:"tokens"`
	Cost   float64 `json:"cost"`
	Models []struct {
		Model struct {
			ID         string `json:"id"`
			ProviderID string `json:"providerID"`
		} `json:"model"`
		Tokens struct {
			Input  float64 `json:"input"`
			Output float64 `json:"output"`
		} `json:"tokens"`
		Cost float64 `json:"cost"`
	} `json:"models"`
}

var ocUsageCache struct {
	sync.Mutex
	at  time.Time
	val *OpenCodeUsage
}

func ocStatsFor(bin string, days int) (ocStats, bool) {
	var s ocStats
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, bin, "stats", "--days", strconv.Itoa(days), "--models", "--cost", "--json").Output()
	if err != nil || json.Unmarshal(b, &s) != nil {
		return s, false
	}
	return s, true
}

func period(s ocStats) UsagePeriod {
	return UsagePeriod{Prompts: s.Prompts, TokensIn: s.Tokens.Input, TokensOut: s.Tokens.Output, CostUSD: s.Cost}
}

// OpenCodeUsageNow reads OpenCode's own statistics (cached for a minute); nil when the CLI is
// missing or does not answer.
func OpenCodeUsageNow() *OpenCodeUsage {
	ocUsageCache.Lock()
	defer ocUsageCache.Unlock()
	if ocUsageCache.val != nil && time.Since(ocUsageCache.at) < time.Minute {
		return ocUsageCache.val
	}
	bin, err := exec.LookPath("opencode")
	if err != nil {
		return nil
	}
	today, ok1 := ocStatsFor(bin, 0)
	month, ok2 := ocStatsFor(bin, 30)
	if !ok1 && !ok2 {
		return nil
	}
	u := &OpenCodeUsage{Today: period(today), Month: period(month), Models: []ModelUsage{}}
	for _, m := range month.Models {
		u.Models = append(u.Models, ModelUsage{Provider: m.Model.ProviderID, Model: m.Model.ID, Tokens: m.Tokens.Input + m.Tokens.Output, CostUSD: m.Cost})
	}
	ocUsageCache.at, ocUsageCache.val = time.Now(), u
	return u
}

// OpenCodeWindow: one quota window of the OpenCode Go plan (percent 0..100).
type OpenCodeWindow struct {
	Percent  float64 `json:"percent"`
	ResetsAt string  `json:"resetsAt"`
}

// OpenCodeQuota: rolling, weekly and monthly windows from /inference/go/v1/usage.
type OpenCodeQuota struct {
	Rolling *OpenCodeWindow `json:"rolling,omitempty"`
	Weekly  *OpenCodeWindow `json:"weekly,omitempty"`
	Monthly *OpenCodeWindow `json:"monthly,omitempty"`
}

// OpenCodeQuotaNow asks the OpenCode Go usage endpoint; nil without a key or on any failure.
func OpenCodeQuotaNow(root string) *OpenCodeQuota {
	key, _ := OpenCodeKey(root)
	if key == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://opencode.ai/inference/go/v1/usage", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 200 {
		return nil
	}
	defer res.Body.Close()
	var r struct {
		Usage OpenCodeQuota `json:"usage"`
	}
	if json.NewDecoder(res.Body).Decode(&r) != nil {
		return nil
	}
	return &r.Usage
}
