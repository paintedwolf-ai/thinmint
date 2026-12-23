package checks

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// matcher reads operands that can be matchers. One that is no matcher is left
// for a later operand of the row, if its type shows that it is a value.
func (c *call) matcher(s *Step, o frameworks.Operand, f found, item bool) {
	start := c.group(o.Group)
	for i, n := range f.nodes {
		var own found
		if i < len(f.from) {
			own.from = f.from[i : i+1]
		}
		from := c.origin(n)
		if m, ok := c.read(from, start); ok {
			c.claim(own)
			c.matchers[n] = true
			s.Operands = append(s.Operands, Operand{Role: o.Role, Row: o, Node: n, Matcher: &m, Item: item})
			continue
		}
		inside := c.mentions(n, start, map[syntax.Node]bool{})
		switch {
		case !inside && (c.typeOf(from) != "" || len(c.names.Kinds(from)) > 0): // a value
		case inside || !s.takesValue(o) || c.set.Near(c.surface, o.Group, c.names.Identity(from)):
			c.claim(own)
			c.matchers[n] = true
			s.gap(n, "this can be a matcher")
		default:
			s.assume(n, NoMatcher)
		}
	}
}

// group finds the rows of a group of matchers.
func (r *reader) group(name string) find {
	return func(surface string, id resolve.Identity, runners ...string) (frameworks.Match, bool) {
		return r.set.Matcher(surface, name, id, runners...)
	}
}

// matches reports whether a value is a matcher of a group, or holds one.
func (c *call) matches(n syntax.Node, group string) frameworks.Settled {
	from := c.origin(n)
	switch {
	case c.mentions(n, c.group(group), map[syntax.Node]bool{}):
		return frameworks.Is
	case c.typeOf(from) != "" || len(c.names.Kinds(from)) > 0:
		return frameworks.Not
	}
	return frameworks.Open
}

// mentions reports whether a part of a value is a matcher: an entry of a
// collection, an argument, or what a link without a row follows.
func (r *reader) mentions(n syntax.Node, start find, seen map[syntax.Node]bool) bool {
	n = r.origin(n)
	if !n.Valid() || seen[n] || n.Kind() == syntax.Lambda {
		return false
	}
	seen[n] = true
	if l, ok := linkOf(n); ok {
		if _, ok := start(r.surface, r.identity(l), r.runners...); ok {
			return true
		}
	}
	parts := n.Children()
	if n.Kind() == syntax.Member { // its name is no value
		parts = []syntax.Node{n.One(syntax.PartObject)}
	}
	return slices.ContainsFunc(parts, func(p syntax.Node) bool { return r.mentions(p, start, seen) })
}

// NoMatcher is the reason of the assumption that a value of no known type is
// none that the check would ask.
const NoMatcher = "no matcher is passed here"

// takesValue reports whether the row reads what is no matcher as a value.
func (s *Step) takesValue(matcher frameworks.Operand) bool {
	return slices.ContainsFunc(s.Row.Operands, func(o frameworks.Operand) bool {
		return o.Role != frameworks.AsMatcher && slices.ContainsFunc(o.At, func(at frameworks.Source) bool { return slices.Contains(matcher.At, at) })
	})
}

