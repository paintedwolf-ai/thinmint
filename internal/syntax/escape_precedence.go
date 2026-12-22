package syntax

import (
	"fmt"
	"maps"
	"slices"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// precedence is for a node that comes after its operand, such as a member, a
// call, a cast or an infix operator. Some grammars give it the whole of `!a` or
// `x && a` as that operand, where the language gives it only `a`. It is moved to
// where the language has it. The kinds given are chain, the nodes that bind like
// a member, prefix, infix, cast for an infix operator that ends in a type, and
// the tokens of the infix operators, one group for each rank, from rank_1 up.
// Without infix operators, chain and prefix are enough.
func precedence(c *converter, it item, given groups, _ *rule) []*Draft {
	cases := c.kinds[kindName(it.node)].Cases
	ordinary := slices.IndexFunc(cases, func(r *rule) bool { return r.Escape == "" && c.holds(it, r.When) })
	out := c.make(it, cases[ordinary])
	r := ranks{c, given}
	first := it.node.NamedChild(0)
	start, ok := r.operand(first, r.of(it.node))
	if !ok || len(out) != 1 {
		return out
	}
	whole := spanOf(item{node: first})
	outer := out[0].within(whole)
	if outer == nil {
		return out
	}
	path := (*outer).path(Span{Start: start, End: whole.End})
	if len(path) == 0 {
		return out
	}
	operator, operand := *outer, path[len(path)-1]
	end := out[0].Span.End
	*outer, *operand = *operand, out[0]
	from := (*outer).Span
	out[0].Span = Span{Line: from.Line, Column: from.Column, Start: from.Start, End: end}
	operator.Span.End = end
	for _, d := range path[:len(path)-1] {
		(*d).Span.End = end
	}
	return []*Draft{operator}
}

// ranks compares the operators of one language.
type ranks struct {
	*converter
	given groups
}

const (
	noRank     = 0
	prefixRank = 100
	chainRank  = 101
)

func (r ranks) of(n *ts.Node) int {
	switch {
	case n == nil:
		return noRank
	case r.is(n, r.given["chain"]):
		return chainRank
	case r.is(n, r.given["prefix"]):
		return prefixRank
	case !r.is(n, r.given["infix"]) && !r.is(n, r.given["cast"]):
		return noRank
	}
	for i := 1; r.given[fmt.Sprintf("rank_%d", i)] != nil; i++ {
		for k := range n.ChildCount() {
			if x := n.Child(k); !x.IsNamed() && r.is(x, r.given[fmt.Sprintf("rank_%d", i)]) {
				return i
			}
		}
	}
	return noRank
}

// operand is where the operand starts of a node that follows n and has a rank,
// if n is more than that operand.
func (r ranks) operand(n *ts.Node, rank int) (start int, found bool) {
	for r.of(n) >= rank || r.of(n) == chainRank {
		if r.of(n) == prefixRank {
			return 0, false
		}
		n = n.NamedChild(0)
	}
	for r.of(n) != noRank && r.of(n) < rank && !r.is(n, r.given["cast"]) {
		n = n.Child(n.ChildCount() - 1)
		if !n.IsNamed() {
			break
		}
		start, found = int(n.StartByte()), true
	}
	return start, found
}

// within finds the outermost child inside a span, and says where it is kept.
func (d *Draft) within(at Span) **Draft {
	p := d.path(at)
	if len(p) == 0 {
		return nil
	}
	return p[len(p)-1]
}

// path leads to the outermost child inside a span. An argument is only the place
// of its value.
func (d *Draft) path(at Span) []**Draft {
	for _, part := range slices.Sorted(maps.Keys(d.Parts)) {
		for i, x := range d.Parts[part] {
			switch {
			case at.Start <= x.Span.Start && x.Span.End <= at.End && x.Kind != Argument:
				return []**Draft{&d.Parts[part][i]}
			case x.Span.Start < at.End && at.Start < x.Span.End:
				if p := x.path(at); p != nil {
					return append([]**Draft{&d.Parts[part][i]}, p...)
				}
			}
		}
	}
	return nil
}
