package usage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"selfide/internal/claude"
	"selfide/internal/store"
)

func TestParseUsageText(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, loc)
	txt := "You are currently using your subscription\n\nCurrent session: 8% used · resets Dec 11 at 4:40pm (Europe/Berlin)\nCurrent week (all models): 1% used · resets Dec 18 at 7am (Europe/Berlin)\n"
	l := ParseUsageText(txt, now)
	if l == nil || l.FiveHour == nil || l.SevenDay == nil {
		t.Fatalf("got %+v", l)
	}
	if l.FiveHour.Utilization != 0.08 || l.SevenDay.Utilization != 0.01 {
		t.Fatalf("pct %+v %+v", l.FiveHour, l.SevenDay)
	}
	if got := time.Unix(int64(l.FiveHour.ResetsAt), 0).In(loc); got.Hour() != 16 || got.Minute() != 40 || got.Day() != 11 {
		t.Fatalf("reset %v", got)
	}
	if got := time.Unix(int64(l.SevenDay.ResetsAt), 0).In(loc); got.Hour() != 7 || got.Day() != 18 {
		t.Fatalf("reset %v", got)
	}
}

func TestParseUsageTextDetailedSegments(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Tbilisi")
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, loc)
	txt := "Current session: 25% used · 1h 46m of 5h · resets Dec 17 at 4:30pm (Asia/Tbilisi)\nCurrent week (all models): 20% used · day 6 of 7 · resets Dec 19 at 2am (Asia/Tbilisi)\n"
	l := ParseUsageText(txt, now)
	if l == nil || l.FiveHour == nil || l.SevenDay == nil {
		t.Fatalf("got %+v", l)
	}
	if l.FiveHour.Utilization != 0.25 || l.SevenDay.Utilization != 0.20 {
		t.Fatalf("pct %+v %+v", l.FiveHour, l.SevenDay)
	}
	if l.FiveHour.ResetsAt == 0 || l.SevenDay.ResetsAt == 0 {
		t.Fatalf("missing reset %+v %+v", l.FiveHour, l.SevenDay)
	}
	if got := time.Unix(int64(l.FiveHour.ResetsAt), 0).In(loc); got.Hour() != 16 || got.Minute() != 30 || got.Day() != 17 {
		t.Fatalf("reset %v", got)
	}
	if got := time.Unix(int64(l.SevenDay.ResetsAt), 0).In(loc); got.Hour() != 2 || got.Minute() != 0 || got.Day() != 19 {
		t.Fatalf("reset %v", got)
	}
}

// fakeClaude is a scriptable stand-in for the Claude CLI (no real CLI is invoked):
// `auth status` answers with the email from FAKE_EMAIL, `/usage` prints the text from
// FAKE_USAGE (or exits 1 when that file says FAIL).
const fakeClaude = `#!/bin/sh
case "$*" in
  *"auth status"*) printf '{"loggedIn":true,"email":"%s","subscriptionType":"max"}' "$(cat "$FAKE_EMAIL")" ;;
  *"/usage"*)
    if [ "$(cat "$FAKE_USAGE")" = "FAIL" ]; then echo "boom" >&2; exit 1; fi
    printf '{"result":'
    awk '{ gsub(/\\/, "\\\\"); gsub(/"/, "\\\""); printf "%s\\n", $0 }' "$FAKE_USAGE" | awk 'BEGIN { printf "\"" } { printf "%s", $0 } END { printf "\"" }'
    printf '}' ;;
  *) exit 1 ;;
esac
`

