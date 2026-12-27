package resolve

import (
	"reflect"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// A compact answer can name one route without extra evidence or a circle.
// Its cost still applies when another question uses it.
type compactAnswer struct {
	decl         syntax.Node
	binding      Binding
	reason       string
	module       string
	members      []string
	style        style
	steps, depth int
	outcome      Outcome
	from         origin
	flags        identityFlags
}

func (f final) stored() any {
	id := f.id
	s := compactAnswer{
		decl: id.Decl, binding: id.Binding, reason: id.Reason,
		module: id.Module, members: id.Members, style: id.style,
		steps: f.steps, depth: f.depth, outcome: id.Outcome, from: id.from, flags: id.flags,
	}
	// Check the whole remainder so new fields and even non-nil empty slices survive.
	rest := f
	rest.id.Decl, rest.id.Binding, rest.id.Reason = syntax.Node{}, Binding{}, ""
	rest.id.Module, rest.id.Members, rest.id.style = "", nil, style{}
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
	s := value.(compactAnswer)
	return final{
		id: Identity{
			Decl: s.decl, Binding: s.binding, Reason: s.reason,
			Module: s.module, Members: s.members, style: s.style,
			Outcome: s.outcome, from: s.from, flags: s.flags,
		},
		steps: s.steps, depth: s.depth,
	}
}
