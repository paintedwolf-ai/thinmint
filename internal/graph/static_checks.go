package graph

import (
	"slices"
	"strings"
)

// detachStaticChecks takes checks that a compiler or type checker evaluates
// off the runtime paths where reachability would misjudge them: in code that
// never runs, or in a test whose checks are all static. Other static checks
// keep their place, because they still say what their branch verifies.
func detachStaticChecks(events []event) []event {
	static, runtime := false, false
	eachEvent(events, func(e event) {
		if e.op == "check" && e.name != "inert" {
			static, runtime = static || e.static, runtime || !e.static
		}
	})
	if !static {
		return events
	}
	var detached []event
	kept := takeStaticChecks(events, !runtime, &detached)
	return append(detached, kept...)
}

func takeStaticChecks(events []event, unreachable bool, detached *[]event) []event {
	var kept []event
	for _, e := range events {
		if e.op == "check" && e.static && unreachable {
			e.detached = true
			if !slices.ContainsFunc(*detached, func(d event) bool { return d.at == e.at }) {
				*detached = append(*detached, e)
			}
			continue
		}
		skipped := unreachable || e.op == "region" && e.expr == "uninvoked"
		e.body = takeStaticChecks(e.body, skipped, detached)
		e.other = takeStaticChecks(e.other, skipped, detached)
		e.cleanup = takeStaticChecks(e.cleanup, skipped, detached)
		kept = append(kept, e)
		unreachable = unreachable || alwaysExits(e)
	}
	return kept
}

// alwaysExits reports whether no path continues past e in its own block.
func alwaysExits(e event) bool {
	if e.op == "if" {
		return slices.ContainsFunc(e.body, alwaysExits) && slices.ContainsFunc(e.other, alwaysExits)
	}
	return strings.Contains(" return throw skip fail break continue ", " "+e.op+" ")
}
