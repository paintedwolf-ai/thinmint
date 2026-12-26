package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Type is the established type of an expression.
func (p *Program) Type(n syntax.Node) Identity { return p.query().typ(n) }

// typing answers what type an expression has.
type typing struct{ *query }

const (
	untyped    = "nothing establishes the type"
	manyTypes  = "its values have several types"
	notAsNamed = "the class may give something else than its body names"
)

func (q typing) established(n syntax.Node) Identity {
	f := q.fileOf(n)
	if f == nil {
		return unknown("the file is not part of the scan")
	}
	switch n.Kind() {
	case syntax.Name, syntax.Member:
		if f.reopens() && f.isSelf(n) {
			return q.around(f, n).identity()
		}
		if class := q.selfClass(f, n); class.Valid() {
			return Identity{Outcome: Definite, Decl: class, from: current, flags: itselfFlag(f.isSelf(n) && f.staticAt(n))}
		}
		if f.reopens() && n.Kind() == syntax.Member && n.One(syntax.PartName).Name() == f.rules.Construct.Member {
			return q.created(f, n)
		}
		if t := switched(f, n); t.Valid() {
			return q.identity(t)
		}
		if id := q.identity(n); !id.names() && id.Binding.Name != "" {
			return q.typeOfBinding(id.Binding).assuming(id.Assumed)
		}
	case syntax.Call:
		return q.typeOfCall(f, n, 0)
	case syntax.Literal:
		l := n.Literal()
		if l.Complete && l.Type != "" && len(f.rules.ValueTypes[l.Type]) > 0 {
			if name := f.splitName(l.Type); len(name) >= 2 {
				return f.outside(name).as(made)
			}
		}
		return q.typeOfLiteral(f, kindsOfLiteral(l))
	case syntax.Template:
		if !n.One(syntax.PartTag).Valid() {
			return q.typeOfLiteral(f, []string{"text"})
		}
	case syntax.Binding:
		if v := passedOn(n); v.Valid() {
			return q.typ(v)
		}
	case syntax.Collection:
		if t := n.One(syntax.PartType); t.Valid() {
			return q.identity(t).as(made)
		}
	case syntax.Conversion:
		switch n.Attr(syntax.AttrForm) {
		case "cast", "checked":
			return q.identity(n.One(syntax.PartType))
		case "present":
			return q.typ(n.One(syntax.PartValue))
		}
	case syntax.OperatorNode:
		through := []syntax.Operator{syntax.OpAddress, syntax.OpDereference}
		if ops, operands := n.Ops(), n.All(syntax.PartOperands); len(ops) == 1 && len(operands) == 1 && slices.Contains(through, ops[0]) {
			return q.typ(operands[0])
		}
	case syntax.Await:
		if v := n.One(syntax.PartValue); v.Kind() == syntax.Call {
			if fn := q.identity(v); fn.Outcome == Definite && fn.Decl.Kind() == syntax.Function {
				return q.waited(fn.Decl).assuming(fn.Assumed)
			}
		}
	}
	return unknown(untyped)
}

// switched is the type that a name has inside one arm of a branch that declares
// it and chooses by its type, as in switch v := x.(type). An arm for several
// types leaves the type as it was.
func switched(f *file, n syntax.Node) syntax.Node {
	if n.Kind() != syntax.Name {
		return syntax.Node{}
	}
	ds := inSight(f, n.Name(), n)
	if len(ds) != 1 || ds[0].from.Kind() != syntax.Binding {
		return syntax.Node{}
	}
	branch := ds[0].from.Parent()
	if branch.Kind() != syntax.Branch || branch.One(syntax.PartSubject) != ds[0].from {
		return syntax.Node{}
	}
	arm := n.Parent()
	for arm.Valid() && arm.Parent() != branch {
		arm = arm.Parent()
	}
	if !arm.Valid() || arm.Kind() != syntax.Arm {
		return syntax.Node{}
	}
	if patterns := arm.All(syntax.PartPatterns); len(patterns) == 1 && patterns[0].Attr(syntax.AttrForm) == "type" {
		return patterns[0].One(syntax.PartType)
	}
	return syntax.Node{}
}

