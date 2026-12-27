package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Kinds lists what the value of an expression can be, in the words of the rule
// value.types. It is empty if the type is not established or is not built in.
func (p *Program) Kinds(n syntax.Node) (names []string, assumed []Assumption) {
	k := kinds{p.query(), map[syntax.Node]bool{}}
	out := slices.Clone(k.of(n))
	slices.Sort(out)
	if len(out) == 0 {
		return nil, nil
	}
	return slices.Compact(out), k.relied.Items()
}

type kinds struct {
	*query
	busy map[syntax.Node]bool
}

func (k kinds) of(n syntax.Node) []string {
	if !n.Valid() || k.busy[n] {
		return nil
	}
	k.busy[n] = true
	defer delete(k.busy, n)
	f := k.fileOf(n)
	switch n.Kind() {
	case syntax.Literal:
		return kindsOfLiteral(n.Literal())
	case syntax.Template:
		if !n.One(syntax.PartTag).Valid() {
			return []string{"text"}
		}
	case syntax.Collection:
		if t := n.One(syntax.PartType); t.Valid() {
			return k.ofType(t)
		}
		return form(n.Attr(syntax.AttrForm))
	case syntax.Comprehension:
		if n.Attr(syntax.AttrForm) != "lazy" {
			return form(n.Attr(syntax.AttrForm))
		}
	case syntax.OperatorNode:
		return k.ofOperator(f, n)
	case syntax.Conversion:
		switch n.Attr(syntax.AttrForm) {
		case "cast", "checked":
			return k.ofType(n.One(syntax.PartType))
		case "test":
			return []string{"bool"}
		case "format":
			return []string{"text"}
		}
	case syntax.Call:
		return k.ofCall(f, n)
	case syntax.Name, syntax.Member:
		if t := switched(f, n); t.Valid() {
			return k.ofType(t)
		}
		if id := k.identity(n); !id.names() && id.Binding.Name != "" {
			known := k.declarations(id.Binding)
			for _, w := range id.Writes {
				if !slices.ContainsFunc(known, func(d *decl) bool { return d.said == w }) {
					return nil
				}
			}
			return k.ofBinding(n, id.Binding)
		}
	}
	return nil
}

func form(name string) []string {
	switch name {
	case "list", "map", "set", "tuple":
		return []string{name}
	case "array":
		return []string{"list"}
	case "record":
		return []string{"object"}
	}
	return nil
}

func kindsOfLiteral(l syntax.LiteralValue) []string {
	switch l.Form {
	case "text", "bytes", "bool", "null":
		return []string{l.Form}
	case "number":
	default:
		return nil
	}
	if !l.Complete {
		return nil
	}
	switch l.Number {
	case "integer", "character":
		return []string{"integer"}
	case "real":
		return []string{"float"}
	case "imaginary":
		return nil
	}
	return []string{"number"}
}

// ofBinding joins the kinds of every value that a variable is given.
func (k kinds) ofBinding(n syntax.Node, b Binding) []string {
	var out []string
	ds := k.declarations(b)
	if slices.ContainsFunc(ds, func(d *decl) bool { return !d.typ.Valid() && !d.keeps() }) {
		others, known := k.replacements(n, b)
		set, assumed := k.setByName(b, false)
		if !known || len(set) > 0 {
			return nil
		}
		k.relied.Add(assumed...)
		ds = append(slices.Clone(ds), others...)
	}
	for _, d := range ds {
		var one []string
		assumed, ok := k.asWritten(b, d)
		if !ok {
			return nil
		}
		k.relied.Add(assumed...)
		switch {
		case d.typ.Valid():
			one = k.ofType(d.typ)
			if rest := d.from.One(syntax.PartDefault); len(one) > 0 && d.kind == parameter && rest.Valid() {
				one = append(slices.Clone(one), k.of(rest)...)
			}
		case d.value.Valid():
			one = k.of(d.value)
		case d.nth > 0 && d.whole.Valid() && d.whole.Kind() == syntax.Call:
			if id := k.identity(d.whole); id.runs() {
				one = k.ofType(resultOf(id.Decl, d.nth))
			}
		}
		if len(one) == 0 {
			return nil
		}
		out = append(out, one...)
	}
	return out
}

// runs reports whether an identity is a function, and nothing that marks it can
// have put another in its place.
func (id Identity) runs() bool {
	return id.Outcome == Definite && id.Decl.Kind() == syntax.Function &&
		!id.assumes(AnnotationKeeps)
}

