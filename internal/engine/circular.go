package engine

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func iteratedMembership(op *graph.Operation, loop *graph.Loop) query.Truth {
	if op.Membership == nil || loop.Collection == nil {
		return query.Unknown
	}
	return truth(op.Membership.Collection == *loop.Collection)
}

func (a *arena) membershipSites(args []string, related func(graph.Span)) {
	if len(args) == 2 && a.byID[args[0]] != nil {
		if op, ok := a.byID[args[0]].Data.(*graph.Operation); ok && op.Membership != nil {
			related(op.Membership.Collection)
			related(op.Membership.Lookup)
		}
	}
}
