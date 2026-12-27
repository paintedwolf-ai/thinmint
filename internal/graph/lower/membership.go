package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// looksUp says that a function of one parameter gives back whether a collection
// of the project holds it.
func (c call) looksUp(fn syntax.Node) *graph.Membership {
	params := fn.All(syntax.PartParameters)
	body := fn.One(syntax.PartBody)
	if len(params) != 1 || len(c.arguments) != 1 || !body.Valid() {
		return nil
	}
	items := []syntax.Node{body}
	if body.Kind() == syntax.Block {
		items = body.All(syntax.PartItems)
	}
	if len(items) == 0 {
		return nil
	}
	last := items[len(items)-1]
	if last.Kind() == syntax.Exit && last.Attr(syntax.AttrForm) == byReturn {
		last = last.One(syntax.PartValue)
	} else if !returnsTail(fn) {
		return nil
	}
	if !last.Valid() {
		return nil
	}
	var item, of syntax.Node
	switch len(items) {
	case 1:
		item, of = c.contained(last)
	case 2:
		last, item, of = c.present(items[0], last)
	}
	if !item.Valid() || !of.Valid() || c.Identity(item).Decl != params[0] {
		return nil
	}
	decl := c.collectionAt(of)
	if decl == nil {
		return nil
	}
	return &graph.Membership{Collection: *decl, Lookup: c.span(last)}
}

// contained reads an expression that asks whether a collection holds an item.
func (c call) contained(n syntax.Node) (item, of syntax.Node) {
	switch n.Kind() {
	case syntax.OperatorNode:
		if operands := n.All(syntax.PartOperands); len(operands) == 2 && slices.Equal(n.Ops(), []syntax.Operator{syntax.OpIn}) {
			return operands[0], operands[1]
		}
	case syntax.Call:
		e, ok := c.Read(c.runners, nil, n)
		if !ok || len(e.Steps) != 1 || len(e.Gaps) > 0 {
			break
		}
		if s := e.Steps[0]; s.Row.ReturnsMembership() && s.Kind == frameworks.Contains && !s.Negated && len(s.Unknown)+len(s.Gaps) == 0 && len(s.Operands) == 1 {
			return s.Operands[0].Node, s.Subject.Node
		}
	}
	return item, of
}

// present reads an element and whether it is there, of which only the second is
// given back, as in _, ok := m[k]; return ok.
func (c call) present(first, given syntax.Node) (at, item, of syntax.Node) {
	targets, values := first.All(syntax.PartTargets), first.All(syntax.PartValues)
	if first.Kind() != syntax.Binding || !c.succeeds(values, targets) || values[0].Kind() != syntax.Index || given.Kind() != syntax.Name || targets[1].Kind() != syntax.Name {
		return at, item, of
	}
	b := c.Identity(given).Binding
	keys := values[0].All(syntax.PartKeys)
	if len(keys) != 1 || b == (resolve.Binding{}) || c.Identity(targets[1]).Binding != b {
		return at, item, of
	}
	return values[0], keys[0], values[0].One(syntax.PartObject)
}

// collectionAt gives the place that declares a collection outside every function.
func (w *walker) collectionAt(n syntax.Node) *graph.Span {
	if n.Kind() != syntax.Name && n.Kind() != syntax.Member {
		return nil
	}
	id := w.Identity(n)
	if id.Outcome != resolve.Definite || id.Decl.Kind() == syntax.Function || id.Decl.Kind() == syntax.Class || functionAround(id.Decl).Valid() {
		return nil
	}
	at := w.span(id.Decl)
	return &at
}
