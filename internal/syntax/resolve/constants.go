package resolve

import (
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Constant evaluates an expression that is fixed in the source: a literal, a
// list or record of constants, a negative number, joined text, or a name that
// is given one such value and nothing else.
func (p *Program) Constant(n syntax.Node) (Constant, bool) {
	return evaluation{query: p.query()}.whole(n)
}

// Entries is Constant for a list or record whose items need not be constants,
// as in [Shop, make(3)]. An item that is none has only At, the expression that
// gave it its value where the list was made. That the list still has these items
// is as sure as for a constant one, and says nothing about a change inside them.
func (p *Program) Entries(n syntax.Node) (Constant, bool) {
	c, ok := evaluation{query: p.query(), open: true}.whole(n)
	return c, ok && c.Items != nil
}

// evaluation follows expressions to their values.
type evaluation struct {
	*query
	open bool // an item of a list can be any expression
}

func (q evaluation) whole(n syntax.Node) (Constant, bool) {
	c, ok := q.constant(n, map[syntax.Node]bool{})
	if ok {
		c.Assumed = q.relied.Items()
	}
	return c, ok
}

// item is one value of a list or record.
func (q evaluation) item(n syntax.Node, busy map[syntax.Node]bool) (Constant, bool) {
	before := q.relied.Len()
	c, ok := q.constant(n, busy)
	if !ok && q.open && n.Valid() {
		q.relied.Truncate(before) // the expression itself relies on nothing
		return Constant{At: n}, true
	}
	return c, ok
}

func (q evaluation) constant(n syntax.Node, busy map[syntax.Node]bool) (Constant, bool) {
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

func (q evaluation) constantItems(n syntax.Node, busy map[syntax.Node]bool) (Constant, bool) {
	out := Constant{At: n, Items: []Constant{}}
	for _, e := range n.All(syntax.PartEntries) {
		if e.Kind() != syntax.Entry || e.Attr(syntax.AttrSpread) != "" {
			return Constant{}, false
		}
		if key := e.One(syntax.PartKey); key.Valid() {
			c, ok := evaluation{query: q.query}.constant(key, busy)
			if key.Kind() == syntax.Name && (n.Attr(syntax.AttrForm) == "record" || q.recordType(n).Valid()) {
				c, ok = Constant{At: key, Literal: syntax.LiteralValue{Form: "text", Value: key.Name(), Complete: true}}, true
			}
			if !ok || len(out.Keys) < len(out.Items) {
				return Constant{}, false
			}
			at, sure := slot(out.Keys, c)
			if !sure {
				return Constant{}, false
			}
			if at < len(out.Keys) { // the last value of a key counts
				item, ok := q.item(e.One(syntax.PartValue), busy)
				if !ok {
					return Constant{}, false
				}
				out.Items[at] = item
				continue
			}
			out.Keys = append(out.Keys, c)
		} else if len(out.Keys) > 0 {
			return Constant{}, false
		}
		item, ok := q.item(e.One(syntax.PartValue), busy)
		if !ok {
			return Constant{}, false
		}
		out.Items = append(out.Items, item)
	}
	return out, true
}

// slot is where a key stands among others, or their number if it is new. It is
// not sure if two keys are written differently and may be equal, as 1 and true.
func slot(keys []Constant, key Constant) (at int, sure bool) {
	number := func(l syntax.LiteralValue) bool { return l.Form == "number" || l.Form == "bool" }
	for i, k := range keys {
		switch a, b := k.Literal, key.Literal; {
		case k.Items != nil || key.Items != nil:
			if k.Items != nil && key.Items != nil {
				return 0, false
			}
		case a.Form == b.Form && a.Number == b.Number && a.Value == b.Value:
			return i, true
		case number(a) && number(b) && (a.Form != b.Form || a.Number != b.Number):
			return 0, false
		}
	}
	return len(keys), true
}

// constantOperator takes a sign in front of a number, joins text and calculates
// with whole numbers.
func (q evaluation) constantOperator(n syntax.Node, busy map[syntax.Node]bool) (Constant, bool) {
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
	case op == syntax.OpSub || op == syntax.OpMul:
		return q.calculated(n, op, operands, busy)
	case op == syntax.OpConcat || op == syntax.OpAdd:
		if c, ok := q.calculated(n, op, operands, busy); ok {
			return c, true
		}
		return q.joined(n, operands, busy)
	}
	return Constant{}, false
}

// calculated adds, subtracts or multiplies whole numbers. A result that does not
// fit into 32 bits has no value here, and neither has one of a variable with a
// stated type: it may be a small or unsigned one, in which the result wraps around.
func (q evaluation) calculated(n syntax.Node, op syntax.Operator, operands []syntax.Node, busy map[syntax.Node]bool) (Constant, bool) {
	if len(operands) != 2 {
		return Constant{}, false
	}
	out := Constant{At: n, Literal: syntax.LiteralValue{Form: "number", Number: "integer", Complete: true}}
	var of [2]int64
	for i, operand := range operands {
		c, ok := q.constant(operand, busy)
		if !ok || c.sized || c.Literal.Type != "" || c.Literal.Form != "number" || c.Literal.Number != "integer" {
			return Constant{}, false
		}
		whole, err := strconv.ParseInt(c.Literal.Value, 10, 32)
		if err != nil {
			return Constant{}, false
		}
		of[i], out.typed = whole, out.typed || c.typed
	}
	result := of[0] * of[1]
	switch op {
	case syntax.OpAdd:
		result = of[0] + of[1]
	case syntax.OpSub:
		result = of[0] - of[1]
	}
	if result != int64(int32(result)) {
		return Constant{}, false
	}
	out.Literal.Value = strconv.FormatInt(result, 10)
	return out, true
}

func (q evaluation) joined(n syntax.Node, parts []syntax.Node, busy map[syntax.Node]bool) (Constant, bool) {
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
func (q evaluation) constantName(n syntax.Node, busy map[syntax.Node]bool) (Constant, bool) {
	id := q.identity(n)
	if id.Outcome != Definite || len(id.Writes) > 0 {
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
	assumed, ok := q.asWritten(b, ds[0])
	if !ok {
		return Constant{}, false
	}
	q.relied.Add(assumed...)
	c, ok := q.constant(ds[0].value, busy)
	if !ok || ds[0].kind != constant && q.addressed(ds[0]) {
		return Constant{}, false
	}
	c.typed = c.typed || ds[0].typ.Valid()
	c.sized = c.sized || c.typed && ds[0].kind != constant
	if !ds[0].keeps() {
		if others, known := q.replacements(n, b); len(others) > 0 || !known {
			return Constant{}, false
		}
		set, assumed := q.setByName(b, c.Items != nil)
		if len(set) > 0 {
			return Constant{}, false
		}
		q.relied.Add(assumed...)
	}
	if c.Items == nil && (ds[0].kind == constant || !q.copies(n, language.Record)) {
		return c, true // no method can change it
	}
	return q.receives(n, b, ds[0], c)
}

// keeps reports whether the language stops every later assignment, and no
// object has a value of its own.
func (d *decl) keeps() bool {
	return d.kind == constant || d.node.Has(syntax.IsConst) && d.node.Has(syntax.IsStatic)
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
