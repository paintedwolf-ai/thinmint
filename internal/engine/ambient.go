package engine

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// ambient tells whether a value is read from the environment or computed from
// such a value in the test. What production code returns is its answer, whatever
// it reads.
func ambient(v *graph.Value, seen map[*graph.Value]bool) query.Truth {
	switch {
	case v == nil || seen[v]:
		return query.False
	case v.Ambient:
		return query.True
	case v.Origin != nil && v.Origin.Production:
		return query.False
	}
	seen[v] = true
	out := query.False
	if v.Unknown || v.Origin != nil && (v.Origin.Unknown || v.Origin.MayBeProduction) {
		out = query.Unknown
	}
	for _, d := range deps(v) {
		switch ambient(d, seen) {
		case query.True:
			return query.True
		case query.Unknown:
			out = query.Unknown
		}
	}
	return out
}
