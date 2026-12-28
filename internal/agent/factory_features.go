package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Feature is one unit of work the factory lead split a request into.
type Feature struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Request   string   `json:"request"`
	DependsOn []string `json:"dependsOn"`
}

const (
	factoryQueued  = "queued"
	factoryRunning = "running"
	factoryDone    = "done"
	factoryFailed  = "failed"
)

// factoryRuns: chats whose features are running now (one fan-out per chat).
var factoryRuns sync.Map

var factoryJSONBlock = regexp.MustCompile("(?s)```json\\s*(.*?)```")

// ParseFeatures extracts {"features":[...]} from a ```json block and validates it:
// non-empty unique ids, known dependsOn, no cycles.
func ParseFeatures(text string) ([]Feature, error) {
	m := factoryJSONBlock.FindStringSubmatch(text)
	if m == nil {
		return nil, errors.New("no ```json block with features found")
	}
	var doc struct {
		Features []Feature `json:"features"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(m[1])), &doc); err != nil {
		return nil, fmt.Errorf("invalid features JSON: %w", err)
	}
	feats := doc.Features
	if len(feats) == 0 {
		return nil, errors.New("features list is empty")
	}
	ids := map[string]bool{}
	for i := range feats {
		f := &feats[i]
		f.ID = strings.TrimSpace(f.ID)
		if f.ID == "" {
			return nil, fmt.Errorf("feature #%d has no id", i+1)
		}
		if ids[f.ID] {
			return nil, fmt.Errorf("duplicate feature id %q", f.ID)
		}
		ids[f.ID] = true
		if strings.TrimSpace(f.Request) == "" {
			return nil, fmt.Errorf("feature %q has no request", f.ID)
		}
		if strings.TrimSpace(f.Title) == "" {
			f.Title = f.ID
		}
	}
	for _, f := range feats {
		for _, d := range f.DependsOn {
			if !ids[d] {
				return nil, fmt.Errorf("feature %q depends on unknown %q", f.ID, d)
			}
			if d == f.ID {
				return nil, fmt.Errorf("feature %q depends on itself", f.ID)
			}
		}
	}
	// Cycle check: Kahn's algorithm.
	indeg := map[string]int{}
	for _, f := range feats {
		indeg[f.ID] = len(f.DependsOn)
	}
	var queue []string
	for _, f := range feats {
		if indeg[f.ID] == 0 {
			queue = append(queue, f.ID)
		}
	}
	seen := 0
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		seen++
		for _, f := range feats {
			for _, d := range f.DependsOn {
				if d == id {
					indeg[f.ID]--
					if indeg[f.ID] == 0 {
						queue = append(queue, f.ID)
					}
				}
			}
		}
	}
	if seen != len(feats) {
		return nil, errors.New("features have a dependency cycle")
	}
	return feats, nil
}

// NextReady returns the queued features whose dependencies are all done, in list order,
// limited so that running + returned <= maxParallel (maxParallel < 1 counts as 1).
func NextReady(feats []Feature, status map[string]string, maxParallel int) []Feature {
	if maxParallel < 1 {
		maxParallel = 1
	}
	running := 0
	for _, f := range feats {
		if status[f.ID] == factoryRunning {
			running++
		}
	}
	var out []Feature
	for _, f := range feats {
		if running+len(out) >= maxParallel {
			break
		}
		if st := status[f.ID]; st != "" && st != factoryQueued {
			continue
		}
		ok := true
		for _, d := range f.DependsOn {
			if status[d] != factoryDone {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, f)
		}
	}
	return out
}

// Aggregate renders one compact line per feature plus a summary line.
func Aggregate(feats []Feature, status, results map[string]string) string {
	counts := map[string]int{}
	var b strings.Builder
	for _, f := range feats {
		st := status[f.ID]
		if st == "" {
			st = factoryQueued
		}
		counts[st]++
		fmt.Fprintf(&b, "%s %s: %s", st, f.ID, f.Title)
		if r := strings.Join(strings.Fields(results[f.ID]), " "); r != "" {
			if rs := []rune(r); len(rs) > 160 {
				r = string(rs[:160]) + "…"
			}
			b.WriteString(" — " + r)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "Summary: %d done, %d failed, %d running, %d queued of %d",
		counts[factoryDone], counts[factoryFailed], counts[factoryRunning], counts[factoryQueued], len(feats))
	return b.String()
}

// runFactoryFeatures runs every feature in its own child chat (mode "code") and posts the
// aggregate to the parent. It blocks until all features finish; call it in a goroutine.
// It never panics: errors become system items in the parent.
func (m *Manager) runFactoryFeatures(parent *Chat, feats []Feature, maxParallel int) {
	defer func() {
		if r := recover(); r != nil {
			m.mu.Lock()
			m.sysItem(parent, "error", fmt.Sprintf("Factory stopped: %v", r))
			m.mu.Unlock()
		}
	}()
	status := map[string]string{}
	results := map[string]string{}
	var smu sync.Mutex
	var wg sync.WaitGroup
	done := make(chan struct{}, len(feats))
	for _, f := range feats {
		status[f.ID] = factoryQueued
	}
	finished := 0
	for finished < len(feats) {
		smu.Lock()
		ready := NextReady(feats, status, maxParallel)
		for _, f := range ready {
			status[f.ID] = factoryRunning
		}
		// Features blocked by a failed dependency can never run: fail them.
		for changed := true; changed; {
			changed = false
			for _, f := range feats {
				if status[f.ID] != factoryQueued {
					continue
				}
				for _, d := range f.DependsOn {
					if status[d] == factoryFailed {
						status[f.ID] = factoryFailed
						results[f.ID] = "skipped: dependency " + d + " failed"
						finished++
						changed = true
						break
					}
				}
			}
		}
		running := 0
		for _, st := range status {
			if st == factoryRunning {
				running++
			}
		}
		smu.Unlock()
		for _, f := range ready {
			wg.Add(1)
			go func(f Feature) {
				defer wg.Done()
				res, err := m.runFactoryFeature(parent, f)
				smu.Lock()
				if err != nil {
					status[f.ID], results[f.ID] = factoryFailed, err.Error()
				} else {
					status[f.ID], results[f.ID] = factoryDone, res
				}
				smu.Unlock()
				done <- struct{}{}
			}(f)
		}
		if running == 0 {
			if finished >= len(feats) {
				break
			}
			// Nothing running and nothing became ready: avoid spinning forever.
			smu.Lock()
			stuck := len(NextReady(feats, status, maxParallel)) == 0
			smu.Unlock()
			if stuck {
				break
			}
			continue
		}
		<-done
		finished++
	}
	wg.Wait()
	smu.Lock()
	text := Aggregate(feats, status, results)
	failed := false
	for _, st := range status {
		if st == factoryFailed || st == factoryQueued {
			failed = true
		}
	}
	smu.Unlock()
	level := "info"
	if failed {
		level = "error"
	}
	m.mu.Lock()
	m.sysItem(parent, level, text)
	m.mu.Unlock()
}

// runFactoryFeature creates the child chat, sends the request and waits for the turn to end.
func (m *Manager) runFactoryFeature(parent *Chat, f Feature) (res string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	child := m.NewChat(parent.ProjectRoot)
	m.mu.Lock()
	// No parent-id field on Chat: the parent is recorded in the title prefix.
	// TitleLocked also stops NewChat from reusing this still-empty chat for another feature.
	child.Title = fmt.Sprintf("[factory %s] %s", shortID(parent.ID), f.Title)
	child.TitleLocked = true
	m.persist(child, true)
	m.mu.Unlock()

	if err := m.Send(SendRequest{ChatID: child.ID, ProjectRoot: parent.ProjectRoot, Text: f.Request, ModeID: "code"}); err != nil {
		return "", err
	}
	deadline := time.Now().Add(4 * time.Hour)
	time.Sleep(200 * time.Millisecond)
	for {
		m.mu.Lock()
		st, busy := child.Status, m.running[child.ID] != nil
		if st != "running" && !busy {
			if st == "error" || st == "failed" {
				err = errors.New("child chat ended with status " + st)
			}
			if n := len(child.Items); n > 0 {
				res = child.Items[n-1].Text
			}
			m.mu.Unlock()
			return res, err
		}
		m.mu.Unlock()
		if time.Now().After(deadline) {
			return "", errors.New("timed out waiting for the child chat")
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func shortID(id string) string {
	if len(id) > 6 {
		return id[:6]
	}
	return id
}