// origin follows a name to the expression that gives its value: the one that the
// caller knows, or that of a constant.
func (r *reader) origin(n syntax.Node) syntax.Node {
	seen := map[syntax.Node]bool{}
	for n.Valid() && !seen[n] {
		seen[n] = true
		if v, ok := r.known(n); ok && v.From.Valid() {
			n = v.From
			continue
		}
		if n.Kind() != syntax.Name {
			break
		}
		id := r.names.Identity(n)
		if id.Outcome != resolve.Definite || id.Decl.Kind() != syntax.Binding || !id.Decl.Has(syntax.IsConstant) {
			break
		}
		targets, values := id.Decl.All(syntax.PartTargets), id.Decl.All(syntax.PartValues)
		if len(targets) != 1 || targets[0].Kind() != syntax.Name || len(values) != 1 {
			break
		}
		n = values[0]
	}
	return n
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
	s.Subject.Use = in.Subject.Use
	switch {
	case s.Subject.View == "":
		s.Subject.View = in.Subject.View
	case in.Subject.View != "":
		s.gap(s.Operands[at].Node, "this looks at a part of what the check looks at")
	}
	if s.Each && (in.Each || in.Negated) {
		s.gap(s.Operands[at].Node, "what every element must pass has no meaning here")
	}
	s.Each = s.Each || in.Each
	s.Sets = in.Sets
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

// NoFunction is the reason of the assumption that a value of no known type is
// none that the check would call.
const NoFunction = "no function is passed here"

// tests are the operators that give a truth value and never a function.
var tests = []syntax.Operator{
	syntax.OpEq, syntax.OpNe, syntax.OpSame, syntax.OpNotSame, syntax.OpLooseEq, syntax.OpLooseNe, syntax.OpLt, syntax.OpLe,
	syntax.OpGt, syntax.OpGe, syntax.OpIn, syntax.OpNotIn, syntax.OpHasKey, syntax.OpMatches, syntax.OpNotMatches, syntax.OpNot,
}

// called reports whether the check calls a subject that can be a function or a
// value.
func (c *call) called(s *Step, n syntax.Node) bool {
	is, assumed := c.function(n)
	if assumed {
		s.assume(n, NoFunction)
	}
	return is
}

// function reports whether a value is a function. One of no known type is assumed
// to be none.
func (c *call) function(n syntax.Node) (is, assumed bool) {
	from := c.origin(n)
	switch t := c.typeOf(from); {
	case t == "callable":
		return true, false
	case t != "" || len(c.names.Kinds(from)) > 0, from.Kind() == syntax.Conversion && from.Attr(syntax.AttrForm) == "test",
		from.Kind() == syntax.OperatorNode && slices.Contains(tests, from.Ops()[0]):
		return false, false
	}
	return false, true
}

// eitherSide reads a subject that the equality of the language asks, as in
// assertEqual(approx(3), x). What is checked is then the other side.
func (c *call) eitherSide(s *Step) {
	n := s.Subject.Node
	if !slices.Contains(byEquality, s.Row.Kind) || !n.Valid() || s.Subject.Use != "" && s.Subject.Use != "value" {
		return
	}
	m, whole := c.read(c.origin(n), c.equal)
	if !whole && !c.mentions(n, c.equal, map[syntax.Node]bool{}) {
		return
	}
	at := slices.IndexFunc(s.Operands, func(o Operand) bool { return o.Role == frameworks.AsExpected && !o.Item })
	if !whole || at < 0 || s.Operands[at].Matcher != nil || !s.Operands[at].Node.Valid() || s.Row.Kind != frameworks.Equal && s.Row.Kind != frameworks.NotEqual {
		s.gap(n, "a part of the subject accepts more than itself")
		return
	}
	s.Subject.Node, s.Operands[at].Node, s.Operands[at].Matcher = s.Operands[at].Node, n, &m
}

// assume records what the reading of a value stands on.
func (s *Step) assume(n syntax.Node, reason string) {
	name := ""
	if n.Kind() == syntax.Name {
		name = n.Name()
	}
	s.Assumed = append(slices.Clone(s.Assumed), resolve.Assumption{Reason: reason, Name: name, At: n})
}

// given reads a number that a call can give with what it means, as in
// Times(AtLeast(2)) or isCloseTo(3.0, within(0.1)). Without a row in the group, a
// number is meant as it stands.
func (c *call) given(s *Step, o frameworks.Operand, f found) {
	c.claim(f)
	n := f.nodes[0]
	from := c.origin(n)
	m, ok := c.read(from, c.group(o.Group))
	switch {
	case ok && len(m.Steps) == 1 && len(m.Gaps) == 0 && m.Steps[0].has(o.Role):
		by := m.Steps[0]
		s.Gaps = append(s.Gaps, by.Gaps...)
		s.Assumed = append(slices.Clone(s.Assumed), by.Assumed...)
		if len(by.Unknown) > 0 {
			s.gap(n, "what this says of the "+string(o.Role)+" is open")
		}
		s.Operands = append(s.Operands, by.Operands...)
	case !ok && slices.Contains([]frameworks.ArgumentType{"integer", "real"}, c.typeOf(from)):
		s.Operands = append(s.Operands, Operand{Role: o.Role, Row: o, Node: n})
	default:
		s.gap(n, "this "+string(o.Role)+" is not known")
	}
}
