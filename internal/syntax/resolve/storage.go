package resolve

import (
	"reflect"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// A scalar answer needs neither a full name and its evidence nor a circle.
// Its cost still applies when another question uses it.
type scalarAnswer struct {
	decl         syntax.Node
	binding      Binding
	reason       string
	steps, depth int
	outcome      Outcome
	from         origin
	flags        identityFlags
}

func (f final) stored() any {
	id := f.id
	s := scalarAnswer{id.Decl, id.Binding, id.Reason, f.steps, f.depth, id.Outcome, id.from, id.flags}
	// Check the whole remainder so new fields and even non-nil empty slices survive.
	rest := f
	rest.id.Decl, rest.id.Binding, rest.id.Reason = syntax.Node{}, Binding{}, ""
	rest.id.Outcome, rest.id.from, rest.id.flags = 0, 0, 0
	rest.steps, rest.depth = 0, 0
	if reflect.ValueOf(&rest).Elem().IsZero() {
		return s
	}
	return f
}

func readFinal(value any) final {
	if f, ok := value.(final); ok {
		return f
	}
	s := value.(scalarAnswer)
	return final{
		id: Identity{
			Decl: s.decl, Binding: s.binding, Reason: s.reason,
			Outcome: s.outcome, from: s.from, flags: s.flags,
		},
		steps: s.steps, depth: s.depth,
	}
}