func (k kinds) ofCall(f *file, n syntax.Node) []string {
	callee := n.One(syntax.PartCallee)
	if !callee.Valid() {
		return nil
	}
	id := k.identity(callee)
	switch {
	case id.Outcome == External:
		// A call of a built-in type makes a value of it, also where a class is not
		// made by a call, as with int64(x) in Go.
		return f.rules.ValueTypes[id.FullName()]
	case id.runs():
		if !id.Decl.Has(syntax.IsAsync) || f.rules.CallAsync == language.Inline {
			return k.ofType(resultOf(id.Decl, 0))
		}
	}
	return nil
}

// ofType gives the kinds of the values that a type allows.
func (k kinds) ofType(t syntax.Node) []string {
	if !t.Valid() || k.busy[t] {
		return nil
	}
	k.busy[t] = true
	defer delete(k.busy, t)
	var out []string
	name := t
	if t.Kind() == syntax.Type {
		switch t.Attr(syntax.AttrForm) {
		case "union":
			for _, a := range t.All(syntax.PartArguments) {
				one := k.ofType(a)
				if len(one) == 0 {
					return nil
				}
				out = append(out, one...)
			}
		case "", "named":
			name = t.One(syntax.PartName)
			out = k.ofNamed(name)
		default:
			out = form(t.Attr(syntax.AttrForm))
		}
		if len(out) > 0 && t.Has(syntax.IsNullable) {
			out = append(slices.Clone(out), "null")
		}
		return out
	}
	if t.Kind() == syntax.Literal {
		return kindsOfLiteral(t.Literal())
	}
	return k.ofNamed(name)
}

func (k kinds) ofNamed(name syntax.Node) []string {
	if !name.Valid() || name.Kind() != syntax.Name && name.Kind() != syntax.Member {
		return nil
	}
	id := k.identity(name)
	if id.Outcome == Definite && id.Decl.Kind() == syntax.Class {
		return k.ofType(id.Decl.One(syntax.PartUnderlying))
	}
	return id.DirectKinds(name)
}

// DirectKinds returns the built-in kinds named directly, without following a
// declaration that could further constrain its underlying type.
func (id Identity) DirectKinds(name syntax.Node) []string {
	types := name.Tree().Surface().Rules.ValueTypes
	if id.Outcome == External {
		return types[id.FullName()]
	}
	// A type word that the language reserves is declared nowhere.
	if id.Outcome == Unknown && name.Kind() == syntax.Name && id.Reason == undeclared {
		return types[name.Name()]
	}
	return nil
}

// ofOperator gives the kinds of a result where only built-in values take part.
func (k kinds) ofOperator(f *file, n syntax.Node) []string {
	ops, operands := n.Ops(), n.All(syntax.PartOperands)
	var each [][]string
	known := true
	for _, o := range operands {
		one := k.of(o)
		known = known && len(one) > 0
		each = append(each, one)
	}
	if len(ops) == 0 || len(operands) == 0 {
		return nil
	}
	compares := []syntax.Operator{
		syntax.OpEq, syntax.OpNe, syntax.OpSame, syntax.OpNotSame, syntax.OpLooseEq, syntax.OpLooseNe, syntax.OpLt, syntax.OpLe,
		syntax.OpGt, syntax.OpGe, syntax.OpIn, syntax.OpNotIn, syntax.OpHasKey, syntax.OpNot,
	}
	if all(ops, func(op syntax.Operator) bool { return slices.Contains(compares, op) }) {
		if known || !slices.ContainsFunc(ops, func(op syntax.Operator) bool { return slices.Contains(f.rules.OperatorUser, string(op)) }) {
			return []string{"bool"}
		}
		return nil
	}
	if !known {
		return nil
	}
	only := func(words ...string) bool {
		return all(each, func(one []string) bool { return all(one, func(w string) bool { return slices.Contains(words, w) }) })
	}
	switch ops[0] {
	case syntax.OpAnd, syntax.OpOr:
		return slices.Concat(each...)
	case syntax.OpAdd, syntax.OpSub, syntax.OpMul, syntax.OpNeg, syntax.OpPos:
		switch {
		case only("integer"):
			return []string{"integer"}
		case only("float"), len(each) == 2 && only("integer", "float") && (len(each[0]) == 1 && each[0][0] == "float" || len(each[1]) == 1 && each[1][0] == "float"):
			return []string{"float"}
		case only("number"):
			return []string{"number"}
		case ops[0] == syntax.OpAdd && only("text"):
			return []string{"text"}
		case ops[0] == syntax.OpAdd && only("list") && slices.Contains(f.rules.OperatorUser, "add"):
			return []string{"list"}
		}
	}
	return nil
}
