package engine

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// A direct lookup can yield an empty or nonempty string. A value computed
// from that lookup need not vary, even if it also carries Ambient.
func (a *arena) variableGuard(v *graph.Value) bool {
	if v == nil || !v.Ambient || v.Kind != "call" || v.Unknown || v.Origin == nil || v.Origin.Unknown || len(v.Origin.Arguments) != 1 {
		return false
	}
	key, ok := v.Origin.Arguments[0].StringValue()
	return ok && key != "" && !strings.ContainsAny(key, "=\x00") && !a.mayBeSet(v.Origin)
}

// ambient tells whether a value is read from the environment or computed from
// such a value in the test. What production code returns is its answer, whatever
// it reads.
func (a *arena) ambient(v *graph.Value, seen map[*graph.Value]bool) query.Truth {
	if v == nil || seen[v] {
		return query.False
	}
	// What is computed from a read is marked like it, and the read itself decides.
	computed := slices.ContainsFunc(deps(v), func(d *graph.Value) bool { return d != nil && d.Ambient })
	switch {
	case v.Ambient && !computed && a.mayBeSet(v.Origin):
		return query.Unknown
	case v.Ambient && !computed:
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
		switch a.ambient(d, seen) {
		case query.True:
			return query.True
		case query.Unknown:
			out = query.Unknown
		}
	}
	return out
}

// mayBeSet reports whether the test may have set the variable that a call reads.
// The facts say that an earlier call changes some state and with which arguments,
// but not which state. One that names the same variable, or something that is not
// known, may have set it. So may a write to that element of an object that the
// test did not make.
func (a *arena) mayBeSet(read *graph.Operation) bool {
	if read == nil || len(read.Arguments) == 0 {
		return false
	}
	name, known := literal(read.Arguments[0])
	for x := range a.nodes {
		t, ok := x.(*graph.Test)
		if !ok || t == nil {
			continue
		}
		for _, w := range t.Writes {
			if w.Object == nil || w.Object.Origin != nil || w.Object.Kind == "collection" {
				continue
			}
			if set, ok := literal(w.Key); !ok || !known || set == name {
				return true
			}
		}
		at := slices.Index(t.Operations, read)
		for i, op := range t.Operations {
			if at >= 0 && i >= at || !op.MockSetup && !touchesAmbient(op) { // where the read stands may not be known
				continue
			}
			if len(op.Arguments) == 0 && !ofHandle(op) {
				return true // it names nothing, so it may be about everything
			}
			for _, arg := range op.Arguments {
				if set, ok := literal(arg); !ok || !known || set == name {
					return true
				}
			}
		}
	}
	return false
}

// touchesAmbient reports whether a non-pure operation invokes a method on or
// passes an ambient mapping object (such as os.environ).
func touchesAmbient(op *graph.Operation) bool {
	if op.Pure {
		return false
	}
	if slices.ContainsFunc(op.Results, func(v *graph.Value) bool {
		return v != nil && v.Receiver != nil && v.Receiver.Ambient && v.Receiver.Origin == nil
	}) {
		return true
	}
	return slices.ContainsFunc(op.Arguments, func(v *graph.Value) bool {
		return v != nil && v.Ambient && v.Origin == nil
	})
}

// ofHandle reports a call of the test itself, such as one that makes a directory.
func ofHandle(op *graph.Operation) bool {
	return slices.ContainsFunc(op.Results, func(v *graph.Value) bool { return v != nil && v.Receiver != nil && v.Receiver.IsTestingHandle() })
}
