package resolve

import (
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Constant evaluates an expression that is fixed in the source: a literal, a
// list or record of constants, a negative number, joined text, or a name that
// is given one such value and nothing else.
func (p *Program) Constant(n syntax.Node) (Constant, bool) {
	return evaluation{p.query()}.evaluate(n, false)
}

// Entries asks for a stable list without requiring the result of every
// expression in it. An opaque cell has only At, never a constant value.
func (p *Program) Entries(n syntax.Node) (Constant, bool) {
	return evaluation{p.query()}.evaluate(n, true)
}

func (q evaluation) evaluate(n syntax.Node, entries bool) (Constant, bool) {
	c, ok := q.read(n, map[syntax.Node]bool{}, entries)
	if ok {
		c.Assumed = q.relied.Items()
	}
	return c, ok
}

// evaluation follows expressions to their values.
type evaluation struct{ *query }

func (q evaluation) constant(n syntax.Node, busy map[syntax.Node]bool) (Constant, bool) {
	return q.read(n, busy, false)
}

func (q evaluation) read(n syntax.Node, busy map[syntax.Node]bool, entries bool) (Constant, bool) {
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
		return q.constantItems(n, busy, entries)
	case syntax.Name, syntax.Member:
		return q.constantName(n, busy, entries)
	case syntax.OperatorNode:
		return q.constantOperator(n, busy)
	case syntax.Template:
		if n.One(syntax.PartTag).Valid() {
			break
		}
		return q.joined(n, "", n.All(syntax.PartParts), busy)
	}
	return Constant{}, false
}

