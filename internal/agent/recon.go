package agent

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/open-ssl/harness_ade_core/binding"
	"github.com/open-ssl/harness_ade_core/supervisor"

	"selfide/internal/gitx"
	"selfide/internal/settings"
)

// Reconnaissance (supervisor modes): before the lead's first turn the harness splits the project
// into slices and runs read-only scouts on them at the same time (harness_ade_core/supervisor
// recon.go). The lead gets all findings in one prompt instead of reading the code one tool call
// per round trip. The scouts run on the executor tiers, so it works for every provider mix:
// Claude only, a Claude lead with OpenCode executors, OpenCode only.
//
// Three things keep it fast:
//   - triage: a narrow request (a named file, a symbol that lives in one place) goes straight to
//     the lead; the scouts' fixed cost is about 20 s and only pays off on a wide one;
//   - prescan: the harness greps each slice itself (with context lines) and hands the scout the
//     matches, so it does not spend its first round trips searching;
//   - hard limits: a scout is stopped at its tool-call cap and its time budget (see
//     workspaces.RunOpenCodeLimited) so the slowest one cannot hold the whole phase.
//
// Settings (settings.json, "supervisor"): recon (bool, default true), reconTriage (bool, default
// true), scoutCalls (default 8), scoutTimeoutSec (default 25), execMaxToolCalls (default 0 = none).

// reconCtx: the turn runs scouts first; request is the user's message as the lead should see it.
type reconCtx struct{ request string }

// reconScouts: slices per scan; a narrower slice means fewer steps for the scout that finishes last.
const reconScouts = 4

// reconMinWords: shorter messages ("fix it", "continue") are not worth a scan.
const reconMinWords = 6

// Minimum default scout budget (explicit settings still win; Claude scouts need ~15s to start).
const (
	scoutMinCalls      = 12
	scoutMinTimeoutSec = 60
)

// Prescan bounds: terms per request, matches per file, characters handed to one scout.
const (
	prescanTerms   = 8
	prescanPerFile = 2
	prescanChars   = 6500
)

var reconFiles = struct {
	sync.Mutex
	byRoot map[string]reconEntry
}{byRoot: map[string]reconEntry{}}

type reconEntry struct {
	files []string
	at    time.Time
}

// trackedFiles: the project's files from git, cached for a minute (a scan before every message must not cost a git call).
func trackedFiles(root string) []string {
	reconFiles.Lock()
	e, ok := reconFiles.byRoot[root]
	reconFiles.Unlock()
	if ok && time.Since(e.at) < time.Minute {
		return e.files
	}
	out, err := gitx.Run(root, 5*time.Second, "ls-files", "--cached", "--others", "--exclude-standard")
	var files []string
	if err == nil {
		files = strings.Split(strings.TrimSpace(out), "\n")
	}
	reconFiles.Lock()
	reconFiles.byRoot[root] = reconEntry{files, time.Now()}
	reconFiles.Unlock()
	return files
}

// settingInt / settingBool: settings.json "supervisor.<key>" with a default.
func (m *Manager) settingInt(key string, def int) int {
	if m.settings != nil {
		if v, ok := settings.Dig(m.settings.Get(), "supervisor", key).(float64); ok {
			return int(v)
		}
	}
	return def
}

func (m *Manager) settingBool(key string, def bool) bool {
	if m.settings != nil {
		if v, ok := settings.Dig(m.settings.Get(), "supervisor", key).(bool); ok {
			return v
		}
	}
	return def
}

// termFiles: the files a term occurs in (case-insensitive, literal); nil when nowhere.
func termFiles(root, term string) []string {
	out, err := gitx.Run(root, 3*time.Second, "grep", "--untracked", "--exclude-standard", "-l", "-I", "-i", "-F", "-e", term)
	if err != nil || strings.TrimSpace(out) == "" {
		return nil
	}
	return strings.Split(strings.TrimSpace(out), "\n")
}

// unitsOf: how many project units the files fall in.
func unitsOf(files []string) int {
	seen := map[string]bool{}
	for _, f := range files {
		if u := supervisor.UnitOf(f); u != "" {
			seen[u] = true
		}
	}
	return len(seen)
}

