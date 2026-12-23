package checks

import (
	"slices"
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func (s *Step) has(role frameworks.Role) bool {
	return slices.ContainsFunc(s.Operands, func(o Operand) bool { return o.Role == role })
}

// open reports whether an operand is a number of calls that is not known. Any
// number that the chain states takes its place.
func (o Operand) open() bool { return o.Row.Counts == "unknown" }

// Others says what a call of the expected member with other arguments does to the
// check: fail, expected, or nothing if it is ignored. What the double says goes first.
// A negated check that takes what another expectation accepts rejects only the
// calls it describes.
func (s Step) Others() string {
	says := s.others
	for _, o := range s.Operands {
		if says == "" {
			says = o.Row.Others
		}
	}
	if says == "ignored" || s.Negated && says == "expected" {
		return ""
	}
	return says
}

// limit adds a later link of the chain to the call that a check expects: which
// calls count, how many, or what they give.
func (s *Step) limit(by Step) {
	if by.Row.Sets == "" {
		s.Gaps = append(s.Gaps, by.Gaps...)
		s.Assumed = append(slices.Clone(s.Assumed), by.Assumed...)
		if len(by.Unknown) > 0 {
			s.gap(by.At, "what this link says of the expected call is open")
		}
	} else { // what a call gives says nothing of which calls are expected
		// The usual number is one call, and so is the first result for one call.
		usual := by.Row.Once && !slices.ContainsFunc(s.Sets, func(b Step) bool { return b.Row.Once })
		s.Sets = append(s.Sets, by)
		by.Operands = slices.DeleteFunc(slices.Clone(by.Operands), func(o Operand) bool { return o.Role != frameworks.AsCount || o.open() && usual })
	}
	if by.has(frameworks.AsCount) { // it takes the place of the usual number
		s.Operands = slices.DeleteFunc(slices.Clone(s.Operands), func(o Operand) bool { return o.Role == frameworks.AsCount && !o.linked && !o.Node.Valid() })
	}
	for _, o := range by.Operands {
		o.linked = true
		s.Operands = append(s.Operands, o)
	}
}

// replaced is what a double replaces, as a call: the member that it names, or the
// call that it describes, as in Setup(x => x.Save(1)).
func (s *Step) replaced() Operand {
	for _, o := range s.Operands {
		if o.Role == frameworks.AsCall {
			return o
		}
	}
	return Operand{Role: frameworks.AsCall, Node: s.Replaces.Member}
}

// replacing finds the last double of the chain that replaces a call, or gives -1.
func (c *chain) replacing() int {
	for i := len(c.Steps) - 1; i >= 0; i-- {
		if s := &c.Steps[i]; s.Row.Effect == "double" && s.replaced().Node.Valid() {
			return i
		}
	}
	return -1
}

// already adds the links between a double and a check of its calls to that check,
// as in shouldReceive("save")->with(3)->once().
func (c *chain) already() {
	last := len(c.Steps) - 1
	for _, by := range c.Steps[c.replacing()+1 : last] {
		if by.Row.Effect == "step" {
			c.Steps[last].limit(by)
		}
	}
}

// expected closes the call that a check expects, when its chain has been read.
func (c *chain) expected() {
	if c.expects == 0 {
		return
	}
	s := &c.Steps[c.expects-1]
	if c.ended {
		s.Gaps = append(s.Gaps, c.Gaps...)
	}
	calls := 0
	var counts []string
	stated := slices.ContainsFunc(s.Operands, func(o Operand) bool { return o.Role == frameworks.AsCount && !o.open() })
	s.Operands = slices.DeleteFunc(s.Operands, func(o Operand) bool {
		if !o.open() {
			return false
		}
		again := stated
		stated = true
		return again
	})
	for _, o := range s.Operands {
		switch {
		case o.Role == frameworks.AsCount:
			counts = append(counts, o.Row.Counts)
		case o.Role == frameworks.AsCall:
			calls++
		}
	}
	if calls != 1 {
		s.gap(s.At, "it does not say which one call is expected")
	}
	slices.Sort(counts)
	if len(counts) > 1 && !slices.Equal(counts, []string{"least", "most"}) {
		s.gap(s.At, "it states two numbers of calls")
	}
}

// accepts reads a value that is compared by equality or stands for an argument
// of an expected call, and can be a matcher there.
func (c *call) accepts(s *Step, o *Operand) {
	starts := []find{c.equal}
	if o.Row.Group != "" {
		starts = append(starts, func(surface string, id resolve.Identity, runners ...string) (frameworks.Match, bool) {
			return c.set.Matcher(surface, o.Row.Group, id, runners...)
		})
	}
	from := c.origin(o.Node)
	for _, start := range starts {
		if m, ok := c.read(from, start); ok {
			o.Matcher = &m
			if o.Role == frameworks.AsExpected && slices.ContainsFunc(m.Steps, func(by Step) bool { return slices.Contains(by.Unknown, "kind") }) {
				s.gap(o.Node, "it is open what this part does to the comparison")
			}
			return
		}
		if c.mentions(o.Node, start, map[syntax.Node]bool{}) {
			s.gap(o.Node, "a part of this value accepts more than itself")
			return
		}
	}
	if o.Row.Group == "" || c.typeOf(from) != "" || len(c.names.Kinds(from)) > 0 {
		return
	}
	if c.set.Near(c.surface, o.Row.Group, c.names.Identity(from)) {
		s.gap(o.Node, "this can be a matcher")
		return
	}
	s.assume(o.Node, NoMatcher)
}

// described gives the arguments of a call that a row describes and that is not
// made: m.get(any()) itself, or as the body of a function.
//
// A macro makes the name of a member of a bare name that stands there, and then
// nothing limits the arguments. Elsewhere it is a variable that holds the call.
func (c *call) described(s *Step, o *Operand, at frameworks.Source) []Operand {
	n := o.Node
	if n.Kind() == syntax.Name {
		name, ok := "", false
		if at.Spelled {
			name, ok = c.names.Spelling(n)
		}
		if !ok {
			s.gap(n, "which call this name stands for is not known")
			return nil
		}
		o.Value = frameworks.Constant{Form: "text", Text: name}
		return nil
	}
	if n.Kind() == syntax.Lambda {
		n = n.One(syntax.PartBody)
		if n.Valid() && n.Kind() == syntax.Block {
			items := n.All(syntax.PartItems)
			if len(items) != 1 {
				s.gap(o.Node, "the function does not hold just the expected call")
				return nil
			}
			n = items[0]
		}
	}
	if n.Valid() && n.Kind() == syntax.Member {
		return nil // a property that is read has no arguments
	}
	if !n.Valid() || n.Kind() != syntax.Call {
		s.gap(o.Node, "this is not a call that can be expected")
		return nil
	}
	if l := links(n); len(l) > 0 && !slices.ContainsFunc(o.Row.At, func(at frameworks.Source) bool { return at.From == "link" }) {
		if _, ok := c.set.Row(c.surface, c.identity(l[len(l)-1]), c.runners...); ok {
			s.gap(n, "this call has a meaning of its own")
			return nil
		}
	}
	var out []Operand
	for i, a := range n.All(syntax.PartArguments) {
		v := Operand{Role: frameworks.AsArguments, Row: o.Row, Node: value(a), Label: label(a), Item: true}
		if a.Kind() == syntax.Argument && a.Attr(syntax.AttrSpread) != "" {
			s.gap(a, "the arguments of the expected call are open from "+strconv.Itoa(i+1))
			return out
		}
		c.accepts(s, &v)
		out = append(out, v)
	}
	return out
}

// given reads a number of calls, a tolerance or a result that another call can
// give, as in Times(AtLeast(2)), isCloseTo(3.0, within(0.1)) and WillOnce(Return(5)).
func (c *call) given(s *Step, o frameworks.Operand, f found) {
	c.claim(f)
	n := f.nodes[0]
	from := c.origin(n)
	m, ok := c.read(from, c.group(o.Group))
	itself := []frameworks.ArgumentType{"integer", "real"}
	if o.Role == frameworks.AsResult {
		itself = []frameworks.ArgumentType{"callable"}
	}
	switch {
	case ok && len(m.Steps) == 1 && len(m.Gaps) == 0 && m.Steps[0].has(o.Role):
		by := m.Steps[0]
		s.Gaps = append(s.Gaps, by.Gaps...)
		s.Assumed = append(slices.Clone(s.Assumed), by.Assumed...)
		if len(by.Unknown) > 0 {
			s.gap(n, "what this call gives is open")
		}
		if by.Row.Sets != "" {
			s.States = by.Row
		}
		s.Operands = append(s.Operands, by.Operands...)
	case !ok && slices.Contains(itself, c.typeOf(from)):
		s.Operands = append(s.Operands, Operand{Role: o.Role, Row: o, Node: n})
	default:
		s.gap(n, "what this gives is not known")
	}
}
