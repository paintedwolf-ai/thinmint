package lower

import (
	regex "regexp/syntax"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// failures are the types that a check expects or a row accepts. Without one,
// any failure will do.
func (r *reading) failures(s checks.Step) []syntax.Node {
	var out []syntax.Node
	for _, o := range s.Operands {
		if o.Role == frameworks.AsFailure && o.Node.Valid() {
			out = append(out, alternatives(o.Node)...)
		}
	}
	return out
}

// alternatives are the types in a list of them, or the one type.
func alternatives(n syntax.Node) []syntax.Node {
	if n.Kind() != syntax.Collection {
		return []syntax.Node{n}
	}
	var out []syntax.Node
	for _, e := range n.All(syntax.PartEntries) {
		if v := e.One(syntax.PartValue); v.Valid() && e.Attr(syntax.AttrSpread) == "" {
			out = append(out, alternatives(v)...)
		} else {
			out = append(out, e)
		}
	}
	return out
}

// activateExpected records an expected-failure check when control enters its
// region after operand setup succeeds.
func (r *reading) activateExpected(s checks.Step, operands []*graph.Value) *graph.Check {
	c := r.newCheck(s.At, string(frameworks.Throws), operands...)
	recordRelation(c, s, false)
	c.Fatal = failing(s.Row)
	r.breadth(c, r.failures(s), constrainsFailure(s) || slices.Contains(s.Unknown, "operands"))
	if len(s.Unknown) > 0 {
		c.Kind = "condition"
	} else if len(s.Gaps) > 0 {
		// The row establishes an expectation but not which failures it accepts.
		c.Variant = "unknown_failure"
	}
	r.record(c)
	return c
}

// expected judges the extent of an expected failure. It holds on a path where a
// failure that it accepts leaves the extent, and fails on every other.
func (r *reading) expected(s checks.Step, base *env, out []leaving, c *graph.Check, region *graph.Region) *graph.Value {
	types := r.failures(s)
	completed := r.now
	var held []flow
	var what failure
	open := false
	for _, l := range out {
		accepts := no
		if l.thrown() {
			accepts = min(r.accepts(types, l.failure), r.passes(s.Row.NeverAccepts, types, l.failure), r.fits(s, l, region))
		}
		open = open || l.opens(accepts)
		if accepts != no {
			held = append(held, r.catchWith(l, accepts, caught{expectedBy: c}))
			what = what.or(l.failure)
		}
		if accepts != yes {
			r.out = append(r.out, l.unless(accepts))
		}
	}
	r.now = completed
	if r.now.live() {
		r.sometimesIf(len(held) > 0, func() { r.fail(s.At, s.Row, nil) })
	}
	r.now = r.join(base, append(held, r.now)...)
	if open {
		r.mayNotTake(s.At, true)
	}
	caught := r.keep(&graph.Value{Span: c.Span, Kind: "exception"})
	r.about[caught] = about{failure: &what}
	if constrainsFailure(s) && failing(s.Row) && r.now.live() {
		r.mayFail(s, c)
	}
	return caught
}

// breadth says which failures an expectation takes. One that asks for more than
// a type is not broad. A type that nothing describes may be another name of the
// root.
func (r *reading) breadth(c *graph.Check, types []syntax.Node, asksMore bool) {
	for _, t := range types {
		id := r.Identity(t)
		switch {
		case asksMore:
		case r.broad(id):
			c.Variant = "root_failure"
		case c.Variant == "" && !r.described(id):
			c.Variant = "unknown_failure"
		}
		c.ExpectedFailures = append(c.ExpectedFailures, typeNamed(id, t))
	}
	if len(types) == 0 && !asksMore {
		c.Variant = "any"
	}
}

// typeNamed is the full name of a type. One of the project is told apart by
// where it stands.
func typeNamed(id resolve.Identity, t syntax.Node) string {
	if id.Outcome == resolve.Definite {
		return id.Decl.Tree().Path() + "#" + id.Decl.Name()
	}
	if name := id.FullName(); name != "" {
		return name
	}
	return textOf(t)
}

// A snapshot constrains the failure even when its contents live outside the test.
func constrainsFailure(s checks.Step) bool {
	return s.Kind == frameworks.Snapshot || len(asked(s)) > 0
}

// asked are the operands that say what a failure must be besides its type.
func asked(s checks.Step) []checks.Operand {
	return slices.DeleteFunc(slices.Clone(s.Operands), func(o checks.Operand) bool {
		return o.Matcher == nil && o.Role != frameworks.AsExpected
	})
}

// fits says whether a failure is what an expectation asks for besides its type.
// What cannot be compared is left to the check, as the result of any other check
// is. It is unknown only where the source states both sides.
func (r *reading) fits(s checks.Step, l leaving, extent *graph.Region) verdict {
	if len(s.Gaps) > 0 {
		return perhaps
	}
	more, f := asked(s), l.failure
	if len(more) == 0 || !r.constant(f.value) {
		return yes
	}
	if r.about[f.value].literal == nil {
		if writtenIn(l.exit.Region, extent) && r.misses(s, more, f.value) {
			return perhaps
		}
		return yes // else as after any check, the code behind it is about a test that passed
	}
	if len(more) > 1 || more[0].Matcher != nil || s.Negated || len(s.Compares) > 0 || s.Subject.View != "" {
		return perhaps
	}
	want, got := r.about[r.valueOf(more[0].Node)].literal, r.about[f.value].literal
	if want == nil {
		return yes
	}
	return holdsFor(s.Kind, *got, *want)
}

// writtenIn says that a region is a part of another, and not of what that calls.
func writtenIn(in, outer *graph.Region) bool {
	for ; in != nil && in != outer; in = in.Parent {
		if in.Kind == "helper" {
			return false
		}
	}
	return in == outer
}

// misses says that no part of a new failure has the text that is asked of it. How
// its type makes one text of the parts is not known.
func (r *reading) misses(s checks.Step, more []checks.Operand, failure *graph.Value) bool {
	if len(more) > 1 || more[0].Matcher != nil || s.Negated || len(s.Compares) > 0 {
		return false
	}
	want := r.about[r.valueOf(more[0].Node)].literal
	return want != nil && !slices.ContainsFunc(failure.Args, func(x *graph.Value) bool {
		return holdsFor(s.Kind, *r.about[x].literal, *want) != no
	})
}

// constant says that the source shows all of a value that is thrown: a constant,
// or a new failure made of constants.
func (r *reading) constant(v *graph.Value) bool {
	if v == nil {
		return false
	}
	if r.about[v].failure == nil || v.Origin == nil {
		return r.about[v].literal != nil
	}
	return !slices.ContainsFunc(v.Args, func(x *graph.Value) bool { return r.about[x].literal == nil })
}

// holdsFor compares a constant with what is asked of it. It is unknown where
// that depends on more than the two texts.
func holdsFor(kind frameworks.Kind, got, want syntax.LiteralValue) verdict {
	answer := func(is bool) verdict {
		if is {
			return yes
		}
		return no
	}
	if kind == frameworks.Equal {
		is, known := compare("==", got, want)
		if !known || is && got.Value != want.Value || got.Number != want.Number {
			return perhaps
		}
		return answer(is)
	}
	if !got.Complete || !want.Complete || got.Form != "text" || want.Form != "text" && want.Form != "pattern" {
		return perhaps
	}
	switch kind {
	case frameworks.Contains:
		return answer(strings.Contains(got.Value, want.Value))
	case frameworks.Pattern:
		if text, ok := plainText(want.Value); ok {
			return answer(strings.Contains(got.Value, text))
		}
	}
	return perhaps
}

// plainText is the text that a pattern stands for if it has just one. Other patterns
// are not judged, since the languages do not read them alike.
func plainText(pattern string) (string, bool) {
	for i, c := range pattern {
		if c == '\\' && (i+1 == len(pattern) || !strings.ContainsRune(`\.+*?()|[]{}^$-/`, rune(pattern[i+1]))) {
			return "", false
		}
	}
	re, err := regex.Parse(pattern, 0)
	if err != nil || re.Op != regex.OpLiteral || re.Flags&regex.FoldCase != 0 {
		return "", false
	}
	return string(re.Rune), true
}
