package resolve

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Where full names start at a root, as in PHP, the name of a class, function or
// constant is settled by the namespace and the imports of its file alone. No
// scope around it has a say, and a variable is written with a sign in front.
const sign = "$"

// rootedName is a name that is looked up from the root.
type rootedName struct {
	*query
	file *file
	node syntax.Node
}

// resolve finds a class, function or constant.
func (q rootedName) resolve() (Identity, bool) {
	f, n, name := q.file, q.node, q.node.Name()
	if f.rules.NamePath.Root == "" || strings.HasPrefix(name, sign) {
		return Identity{}, false
	}
	r := f.role(n)
	if slices.ContainsFunc(f.rules.MemberSelf.Type, func(word string) bool { return strings.EqualFold(word, name) }) {
		return q.self(), true
	}
	if up := n.Parent(); up.Kind() == syntax.Member && up.Has(syntax.IsStatic) {
		r = typeSpace // Cart in Cart::save()
	}
	if r == typeSpace && f.rules.ValueTypes[name] != nil {
		return unknown(undeclared), true
	}
	full, root := f.fullName(n, r)
	id, found := q.stands(full, r)
	if found && root && len(full) > 1 && id.Decl.Valid() && id.Decl.Tree() != n.Tree() {
		// Nothing loads a function by its name.
		id = id.assuming([]Assumption{{Reason: "the file that declares it has run", Name: name, At: id.Decl}})
	}
	if found || !root {
		return id, true
	}
	// A name that the namespace lacks comes from the root.
	other, found := q.stands(full[len(full)-1:], r)
	if len(full) == 1 || !id.names() || other.Outcome == Unknown {
		return other, true
	}
	return other.assuming([]Assumption{{Reason: "the namespace declares no such name", Name: f.style().join(full...), At: n}}), true
}

// self is the class that a word such as self stands for. In a trait it is
// the class that uses it.
func (q rootedName) self() Identity {
	f, n := q.file, q.node
	class := f.enclosingClass(n)
	switch {
	case !class.Valid():
		return unknown("no class is around it")
	case class.Attr(syntax.AttrForm) == "interface" && class.Has(syntax.IsAbstract):
		return unknown("the class that uses the trait decides")
	}
	id := Identity{Outcome: Definite, Decl: class}
	if strings.EqualFold(n.Name(), f.rules.MemberSelf.Type[0]) {
		return id
	}
	id.from = current
	if up := n.Parent(); up.Kind() == syntax.Member && f.memberRole(up) != functionSpace {
		h, name := q.heirs(), up.One(syntax.PartName).Name()
		if h.loose[class.Name()] || slices.ContainsFunc(h.of[class], func(below syntax.Node) bool { return len(q.fileOf(below).named(below, name, anySpace)) > 0 }) {
			return unknown("a class below may declare the member again")
		}
	}
	return id
}

// namespaceOf is the namespace around a node, or the file.
func namespaceOf(n syntax.Node) syntax.Node {
	for ; n.Valid(); n = n.Parent() {
		if n.Kind() == syntax.Module || n.Kind() == syntax.Class && n.Attr(syntax.AttrForm) == "namespace" {
			return n
		}
	}
	return n
}

// fullName gives the parts of the full name that a name stands for, and
// whether the root can supply its last part if nothing has the full name.
func (f *file) fullName(n syntax.Node, r role) (parts []string, root bool) {
	style, home := f.rules.NamePath, namespaceOf(n)
	parts = f.splitName(n.Name())
	if strings.HasPrefix(n.Name(), style.Root) {
		return parts, false
	}
	own := f.fullOf(home)
	if home.Kind() == syntax.Class && home.Name() == "" {
		own = f.packageName()
	}
	if len(parts) > 1 && strings.EqualFold(parts[0], f.rules.ImportAnchors.Self) {
		return append(own, parts[1:]...), false
	}
	of := r
	if len(parts) > 1 {
		of = typeSpace // the first part names a class or a namespace
	}
	if path := f.importedAs(home, parts[0], of); path != nil {
		return append(path, parts[1:]...), false
	}
	falls := map[role]language.Choice{functionSpace: language.Function, valueSpace: language.Constant}[r]
	return append(own, parts...), len(parts) == 1 && slices.Contains(f.rules.ImportFallback, falls)
}

// importedAs is the full name that an import of a namespace gives a name.
func (f *file) importedAs(home syntax.Node, name string, r role) []string {
	own := f.scopes[home]
	if own == nil {
		return nil
	}
	want := map[role]string{functionSpace: "function", valueSpace: "value"}[r]
	for key, ds := range own.names {
		if key != name && (r == valueSpace || !strings.EqualFold(key, name)) {
			continue
		}
		for _, d := range ds {
			space, entry := "", d.entry
			if up := d.from.Parent(); up.Kind() == syntax.Entry {
				entry = up // use A\{function B\c}
			}
			if entry.Valid() {
				space = entry.Attr(syntax.AttrSpace)
			}
			if d.kind != imported || space != want {
				continue
			}
			path := slices.Clone(f.split(d.from.One(syntax.PartPath)))
			if d.entry.Valid() && d.from.Attr(syntax.AttrForm) != "whole" {
				last := d.entry.One(syntax.PartValue)
				if key := d.entry.One(syntax.PartKey); key.Valid() {
					last = key
				}
				path = append(path, textOf(last))
			} else if up := d.from.Parent(); up.Kind() == syntax.Entry { // use A\{B\C}
				path = append(slices.Clone(f.split(up.Parent().One(syntax.PartPath))), path...)
			}
			return path
		}
	}
	return nil
}

// stands gives what the tree declares under a full name. found is false if it
// declares nothing, and the identity is then one outside the tree.
func (q rootedName) stands(full []string, r role) (id Identity, found bool) {
	f, at, last := q.file, q.node, len(full)-1
	if last < 0 {
		return unknown("an empty name"), true
	}
	var ds []*decl
	if s := q.top.find(f, full[:last]); s != nil {
		for _, p := range s.parts {
			if own := p.file.scopes[p.node]; own != nil {
				for _, d := range own.of(p.file, full[last]) {
					if d.kind != imported && p.file.holds(d, r) && !strings.HasPrefix(d.name, sign) {
						ds = append(ds, d)
					}
				}
			}
		}
	}
	if len(ds) == 0 {
		if q.unreadFor(f, full) {
			return unknown(unloaded), true
		}
		return f.outside(full), false
	}
	var ids []Identity
	for _, d := range ds {
		if d.from.Tree() == at.Tree() && !inEffect(d, at) {
			return unknown(unset, d.node), true
		}
		id := q.declared(q.fileOf(d.node), d)
		if d.elsewhere() || d.conditional(at) {
			id = id.assuming([]Assumption{{Reason: notRun, Name: d.name, At: d.from}})
		}
		ids = append(ids, id)
	}
	return agree(ids, several), true
}

// inEffect reports whether a declaration can have run where its name is used.
// A function or class that stands under nothing is there from the start.
func inEffect(d *decl, at syntax.Node) bool {
	if (d.kind == function || d.kind == class) && !d.elsewhere() && !d.conditional(at) {
		return true
	}
	for n := at.Parent(); n.Valid() && n != d.home; n = n.Parent() {
		if n.Kind() == syntax.Function || n.Kind() == syntax.Lambda {
			return true // it runs later
		}
	}
	return d.from.Span().End <= at.Span().Start || shareLoop(d.from, at, d.home)
}
