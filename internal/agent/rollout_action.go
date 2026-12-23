package agent

import "errors"

// RolloutRequest is the agent's request to merge a task worktree and roll it out in one step.
type RolloutRequest struct {
	Root              string `json:"root"`
	WorktreePath      string `json:"worktreePath"`
	TestsGreen        bool   `json:"testsGreen"`
	AcceptancePassed  bool   `json:"acceptancePassed"`
	RequireAcceptance bool   `json:"requireAcceptance"`
	TargetOverride    string `json:"targetOverride,omitempty"`
}

// RolloutResult always comes back as a structure: the IDE shows the error, it never panics.
type RolloutResult struct {
	Branch   string `json:"branch"`
	Merged   bool   `json:"merged"`
	Conflict bool   `json:"conflict"`
	Error    string `json:"error"`
}

// DoRollout merges the worktree into the target branch (the lowest of dev/stage, else the main branch,
// unless TargetOverride names one). Nothing is pushed.
func DoRollout(r RolloutRequest) RolloutResult {
	branch := r.TargetOverride
	if branch == "" {
		b, err := PickRolloutBranch(r.Root)
		if err != nil {
			return RolloutResult{Error: err.Error()}
		}
		branch = b
	}
	err := RolloutMerge(r.Root, r.WorktreePath, RolloutOpts{TestsGreen: r.TestsGreen, AcceptancePassed: r.AcceptancePassed,
		RequireAcceptance: r.RequireAcceptance, TargetOverride: branch})
	if err != nil {
		return RolloutResult{Branch: branch, Conflict: errors.Is(err, ErrMergeConflict), Error: err.Error()}
	}
	return RolloutResult{Branch: branch, Merged: true}
}

// DoRolloutPush pushes a branch to the remote only after the user confirmed it.
func DoRolloutPush(root, branch string, confirmed bool) RolloutResult {
	if err := RolloutPush(root, branch, confirmed); err != nil {
		return RolloutResult{Branch: branch, Error: err.Error()}
	}
	return RolloutResult{Branch: branch, Merged: true}
}