// typeOfLiteral is the one built-in type whose values are first of all of the
// kind that a literal or a template has. A type that is only a word of the
// language has no members that a name leads to.
func (q typing) typeOfLiteral(f *file, kinds []string) Identity {
	var names []string
	for name, holds := range f.rules.ValueTypes {
		if len(kinds) == 1 && len(holds) > 0 && holds[0] == kinds[0] {
			names = append(names, name)
		}
	}
	if len(names) != 1 {
		return unknown(untyped)
	}
	path := f.splitName(names[0])
	if len(path) < 2 {
		return unknown(untyped)
	}
	return f.outside(path).as(made)
}

// typeOfBinding is the type that a variable has from its declaration, or that all
// its values have in common. It is a question of its own: each value can lead
// back to the variable.
func (q typing) typeOfBinding(b Binding) Identity {
	return q.answer(b, unknown(itsOwn), func() Identity {
		var ids []Identity
		for _, d := range q.typed(b) {
			if v := d.value; v.Valid() && !d.typ.Valid() && v.Kind() == syntax.Literal && v.Attr(syntax.AttrForm) == "null" {
				continue // its members can only be reached once it has another value
			}
			id := q.typeOfMember(b, d)
			if id.Outcome == Unknown && len(ids) > 0 {
				return unknown(manyTypes)
			}
			if ids = append(ids, id); id.Outcome == Unknown {
				break
			}
		}
		if len(ids) == 0 {
			return unknown(untyped)
		}
		id := agree(ids, manyTypes)
		for _, other := range ids {
			id.from = min(id.from, other.from)
		}
		return id.as(id.from)
	})
}

// typed lists what gives a variable its type.
func (q typing) typed(b Binding) []*decl {
	ds := q.declarations(b)
	if !b.Scope.Valid() || q.fileOf(b.Scope).rules.ScopeTypes != language.Decl || len(ds) == 0 {
		return ds
	}
	stating := slices.DeleteFunc(slices.Clone(ds), func(d *decl) bool { return !d.typ.Valid() })
	switch first := ds[0]; {
	case len(stating) > 0:
		return stating // two if the build chooses one of them
	case b.Scope.Kind() != syntax.Class && (first.value.Valid() || first.whole.Valid() || first.from.Kind() == syntax.Loop):
		return ds[:1]
	}
	return ds
}

// declarations lists what declares and assigns a variable or member.
func (q *naming) declarations(b Binding) []*decl {
	if !b.Scope.Valid() {
		return nil
	}
	f := q.fileOf(b.Scope)
	if b.Scope.Kind() == syntax.Class {
		return q.kinship.own(q.partsOf(b.Scope), b.Name, anySpace, f)
	}
	declares := func(d *decl) bool { return d.home == b.Scope || d.from == b.Scope }
	for home := b.Scope; home.Valid(); home = home.Parent() {
		s := f.scopes[home]
		if s == nil || !slices.ContainsFunc(s.names[b.Name], declares) {
			continue
		}
		var ds []*decl
		for _, d := range s.names[b.Name] {
			if declares(d) {
				ds = append(ds, d)
			}
		}
		return q.writes(f, ds)
	}
	return nil
}

// typeOfMember is typeOfDecl where the variable can be a member of a class.
func (q typing) typeOfMember(b Binding, d *decl) Identity {
	assumed, ok := q.asWritten(b, d)
	if !ok {
		return unknown(notAsNamed)
	}
	id := q.typeOfDecl(d)
	if d.value.Valid() && inBody(b, d) {
		more, ok := q.asItself(id)
		if !ok {
			return unknown(notAsNamed)
		}
		assumed = also(assumed, more)
	}
	return id.assuming(assumed)
}

