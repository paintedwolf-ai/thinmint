package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Constant evaluates an expression that is fixed in the source: a literal, a
// list or record of constants, a negative number, joined text, or a name that
// is given one such value and nothing else.
func (p *Program) Constant(n syntax.Node) (Constant, bool) {
	return p.query().constant(n, map[syntax.Node]bool{})
}

func (q *query) constant(n syntax.Node, busy map[syntax.Node]bool) (Constant, bool) {
	if !n.Valid() || busy[n] {
		return Constant{}, false
	}
	busy[n] = true
	defer delete(busy, n)
	switch n.Kind() {
	case syntax.Literal:
		l := n.Literal()
		return Constant{At: n, Literal: l}, l.Complete
	case syntax.Collection:
		return q.constantItems(n, busy)
	case syntax.Name, syntax.Member:
		return q.constantName(n, busy)
	case syntax.OperatorNode:
		return q.constantOperator(n, busy)
	case syntax.Template:
		if n.One(syntax.PartTag).Valid() {
			break
		}
		return q.joined(n, n.All(syntax.PartParts), busy)
	}
	return Constant{}, false
}

func (q *query) constantItems(n syntax.Node, busy map[syntax.Node]bool) (Constant, bool) {
	out := Constant{At: n, Items: []Constant{}}
	for _, e := range n.All(syntax.PartEntries) {
		if e.Kind() != syntax.Entry || e.Attr(syntax.AttrSpread) != "" {
			return Constant{}, false
		}
		if key := e.One(syntax.PartKey); key.Valid() {
			c, ok := q.constant(key, busy)
			if key.Kind() == syntax.Name && n.Attr(syntax.AttrForm) == "record" {
				c, ok = Constant{At: key, Literal: syntax.LiteralValue{Form: "text", Value: key.Name(), Complete: true}}, true
			}
			if !ok || len(out.Keys) < len(out.Items) {
				return Constant{}, false
			}
			out.Keys = append(out.Keys, c)
		} else if len(out.Keys) > 0 {
			return Constant{}, false
		}
		item, ok := q.constant(e.One(syntax.PartValue), busy)
		if !ok {
			return Constant{}, false
		}
		out.Items = append(out.Items, item)
	}
	return out, true
}

// constantOperator takes a sign in front of a number and joins text.
func (q *query) constantOperator(n syntax.Node, busy map[syntax.Node]bool) (Constant, bool) {
	ops, operands := n.Ops(), n.All(syntax.PartOperands)
	if len(ops) != 1 {
		return Constant{}, false
	}
	switch op := ops[0]; {
	case op == syntax.OpNeg && len(operands) == 1:
		c, ok := q.constant(operands[0], busy)
		if !ok || c.Literal.Form != "number" || c.Literal.Value == "" {
			break
		}
		if c.Literal.Value[0] == '-' {
			c.Literal.Value = c.Literal.Value[1:]
		} else {
			c.Literal.Value = "-" + c.Literal.Value
		}
		c.At = n
		return c, true
	case op == syntax.OpConcat || op == syntax.OpAdd:
		return q.joined(n, operands, busy)
	}
	return Constant{}, false
}

func (q *query) joined(n syntax.Node, parts []syntax.Node, busy map[syntax.Node]bool) (Constant, bool) {
	out := Constant{At: n, Literal: syntax.LiteralValue{Form: "text", Complete: true}}
	for _, p := range parts {
		c, ok := q.constant(p, busy)
		if !ok || c.Literal.Form != "text" {
			return Constant{}, false
		}
		out.Literal.Value += c.Literal.Value
	}
	return out, true
}

// constantName follows a name that is given a value once. A list can still
// change through a call that receives it.
func (q *query) constantName(n syntax.Node, busy map[syntax.Node]bool) (Constant, bool) {
	id := q.identity(n)
	if id.Outcome != Definite {
		return Constant{}, false
	}
	b := id.Binding
	if id.Decl.Tree() != n.Tree() || b.Scope.Kind() != syntax.Class { // a name that was imported stands for the one it names
		if d := q.fileOf(id.Decl).said[id.Decl]; d != nil && d.home.Valid() {
			b = d.binding(q.fileOf(id.Decl).rules)
		}
	}
	ds := q.declarations(b)
	if len(ds) != 1 || !ds[0].fixed(q.fileOf(ds[0].node)) {
		return Constant{}, false
	}
	c, ok := q.constant(ds[0].value, busy)
	if !ok || ds[0].kind != constant && q.addressed(b, ds[0]) {
		return Constant{}, false
	}
	if c.Items == nil {
		return c, true
	}
	shared, ok := q.receives(b, ds[0])
	c.Shared = append(slices.Clone(c.Shared), shared...)
	return c, ok
}

// fixed reports whether one declaration is all that ever gives a name its value.
func (d *decl) fixed(f *file) bool {
	switch d.kind {
	case constant:
		return true
	case variable:
		return len(d.keys) == 0
	case field:
		return d.node.Has(syntax.IsConst) || f.rules.ScopeAssignment == language.Declares
	}
	return false
}

// addressed reports whether a pointer to a variable is taken, through which
// anything could give it another value.
func (q *query) addressed(b Binding, d *decl) bool {
	return slices.ContainsFunc(q.words()[b.Name], func(n syntax.Node) bool {
		at := n
		for up := at.Parent(); up.Valid() && (up.Kind() == syntax.Member || up.Kind() == syntax.Index); up = up.Parent() {
			at = up
		}
		up := at.Parent()
		if !up.Valid() || up.Kind() != syntax.OperatorNode || !slices.Contains(up.Ops(), syntax.OpAddress) {
			return false
		}
		id := q.identity(n)
		return id.Binding == b || id.Decl == d.node || id.Outcome == Unknown
	})
}

// receives lists the calls that get a list through its name. It is false if a
// part of it is assigned, or if another name comes to stand for it.
func (q *query) receives(b Binding, d *decl) (calls []syntax.Node, ok bool) {
	for _, n := range q.words()[b.Name] {
		if n == d.said {
			continue
		}
		if up := n.Parent(); up.Kind() == syntax.Member && up.One(syntax.PartName) == n {
			n = up
		}
		if id := q.identity(n); id.Binding != b && id.Decl != d.node {
			continue
		}
		up := n.Parent()
		switch up.Kind() {
		case syntax.Argument:
			calls = append(calls, up.Parent())
		case syntax.Member:
			if call := up.Parent(); call.Kind() == syntax.Call && call.One(syntax.PartCallee) == up {
				calls = append(calls, call)
			} else if stored(up) {
				return nil, false
			}
		case syntax.Index:
			for up.Parent().Kind() == syntax.Index || up.Parent().Kind() == syntax.Member {
				up = up.Parent()
			}
			if stored(up) {
				return nil, false
			}
		case syntax.Loop, syntax.OperatorNode, syntax.Import, syntax.Block, syntax.Branch, syntax.Arm, syntax.Template:
		case syntax.Entry:
			if up.Parent().Kind() != syntax.Import {
				return nil, false
			}
		default:
			return nil, false
		}
	}
	return calls, true
}

// stored reports whether an expression is given a new value.
func stored(n syntax.Node) bool {
	up := n.Parent()
	return up.Kind() == syntax.Binding && slices.Contains(up.All(syntax.PartTargets), n)
}
