package lifecycle

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

func joined(names []string) string { return strings.Join(names, " ") }

// assemble gives a found test everything that its scopes hold for it.
func (e *engine) assemble(f *found) *Test {
	scopes := append(f.scope.chain(), e.within(f)...)
	t := f.test
	*t = Test{
		Parent:      f.owner(),
		Name:        joined(e.names(f.role, f.decl)),
		Framework:   f.framework(),
		Declaration: f.decl,
		Body:        f.body.body(),
		Via:         f.via,
		Excluded:    f.excluded,
		Provisional: f.provisional,
		Runs:        e.narrowed(f.mark).verdict(),
		Expects:     e.expects(f.mark.expects),
		Prints:      f.prints,
		Result:      f.result(),
		Gaps:        f.gaps,
	}
	if t.Name == "" {
		t.Name = f.origin.Name // a registration that gives no title
	}
	t.Gaps = append(t.Gaps, f.role.open("through", "matched", "provides", "completion_parameter")...)
	for _, r := range f.others {
		t.Gaps = append(t.Gaps, r.open()...)
	}
	if f.mark.lenient != nil {
		v := f.mark.lenient.verdict()
		t.Lenient = &v
		t.rely(f.mark.lenient.assumed)
	}
	for _, s := range scopes {
		if s.kind != inFile {
			t.Scopes = append(t.Scopes, Scope{Node: s.node, Name: s.name})
		}
		for _, c := range s.family() {
			t.Gaps = append(t.Gaps, c.gaps...)
		}
	}
	t.rely(f.mark.assumed)
	t.rely(e.gather(func() { e.addRows(t, f) }))
	in := &inputs{engine: e, scopes: scopes, test: t, taken: map[syntax.Node][]Input{}, gaps: &t.Gaps}
	var supplied []syntax.Node
	if t.RowsUnknown {
		t.rely(e.gather(func() { supplied = in.reserve(f) }))
	} else {
		supplied, in.rows = rowTargets(t.Rows)
		supplied = append(supplied, f.made...)
	}
	// Providers are made in this order, and the first that takes one decides what it is made of.
	hooks := e.unasked(t, f, reaching(scopes), in)
	for _, p := range e.asked(t, f, reaching(scopes), in) {
		hooks.around(p)
	}
	t.Inputs = in.fields()
	for _, s := range scopes {
		for _, d := range s.providers {
			if d.unknownField("through") {
				in.gap(d.decl, "how a provided value reaches the test is not known")
			}
		}
		in.of(s.body, role{}, supplied) // a suite's own parameters have only rows
	}
	filled := in.filled(f, scopes)
	for _, i := range filled {
		supplied = append(supplied, i.Target)
	}
	t.Inputs = append(t.Inputs, filled...)
	for _, p := range f.made {
		t.Inputs = append(t.Inputs, Input{Target: p, Name: parameterName(p), Through: "parameter"})
	}
	t.Inputs = append(t.Inputs, in.callback(f, supplied)...)
	if g, ok := completionGap(f.decl, f.body, f.row, "test"); ok {
		t.Gaps = append(t.Gaps, g)
	}
	in.rowGaps(f)
	t.Before = slices.Concat(hooks.before[:]...)
	t.After = slices.Concat(hooks.after[forTest], hooks.after[forScope])
	for one := f; one != nil; one = one.parent { // a subtest runs only if its parent does
		t.assume(append([]role{one.role}, one.others...)...)
	}
	for _, s := range scopes {
		for _, c := range s.family() {
			t.rely(c.assumed)
			t.assume(c.suite)
			t.assume(c.marks...)
			for _, d := range c.hooks {
				t.assume(d.role)
			}
		}
	}
	return t
}

// rowGaps records unsupplied-parameter gaps on individual rows that omit a
// positional callback parameter supplied by another row in the same table.
func (in *inputs) rowGaps(f *found) {
	if len(in.test.Rows) < 2 {
		return
	}
	// Fast path: homogeneous unkeyed rows with identical width and matching
	// targets cannot omit a parameter supplied by a sibling row.
	first := in.test.Rows[0].Cells
	mixed := slices.ContainsFunc(first, func(c Cell) bool { return c.Key != nil })
	for i := 1; i < len(in.test.Rows) && !mixed; i++ {
		cells := in.test.Rows[i].Cells
		if len(cells) != len(first) {
			mixed = true
			break
		}
		for j, c := range cells {
			if c.Key != nil || c.Target != first[j].Target {
				mixed = true
				break
			}
		}
	}
	if !mixed {
		return
	}
	union, _ := rowTargets(in.test.Rows)
	if len(union) == 0 {
		return
	}
	covered := make([]syntax.Node, 0, len(f.made)+len(in.test.Inputs))
	for _, p := range f.body.parameters() {
		if !slices.Contains(union, p) {
			covered = append(covered, p)
		}
	}
	covered = append(covered, f.made...)
	for _, item := range in.test.Inputs {
		if item.Target.Valid() {
			covered = append(covered, item.Target)
		}
	}
	for i := range in.test.Rows {
		row := &in.test.Rows[i]
		present, _ := rowTargets(in.test.Rows[i : i+1])
		if len(present) == len(union) {
			continue
		}
		perRow := *in
		perRow.gaps = &row.Gaps
		perRow.of(f.body, role{}, append(slices.Clip(covered), present...))
	}
}