func (q typing) typeOfDecl(d *decl) Identity {
	switch {
	case d.typ.Valid():
		return q.within(d.typ).as(stated)
	case d.entered.Valid():
		return q.entered(d)
	case d.value.Valid():
		return q.typ(d.value)
	case d.nth > 0 && d.whole.Valid() && len(d.keys) == 0:
		if d.whole.Kind() == syntax.Call {
			return q.typeOfCall(q.fileOf(d.whole), d.whole, d.nth)
		}
		if d.nth == 1 && d.whole.Kind() == syntax.Conversion {
			return q.typ(d.whole)
		}
	case d.kind == parameter && d.said.Valid():
		if class := q.selfClass(q.fileOf(d.said), d.said); class.Valid() {
			return Identity{Outcome: Definite, Decl: class, from: current}
		}
	case d.from.Kind() == syntax.Loop:
		return q.element(d)
	}
	return unknown(untyped)
}

// within is the type whose members a value of a type has. Some types pass on the
// members of what they hold.
func (q typing) within(t syntax.Node) Identity {
	if !t.Valid() {
		return unknown(untyped)
	}
	id := q.identity(t)
	passes := q.fileOf(t).rules.MemberSelf.Passes
	for id.Outcome == External && slices.Contains(passes, id.FullName()) {
		for t.Attr(syntax.AttrForm) == "pointer" {
			t = first(t.All(syntax.PartArguments))
		}
		given := t.All(syntax.PartArguments)
		if len(given) != 1 {
			return unknown(untyped)
		}
		of, name := given[0], id.FullName()
		if id = q.identity(of); id.Outcome == Unknown {
			return id
		}
		id = id.assuming([]Assumption{{Reason: HolderLacks, Name: name, At: t}})
		t = of
	}
	return id
}

// entered is the type of what a resource gives when it is opened.
func (q typing) entered(d *decl) Identity {
	of := q.typ(d.entered)
	if of.Outcome != Definite || of.Decl.Kind() != syntax.Class || d.from.Parent().Has(syntax.IsAsync) {
		return unknown(untyped)
	}
	if fn, ok := q.method(of.Decl, q.fileOf(d.from).rules.MemberEnter); ok {
		return q.gives(fn, of).assuming(of.Assumed)
	}
	return unknown(untyped)
}

// element is the type of what a loop takes from a list whose type says it.
func (q typing) element(d *decl) Identity {
	over := d.from.One(syntax.PartOver)
	up := d.said.Parent()
	item := up == d.from && q.fileOf(up).rules.LoopSingle == language.Item || up.Kind() == syntax.Entry && up.One(syntax.PartValue) == d.said
	if !over.Valid() || !item {
		return unknown(untyped)
	}
	lists := []syntax.Node{over}
	var assumed []Assumption
	if over.Kind() == syntax.Name || over.Kind() == syntax.Member {
		lists = nil
		of := q.identity(over)
		assumed = of.Assumed
		for _, w := range q.typed(of.Binding) {
			if w.typ.Valid() {
				lists = append(lists, w.typ)
			} else {
				lists = append(lists, w.value)
			}
		}
	}
	if len(lists) != 1 || !lists[0].Valid() {
		return unknown(untyped)
	}
	list := lists[0]
	if list.Kind() == syntax.Collection {
		list = list.One(syntax.PartType)
	}
	if !list.Valid() || list.Kind() != syntax.Type || list.Attr(syntax.AttrForm) != "list" && list.Attr(syntax.AttrForm) != "array" {
		return unknown(untyped)
	}
	return q.identity(first(list.All(syntax.PartArguments))).assuming(assumed)
}

