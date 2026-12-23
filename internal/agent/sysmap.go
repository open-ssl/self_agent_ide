package agent

import (
	"context"
	"fmt"
	"strings"

	"selfide/internal/agentcfg"
	"selfide/internal/claude"
	"selfide/internal/sysmap"
)

// System map (internal/sysmap): a light map of the project's product sections kept in the repo.
// The IDE does three things with it, none of them needs the lead to remember anything:
//   - every request gets a short note: read the map, plan every node the task touches;
//   - after a request that may have changed code, the nodes whose code changed are found by hash
//     (no model, every mode that can edit) and a light agent rewrites only those; the IDE saves
//     its answer and seals the hashes;
//   - the plan review gets the map and the nodes the plan probably forgot.

// mapFailLimit: a node the updater could not rewrite this many times in one chat is left to the
// lead (it is told once) instead of being offered again on every request.
const mapFailLimit = 2

// mapTurnNote: the per-message guidance; "" for a project without a map.
func mapTurnNote(selfBin, root string) string {
	if !sysmap.Exists(root) {
		return ""
	}
	s := "System map: this project keeps a map of its product sections at " + sysmap.IndexPath(root) +
		" (a folder holds several units when it is a monorepo or several repos: each unit has its own map, linked from there). " +
		"Before you plan or change behaviour, read the index, then the _node.md of every node the task can touch, and check every dimension those nodes list: " +
		"a change for one value of a dimension (one direction, one role) touches every node that has that dimension, so plan all of them together and name them in an \"Impact\" section of the plan. " +
		"If your change alters what a section does, update its _node.md (body, paths, dims, invariants); never edit a hash line, the IDE re-seals it."
	if selfBin != "" {
		s += " Tools: `\"" + selfBin + "\" --sysmap status|impact <task text>` (run in the project folder)."
	}
	return s
}

// mapRefresh checks the map against the code after a request and updates the stale nodes. It runs
// in every mode that can edit; read-only modes change no code. Caller does NOT hold m.mu.
func (m *Manager) mapRefresh(c *Chat, req SendRequest, md claude.Mode) {
	root := req.ProjectRoot
	if readOnlyMode(md) || root == "" || !sysmap.Exists(root) {
		return
	}
	reps := sysmap.Check(root)
	if len(reps) == 0 {
		return
	}
	units := sysmap.Discover(root)

	// Nodes the updater already failed on in this chat go to the lead.
	m.mu.Lock()
	if c.mapFail == nil {
		c.mapFail = map[string]int{}
	}
	var ask []sysmap.UnitReport
	stuck, waiting := 0, 0
	for _, r := range reps {
		if !r.Unit.Config().Auto() {
			waiting += len(r.Need())
			continue
		}
		keep := func(ids []string) []string {
			var out []string
			for _, id := range ids {
				if c.mapFail[r.Unit.ID+":"+id] >= mapFailLimit {
					stuck++
					continue
				}
				out = append(out, id)
			}
			return out
		}
		r.Stale, r.Unsealed = keep(r.Stale), keep(r.Unsealed)
		ask = append(ask, r)
	}
	line := sysmap.Summary(reps)
	changed := line != c.mapLine
	c.mapLine = line
	m.mu.Unlock()

	input, refs, more := sysmap.UpdateInput(ask)
	a, haveAgent := agentcfg.ByID("map-updater", agentcfg.KindCheck)
	if len(refs) == 0 || !haveAgent {
		m.mu.Lock()
		switch {
		case waiting > 0:
			m.sysItem(c, "warning", fmt.Sprintf("System map: %d node(s) are stale and auto-update is off for them (autoUpdate in map.json). %s", waiting, line))
		case stuck > 0:
			m.sysItem(c, "warning", fmt.Sprintf("System map: %d node(s) could not be updated automatically: update their _node.md by hand, then run `--sysmap seal`. %s", stuck, line))
		case changed && !allFresh(reps):
			m.sysItem(c, "info", "System map: "+line)
		}
		m.mu.Unlock()
		return
	}

	m.mu.Lock()
	m.setPhase(c, "updating system map")
	m.mu.Unlock()
	r := runStageFunc(context.Background(), root, "map_update", a, md, input)
	m.logStage(c, md, r)

	res := sysmap.Apply(units, r.Text, refs)
	_ = sysmap.Refresh(root)

	m.mu.Lock()
	defer m.mu.Unlock()
	for _, ref := range append(append([]string{}, res.Failed...), res.Silent...) {
		c.mapFail[ref]++
	}
	switch {
	case r.Status == "error":
		m.sysItem(c, "warning", fmt.Sprintf("System map: the update agent failed (%s), %d node(s) stay stale", r.Model, len(refs)))
	default:
		lvl, txt := "info", "System map updated ("+r.Model+"): "+res.Line()
		if len(res.Failed)+len(res.Silent) > 0 {
			lvl = "warning"
			txt += ": " + strings.Join(append(append([]string{}, res.Failed...), res.Silent...), ", ")
		}
		if more > 0 {
			txt += fmt.Sprintf("; %d more stale node(s) follow after the next request", more)
		}
		m.sysItem(c, lvl, txt)
	}
	c.mapLine = sysmap.Summary(sysmap.Check(root))
}

func allFresh(reps []sysmap.UnitReport) bool {
	for _, r := range reps {
		if !r.Fresh() {
			return false
		}
	}
	return true
}

// runMapOnly: the end of a request in a mode without a post_check: update the map, then go idle.
func (m *Manager) runMapOnly(c *Chat, req SendRequest, md claude.Mode) {
	m.mapRefresh(c, req, md)
	m.mu.Lock()
	if c.Status == "running" {
		m.setStatus(c, "idle")
		m.afterStatus(c)
	}
	m.persist(c, true)
	m.mu.Unlock()
}

// mapReviewInput: the map for the plan reviewer, with the nodes the plan probably touches.
func mapReviewInput(root, goal string) string {
	ctx := sysmap.Context(root, goal, 9000)
	if ctx == "" {
		return ""
	}
	return "<system_map note=\"The product's map. Check the plan against it: for every node under 'Probably touched' and every node that carries a dimension the plan changes, the plan must have a step or say why the node is not affected. A node nobody planned for is a blocking gap (the usual miss: one screen is changed and the other screens that show the same data, per direction/role/type, are forgotten). The list is plain matching, so also look for nodes it missed.\">\n" + ctx + "\n</system_map>"
}