// result says how what the body returns is judged, by the registration or by a
// mark on it.
func (f *found) result() Result {
	var out Result
	for _, r := range append([]role{f.role}, f.others...) {
		if r.unknownField("result") {
			return ResultUnknown
		}
		if r.row == nil || r.row.Result == "" {
			continue
		}
		if out != "" && out != Result(r.row.Result) {
			return ResultUnknown
		}
		out = Result(r.row.Result)
	}
	switch { // by a mark on what is around it
	case out == "" && f.mark.settles:
		return ResultSettles
	case out == "" && f.mark.maySettle:
		return ResultUnknown
	}
	return out
}

// within finds the class that an argument puts around the test.
func (e *engine) within(f *found) []*scope {
	n, open := e.first(f.at, f.row.Takes, f.row.Within)
	if open {
		f.gaps = append(f.gaps, Gap{At: f.at, Reason: "the class around the test is not known"})
	}
	if !n.Valid() {
		return nil
	}
	id := e.Identity(n)
	if id.Decl.Valid() && id.Decl.Kind() == syntax.Class {
		return []*scope{e.class(id.Decl, f.scope)}
	}
	f.gaps = append(f.gaps, Gap{At: n, Missing: id, Reason: "the class around the test is outside the tree"})
	return nil
}

// anyFailure is what a mark without a check row expects: some failure. The test
// fails after its body if none comes.
var anyFailure = &frameworks.CheckRow{Effect: "check", Meaning: frameworks.Meaning{Kind: frameworks.Throws}, Use: "must_fail", Failure: "record"}

func (e *engine) expects(roles []role) []checks.Step {
	var out []checks.Step
	for _, r := range roles {
		step := checks.Step{At: r.at, Row: r.check, Unknown: r.vague, Kind: frameworks.Throws, Subject: checks.Subject{Use: "must_fail"}}
		if r.check != nil {
			for _, o := range r.check.Operands {
				operand, open := e.operand(r.at, r.check.Takes, o)
				if open {
					step.Gaps = append(step.Gaps, checks.Gap{At: r.at, Reason: "which " + string(o.Role) + " is expected is not known"})
				} else if operand.Node.Valid() || operand.Value != (frameworks.Constant{}) {
					step.Operands = append(step.Operands, operand)
				}
			}
			out = append(out, step)
			continue
		}
		step.Row = anyFailure
		if r.row.By == "annotation" && r.at.Kind() == syntax.Call {
			annotationArguments(&step, r.row.MessageArgument)
		}
		out = append(out, step)
	}
	return out
}

// A named message constrains what the runner accepts. Boolean options on
// other annotations have already been interpreted by the lifecycle row.
func annotationArguments(step *checks.Step, message string) {
	args := step.At.All(syntax.PartArguments)
	for _, a := range args {
		v := argumentValue(a)
		if v.Kind() == syntax.Literal {
			lit := v.Literal()
			if message == "" && lit.Form == "bool" {
				continue
			}
			if message != "" && len(args) == 1 && a.Label() == message && lit.Complete && lit.Form == "text" && lit.Value != "" {
				step.Operands = []checks.Operand{{Role: frameworks.AsExpected, Node: v}}
				return
			}
		}
		step.Gaps = append(step.Gaps, checks.Gap{At: v, Reason: "what an argument says of the expected failure is not known"})
	}
}

// operand reads the first of the places of an operand that holds something.
func (e *reader) operand(at syntax.Node, takes *frameworks.Takes, o frameworks.Operand) (out checks.Operand, open bool) {
	out = checks.Operand{Role: o.Role, Row: o}
	for _, place := range o.At {
		if place.From == "value" {
			out.Value = place.Value
			return out, false
		}
		nodes, open := e.source(at, takes, place)
		if open || len(nodes) > 0 {
			out.Node = only(nodes)
			return out, open
		}
	}
	return out, false
}

// candidates lists the frameworks that the test can belong to: those that its
// own registration and each suite around it have in common.
func (f *found) candidates() []string {
	out := f.frameworks
	for _, s := range f.scope.chain() {
		if s.kind == inSuite {
			out = shared(out, s.suite.frameworks)
		}
	}
	return out
}

// framework is empty unless one framework is established.
func (f *found) framework() string {
	if all := f.candidates(); len(all) == 1 {
		return all[0]
	}
	return ""
}

func shared(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(s string) bool { return !slices.Contains(b, s) })
}
