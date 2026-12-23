package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// settle leaves out the values that only say what a place could hold and that
// nothing asked for. A call can change many places, most of which the test never
// looks at again.
func (w *walker) settle() {
	stands := func(v *graph.Value) bool { return v.Kind == joinKind || w.about[v].stands }
	var from []*graph.Value
	for _, t := range w.members {
		from = append(from, t.Parameters...)
		for _, v := range t.Values {
			if !stands(v) {
				from = append(append(append(from, v.Args...), v.Deps...), v.IterSources...)
				from = append(from, v.Receiver, v.SizeOf)
			}
		}
		for _, c := range t.Checks {
			from = append(append(append(from, c.Operands...), c.Controls...), c.Caught, c.Message)
		}
		for _, op := range t.Operations {
			from = append(append(append(from, op.Arguments...), op.Results...), op.Returned)
			for _, e := range op.Effects {
				from = append(from, e.Subject)
			}
		}
		for _, u := range t.Unknowns {
			from = append(from, u.Reach...)
		}
		for _, l := range t.Loops {
			from = append(from, l.Guard, l.Element)
		}
		for _, p := range t.Paths {
			from = append(from, p.Guard)
		}
	}
	used := map[*graph.Value]bool{}
	for _, v := range sources(from...) {
		used[v] = true
	}
	for _, t := range w.members {
		t.Values = slices.DeleteFunc(t.Values, func(v *graph.Value) bool { return stands(v) && !used[v] })
	}
}
