package lower

import (
	"cmp"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// relying passes every question on and keeps the assumptions of the answers, so
// that no caller has to.
type relying struct {
	meanings
	*resolve.Assumptions
}

// kept notes what an identity relies on.
func (r relying) kept(id resolve.Identity) resolve.Identity {
	r.Add(id.Assumed...)
	return id
}

func (r relying) Identity(n syntax.Node) resolve.Identity { return r.kept(r.meanings.Identity(n)) }

func (r relying) BoundReceiver(b resolve.Binding) (syntax.Node, []resolve.Assumption) {
	n, assumed := r.meanings.BoundReceiver(b)
	r.Add(assumed...)
	return n, assumed
}

func (r relying) Functions(n syntax.Node) ([]syntax.Node, bool, []resolve.Assumption) {
	fns, complete, assumed := r.meanings.Functions(n)
	r.Add(assumed...)
	return fns, complete, assumed
}

func (r relying) Lineage(class syntax.Node) ([]syntax.Node, []resolve.Base, []resolve.Assumption) {
	classes, outside, assumed := r.meanings.Lineage(class)
	r.Add(assumed...)
	return classes, outside, assumed
}

func (r relying) Constant(n syntax.Node) (resolve.Constant, bool) {
	c, ok := r.meanings.Constant(n)
	r.Add(c.Assumed...)
	return c, ok
}

func (r relying) Kept(field syntax.Node) ([]syntax.Node, bool, []resolve.Assumption) {
	calls, kept, assumed := r.meanings.Kept(field)
	r.Add(assumed...)
	return calls, kept, assumed
}

func (r relying) Touches(n syntax.Node) resolve.Touch {
	t := r.meanings.Touches(n)
	r.Add(t.Assumed...)
	return t
}

func (r relying) Path(at syntax.Node, text string) resolve.Identity {
	return r.kept(r.meanings.Path(at, text))
}

func (r relying) Member(of resolve.Identity, member syntax.Node) resolve.Identity {
	return r.kept(r.meanings.Member(of, member))
}

func (r relying) Named(of resolve.Identity, name string) resolve.Identity {
	return r.kept(r.meanings.Named(of, name))
}

func (r relying) Read(runners []string, known checks.Known, call syntax.Node) (checks.Expression, bool) {
	e, ok := r.meanings.Read(runners, known, call)
	r.steps(e)
	return e, ok
}

func (r relying) Matcher(runners []string, known checks.Known, value syntax.Node) (checks.Expression, bool) {
	e, ok := r.meanings.Matcher(runners, known, value)
	r.steps(e)
	return e, ok
}

func (r relying) Row(n syntax.Node) *frameworks.CheckRow {
	r.kept(r.meanings.Identity(n))
	return r.meanings.Row(n)
}

func (r relying) steps(e checks.Expression) {
	for _, s := range e.Steps {
		r.Add(s.Assumed...)
	}
}

// assumed writes the assumptions into the facts of the test.
func (w *state) assumed(from ...resolve.Assumption) {
	w.relies.Add(from...)
	for _, a := range w.relies.Items() {
		out := graph.Assumption{Reason: string(a.Reason), Name: a.Name}
		if a.At.Valid() {
			out.Span = w.span(a.At)
		}
		w.test.Assumed = append(w.test.Assumed, out)
	}
	slices.SortFunc(w.test.Assumed, func(a, b graph.Assumption) int {
		return cmp.Or(cmp.Compare(a.Span.Path, b.Span.Path), cmp.Compare(a.Span.Start, b.Span.Start), cmp.Compare(a.Reason, b.Reason), cmp.Compare(a.Name, b.Name))
	})
}
