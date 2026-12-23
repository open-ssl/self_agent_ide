// Package usage: account + 5h/7d limits, persisted to
// ~/.self_ide/usage.json.
package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"selfide/internal/claude"
	"selfide/internal/store"
)

type stored struct {
	// Account: email the cached limits belong to (empty/absent = unknown; the limits are not served).
	Account   string            `json:"account,omitempty"`
	Limits    claude.RateLimits `json:"limits"`
	UpdatedAt *int64            `json:"updatedAt"`
	// Cost: day (YYYY-MM-DD, local) → model → USD, from the CLI result of every turn.
	Cost map[string]map[string]float64 `json:"cost,omitempty"`
}

// costDays: how many days of cost history are kept.
const costDays = 90

type Info struct {
	// Provider: whose subscription these limits are ("Anthropic"); one panel per provider.
	Provider  string            `json:"provider"`
	Account   *string           `json:"account"`
	Name      *string           `json:"name"`
	Plan      *string           `json:"plan"`
	Limits    claude.RateLimits `json:"limits"`
	UpdatedAt *int64            `json:"updatedAt"`
}

type Service struct {
	// OnRefresh receives the limits read by Refresh (the agent manager's copy).
	OnRefresh func(claude.RateLimits)
	mu        sync.Mutex
	st        stored
	provider  *claude.Adapter
	emit      func(claude.RateLimits)
}

func file() string { return filepath.Join(store.AppDir(), "usage.json") }

func New(p *claude.Adapter, emit func(claude.RateLimits)) *Service {
	s := &Service{provider: p, emit: emit}
	store.ReadJSON(file(), &s.st)
	return s
}

// Start re-reads the live limits once at launch (the local "/usage" command, no model call),
// so the panel never shows the stale copy from usage.json left over from the last session.
func (s *Service) Start() {
	_, _ = s.Refresh()
}

// currentAccount is the authenticated Claude email as reported right now ("" when unavailable).
func (s *Service) currentAccount() string {
	info := s.provider.Detect()
	acct := ""
	if info.Account != nil {
		acct = strings.TrimSpace(*info.Account)
	}
	if acct == "" && info.Path != nil {
		if a := s.provider.AuthStatus(*info.Path); a != nil {
			if v, _ := a["email"].(string); v != "" {
				acct = strings.TrimSpace(v)
			}
		}
	}
	return acct
}

// reconcile drops the cached limits when the stored snapshot belongs to another account
// (or to an unknown one). Cost history is kept; the cleared state is persisted atomically.
func hasLimits(st stored) bool {
	return st.Limits.FiveHour != nil || st.Limits.SevenDay != nil || st.UpdatedAt != nil
}

func (s *Service) reconcile(acct string) {
	s.mu.Lock()
	if hasLimits(s.st) && (acct == "" || s.st.Account != acct) {
		s.st.Account = acct
		s.st.Limits = claude.RateLimits{}
		s.st.UpdatedAt = nil
		snap := s.st
		s.mu.Unlock()
		_ = store.WriteJSONLocked(file(), snap)
		return
	}
	if !hasLimits(s.st) && acct != "" && s.st.Account != acct {
		s.st.Account = acct
	}
	s.mu.Unlock()
}

func (s *Service) Observe(l claude.RateLimits) {
	acct := s.currentAccount()
	s.mu.Lock()
	if acct == "" {
		// Identity unavailable: never attribute a reading to an account we cannot name.
		if hasLimits(s.st) || s.st.Account != "" {
			s.st.Account = ""
			s.st.Limits = claude.RateLimits{}
			s.st.UpdatedAt = nil
			snap := s.st
			s.mu.Unlock()
			_ = store.WriteJSONLocked(file(), snap)
			return
		}
		s.mu.Unlock()
		return
	}
	if s.st.Account != acct {
		// Account changed: drop the previous account's limits; never merge across identities.
		s.st.Limits = claude.RateLimits{}
		s.st.UpdatedAt = nil
	}
	s.st.Account = acct
	s.st.Limits = l
	t := time.Now().UnixMilli()
	s.st.UpdatedAt = &t
	snap := s.st
	s.mu.Unlock()
	_ = store.WriteJSONLocked(file(), snap)
}

// AddCost adds one turn's per-model cost to today's totals.
func (s *Service) AddCost(models []claude.ModelCost) {
	if len(models) == 0 {
		return
	}
	day := time.Now().Format("2006-01-02")
	s.mu.Lock()
	if s.st.Cost == nil {
		s.st.Cost = map[string]map[string]float64{}
	}
	if s.st.Cost[day] == nil {
		s.st.Cost[day] = map[string]float64{}
	}
	for _, m := range models {
		s.st.Cost[day][m.Model] += m.CostUSD
	}
	cut := time.Now().AddDate(0, 0, -costDays).Format("2006-01-02")
	for d := range s.st.Cost {
		if d < cut {
			delete(s.st.Cost, d)
		}
	}
	snap := s.st
	b, _ := json.Marshal(snap) // deep copy: the maps are written outside the lock
	s.mu.Unlock()
	var cp stored
	_ = json.Unmarshal(b, &cp)
	_ = store.WriteJSONLocked(file(), cp)
}

