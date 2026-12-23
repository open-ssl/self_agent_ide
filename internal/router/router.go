// Package router is the IDE's view of the routing core (harness_ade_core/router): the decision
// engine lives in the core so it works the same for any provider; change it there.
package router

import core "github.com/open-ssl/harness_ade_core/router"

type (
	Decision = core.Decision
	Input    = core.Input
	Asker    = core.Asker
)

const WarmSwitchMin = core.WarmSwitchMin

var (
	Heuristic = core.Heuristic
	Decide    = core.Decide
	Escalate  = core.Escalate
)