// reconPlan: the scout plan for a plain user message, or false when the lead goes straight to work
// (a short message, a small project, a project outside git, a narrow request).
func (m *Manager) reconPlan(root, request string) (supervisor.Plan, bool) {
	if !m.settingBool("recon", true) {
		return supervisor.Plan{}, false
	}
	if len(strings.Fields(request)) < reconMinWords {
		return supervisor.Plan{}, false
	}
	areas := supervisor.SplitAreas(trackedFiles(root), reconScouts)
	if len(areas) < 2 {
		return supervisor.Plan{}, false
	}
	strong, weak := supervisor.ExtractTerms(request)
	// How the terms are spread over the project: the triage uses it, the prescan drops the useless ones.
	spread := map[string][]string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, t := range append(append([]string{}, strong...), weak...) {
		if len(spread) >= 12 {
			break
		}
		spread[t] = nil
	}
	for t := range spread {
		wg.Add(1)
		go func(t string) {
			defer wg.Done()
			f := termFiles(root, t)
			mu.Lock()
			spread[t] = f
			mu.Unlock()
		}(t)
	}
	wg.Wait()
	if m.settingBool("reconTriage", true) {
		if d := supervisor.TriageRequest(request, func(term string) int { return unitsOf(spread[term]) }); !d.Wide {
			return supervisor.Plan{}, false
		}
	}
	// Prescan terms: strong ones first, then weak ones that single out a part of the project.
	var terms []string
	for _, t := range strong {
		if len(spread[t]) > 0 {
			terms = append(terms, t)
		}
	}
	for _, t := range weak {
		if n := unitsOf(spread[t]); n > 0 && n <= 2 {
			terms = append(terms, t)
		}
	}
	if len(terms) > prescanTerms {
		terms = terms[:prescanTerms]
	}
	opts := supervisor.ReconOptions{
		MaxToolCalls: m.settingInt("scoutCalls", max(supervisor.ReconCalls, scoutMinCalls)),
		TimeoutSec:   m.settingInt("scoutTimeoutSec", max(supervisor.ReconTimeoutSec, scoutMinTimeoutSec)),
		Prescan:      func(a supervisor.Area) string { return prescan(root, a, terms) },
	}
	plan := supervisor.ReconPlanWith(request, areas, binding.Mid, opts)
	for i := range plan.Tasks {
		plan.Tasks[i].Prompt = plainScoutFormat(plan.Tasks[i].Prompt)
		plan.Tasks[i].Acceptance = "short findings, or 'Nothing relevant'"
	}
	return plan, true
}

// harness_ade_core asks scouts for `path:line — fact` lines and the read-only lead for file:line
// references. Line-level citations make slow models re-read code to pin every line and are noise
// for the user; the scout agent file (agentcfg) carries the report format instead.
const (
	libScoutFormat = "Format: at most 15 lines of `path:line — fact` (quote the key line when it carries the meaning), then"
	libLeadRefs    = "Answer the request in plain text, with file:line references. "
)

func plainScoutFormat(p string) string {
	return strings.Replace(p, libScoutFormat, "Format: at most 15 short facts (see the report rules below), then", 1)
}

func plainReconReport(r string) string {
	return strings.Replace(r, libLeadRefs, "Answer the request in plain text; no file:line references or code quotes unless the user asks. ", 1)
}

var grepLineRe = regexp.MustCompile(`^(.+?)[:-](\d+)[:-]`)

// prescan: the harness's own grep of one slice for the request's terms: `git grep -C1` with a cap
// of matches per file, files that match the most distinct terms first, cut to prescanChars.
func prescan(root string, a supervisor.Area, terms []string) string {
	if len(terms) == 0 {
		return ""
	}
	args := []string{"grep", "--untracked", "--exclude-standard", "-n", "-I", "-i", "-F", "-C", "1", "--max-count", strconv.Itoa(prescanPerFile)}
	for _, t := range terms {
		args = append(args, "-e", t)
	}
	args = append(args, "--")
	args = append(args, a.Paths...)
	out, err := gitx.Run(root, 3*time.Second, args...)
	if err != nil || strings.TrimSpace(out) == "" {
		return ""
	}
	type block struct {
		path  string
		lines []string
		hit   map[string]bool
	}
	var blocks []*block
	byPath := map[string]*block{}
	for _, ln := range strings.Split(out, "\n") {
		if ln == "--" || ln == "" {
			continue
		}
		m := grepLineRe.FindStringSubmatch(ln)
		if m == nil {
			continue
		}
		b := byPath[m[1]]
		if b == nil {
			b = &block{path: m[1], hit: map[string]bool{}}
			byPath[m[1]] = b
			blocks = append(blocks, b)
		}
		b.lines = append(b.lines, ln)
		low := strings.ToLower(ln)
		for _, t := range terms {
			if strings.Contains(low, strings.ToLower(t)) {
				b.hit[t] = true
			}
		}
	}
	sort.SliceStable(blocks, func(i, j int) bool { return len(blocks[i].hit) > len(blocks[j].hit) })
	var sb strings.Builder
	for _, b := range blocks {
		chunk := strings.Join(b.lines, "\n") + "\n"
		if sb.Len()+len(chunk) > prescanChars {
			sb.WriteString("…[more matches cut]\n")
			break
		}
		sb.WriteString(chunk)
	}
	return strings.TrimSpace(sb.String())
}
