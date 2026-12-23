package agent

import (
	"regexp"
	"strings"
)

// EvidenceItem is one line of the "## Evidence report" block (mirrors the TS type).
type EvidenceItem struct{ ID, Requirement, Check, Result, Proof string }

var evidenceLine = regexp.MustCompile(`^\s*[-*]\s*\[(R\d+)\]\s*(.*)$`)

// ParseEvidence extracts items from the "## Evidence report" block.
// Returns nil when the block is absent.
func ParseEvidence(text string) []EvidenceItem {
	var items []EvidenceItem
	in := false
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "#") {
			in = strings.EqualFold(strings.TrimSpace(strings.TrimLeft(t, "#")), "Evidence report")
			continue
		}
		if !in {
			continue
		}
		m := evidenceLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		it := EvidenceItem{ID: m[1]}
		parts := strings.Split(m[2], "|")
		it.Requirement = strings.TrimSpace(parts[0])
		for _, p := range parts[1:] {
			p = strings.TrimSpace(p)
			switch {
			case strings.HasPrefix(p, "check:"):
				it.Check = strings.TrimSpace(strings.TrimPrefix(p, "check:"))
			case strings.HasPrefix(p, "result:"):
				it.Result = strings.TrimSpace(strings.TrimPrefix(p, "result:"))
			case strings.HasPrefix(p, "proof:"):
				it.Proof = strings.TrimSpace(strings.TrimPrefix(p, "proof:"))
			}
		}
		items = append(items, it)
	}
	return items
}

// EvidenceComplete reports whether there are at least n items and each has
// result pass or fail with non-empty check and proof.
func EvidenceComplete(items []EvidenceItem, n int) bool {
	if len(items) < n {
		return false
	}
	for _, it := range items {
		if it.Result != "pass" && it.Result != "fail" {
			return false
		}
		if strings.TrimSpace(it.Check) == "" || strings.TrimSpace(it.Proof) == "" {
			return false
		}
	}
	return true
}
