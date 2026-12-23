package graph

import (
	"slices"
	"strings"
)

// Dynamic inputs have both symbolic successors. Opaque inputs have lost
// information during lowering, so neither successor proves a bypass.
type cardinality uint8

const (
	dynamic cardinality = iota
	opaque
	empty
	once
	multiple
	mayBeEmpty
)

// MayBeEmpty notes that the source shows a value can have zero or more elements.
func (v *Value) MayBeEmpty() { v.iterationBound = mayBeEmpty }

// Iterates states how many elements a value has. most is negative if there is no
// known limit.
func (v *Value) Iterates(least, most int) {
	switch {
	case most == 0:
		v.iterationBound = empty
	case most == 1 && least == 1:
		v.iterationBound = once
	case least > 0:
		v.iterationBound = multiple
	default:
		v.iterationBound = opaque
	}
}

func sizeClass(n int64) cardinality {
	if n <= 0 {
		return empty
	}
	if n == 1 {
		return once
	}
	return multiple
}

func iterations(v *Value) cardinality {
	if v != nil && v.iterationBound == mayBeEmpty {
		return dynamic
	}
	if v == nil || v.Unknown {
		return opaque
	}
	if v.iterationBound != dynamic {
		return v.iterationBound
	}
	if v.Kind == "collection" {
		var known int64
		spread := false
		for _, arg := range v.Args {
			if arg.Unknown && (strings.HasPrefix(arg.Raw, "...") || strings.HasPrefix(arg.Raw, "*")) {
				spread = true
			} else {
				known++
			}
		}
		if spread && known == 0 {
			return opaque
		}
		return sizeClass(known)
	}
	return dynamic
}

// EmptyIteration exposes the same cardinality abstraction as loop paths.
// A symbolic input admits the empty case conditionally.
func EmptyIteration(v *Value) (possible, known bool) {
	switch iterations(v) {
	case dynamic, empty:
		return true, true
	case once, multiple:
		return false, true
	}
	return false, false
}

func isTruncatingZip(guard *Value) (*Value, bool) {
	if guard == nil || guard.IterKind != IteratorShortest || len(guard.IterSources) < 2 {
		return nil, false
	}
	var dyns []*Value
	var lit *Value
	for _, arg := range guard.IterSources {
		if arg.ShapeKind == SequenceLiteral || arg.Kind == "collection" {
			if len(arg.Args) >= 2 {
				lit = arg
			}
			continue
		}
		dyns = append(dyns, arg)
	}
	if len(dyns) != 1 || lit == nil {
		return nil, false
	}
	return dyns[0], true
}

// MarkTruncatingLoops marks the loops that go through a value of the code under
// test side by side with written items, where no check looks at how many
// elements the value has. It needs the paths of the test.
func (t *Test) MarkTruncatingLoops() {
	for _, l := range t.Loops {
		dyn, ok := isTruncatingZip(l.Guard)
		if !ok {
			continue
		}
		constrained := false
		for _, c := range t.Checks {
			if t.IsIdle(c) || c.Kind == "inert" {
				continue
			}
			if onPath, known := t.OnModeledPath(c); known && !onPath {
				continue
			}
			if c.Kind == "length" && len(c.Operands) > 0 && SameView(c.Operands[0], dyn) {
				constrained = true
				break
			}
			if c.Kind == "equal" && c.Variant != "negated" && len(c.Operands) >= 2 &&
				!slices.Contains(l.Checks, c) && !SameView(c.Operands[0], c.Operands[1]) &&
				(SameView(c.Operands[0], dyn) || SameView(c.Operands[1], dyn)) {
				constrained = true
				break
			}
			for _, op := range c.Operands {
				if sz := SizeOf(op); sz != nil && SameView(sz, dyn) {
					constrained = true
					break
				}
			}
			if constrained {
				break
			}
		}
		if !constrained {
			l.Truncating = true
		}
	}
}