// typeOfCall is what a call gives: an instance, or what the function says it
// returns. nth picks one of several results, from 1.
func (q typing) typeOfCall(f *file, call syntax.Node, nth int) Identity {
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() {
		return unknown(untyped)
	}
	by := f.rules.Construct
	if f.reopens() && callee.Kind() == syntax.Member && callee.One(syntax.PartName).Name() == by.Member {
		return q.created(f, callee)
	}
	given := call.All(syntax.PartArguments)
	if by.Allocator != "" && len(given) > 0 && callee.Kind() == syntax.Member && callee.One(syntax.PartName).Name() == by.Allocator {
		if class := q.selfClass(f, given[0].One(syntax.PartValue)); class.Valid() {
			return Identity{Outcome: Definite, Decl: class, from: current}
		}
	}
	id := q.identity(callee)
	return q.called(f, call, id, nth).assuming(id.Assumed)
}

// called is what a call gives if its callee has this identity.
func (q typing) called(f *file, call syntax.Node, id Identity, nth int) Identity {
	by := f.rules.Construct
	switch {
	case call.Attr(syntax.AttrForm) == "construct":
		return q.instance(f, id)
	case id.Outcome == External && slices.Contains(by.Functions, id.FullName()):
		return q.allocated(first(call.All(syntax.PartArguments)).One(syntax.PartValue))
	case id.Outcome == External && nth == 0 && q.names != nil:
		if name, ok := q.names.Result(f.tree.Surface().Name, id); ok {
			return f.outside(f.splitName(name)).as(stated)
		}
		return unknown(untyped)
	case id.Outcome != Definite:
		return unknown(untyped)
	case id.Decl.Kind() == syntax.Class && slices.Contains(by.By, language.Call):
		return q.instance(f, id)
	case id.Decl.Kind() == syntax.Function:
		if id.Decl.Has(syntax.IsAsync) && f.rules.CallAsync != language.Inline {
			return unknown("the call gives something to wait for")
		}
		return q.result(id.Decl, nth)
	}
	return unknown(untyped)
}

// allocated is the type of what new or make gives for its first argument. A bare
// name there is a type or, for new, a variable whose value is copied.
func (q typing) allocated(of syntax.Node) Identity {
	if of.Kind() != syntax.Type {
		return q.typ(of)
	}
	id := q.identity(of)
	switch {
	case id.names() || id.Binding.Name == "":
		return id.as(made)
	case of.Attr(syntax.AttrForm) == "named" && len(of.All(syntax.PartArguments)) > 0:
		return unknown(untyped) // an element of the variable
	}
	return q.typeOfBinding(id.Binding).assuming(id.Assumed)
}

// waited is what waiting for the call of a function gives. Where a call starts
// at once, the function states the type of what is waited for, and its argument
// is the type of the result.
func (q typing) waited(fn syntax.Node) Identity {
	id := q.result(fn, 0)
	if q.fileOf(fn).rules.CallAsync != language.Eager || id.Outcome != External {
		return id
	}
	if given := resultOf(fn, 0).All(syntax.PartArguments); len(given) == 1 {
		return q.identity(given[0])
	}
	return unknown(untyped)
}

// result is the type that a function states for one of its results.
func (q typing) result(fn syntax.Node, nth int) Identity {
	if !fn.One(syntax.PartResult).Valid() {
		return unknown("the function states no result")
	}
	return q.within(resultOf(fn, nth))
}

// resultOf is the node of a type that a function states. nth picks one of
// several, from 1, and 0 means the only one.
func resultOf(fn syntax.Node, nth int) syntax.Node {
	t := fn.One(syntax.PartResult)
	if !t.Valid() || t.Kind() != syntax.Type || t.Attr(syntax.AttrForm) != "tuple" {
		if nth > 1 {
			return syntax.Node{}
		}
		return t
	}
	parts := t.All(syntax.PartArguments)
	if nth < 1 || nth > len(parts) {
		return syntax.Node{}
	}
	if t = parts[nth-1]; t.Kind() == syntax.Parameter {
		t = t.One(syntax.PartType)
	}
	return t
}
