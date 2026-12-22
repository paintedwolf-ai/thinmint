package checks

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// matcher reads operands that can be matchers. One that is no matcher is left
// for a later operand of the row, if its type shows that it is a value.
func (c *call) matcher(s *Step, o frameworks.Operand, f found, item bool) {
	start := func(surface string, id resolve.Identity, runners ...string) (frameworks.Match, bool) {
		return c.set.Matcher(surface, o.Group, id, runners...)
	}
	for i, n := range f.nodes {
		var own found
		if i < len(f.from) {
			own.from = f.from[i : i+1]
		}
		if m, ok := c.read(n, start); ok {
			c.claim(own)
			c.matchers[n] = true
			s.Operands = append(s.Operands, Operand{Role: o.Role, Row: o, Node: n, Matcher: &m, Item: item})
			continue
		}
		if len(c.names.Kinds(n)) == 0 {
			c.claim(own)
			c.matchers[n] = true
			s.gap(n, "this can be a matcher")
		}
	}
}

// fold makes a check that only applies a matcher the check that the matcher
// states: expect(x).to eq(3) is the same check as assertEquals(3, x). To equal a
// matcher is to be accepted by it.
func (s *Step) fold() {
	at := slices.IndexFunc(s.Operands, func(o Operand) bool { return o.Matcher != nil })
	if at < 0 || s.Row.Use != "" || s.Kind != "" && (s.Kind != frameworks.Equal && s.Kind != frameworks.NotEqual || s.Operands[at].Item) {
		return
	}
	unequal := s.Kind == frameworks.NotEqual
	in, ok := s.Operands[at].Matcher.single()
	if ok = ok && !slices.ContainsFunc(s.Operands[at+1:], func(o Operand) bool { return o.Matcher != nil }); !ok {
		s.Kind, s.Compares, s.Negated = "", nil, unequal // the matchers say what is accepted
		return
	}
	s.States, s.Kind, s.Compares, s.Negated = in.Row, in.Kind, in.Compares, in.Negated != unequal
	s.Unknown = append(s.Unknown, in.Unknown...)
	s.Gaps = append(s.Gaps, in.Gaps...)
	s.Assumed = append(s.Assumed, in.Assumed...)
	s.Subject.View, s.Subject.Use = in.Subject.View, in.Subject.Use
	s.Operands = slices.Concat(s.Operands[:at], in.Operands, s.Operands[at+1:])
}

// single gives the only check of an expression, if the steps before it do no
// more than negate it.
func (e *Expression) single() (Step, bool) {
	if len(e.Gaps) > 0 || len(e.Steps) == 0 {
		return Step{}, false
	}
	last := e.Steps[len(e.Steps)-1]
	for _, s := range e.Steps[:len(e.Steps)-1] {
		if s.Row.Effect != "step" || s.Row.Settles != "" || len(s.Gaps)+len(s.Unknown) > 0 {
			return Step{}, false
		}
		last.Assumed = append(slices.Clone(s.Assumed), last.Assumed...)
	}
	return last, last.Row.Effect == "check"
}
