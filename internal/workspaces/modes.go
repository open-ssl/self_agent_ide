package workspaces

import (
	"maps"
)

// Modes of a workspace. A mode is either a full mode or a reference:
//   {"id": "...", "extends": {"workspaceId": "<id>|global", "modeId": "..."}, "overrides": {...}}
// References resolve at read time, so changes to the source mode are picked up.

type M = map[string]any

// ResolveModes returns the workspace's effective modes; global supplies Settings → Agent Modes.
func (s *Service) ResolveModes(w Workspace, global func() []M) []M {
	return s.resolve(w, global, 0)
}

func (s *Service) resolve(w Workspace, global func() []M, depth int) []M {
	if w.Modes == nil || depth > 4 {
		return global()
	}
	out := make([]M, 0, len(w.Modes))
	for _, m := range w.Modes {
		if r := s.resolveOne(m, global, depth); r != nil {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return global()
	}
	return out
}

func (s *Service) resolveOne(m M, global func() []M, depth int) M {
	ext, _ := m["extends"].(M)
	if ext == nil {
		return m
	}
	wsID, _ := ext["workspaceId"].(string)
	modeID, _ := ext["modeId"].(string)
	var src []M
	if wsID == "" || wsID == "global" {
		src = global()
	} else if w, ok := s.Get(wsID); ok {
		src = s.resolve(w, global, depth+1)
	}
	var base M
	for _, x := range src {
		if x["id"] == modeID {
			base = x
		}
	}
	if base == nil {
		return nil // the source mode is gone
	}
	out := maps.Clone(base)
	if ov, ok := m["overrides"].(M); ok {
		maps.Copy(out, ov)
	}
	out["id"] = m["id"]
	out["extends"] = ext
	out["overrides"] = m["overrides"]
	out["builtin"] = false
	return out
}
