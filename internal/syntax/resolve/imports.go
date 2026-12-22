package resolve

import (
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

const unloaded = "the file it names was not read"

func (f *file) style() style {
	return style{root: f.rules.NamePath.Root, separator: f.rules.NamePath.Separator}
}

// outside is the identity of a full name that nothing in the tree declares.
// Where every full name starts at a root, no part of it is a module.
func (f *file) outside(parts []string) Identity {
	id := Identity{Outcome: External, style: f.style()}
	if len(parts) == 0 || id.style.root != "" {
		id.Members = parts
		return id
	}
	cut := max(1, len(parts)-1)
	id.Module, id.Members = id.style.join(parts[:cut]...), parts[cut:]
	return id
}

// imports is the module, package or declaration that the path of an import names.
func (q *query) imports(f *file, imp syntax.Node) Identity {
	at := imp.One(syntax.PartPath)
	if !at.Valid() {
		return unknown("an import without a path")
	}
	if at.Kind() == syntax.Literal {
		return q.path(f, at.Literal().Value)
	}
	return q.dotted(f, f.split(at), imp)
}

// inImport resolves a name inside an import: a part of its path, or a name it lists.
func (q *query) inImport(f *file, imp, entry, n syntax.Node) Identity {
	if entry.Valid() {
		if d := f.said[entry.One(syntax.PartValue)]; d != nil {
			return q.declared(f, d)
		}
		return unknown("a name of an import that binds nothing")
	}
	if up := n.Parent(); up.Kind() == syntax.Member && up.One(syntax.PartName) == n {
		n = up
	}
	return q.dotted(f, f.split(n), imp)
}

// imported is what a name that an import binds refers to.
func (q *query) imported(f *file, d *decl) Identity {
	imp := d.from
	if !d.entry.Valid() {
		if f.rules.ImportBinds == language.First {
			if parts := f.split(imp.One(syntax.PartPath)); len(parts) > 0 {
				return q.path(f, parts[0])
			}
		}
		id := q.imports(f, imp)
		if f.rules.ImportPath.By == language.Directory && id.Outcome == External {
			return id.assuming([]Assumption{{Reason: "the package has the name that its path ends with", Name: d.name, At: imp}})
		}
		return id
	}
	of := q.imports(f, imp)
	if imp.Attr(syntax.AttrForm) == "whole" {
		return of
	}
	name := d.name
	if key := d.entry.One(syntax.PartKey); key.Valid() {
		name = textOf(key)
	} else if self := f.rules.ImportAnchors.Self; self != "" && textOf(d.entry.One(syntax.PartValue)) == self {
		return of
	}
	return q.memberOf(of, name, anySpace, d.entry)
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

// loaded is the module that a call loads, as require("x") does.
func (q *query) loaded(f *file, call syntax.Node) (Identity, bool) {
	given := call.All(syntax.PartArguments)
	if !slices.Contains(f.loads, call) || len(given) != 1 || given[0].Kind() != syntax.Argument {
		return Identity{}, false
	}
	callee, at := call.One(syntax.PartCallee), given[0].One(syntax.PartValue)
	if at.Kind() != syntax.Literal || q.identity(callee).Outcome != External {
		return Identity{}, false // or a function of the project that has this name
	}
	text := at.Literal().Value
	return q.found(f, text, q.paths.find(f.rules.ImportCalls[callee.Name()], f.rules.ImportPath, f.path, text)), true
}

// path resolves the text of an import path.
func (q *query) path(f *file, text string) Identity {
	by := f.rules.ImportPath.By
	if by == language.Declared || by == language.Module {
		return q.dotted(f, f.splitName(text), f.root)
	}
	return q.found(f, text, q.paths.find(by, f.rules.ImportPath, f.path, text))
}

// found turns the place that a path names into an identity.
func (q *query) found(f *file, text string, at found) Identity {
	switch {
	case at.reason != "":
		return unknown(at.reason)
	case at.none():
		return Identity{Outcome: External, Module: text, style: f.style()}
	case len(at.many) > 0:
		id := unknown("the path could name several files")
		for _, name := range at.many {
			if other := q.files[name]; other != nil {
				id.Candidates = append(id.Candidates, other.root)
			}
		}
		return id
	case at.folder != "" && f.rules.ImportPath.By == language.Directory:
		return q.packageIn(at.folder)
	case at.folder != "":
		return Identity{Reason: "a directory without a file of its own", dir: at.folder}
	}
	other := q.files[at.file]
	if other == nil {
		return unknown(unloaded)
	}
	id := Identity{Outcome: Definite, Decl: other.root}
	if at.assumed != "" {
		id.Assumed = []Assumption{{Reason: "imports are searched in the directory", Name: at.assumed, At: other.root}}
	}
	return id
}

// packageIn is the namespace that the files of a directory make. Where a
// directory holds two, the name of one starts with that of the other, and only
// the shorter can be imported.
func (q *query) packageIn(dir string) Identity {
	var best *space
	for _, s := range q.byDir[dir] {
		if best == nil || strings.HasPrefix(best.name, s.name) {
			best = s
		} else if !strings.HasPrefix(s.name, best.name) {
			return unknown("the directory holds several packages")
		}
	}
	if best == nil {
		return unknown(unloaded)
	}
	return Identity{Outcome: Definite, Decl: best.parts[0].node, space: best}
}

// dotted resolves a path whose parts files declare.
func (q *query) dotted(f *file, parts []string, at syntax.Node) Identity {
	switch f.rules.ImportPath.By {
	case language.Declared:
	case language.Module:
		return unknown("paths in a tree of modules are not resolved yet")
	default:
		return q.path(f, path.Join(parts...))
	}
	for i := len(parts); i > 0; i-- {
		s := q.top.find(parts[:i])
		if s == nil || len(s.parts) == 0 {
			continue
		}
		id := s.identity()
		for _, name := range parts[i:] {
			id = q.memberOf(id, name, anySpace, at)
		}
		return id
	}
	if q.unreadFor(f, parts) {
		return unknown(unloaded)
	}
	return f.outside(parts)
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