func sp(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *Service) Get() Info {
	info := s.provider.Detect()
	in := Info{Provider: "Anthropic", Account: info.Account, Plan: info.Plan}
	if info.Path != nil {
		if a := s.provider.AuthStatus(*info.Path); a != nil {
			if v, _ := a["email"].(string); v != "" {
				in.Account = &v
			}
			if v, _ := a["subscriptionType"].(string); v != "" {
				in.Plan = &v
			}
			for _, k := range []string{"name", "displayName", "fullName"} {
				if v, _ := a[k].(string); v != "" {
					in.Name = &v
					break
				}
			}
		}
	}
	if in.Name == nil && in.Account != nil {
		local := strings.FieldsFunc(strings.Split(*in.Account, "@")[0], func(r rune) bool { return strings.ContainsRune("._+-", r) })
		if len(local) > 0 && local[0] != "" {
			r := []rune(local[0])
			in.Name = sp(strings.ToUpper(string(r[0])) + string(r[1:]))
		}
	}
	acct := ""
	if in.Account != nil {
		acct = strings.TrimSpace(*in.Account)
	}
	s.reconcile(acct)
	s.mu.Lock()
	in.Limits, in.UpdatedAt = s.st.Limits, s.st.UpdatedAt
	s.mu.Unlock()
	return in
}

// Refresh re-reads account info and the current limits. Limits come from the CLI's local
// "/usage" command: it costs no model call (0 turns) but reports live 5h/7d percentages,
// so Refresh shows the same numbers as the Usage page even when no turn ran recently.
func (s *Service) Refresh() (Info, error) {
	l, err := s.fetchUsage()
	if err != nil {
		return s.Get(), err
	}
	s.Observe(*l)
	s.mu.Lock()
	all := s.st.Limits
	s.mu.Unlock()
	if s.OnRefresh != nil {
		s.OnRefresh(all)
	}
	if s.emit != nil {
		s.emit(all)
	}
	return s.Get(), nil
}

func (s *Service) fetchUsage() (*claude.RateLimits, error) {
	bin, err := s.provider.Binary()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-p", "/usage", "--output-format", "json", "--no-session-persistence", "--strict-mcp-config")
	cmd.Dir = os.TempDir()
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return nil, fmt.Errorf("usage command failed: %s", strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, fmt.Errorf("usage command failed: %w", err)
	}
	var r struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, fmt.Errorf("malformed usage output: %w", err)
	}
	l := ParseUsageText(r.Result, time.Now())
	if l == nil {
		return nil, errors.New("usage output contained no limits")
	}
	return l, nil
}

var usageLine = regexp.MustCompile(`(?m)^\s*Current (session|week \(all models\))\s*:\s*(\d+(?:\.\d+)?)% used(?:\s*·[^·\n]*)*?(?:\s*·\s*resets\s+(.+?))?\s*$`)
var resetTZ = regexp.MustCompile(`\s*\(([^)]+)\)\s*$`)

// ParseUsageText reads the "/usage" text: "Current session: 8% used · resets Dec 11 at 4:40pm (Europe/Berlin)".
func ParseUsageText(text string, now time.Time) *claude.RateLimits {
	var l claude.RateLimits
	for _, m := range usageLine.FindAllStringSubmatch(text, -1) {
		pct, _ := strconv.ParseFloat(m[2], 64)
		w := &claude.RateWindow{Utilization: pct / 100, ResetsAt: parseReset(m[3], now)}
		if m[1] == "session" {
			l.FiveHour = w
		} else {
			l.SevenDay = w
		}
	}
	if l.FiveHour == nil && l.SevenDay == nil {
		return nil
	}
	return &l
}

func parseReset(s string, now time.Time) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	loc := now.Location()
	if m := resetTZ.FindStringSubmatch(s); m != nil {
		if z, err := time.LoadLocation(m[1]); err == nil {
			loc = z
		}
		s = resetTZ.ReplaceAllString(s, "")
	}
	n := now.In(loc)
	for _, layout := range []string{"Jan 2 at 3:04pm", "Jan 2 at 3pm", "Jan 2, 3:04pm", "Jan 2, 3pm"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			t = time.Date(n.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, loc)
			if t.Before(n.Add(-24 * time.Hour)) {
				t = t.AddDate(1, 0, 0)
			}
			return float64(t.Unix())
		}
	}
	for _, layout := range []string{"3:04pm", "3pm"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			t = time.Date(n.Year(), n.Month(), n.Day(), t.Hour(), t.Minute(), 0, 0, loc)
			if t.Before(n) {
				t = t.AddDate(0, 0, 1)
			}
			return float64(t.Unix())
		}
	}
	return 0
}
