package checks

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
)

func (s *Step) has(role frameworks.Role) bool {
	return slices.ContainsFunc(s.Operands, func(o Operand) bool { return o.Role == role })
}

// open reports whether an operand is a number of calls that is not known. Any
// number that the chain states takes its place.
func (o Operand) open() bool { return o.Row.Counts == "unknown" || o.once() }

// once is the count of a link that gives the result of one call. The first such
// link leaves the usual number, and a second one makes it unknown.
func (o Operand) once() bool { return o.Row.Counts == "once" }

// limit adds a later link of the chain to the call that a check expects: which
// calls count, how many, or what they give.
func (s *Step) limit(by Step) {
	s.Gaps = append(s.Gaps, by.Gaps...)
	s.Assumed = append(slices.Clone(s.Assumed), by.Assumed...)
	if len(by.Unknown) > 0 {
		s.gap(by.At, "what this link says of the expected call is open")
	}
	if by.Row.Sets != "" {
		again := slices.ContainsFunc(s.Sets, func(b Step) bool { return slices.ContainsFunc(b.Operands, Operand.once) })
		s.Sets = append(s.Sets, by)
		by.Operands = slices.DeleteFunc(slices.Clone(by.Operands), func(o Operand) bool { return o.Role != frameworks.AsCount || o.once() && !again })
	}
	if by.has(frameworks.AsCount) { // it takes the place of the usual number
		s.Operands = slices.DeleteFunc(slices.Clone(s.Operands), func(o Operand) bool { return o.Role == frameworks.AsCount && !o.Node.Valid() && !o.open() })
	}
	s.Operands = append(s.Operands, by.Operands...)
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
	calls, counts := 0, 0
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
			counts++
		case o.Role == frameworks.AsCall:
			calls++
		}
	}
	if calls != 1 {
		s.gap(s.At, "it does not say which one call is expected")
	}
	if counts > 1 {
		s.gap(s.At, "it states two numbers of calls")
	}
}
