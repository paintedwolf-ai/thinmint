package resolve

import (
	"path"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

const unloaded = "the file it names was not read"

func (f *file) style() style {
	return style{separator: f.rules.NamePath.Separator}
}

// outside is the identity of a full name that nothing in the tree declares.
func (f *file) outside(parts []string) Identity {
	id := Identity{Outcome: External, style: f.style()}
	if len(parts) == 0 {
		id.Members = parts
		return id
	}
	cut := max(1, len(parts)-1)
	id.Module, id.Members = id.style.join(parts[:cut]...), parts[cut:]
	return id
}

// imports is the module, package or declaration that the path of an import names.
func (q *importing) imports(f *file, imp syntax.Node) Identity {
	// Parser recovery can preserve the path while losing a modifier.
	if imp.One(syntax.PartUnread).Valid() {
		return unknown("part of the import was not understood")
	}
	at := imp.One(syntax.PartPath)
	if !at.Valid() {
		return unknown("an import without a path")
	}
	if at.Kind() == syntax.Literal {
		if !at.Literal().Complete {
			return unknown("part of the import path was not understood")
		}
		return q.path(f, at.Literal().Value)
	}
	return q.dotted(f, f.split(at), imp)
}

// inImport resolves a name inside an import: a part of its path, or a name it lists.
func (q *importing) inImport(f *file, imp, entry, n syntax.Node) Identity {
	if entry.Valid() {
		if d := f.saidAt(entry.One(syntax.PartValue)); d != nil {
			return q.naming.declared(f, d, anySpace)
		}
		return unknown("a name of an import that binds nothing")
	}
	if up := n.Parent(); up.Kind() == syntax.Member && up.One(syntax.PartName) == n {
		n = up
	}
	return q.dotted(f, f.split(n), imp)
}

// imported is what a name that an import binds refers to.
func (q *importing) imported(f *file, d *decl, r role) Identity {
	// Only an entry binds a specific name, always through its value.
	entry := d.said().Parent()
	id := q.targetOfImport(f, d, entry, r)
	if d.from.Attr(syntax.AttrSpace) == "type" || entry.Valid() && entry.Attr(syntax.AttrSpace) == "type" {
		id.flags |= flagTypeOnly
	}
	return id
}

func (q *importing) targetOfImport(f *file, d *decl, entry syntax.Node, r role) Identity {
	imp := d.from
	if !entry.Valid() {
		if f.rules.ImportBinds == language.First {
			if parts := f.split(imp.One(syntax.PartPath)); len(parts) > 0 {
				return q.path(f, parts[0])
			}
		}
		id := q.imports(f, imp)
		if f.namedByPath(d, id) && q.packages[id.Module] != d.name {
			return id.assuming([]Assumption{{Reason: PathNamesPackage, Name: d.name, At: imp}})
		}
		return id
	}
	switch imp.Attr(syntax.AttrForm) {
	case "loaded":
		return q.moduleValue(q.imports(f, imp))
	case "whole":
		return q.whole(f, imp)
	}
	if !imp.One(syntax.PartPath).Valid() {
		return q.local(f, d, r)
	}
	of := q.imports(f, imp)
	name := d.name
	if key := entry.One(syntax.PartKey); key.Valid() {
		name = textOf(key)
	} else if self := f.rules.ImportAnchors.Self; self != "" && textOf(entry.One(syntax.PartValue)) == self {
		return of
	}
	// A relative export can supply distinct types and values to its users,
	// and an ordered module can pair a runtime binding with a bare annotation.
	if f.rules.ImportPath.By != language.Relative && (!f.ordered() || r != typeSpace) {
		r = anySpace
	}
	return q.memberOf(of, name, r, entry)
}

func textOf(n syntax.Node) string {
	switch n.Kind() {
	case syntax.Literal:
		return n.Literal().Value
	case syntax.Member:
		return n.One(syntax.PartName).Name()
	}
	return n.Name()
}

// A re-export can pass a type through ordinary imports. Only the use
// decides whether a type is sufficient.
func (id Identity) usedAt(n syntax.Node) Identity {
	if id.flags&flagTypeOnly == 0 || n.Attr(syntax.AttrSpace) == "type" {
		return id
	}
	if inType(n) {
		return id
	}
	return id.runtime()
}

func (id Identity) runtime() Identity {
	if id.flags&flagTypeOnly != 0 {
		return unknown("a type is known but its runtime value is not established")
	}
	return id
}

// loaded is the module that a call loads, as require("x") does.
func (q *importing) loaded(f *file, call syntax.Node) (Identity, bool) {
	given := call.All(syntax.PartArguments)
	if !slices.Contains(f.loads, call) || len(given) != 1 || given[0].Kind() != syntax.Argument {
		return Identity{}, false
	}
	callee, at := call.One(syntax.PartCallee), given[0].One(syntax.PartValue)
	if !at.Valid() || at.Kind() != syntax.Literal || given[0].Attr(syntax.AttrSpread) != "" {
		return Identity{}, false
	}
	literal := at.Literal()
	if !literal.Complete || literal.Form != "text" {
		return Identity{}, false
	}
	builtin, ok := q.implicit(f, callee.Name())
	id := q.identity(callee)
	if !ok || len(id.Writes) != 0 || id.Module != builtin.Module || !id.same(builtin) {
		return Identity{}, false // or a function of the project that has this name
	}
	text := literal.Value
	return q.moduleValue(q.found(f, text, q.paths.find(language.Relative, f.rules.ImportPath, f.path, text))), true
}

func (q *importing) moduleValue(id Identity) Identity {
	if id.Outcome == External {
		id.flags |= flagLoaded
	}
	return q.handed(id)
}

// path resolves the text of an import path.
func (q *importing) path(f *file, text string) Identity {
	by := f.rules.ImportPath.By
	if by == language.Module {
		return q.dotted(f, f.splitName(text), f.root)
	}
	return q.found(f, text, q.paths.find(by, f.rules.ImportPath, f.path, text))
}

// found turns the place that a path names into an identity.
func (p *Program) found(f *file, text string, at found) Identity {
	switch {
	case at.reason != "":
		return unknown(at.reason)
	case at.none():
		return Identity{Outcome: External, Module: text, style: f.style()}
	case len(at.many) > 0:
		reason := "the path could name several files"
		if len(at.many) == 1 {
			reason = "the search path might not include this file"
		}
		id := unknown(reason)
		for _, name := range at.many {
			if other := p.files[name]; other != nil {
				id.Candidates = append(id.Candidates, other.root)
			}
		}
		return id
	case at.folder != "" && f.rules.ImportPath.By == language.Directory:
		return p.packageIn(at.folder)
	case at.folder != "":
		id := Identity{Reason: "a directory without a file of its own", dir: at.folder}
		if at.assumed != "" {
			id.Assumed = []Assumption{{Reason: DirectorySearched, Name: at.assumed, At: f.root}}
		}
		return id
	}
	other := p.files[at.file]
	if other == nil {
		return unknown(unloaded)
	}
	id := Identity{Outcome: Definite, Decl: other.root}
	if at.assumed != "" {
		id.Assumed = []Assumption{{Reason: DirectorySearched, Name: at.assumed, At: other.root}}
	}
	return id
}

// dotted resolves a path whose parts files declare.
func (q *importing) dotted(f *file, parts []string, at syntax.Node) Identity {
	switch f.rules.ImportPath.By {
	case language.Module:
		return q.along(f, parts, at)
	}
	return q.path(f, path.Join(parts...))
}

// Path resolves a dotted path, such as the text in patch("shop.price"), as an
// import at a node would.
func (p *Program) Path(at syntax.Node, text string) Identity {
	q := p.query()
	f := q.fileOf(at)
	if f == nil {
		return unknown("the file is not part of the scan")
	}
	if f.rules.ImportPath.By != language.Package {
		return q.path(f, text)
	}
	parts := f.splitName(text)
	if len(parts) == 0 {
		return unknown("an empty path")
	}
	id := q.path(f, parts[0])
	for _, name := range parts[1:] {
		id = q.memberOf(id, name, anySpace, at)
	}
	return id
}
