package engine

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

const partlyResolved = "what this call does is only partly resolved"

// unknowns lists everything in a test that was not understood. The graph keeps
// what production code leaves open on its call, since it does not make the test
// incomplete. Conditions read it there, so it is a reason like the others.
func (a *arena) unknowns(t *graph.Test) []*graph.Unknown {
	if all, ok := a.open[t]; ok {
		return all
	}
	all := slices.Clone(t.Unknowns)
	named := map[*graph.Operation]bool{}
	for _, u := range all {
		// A callback can run at this call without explaining its result.
		if u.Call != nil && u.Site == u.Call.Span {
			named[u.Call] = true
		}
	}
	for _, op := range t.Operations {
		if op.Unknown && !named[op] {
			all = append(all, &graph.Unknown{Reason: partlyResolved, Site: op.Span, Extent: graph.CallExtent, Call: op, Reach: op.Results})
		}
	}
	graph.Settle(all[len(t.Unknowns):])
	if a.open == nil {
		a.open = map[*graph.Test][]*graph.Unknown{}
	}
	a.open[t] = all
	return all
}

// hidesCall says that a call that is not resolved could stand there.
func hidesCall(u *graph.Unknown) bool { return u.Extent != graph.VariableExtent }

// blocks says that an unknown is the reason why a condition was not decided:
// what the condition was asked about depends on it.
func (a *arena) blocks(u *graph.Unknown, decisive *query.Step) bool {
	return decisive != nil && slices.ContainsFunc(decisive.Args, func(id string) bool {
		n := a.byID[id]
		if n == nil {
			return false
		}
		switch v := n.Data.(type) {
		case *graph.Unknown:
			return u == v
		case *graph.Test:
			return decisive.Op == "calls_resolved" && hidesCall(u)
		case *graph.Operation:
			return u.Call == v
		case *graph.Check:
			return decisive.Op == "check_operator" && v.Kind == "condition" && u.Call != nil && u.Site == v.Span
		case *graph.Value:
			return decisive.Op != "unknown_reaches" && v.Origin != nil && v.Origin == u.Call
		}
		return false
	})
}
