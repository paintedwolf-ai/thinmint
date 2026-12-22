package lifecycle

import (
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

func joined(names []string) string { return strings.Join(names, " ") }

// assemble gives a found test everything that its scopes hold for it.
func (e *engine) assemble(f *found) *Test {
	scopes := append(f.scope.chain(), e.within(f)...)
	t := &Test{
		Name:        joined(e.names(f.role, f.decl)),
		Framework:   f.origin.Framework,
		Declaration: f.decl,
		Body:        f.body.body(),
		Runs:        e.narrowed(f.mark).verdict(),
		Expects:     expects(f.mark.expects),
		Result:      Result(f.row.Result),
		Gaps:        f.gaps,
	}
	if t.Name == "" {
		t.Name = f.origin.Name // a registration that gives no title
	}
	if f.mark.lenient != nil {
		v := f.mark.lenient.verdict()
		t.Lenient = &v
	}
	for _, s := range scopes {
		if s.kind != inFile {
			t.Scopes = append(t.Scopes, Scope{Node: s.node, Name: s.name})
		}
		for _, c := range s.family() {
			t.Gaps = append(t.Gaps, c.gaps...)
		}
	}
	e.addRows(t, f)
	in := &inputs{engine: e, scopes: scopes, gaps: &t.Gaps}
	t.Inputs = append(in.fields(), in.lazy()...)
	t.Inputs = append(t.Inputs, in.of(f.body, f.role, f.decl, rowTargets(t.Rows))...)
	e.addHooks(t, f, scopes, in)
	return t
}

// within finds the class that an argument puts around the test.
func (e *engine) within(f *found) []*scope {
	n := firstSource(f.at, f.row.Within)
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

func expects(roles []role) []checks.Step {
	var out []checks.Step
	for _, r := range roles {
		step := checks.Step{At: r.at, Row: r.check, Kind: frameworks.Throws, Subject: checks.Subject{Use: "must_fail"}}
		if r.check != nil {
			for _, o := range r.check.Operands {
				if n := firstSource(r.at, o.At); n.Valid() {
					step.Operands = append(step.Operands, checks.Operand{Role: o.Role, Node: n})
				}
			}
		}
		out = append(out, step)
	}
	return out
}
