package resolve

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

func unknown(reason string, candidates ...syntax.Node) Identity {
	return Identity{Reason: reason, Candidates: candidates}
}

// Identity resolves a name, a member, a type, a call by its callee, or an
// annotation by its value. A name that a declaration, pattern or import gives
// resolves too.
func (p *Program) Identity(n syntax.Node) Identity {
	if !n.Valid() {
		return unknown("nothing is written here")
	}
	key := ask{n, false}
	if got, ok := p.answers.owner(key).Load(key); ok {
		return readFinal(got).id
	}
	return p.query().identity(n)
}

func (q *query) resolve(n syntax.Node) Identity {
	f := q.fileOf(n)
	if f == nil {
		return unknown("the file is not part of the scan")
	}
	if f.stands(n) {
		return q.object(f, n)
	}
	switch n.Kind() {
	case syntax.Name:
		return q.bare(f, n).usedAt(n)
	case syntax.Pattern:
		if d := f.saidAt(n); d != nil {
			if id, ok := q.compared(f, d); ok {
				return id
			}
			return q.declared(f, d, anySpace)
		}
	case syntax.Member:
		return q.memberNode(f, n).usedAt(n)
	case syntax.Type:
		if name := n.One(syntax.PartName); name.Valid() {
			return q.identity(name)
		}
		if n.Attr(syntax.AttrForm) == "pointer" {
			return q.identity(first(n.All(syntax.PartArguments)))
		}
		return unknown("a type without a name")
	case syntax.Call:
		callee := n.One(syntax.PartCallee)
		if !callee.Valid() {
			return unknown("a call without a callee")
		}
		id := q.identity(callee)
		if types := n.All(syntax.PartTypeArguments); len(types) > 0 && id.Outcome == Definite && !id.names() && q.holdsItems(callee, types) {
			return unknown(anItem)
		}
		return id
	case syntax.Index:
		id, keys := q.identity(n.One(syntax.PartObject)), n.All(syntax.PartKeys)
		if id.Outcome == Definite && id.Decl.Kind() == syntax.Function && len(id.Decl.All(syntax.PartTypeParameters)) > 0 && !slices.ContainsFunc(keys, q.isValue) {
			return id // with its type arguments, as in each[int]
		}
		return unknown(anItem)
	case syntax.Annotation, syntax.Argument, syntax.Entry:
		return q.identity(n.One(syntax.PartValue))
	case syntax.Function, syntax.Class, syntax.Field:
		return Identity{Outcome: Definite, Decl: n, Binding: Binding{Scope: f.homeOf(n), Name: n.Name()}}
	case syntax.Parameter:
		return q.identity(n.One(syntax.PartTarget))
	case syntax.Module:
		return Identity{Outcome: Definite, Decl: n}
	case syntax.Import:
		return q.imports(f, n)
	}
	return unknown("an expression that names no declaration")
}

const anItem = "an item of a value"

// holdsItems reports whether what a grammar reads as type arguments are the keys
// of an item, as in handlers[i](t).
func (q *query) holdsItems(of syntax.Node, types []syntax.Node) bool {
	holds := kinds{q, map[syntax.Node]bool{}}.of(of)
	return slices.Contains(holds, "list") || slices.Contains(holds, "map") || slices.ContainsFunc(types, q.isValue)
}

// isValue reports whether an expression in brackets is known to be no type.
func (q *query) isValue(n syntax.Node) bool {
	switch n.Kind() {
	case syntax.Literal:
		return true
	case syntax.Type:
		name := n.One(syntax.PartName)
		return name.Valid() && q.isValue(name)
	case syntax.Name, syntax.Member:
		id := q.identity(n)
		if id.Outcome != Definite || id.Decl.Kind() == syntax.Class {
			return false
		}
		up := id.Decl.Parent()
		return !up.Valid() || up.Kind() != syntax.Type && !slices.Contains(up.All(syntax.PartTypeParameters), id.Decl)
	}
	return false
}

// homeOf is the node that owns the name of a function, class or field.
func (f *file) homeOf(n syntax.Node) syntax.Node {
	for s := n.Parent(); s.Valid(); s = s.Parent() {
		if own := f.scopes[s]; own != nil && slices.ContainsFunc(own.named(n.Name()), func(d *decl) bool { return d.node() == n }) {
			return s
		}
	}
	return f.root
}

// hosted reports whether an element of this name is one that the page has.
func hosted(name string) bool {
	return strings.Contains(name, "-") || name != "" && strings.ToLower(name[:1]) == name[:1] && strings.ToUpper(name[:1]) != name[:1]
}