func (q evaluation) constantItems(n syntax.Node, busy map[syntax.Node]bool, opaque bool) (Constant, bool) {
	out := Constant{At: n, Items: []Constant{}}
	written := n.All(syntax.PartEntries)
	entries, sequence, complete := IterationEntries(n, written, q.identity, func(k syntax.Node) (Constant, bool) {
		return q.constant(k, busy)
	})
	if entries == nil && len(written) != 0 {
		return Constant{}, false // retrying a nested key doubles the work at each level
	}
	entryValue := func(e syntax.Node) (Constant, bool) {
		v := e.One(syntax.PartValue)
		if opaque && v.Valid() {
			switch v.Kind() {
			case syntax.Call, syntax.Function, syntax.Lambda:
				return Constant{At: v, opaque: true}, true
			case syntax.Collection:
				return q.read(v, busy, true)
			case syntax.OperatorNode:
				if ops := v.Ops(); len(ops) == 1 && ops[0] == syntax.OpAddress {
					return Constant{At: v, opaque: true}, true
				}
			}
		}
		return q.constant(v, busy)
	}
	for _, e := range entries {
		if e.Kind() != syntax.Entry || e.Attr(syntax.AttrSpread) != "" {
			return Constant{}, false
		}
		if key := e.One(syntax.PartKey); key.Valid() && !(sequence && complete) {
			var c Constant
			ok := true
			field, known := FieldKey(e, q.identity)
			if !known {
				return Constant{}, false
			}
			if field {
				c = Constant{At: key, Literal: syntax.LiteralValue{Form: "text", Value: key.Name(), Complete: true}}
			} else {
				c, ok = q.constant(key, busy)
			}
			if !ok || len(out.Keys) < len(out.Items) {
				return Constant{}, false
			}
			if n.Tree().Surface().Rules.MemberKeys == language.Yes {
				c.Literal = c.Literal.AsKey(language.Yes)
				if !c.Literal.Complete {
					return Constant{}, false
				}
			}
			at, sure := slot(out.Keys, c)
			if !sure {
				return Constant{}, false
			}
			if at < len(out.Keys) { // the last value of a key counts
				item, ok := entryValue(e)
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
		item, ok := entryValue(e)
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
	sameZero := func(a, b syntax.LiteralValue) bool {
		if a.Form != "number" || b.Form != "number" || a.Number != b.Number {
			return false
		}
		av, bv := strings.TrimPrefix(a.Value, "-"), strings.TrimPrefix(b.Value, "-")
		return (av == "0" || av == "0.0") && (bv == "0" || bv == "0.0")
	}
	for i, k := range keys {
		switch a, b := k.Literal, key.Literal; {
		case k.Items != nil || key.Items != nil:
			if k.Items != nil && key.Items != nil {
				return 0, false
			}
		case a.Form == b.Form && a.Number == b.Number && (a.Value == b.Value || sameZero(a, b)):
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
	case op == syntax.OpAdd && len(operands) != 2:
		return q.joined(n, "", operands, busy)
	case op == syntax.OpAdd || op == syntax.OpSub || op == syntax.OpMul:
		return q.calculated(n, op, operands, busy)
	}
	return Constant{}, false
}

// calculated selects text addition from the first operand. Retrying the left
// subtree as text after failed arithmetic doubles the work at every level.
//
// Whole numbers must fit in 32 bits. A variable with a stated type may
// wrap earlier or be unsigned.
func (q evaluation) calculated(n syntax.Node, op syntax.Operator, operands []syntax.Node, busy map[syntax.Node]bool) (Constant, bool) {
	if len(operands) != 2 {
		return Constant{}, false
	}
	out := Constant{At: n, Literal: syntax.LiteralValue{Form: "number", Number: "integer", Complete: true}}
	var of [2]int64
	for i, operand := range operands {
		c, ok := q.constant(operand, busy)
		if !ok {
			return Constant{}, false
		}
		if i == 0 && op == syntax.OpAdd && c.Literal.Form == "text" {
			return q.joined(n, c.Literal.Value, operands[1:], busy)
		}
		if c.sized || c.Literal.Type != "" || c.Literal.Form != "number" || c.Literal.Number != "integer" {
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

func (q evaluation) joined(n syntax.Node, prefix string, parts []syntax.Node, busy map[syntax.Node]bool) (Constant, bool) {
	out := Constant{At: n, Literal: syntax.LiteralValue{Form: "text", Value: prefix, Complete: true}}
	for _, p := range parts {
		c, ok := q.constant(p, busy)
		if !ok || c.Literal.Form != "text" {
			return Constant{}, false
		}
		out.Literal.Value += c.Literal.Value
	}
	return out, true
}

// An imported name has a local binding but its initializer belongs to
// the exported declaration.
func (q evaluation) declaredBinding(id Identity) Binding {
	f := q.fileOf(id.Decl)
	if d := f.saidAt(id.Decl); d != nil && d.home.Valid() {
		return d.binding(f.rules)
	}
	return id.Binding
}

// constantName follows a name that is given a value once. A list can still
// change through a call that receives it.
func (q evaluation) constantName(n syntax.Node, busy map[syntax.Node]bool, entries bool) (Constant, bool) {
	id := q.identity(n)
	if id.Outcome == External && id.flags&flagAmbientNull != 0 && len(id.Members) == 1 && len(id.Writes) == 0 && len(id.Assumed) == 0 {
		return Constant{At: n, Literal: syntax.LiteralValue{Form: "null", Value: id.Members[0], Complete: true}}, true
	}
	if id.Outcome != Definite || len(id.Writes) > 0 {
		return Constant{}, false
	}
	b := id.Binding
	if id.Decl.Tree() != n.Tree() || b.Scope.Kind() != syntax.Class {
		b = q.declaredBinding(id)
	}
	ds := q.declarations(b)
	if len(ds) != 1 || !ds[0].fixed(q.fileOf(ds[0].node())) {
		return Constant{}, false
	}
	assumed, ok := q.asWritten(b, ds[0])
	if !ok {
		return Constant{}, false
	}
	q.relied.Add(assumed...)
	value := ds[0].value()
	c, ok := q.read(value, busy, entries && value.Valid() && value.Kind() == syntax.Collection)
	if !ok || ds[0].kind != constant && q.addressed(ds[0]) {
		return Constant{}, false
	}
	c.typed = c.typed || ds[0].typ().Valid()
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
	return d.kind == constant || d.node().Has(syntax.IsConst) && d.node().Has(syntax.IsStatic)
}

// fixed reports whether one declaration is all that ever gives a name its value.
func (d *decl) fixed(f *file) bool {
	switch d.kind {
	case constant:
		return true
	case variable:
		return (d.via == nil || len(d.via.keys) == 0) && !d.from.Has(syntax.IsSharedVar)
	case field:
		return d.node().Has(syntax.IsConst) || f.rules.ScopeAssignment == language.Declares
	}
	return false
}
