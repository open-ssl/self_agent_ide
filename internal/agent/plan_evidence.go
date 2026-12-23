package agent

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"selfide/internal/gitx"
)

// PlanTick: how a plan item was closed. The agent ticks its own items, so a tick is a claim;
// the IDE records what it could see at that moment.
type PlanTick struct {
	By       string `json:"by"`                 // user | agent
	Evidence string `json:"evidence,omitempty"` // agent only: changes (the project changed since the previous tick) | none | unknown
	Rev      string `json:"rev,omitempty"`      // the project's git HEAD at the tick
	At       int64  `json:"at"`
}

const (
	evChanges = "changes"
	evNone    = "none"
	evUnknown = "unknown"
)

// projectFingerprint: HEAD plus the uncommitted state of the project ("" when it is not a git repository).
func projectFingerprint(root string) (rev, fp string) {
	head, err := gitx.Run(root, 3*time.Second, "rev-parse", "HEAD")
	if err != nil {
		return "", ""
	}
	rev = strings.TrimSpace(head)
	status, _ := gitx.Run(root, 3*time.Second, "status", "--porcelain")
	diff, _ := gitx.Run(root, 3*time.Second, "diff", "HEAD", "--stat")
	sum := sha1.Sum([]byte(rev + "\n" + status + "\n" + diff))
	return rev, hex.EncodeToString(sum[:])
}

// recordAgentTicks notes how the agent's newly ticked items were closed: with changes in the
// project since the previous tick, without any, or unknown (first tick, no git).
func (p *ChatPlan) recordAgentTicks(root string, nums []string) {
	rev, fp := projectFingerprint(root)
	ev := evUnknown
	switch {
	case fp == "" || p.lastFP == "":
	case fp != p.lastFP:
		ev = evChanges
	default:
		ev = evNone
	}
	if fp != "" {
		p.lastFP = fp
	}
	if p.Ticks == nil {
		p.Ticks = map[string]PlanTick{}
	}
	for _, n := range nums {
		p.Ticks[n] = PlanTick{By: "agent", Evidence: ev, Rev: rev, At: time.Now().UnixMilli()}
	}
}

// recordUserTick: the user's own decision on an item is trusted; going back to todo clears it.
func (p *ChatPlan) recordUserTick(num, state string) {
	if p.Ticks == nil {
		p.Ticks = map[string]PlanTick{}
	}
	if state == "done" {
		p.Ticks[num] = PlanTick{By: "user", At: time.Now().UnixMilli()}
	} else {
		delete(p.Ticks, num)
	}
}

// claimsNote: for the checks, which closed items are only the agent's word. "" when there are none.
func (p *ChatPlan) claimsNote() string {
	const maxListed = 30
	var unverified []string
	user := 0
	for _, it := range p.Items {
		if it.State != "done" {
			continue
		}
		t, ok := p.Ticks[it.Num]
		switch {
		case ok && t.By == "user":
			user++
		case ok && t.Evidence == evChanges:
			unverified = append(unverified, it.Num+" (ticked with changes in the project, not verified)")
		case ok && t.Evidence == evNone:
			unverified = append(unverified, it.Num+" (ticked with no change in the project since the previous tick)")
		default:
			unverified = append(unverified, it.Num+" (no record of how it was closed)")
		}
	}
	if len(unverified) == 0 {
		return ""
	}
	listed := unverified
	if len(listed) > maxListed {
		listed = listed[:maxListed]
	}
	out := fmt.Sprintf("Plan status is not evidence: %d closed items were ticked by the coding agent and the IDE has not verified them (%d were closed by the user): %s", len(unverified), user, strings.Join(listed, "; "))
	if len(unverified) > len(listed) {
		out += fmt.Sprintf("; and %d more", len(unverified)-len(listed))
	}
	return out + ". Treat every such tick as unverified: check the code or say so, never cite the tick."
}