// bare resolves a name node by the place where it stands.
func (q *query) bare(f *file, n syntax.Node) Identity {
	parent := n.Parent()
	if parent.Valid() && parent.Kind() == syntax.Member && parent.One(syntax.PartName) == n {
		return q.identity(parent)
	}
	path := f.rules.ImportPath.By == language.Module && parent.Valid() && parent.Kind() == syntax.Member && parent.Has(syntax.IsStatic)
	if path {
		if id, ok := q.anchored(f, moduleAround(n), n.Name()); ok {
			return id
		}
	}
	if f.rules.ElementHost == language.Lower && parent.IsElement() && hosted(n.Name()) {
		return unknown("an element that the page has")
	}
	if f.isSelf(n) {
		return Identity{Reason: "the current object", Binding: Binding{Scope: f.enclosingClass(n), Name: n.Name()}}
	}
	if class := f.enclosingClass(n); class.Valid() && slices.Contains(f.rules.MemberSelf.Type, n.Name()) {
		if t := class.One(syntax.PartExtends); t.Valid() {
			return q.identity(t)
		}
		return Identity{Outcome: Definite, Decl: class, from: current}
	}
	if n.Attr(syntax.AttrSpace) == "keyword" {
		if q.names != nil && q.names.Ambient(f.tree.Surface().Name, n.Name()) {
			return Identity{Outcome: External, Members: []string{n.Name()}, style: f.style(), Binding: Binding{Name: n.Name()}}
		}
		return unknown("a word of the language")
	}
	if d := f.saidAt(n); d != nil {
		return q.declared(f, d, anySpace)
	}
	if imp, key := f.importAround(n); imp.Valid() {
		return q.inImport(f, imp, key, n)
	}
	if id, ok := q.key(f, n); ok {
		id.flags |= flagFieldKey
		return id
	}
	a := asking{file: f, name: n.Name(), at: n, role: f.role(n)}
	id, ok := q.lookup(a)
	if !ok && a.role != anySpace && a.role != attributeSpace {
		a.role = anySpace
		if other, found := q.lookup(a); found {
			return other
		}
	}
	if !ok && path && id.Reason == undeclared {
		return q.crate(f, []string{n.Name()}, n)
	}
	return id
}

// enclosingClass is the class whose members the code around a node belongs to.
func (f *file) enclosingClass(n syntax.Node) syntax.Node {
	for n = n.Parent(); n.Valid() && !n.Has(syntax.IsOwnSelf); n = n.Parent() {
		if n.Kind() == syntax.Class && n.Attr(syntax.AttrForm) != "namespace" {
			return n
		}
	}
	return syntax.Node{}
}

// importAround is the import whose path or names hold a node, and the entry if
// it is in the names.
func (f *file) importAround(n syntax.Node) (imp, entry syntax.Node) {
	for ; n.Valid(); n = n.Parent() {
		switch n.Kind() {
		case syntax.Import:
			return n, entry
		case syntax.Entry:
			entry = n
		case syntax.Name, syntax.Member:
		default:
			return syntax.Node{}, entry
		}
	}
	return syntax.Node{}, entry
}

// role is the space of names in which a node is looked up.
type role uint8

const (
	anySpace role = iota
	valueSpace
	functionSpace
	typeSpace
	macroSpace
	attributeSpace
	rootSpace // type lookup that also needs evidence for absence at the crate root
)

func inType(n syntax.Node) bool {
	up := n.Parent()
	for up.Valid() && up.Kind() == syntax.Member {
		n, up = up, up.Parent()
	}
	// A base expression can name a runtime value while its arguments name types.
	return up.Valid() && up.Kind() == syntax.Type && (up.Attr(syntax.AttrSpace) != "value" || up.One(syntax.PartName) != n)
}

func (f *file) role(n syntax.Node) role {
	switch n.Attr(syntax.AttrSpace) {
	case "type":
		return typeSpace
	case "macro":
		return macroSpace
	case "attribute":
		return attributeSpace
	}
	parent := n.Parent()
	switch parent.Kind() {
	case syntax.Class:
		return typeSpace
	case syntax.Type, syntax.Member:
		if inType(n) {
			return typeSpace
		}
	case syntax.Call:
		if parent.One(syntax.PartCallee) != n {
			break
		}
		if parent.Attr(syntax.AttrForm) == "construct" {
			if slices.Contains(f.rules.Construct.By, language.Keyword) {
				return valueSpace
			}
			return typeSpace
		}
		return functionSpace
	}
	return valueSpace
}

// holds reports whether a declaration has a meaning in a space. Where a
// language keeps no spaces apart, every declaration does.
func (f *file) holds(d *decl, r role) bool {
	apart := func(c language.Choice) bool { return slices.Contains(f.rules.ScopeSpaces, c) }
	if r == anySpace || d.kind == imported {
		return true
	}
	// Local macro declarations introduce bang macros. Only imports can
	// supply an attribute here before lookup reaches the prelude.
	if r == attributeSpace || apart(language.Macro) && d.macro != (r == macroSpace) {
		return false
	}
	if apart(language.Method) && d.home.Valid() && d.home.Kind() == syntax.Class && d.home.Attr(syntax.AttrForm) != "namespace" && r != typeSpace {
		return (d.kind == function) == (r == functionSpace) || d.kind == class
	}
	isType := d.kind == class || d.kind == typeParameter
	switch {
	case r == typeSpace:
		return isType || !apart(language.Type)
	case isType && apart(language.Type):
		if space := d.node().Attr(syntax.AttrSpace); d.kind == class && (space == "value" || space == "open") {
			return r == valueSpace || r == functionSpace
		}
		// A call of a type can make an instance.
		return r == functionSpace && slices.Contains(f.rules.Construct.By, language.Call) && d.node().Attr(syntax.AttrForm) != "namespace"
	}
	return true
}