type testEnv struct {
	svc       *Service
	emailFile string
	usageFile string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	if err := os.WriteFile(bin, []byte(fakeClaude), 0o755); err != nil {
		t.Fatal(err)
	}
	emailFile, usageFile := filepath.Join(dir, "email"), filepath.Join(dir, "usage")
	for p, v := range map[string]string{emailFile: "a@example.com", usageFile: ""} {
		if err := os.WriteFile(p, []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("FAKE_EMAIL", emailFile)
	t.Setenv("FAKE_USAGE", usageFile)
	return &testEnv{svc: &Service{provider: claude.NewAdapter(func() string { return bin })}, emailFile: emailFile, usageFile: usageFile}
}

func (e *testEnv) setEmail(t *testing.T, email string) {
	t.Helper()
	if err := os.WriteFile(e.emailFile, []byte(email), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (e *testEnv) setUsage(t *testing.T, txt string) {
	t.Helper()
	if err := os.WriteFile(e.usageFile, []byte(txt), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readStored(t *testing.T) stored {
	t.Helper()
	var st stored
	if !store.ReadJSON(file(), &st) {
		t.Fatalf("usage.json missing or unreadable at %s", file())
	}
	return st
}

func TestAccountChangeInvalidatesCachedLimits(t *testing.T) {
	e := newTestEnv(t)
	var last claude.RateLimits
	e.svc.OnRefresh = func(l claude.RateLimits) { last = l }

	// Account A: full 5h/7d limits plus a cost-history entry.
	e.setUsage(t, "Current session: 20% used\nCurrent week (all models): 97% used\n")
	info, err := e.svc.Refresh()
	if err != nil {
		t.Fatalf("refresh A: %v", err)
	}
	if info.Account == nil || *info.Account != "a@example.com" || info.Limits.SevenDay == nil || info.Limits.SevenDay.Utilization != 0.97 {
		t.Fatalf("unexpected info %+v", info)
	}
	e.svc.AddCost([]claude.ModelCost{{Model: "m", CostUSD: 1.5}})

	// Switch to account B: the old account's limits must not be served or kept.
	e.setEmail(t, "b@example.com")
	got := e.svc.Get()
	if got.Account == nil || *got.Account != "b@example.com" {
		t.Fatalf("account %v", got.Account)
	}
	if got.Limits.SevenDay != nil || got.Limits.FiveHour != nil || got.UpdatedAt != nil {
		t.Fatalf("old account limits leaked: %+v", got)
	}
	st := readStored(t)
	if st.Account != "b@example.com" || st.Limits.SevenDay != nil || st.Limits.FiveHour != nil || st.UpdatedAt != nil {
		t.Fatalf("old limits persisted: %+v", st)
	}
	if len(st.Cost) == 0 {
		t.Fatalf("cost history lost")
	}

	// A partial response for B must not merge A's 7d value back in.
	e.setUsage(t, "Current session: 5% used\n")
	if _, err := e.svc.Refresh(); err != nil {
		t.Fatalf("refresh B: %v", err)
	}
	if last.SevenDay != nil || last.FiveHour == nil || last.FiveHour.Utilization != 0.05 {
		t.Fatalf("partial response merged stale window: %+v", last)
	}
	final := e.svc.Get()
	if final.Limits.SevenDay != nil || final.Limits.FiveHour == nil || final.Limits.FiveHour.Utilization != 0.05 {
		t.Fatalf("partial response merged stale window (Get): %+v", final)
	}

	// Observe cannot merge a reading from another account either.
	e.setEmail(t, "c@example.com")
	e.svc.Observe(claude.RateLimits{FiveHour: &claude.RateWindow{Utilization: 0.1}})
	obs := e.svc.Get()
	if obs.Limits.SevenDay != nil || obs.Limits.FiveHour == nil || obs.Limits.FiveHour.Utilization != 0.1 {
		t.Fatalf("Observe merged across accounts: %+v", obs.Limits)
	}
}

func TestFreshRefreshReplacesStaleWindows(t *testing.T) {
	e := newTestEnv(t)
	e.setUsage(t, "Current session: 30% used\nCurrent week (all models): 40% used\n")
	if _, err := e.svc.Refresh(); err != nil {
		t.Fatalf("seed refresh: %v", err)
	}
	// A fresh reading without the 7d window must replace (not merge) the stored value.
	e.setUsage(t, "Current session: 7% used\n")
	info, err := e.svc.Refresh()
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if info.Limits.SevenDay != nil || info.Limits.FiveHour == nil || info.Limits.FiveHour.Utilization != 0.07 {
		t.Fatalf("fresh reading did not replace stale window: %+v", info.Limits)
	}
	st := readStored(t)
	if st.Limits.SevenDay != nil || st.Limits.FiveHour == nil || st.Limits.FiveHour.Utilization != 0.07 {
		t.Fatalf("stored limits not replaced: %+v", st.Limits)
	}
}

func TestRefreshSurfacesErrors(t *testing.T) {
	e := newTestEnv(t)
	e.setUsage(t, "not usage text")
	if _, err := e.svc.Refresh(); err == nil || !strings.Contains(err.Error(), "no limits") {
		t.Fatalf("missing limits error: %v", err)
	}
	e.setUsage(t, "FAIL")
	if _, err := e.svc.Refresh(); err == nil || !strings.Contains(err.Error(), "usage command failed") {
		t.Fatalf("command error: %v", err)
	}
	// A missing CLI is reported, not swallowed.
	empty := t.TempDir()
	ni := &Service{provider: claude.NewAdapter(func() string { return filepath.Join(empty, "claude") })}
	if _, err := ni.Refresh(); err == nil {
		t.Fatalf("expected binary lookup error")
	}
}
