package agent

import (
	"selfide/internal/claude"
	"selfide/internal/workspaces"
)

// authorModels: every model that may write code in this mode (lead and executor tiers).
func authorModels(md claude.Mode) []string {
	var out []string
	for _, m := range []string{md.HeavyModel, md.MidModel, md.LightModel, md.OpenCodeModel, md.OpenCodeLightModel} {
		if m != "" {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		out = append(out, "opus")
	}
	return out
}

// pickCrossFamily: the first candidate whose family is known and differs from the family of every
// author; "" when there is none (then the caller keeps the lead's model).
func pickCrossFamily(authors, candidates []string) string {
	used := map[string]bool{}
	for _, a := range authors {
		if f := workspaces.ModelFamily(a); f != "" {
			used[f] = true
		}
	}
	for _, c := range candidates {
		if f := workspaces.ModelFamily(c); f != "" && !used[f] {
			return c
		}
	}
	return ""
}

// reviewerCandidates: the models this machine can run for a review, Claude first, then the OpenCode
// models of the connected providers (the ids the IDE already lists).
func reviewerCandidates() []string {
	out := []string{"opus"}
	for _, id := range workspaces.OpenCodeModels() {
		out = append(out, OpenCodePrefix+id)
	}
	return out
}
