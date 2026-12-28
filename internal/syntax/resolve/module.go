package resolve

import (
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// modules is the tree that module declarations build out of files. A file that
// none of them names is the root of a program or library.
type modules struct {
	library map[*file]LibraryRole
	files   map[syntax.Node]string    // the file of a module that is declared without a body
	above   map[*file][]syntax.Node   // the declarations that name a file
	dirs    map[*file]string          // where the modules of a file are looked for
	macros  map[*file]map[string]bool // possible textual macros in connected modules
}

const (
	noModule  = "the tree has no file for the module"
	noLibrary = "the tree holds the package but not its library"
)

// grow finds the file of each module. Where a file looks for its modules depends
// on whether it is a root itself.
func (p *Program) grow() {
	m := &modules{files: map[syntax.Node]string{}, above: map[*file][]syntax.Node{}, dirs: map[*file]string{}, macros: map[*file]map[string]bool{}}
	p.modules = m
	var all, rest []*file
	for _, f := range p.order {
		if f.rules.ImportPath.By == language.Module {
			all = append(all, f)
		}
	}
	stands := func(f *file) bool { // for its directory
		return slices.ContainsFunc(f.rules.ImportPath.Suffixes, func(s string) bool { return s == "/"+path.Base(f.path) })
	}
	for _, f := range all {
		p.linking = f.path
		if stands(f) {
			p.branchOut(f, path.Dir(f.path))
		} else {
			rest = append(rest, f)
		}
	}
	// Whatever another file names is no root, so the others are tried as roots first.
	named := map[string]bool{}
	for _, f := range rest {
		p.linking = f.path
		for _, n := range f.outlines() {
			if at := p.fileOfModule(f, n, path.Dir(f.path)); at != f.path {
				named[at] = true
			}
		}
	}
	for _, f := range rest {
		p.linking = f.path
		if !named[f.path] && m.dirs[f] == "" {
			p.branchOut(f, path.Dir(f.path))
		}
	}
	p.indexMacros(all)
	p.indexLibraries()
}

// A macro can be visible in another module of the same program. Files shared
// by several roots join their scopes conservatively, even in a cycle.
func (p *Program) indexMacros(all []*file) {
	m := p.modules
	linked := map[*file][]*file{}
	for child, places := range m.above {
		for _, place := range places {
			parent := p.fileOf(place)
			linked[parent] = append(linked[parent], child)
			linked[child] = append(linked[child], parent)
		}
	}
	for _, first := range all {
		if _, seen := m.macros[first]; seen {
			continue
		}
		names := map[string]bool{}
		m.macros[first] = names
		group := []*file{first}
		for i := 0; i < len(group); i++ {
			f := group[i]
			for name, ds := range f.scopeOf(f.root).groups {
				if slices.ContainsFunc(ds, func(d *decl) bool { return d.macro }) {
					names[name] = true
				}
			}
			for _, next := range linked[f] {
				if _, seen := m.macros[next]; !seen {
					m.macros[next] = names
					group = append(group, next)
				}
			}
		}
	}
}

// branchOut records the modules of a file, and of those below it.
func (p *Program) branchOut(f *file, dir string) {
	m := p.modules
	if m.dirs[f] != "" {
		return
	}
	m.dirs[f] = dir
	for _, n := range f.outlines() {
		at := p.fileOfModule(f, n, dir)
		m.files[n] = at
		other := p.files[at]
		if other == nil {
			continue
		}
		m.above[other] = append(m.above[other], n)
		below := path.Dir(at)
		if stated, _ := f.pathOf(n); stated == "" && !strings.HasSuffix(at, "/"+n.Name()+other.rules.ImportPath.Suffixes[len(other.rules.ImportPath.Suffixes)-1]) {
			below = strings.TrimSuffix(at, path.Ext(at))
		}
		p.branchOut(other, below)
	}
}

func (f *file) scopeOf(n syntax.Node) *scope {
	if s := f.scopes[n]; s != nil {
		return s
	}
	return &scope{}
}

// outlines lists the modules that a file declares without a body.
func (f *file) outlines() []syntax.Node {
	var out []syntax.Node
	for _, n := range f.classes {
		if n.Attr(syntax.AttrForm) == "namespace" && n.Has(syntax.IsExternal) {
			out = append(out, n)
		}
	}
	return out
}

// pathOf is the file that an annotation gives to a module.
func (f *file) pathOf(n syntax.Node) (string, bool) {
	var name string
	for _, a := range n.All(syntax.PartAnnotations) {
		if a.Kind() != syntax.Annotation {
			if f.hasPath(a) {
				return "", false
			}
			continue
		}
		if !f.hasPath(a) {
			continue
		}
		v := a.One(syntax.PartValue)
		args := v.All(syntax.PartArguments)
		if len(args) != 1 || name != "" {
			return "", false
		}
		value := args[0].One(syntax.PartValue)
		if !value.Valid() || value.Kind() != syntax.Literal {
			return "", false
		}
		name = value.Literal().Value
		if name == "" || path.IsAbs(name) {
			return "", false
		}
	}
	return name, true
}

func (f *file) hasPath(a syntax.Node) bool {
	if a.Kind() != syntax.Annotation {
		return slices.ContainsFunc(a.Children(), f.hasPath)
	}
	v := a.One(syntax.PartValue)
	if !v.Valid() {
		return false
	}
	if v.Kind() == syntax.Call {
		v = v.One(syntax.PartCallee)
	}
	return v.Valid() && textOf(v) == f.rules.ImportPath.Stated
}

// fileOfModule is the path of the file that holds a module, or empty.
func (p *Program) fileOfModule(f *file, n syntax.Node, dir string) string {
	var names []string
	for up := n.Parent(); up.Valid(); up = up.Parent() {
		if up.Kind() == syntax.Class {
			if dir, ok := f.pathOf(up); !ok || dir != "" {
				return ""
			}
			names = append([]string{up.Name()}, names...)
		}
	}
	if stated, ok := f.pathOf(n); !ok {
		return ""
	} else if stated != "" {
		if len(names) == 0 {
			dir = path.Dir(f.path)
		}
		return p.inTree(path.Join(dir, path.Join(names...), stated))
	}
	var result string
	for _, suffix := range f.rules.ImportPath.Suffixes {
		if at := p.inTree(path.Join(dir, path.Join(names...), n.Name()+suffix)); at != "" {
			if result != "" {
				return ""
			}
			result = at
		}
	}
	return result
}

func (p *Program) inTree(name string) string {
	if p.paths.files[name] {
		return name
	}
	return ""
}

// module is the identity of a module that a file declares.
func (p *Program) module(n syntax.Node) Identity {
	at, outline := p.modules.files[n]
	switch {
	case !outline:
		return Identity{Outcome: Definite, Decl: n}
	case at == "":
		return unknown(noModule)
	case p.files[at] == nil:
		return unknown(unloaded)
	}
	return Identity{Outcome: Definite, Decl: p.files[at].root}
}

// moduleAround is the module that holds a node.
func moduleAround(n syntax.Node) syntax.Node {
	for n = n.Parent(); n.Valid(); n = n.Parent() {
		if n.Kind() == syntax.Module || n.Kind() == syntax.Class && n.Attr(syntax.AttrForm) == "namespace" {
			break
		}
	}
	return n
}

// modulesAbove lists the modules that a module can be in. A file that several
// programs name has several.
func (p *Program) modulesAbove(n syntax.Node) []syntax.Node {
	if n.Kind() != syntax.Module {
		return []syntax.Node{moduleAround(n)}
	}
	var out []syntax.Node
	for _, d := range p.modules.above[p.fileOf(n)] {
		out = append(out, moduleAround(d))
	}
	return out
}

// anchored is the module that a word at the start of a path stands for.
func (p *Program) anchored(f *file, from syntax.Node, word string) (Identity, bool) {
	var at []syntax.Node
	switch words := f.rules.ImportAnchors; {
	case word == "":
		return Identity{}, false
	case word == words.Self:
		at = []syntax.Node{from}
	case word == words.Parent:
		at = p.modulesAbove(from)
	case word == words.Root:
		at = p.rootsOf(from, map[syntax.Node]bool{})
	default:
		return Identity{}, false
	}
	if len(at) == 0 {
		return unknown(noModule), true
	}
	ids := make([]Identity, len(at))
	for i, n := range at {
		ids[i] = Identity{Outcome: Definite, Decl: n}
	}
	return agree(ids, "several programs hold the module"), true
}

func (p *Program) rootsOf(n syntax.Node, seen map[syntax.Node]bool) []syntax.Node {
	root := p.fileOf(n).root
	if seen[root] {
		return nil
	}
	seen[root] = true
	above := p.modulesAbove(root)
	if len(above) == 0 {
		return []syntax.Node{root}
	}
	var out []syntax.Node
	for _, up := range above {
		out = append(out, p.rootsOf(up, seen)...)
	}
	return out
}

// along resolves a path from the place where it is written.
func (q *importing) along(f *file, parts []string, at syntax.Node) Identity {
	if len(parts) == 0 {
		return unknown("an empty path")
	}
	id, ok := q.anchored(f, moduleAround(at), parts[0])
	if !ok {
		id, ok = q.naming.lookup(asking{file: f, name: parts[0], at: at, role: typeSpace})
		if ok && id.Outcome == Definite && at.Kind() == syntax.Import {
			id = q.checkRoot(f, parts[0], at, id)
		}
	}
	if !ok {
		return q.crate(f, parts, at)
	}
	for _, name := range parts[1:] {
		id = q.memberOf(id, name, anySpace, at)
	}
	return id
}

// A nested import may start at the crate root rather than the local
// module or extern prelude. The library does not establish the caller's
// edition. Require any binding at the root to agree.
func (q *importing) checkRoot(f *file, name string, at syntax.Node, id Identity) Identity {
	here := moduleAround(at)
	if here == f.root && len(q.modules.above[f]) == 0 {
		return id
	}
	roots := q.rootsOf(f.root, map[syntax.Node]bool{})
	if len(roots) == 0 {
		return unknown(noModule)
	}
	for _, root := range roots {
		if root == here {
			continue
		}
		caller := q.fileOf(root)
		if caller.tree.ModuleLoss().Valid() {
			return unknown(unsure)
		}
		own := caller.scopeOf(root)
		ds := own.named(name)
		if at.Kind() == syntax.Name || q.paths.modernImports(caller.path) {
			// Ordinary expressions and modern imports see only names of
			// external crates from the root, not its glob imports or modules.
			if !slices.ContainsFunc(ds, func(d *decl) bool { return d.kind == imported && d.from.Has(syntax.IsExternal) }) {
				continue
			}
		}
		var other Identity
		if len(ds) != 0 {
			other = q.inModule(root, name, typeSpace, at)
			if other.Reason == absent {
				continue
			}
		} else {
			// Only an outside glob can be set aside by assumption. An
			// unread or competing binding in this tree remains disputed.
			got := q.supplied(caller, own.wilds, name, typeSpace, syntax.Node{})
			if !got.ok {
				var lacks Assumptions
				for _, one := range got.open {
					if one.id.Outcome != External {
						return unknown(unsure)
					}
					lacks.Add(one.assumption(name))
				}
				id = id.assuming(lacks.Items())
				continue
			}
			other = got.id
		}
		if !other.same(id) {
			return unknown("the crate root may supply a different binding")
		}
		id = id.assuming(other.Assumed)
	}
	return id
}

// crate resolves a path that starts with the name of another library.
func (q *importing) crate(f *file, parts []string, at syntax.Node) Identity {
	dirs := q.paths.crates[parts[0]]
	switch {
	case len(dirs) == 0:
		id := q.checkRoot(f, parts[0], at, f.outside(parts[:1]))
		if id.Outcome == Unknown {
			return id
		}
		return f.outside(parts).assuming(id.Assumed)
	case len(dirs) > 1:
		return unknown("several packages in the tree have this name")
	}
	name := q.paths.cargo[dirs[0]].library
	lib := q.files[name]
	if name == "" || lib == nil {
		return unknown(noLibrary)
	}
	id := q.checkRoot(f, parts[0], at, Identity{Outcome: Definite, Decl: lib.root})
	if id.Outcome == Unknown {
		return id
	}
	if !inside(f.path, dirs[0]) {
		id = id.assuming([]Assumption{{Reason: LibraryNamed, Name: parts[0], At: at}})
	}
	for _, name := range parts[1:] {
		id = q.memberOf(id, name, anySpace, at)
	}
	return id
}

// inModule finds what a module declares, imports or passes on.
func (q *importing) inModule(n syntax.Node, name string, r role, at syntax.Node) Identity {
	f := q.fileOf(n)
	if word := f.rules.ImportAnchors.Parent; name == word {
		id, _ := q.anchored(f, n, name)
		return id
	}
	return solve(q.solver, visit{f, n, name, r, at}, unknown(absent), func() Identity { return q.moduleHas(f, n, name, r, at) })
}

func (q *importing) moduleHas(f *file, n syntax.Node, name string, r role, at syntax.Node) Identity {
	own := f.scopeOf(n)
	var ds []*decl
	for _, d := range own.named(name) {
		if f.holds(d, r) && d.from != at {
			ds = append(ds, d)
		}
	}
	if len(ds) > 0 {
		return q.naming.pick(ds, asking{file: f, name: name, at: at, role: r})
	}
	got := q.supplied(f, own.wilds, name, r, syntax.Node{})
	switch {
	case got.ok:
		return got.id
	case len(got.open) > 0, f.tree.HasLoss():
		return unknown(unsure)
	}
	return unknown(absent)
}

// starred asks the wildcard imports of one scope. They win over what stands
// further out.
func (c *climb) starred(s syntax.Node) (Identity, bool) {
	own := c.file.scopes[s]
	if own == nil || c.file.rules.ImportPath.By != language.Module {
		return Identity{}, false
	}
	var wilds []*decl
	for _, w := range own.wilds {
		if w.from != c.at {
			wilds = append(wilds, w)
		}
	}
	got := c.importing.supplied(c.file, wilds, c.name, c.role, c.at)
	if !got.ok && s != moduleAround(c.at) {
		for _, one := range got.open {
			c.doubt = append(c.doubt, one.assumption(c.name))
		}
	}
	return got.id, got.ok
}

// hides reports whether a module keeps to itself all that it has under a name,
// so that a wildcard import from outside of it does not bring the name.
func (p *Program) hides(module syntax.Node, name string, from syntax.Node) bool {
	f := p.fileOf(module)
	if f.rules.ImportPath.By != language.Module || module.Kind() != syntax.Module && module.Attr(syntax.AttrForm) != "namespace" {
		return false
	}
	ds := f.scopeOf(module).named(name)
	if len(ds) == 0 || !all(ds, func(d *decl) bool {
		switch d.kind {
		case imported:
			return !d.from.Has(syntax.IsReexport)
		case function, class:
			return !d.node().Has(syntax.IsPublic)
		}
		return false
	}) {
		return false
	}
	return !p.holdsPlace(module, from, map[syntax.Node]bool{})
}

// holdsPlace reports whether a node is in a module, or in one inside it.
func (p *Program) holdsPlace(module, n syntax.Node, seen map[syntax.Node]bool) bool {
	at := moduleAround(n)
	if at == module {
		return true
	}
	if seen[at] {
		return false
	}
	seen[at] = true
	if at.Kind() != syntax.Module {
		return p.holdsPlace(module, at, seen)
	}
	return slices.ContainsFunc(p.modules.above[p.fileOf(at)], func(d syntax.Node) bool { return p.holdsPlace(module, d, seen) })
}
