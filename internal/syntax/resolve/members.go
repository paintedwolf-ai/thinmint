package resolve

import (
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

const (
	absent    = "what it belongs to does not declare it"
	unsure    = "what it belongs to may declare it in a way that is not known"
	fromBase  = "a base that is not known in full may declare it"
	noType    = "the type of its object is not established"
	noMembers = "a value whose members are not known"
)

// Member resolves a member node whose object is known to hold an instance of a
// type, or to be a module, class or object, that Type or Identity gave. It is
// how a caller that knows what a receiver holds asks about t.Errorf.
// Identity(member) is Member of what the source says of the object.
func (p *Program) Member(of Identity, member syntax.Node) Identity {
	return p.query().memberOf(of, member.One(syntax.PartName).Name(), memberRole(member), member)
}

// Named is Member for a name that no node states, such as a constructor.
func (p *Program) Named(of Identity, name string) Identity {
	return p.query().memberOf(of, name, anySpace, of.Decl)
}

func memberRole(n syntax.Node) role {
	if up := n.Parent(); up.Valid() && up.Kind() == syntax.Call && up.One(syntax.PartCallee) == n && up.Attr(syntax.AttrForm) != "construct" {
		return functionSpace
	}
	return anySpace
}

func (q *query) memberNode(f *file, n syntax.Node) Identity {
	if imp, entry := f.importAround(n); imp.Valid() {
		return q.inImport(f, imp, entry, n)
	}
	if id, ok := q.packaged(f, n); ok {
		return id
	}
	object, name := n.One(syntax.PartObject), n.One(syntax.PartName).Name()
	if !object.Valid() {
		return q.absolute(f, n, name)
	}
	if class := f.baseOf(object); class.Valid() {
		if steps := q.lineage(class); len(steps) > 1 {
			return q.among(steps[1:], name, memberRole(n), n)
		}
		return unknown(absent)
	}
	of := q.holder(object)
	id := q.memberOf(of, name, memberRole(n), n)
	if id.Outcome != Definite && f.rules.ImportPath.By == language.Declared && !q.identity(object).names() {
		if other := q.extension(f, of, name, n); other.Outcome != Unknown {
			return other
		}
	}
	return id
}

// extension is a function that is written with a receiver and imported by its
// own name. Whether a type outside the tree has a member of that name, which
// would win, is not known.
func (q *query) extension(f *file, of Identity, name string, n syntax.Node) Identity {
	id, _ := q.lookup(asking{file: f, name: name, at: n, role: functionSpace})
	switch id.Outcome {
	case External:
		if id.Binding.Name != "" && id.Binding.Module == "" && !id.Binding.Scope.Valid() {
			return unknown(absent)
		}
	case Definite:
		receiver := id.Decl.One(syntax.PartReceiver)
		if id.Decl.Kind() != syntax.Function || !receiver.Valid() {
			return unknown(absent)
		}
		on := q.identity(receiver.One(syntax.PartType))
		if of.Outcome != Unknown && !on.same(of) && (on.Outcome != Definite || on.Decl.Kind() != syntax.Parameter) {
			return unknown(absent)
		}
	default:
		return id
	}
	return id.assuming([]Assumption{{Reason: "the type of the object has no member of this name", Name: name, At: n}})
}

// packaged resolves a name that is written in full, from its package on. The
// first part has to be a word that nothing else declares, and that starts a
// package which the file imports from or that the tree holds.
func (q *query) packaged(f *file, n syntax.Node) (Identity, bool) {
	if f.rules.ImportPath.By != language.Declared || f.rules.NamePath.Root != "" {
		return Identity{}, false
	}
	start := n
	for start.Valid() && start.Kind() == syntax.Member {
		start = start.One(syntax.PartObject)
	}
	parts := f.split(n)
	if !start.Valid() || start.Kind() != syntax.Name || len(parts) < 2 || !q.startsPackage(f, parts[0]) {
		return Identity{}, false
	}
	switch id := q.identity(start); id.Reason {
	case undeclared, maySupply:
		if id = q.dotted(f, parts, n); id.Outcome != External {
			return id, id.Outcome == Definite
		} else if q.identity(start).Reason == maySupply {
			id = id.assuming([]Assumption{{Reason: "no wildcard import supplies the name", Name: parts[0], At: start}})
		}
		return id, true
	}
	return Identity{}, false
}

func (q *query) startsPackage(f *file, name string) bool {
	starts := func(full string) bool { parts := f.splitName(full); return len(parts) > 0 && parts[0] == name }
	return q.top.children[name] != nil || slices.ContainsFunc(f.rules.ImportImplicit.Modules, starts) ||
		slices.ContainsFunc(f.imports, func(d *decl) bool {
			parts := f.split(d.from.One(syntax.PartPath))
			return len(parts) > 0 && parts[0] == name
		})
}

// holder is the module or class that an expression names, or else its type.
func (q *query) holder(object syntax.Node) Identity {
	switch object.Kind() {
	case syntax.Name, syntax.Member, syntax.Type:
		if id := q.identity(object); id.names() {
			return id
		}
	case syntax.Call:
		if id, ok := q.loaded(q.fileOf(object), object); ok {
			return id
		}
	}
	if t := q.typ(object); t.Outcome != Unknown {
		return t
	}
	return unknown(noType)
}

// absolute resolves a name that is written with the root in front.
func (q *query) absolute(f *file, n syntax.Node, name string) Identity {
	if f.rules.NamePath.Root == "" {
		return unknown("the object is not written")
	}
	return q.dotted(f, f.splitName(name), n)
}

// baseOf is the class around an expression that stands for its base, or not Valid.
func (f *file) baseOf(n syntax.Node) syntax.Node {
	if n.Kind() == syntax.Call {
		n = n.One(syntax.PartCallee)
	}
	if !n.Valid() || n.Kind() != syntax.Name || !slices.Contains(f.rules.MemberSelf.Base, n.Name()) {
		return syntax.Node{}
	}
	return f.enclosingClass(n)
}

func (q *query) memberOf(of Identity, name string, r role, at syntax.Node) Identity {
	of = q.placed(of)
	return q.placed(q.memberIn(of, name, r, at)).through(of, name).assuming(of.Assumed)
}

func (q *query) memberIn(of Identity, name string, r role, at syntax.Node) Identity {
	switch {
	case of.dir != "":
		f := q.fileOf(at)
		if got := q.paths.under(f.rules.ImportPath, of.dir, name); !got.none() {
			return q.found(f, name, got)
		}
		return unknown(absent)
	case of.Outcome == External:
		id := of.member(name)
		id.Assumed = nil
		return id
	case of.Outcome == Unknown:
		return unknown("what it belongs to is not known")
	case of.space != nil:
		return q.inSpace(of.space, asking{file: q.fileOf(at), name: name, at: at, role: r})
	}
	switch of.Decl.Kind() {
	case syntax.Module:
		other := q.fileOf(of.Decl)
		if other.rules.ImportPath.By == language.Directory {
			return q.inSpace(q.folder(other), asking{file: other, name: name, at: at, role: r})
		}
		return q.exported(other, name, r, at)
	case syntax.Class:
		return q.among(q.lineage(of.Decl), name, r, at)
	}
	return unknown(noMembers)
}

func (q *query) inSpace(s *space, a asking) Identity {
	var ds []*decl
	for _, p := range s.parts {
		ds = append(ds, p.file.named(p.node, a.name, a.role)...)
	}
	if len(ds) > 0 {
		return q.pick(ds, a)
	}
	if child := s.children[a.name]; child != nil && len(child.parts) > 0 {
		return child.identity()
	}
	if len(s.parts) > 0 && q.lacks(s.parts[0].file) {
		return unknown(unloaded)
	}
	return unknown(absent)
}

// lacks reports whether a file of the directory of f was not read.
func (q *query) lacks(f *file) bool {
	return f.rules.ImportPath.By == language.Directory && slices.ContainsFunc(q.unread, func(name string) bool {
		return path.Dir(name) == path.Dir(f.path) && slices.Contains(f.tree.Surface().Extensions, path.Ext(name))
	})
}

// unreadFor reports whether a file that was not read lies where the names of
// a path would lead, or has one of them as its own name.
func (q *query) unreadFor(f *file, parts []string) bool {
	return len(parts) > 0 && slices.ContainsFunc(q.unread, func(name string) bool {
		if !slices.Contains(f.tree.Surface().Extensions, path.Ext(name)) && !suffixed(f.rules.ImportPath, name) {
			return false
		}
		dir := path.Join(parts[:len(parts)-1]...)
		return slices.Contains(parts, strings.TrimSuffix(path.Base(name), path.Ext(name))) || dir != "" && strings.HasSuffix("/"+path.Dir(name), "/"+dir)
	})
}

type visit struct {
	file *file
	name string
}

// exported is what a file gives to those that import it.
func (q *query) exported(f *file, name string, r role, at syntax.Node) Identity {
	key := visit{f, name}
	if level, ok := q.visits[key]; ok {
		q.cycle = min(q.cycle, level-1)
		return q.submodule(f, name) // from . import tax in the package that holds tax
	}
	q.visits[key] = len(q.active)
	defer delete(q.visits, key)

	var wilds, ds []*decl
	if own := f.scopes[f.root]; own != nil {
		for _, d := range own.of(f, name) {
			if f.holds(d, r) {
				ds = append(ds, d)
			}
		}
		wilds = append(wilds, own.wilds...)
	}
	if len(ds) > 0 {
		return q.pick(ds, asking{file: f, name: name, at: at, role: r})
	}
	if d := f.exports[name]; d != nil {
		return q.declared(f, d)
	}
	if id := q.submodule(f, name); id.Reason != absent {
		return id
	}
	id, open, ok := q.supplied(f, append(wilds, f.passes...), name, r)
	switch {
	case ok:
		return id
	case len(open) > 0, len(f.tree.Losses()) > 0, f.dynamic(f.root):
		return unknown(unsure)
	}
	return unknown(absent)
}

// submodule is a file or directory inside a package, if f is the file that
// stands for the package.
func (q *query) submodule(f *file, name string) Identity {
	rule := f.rules.ImportPath
	if rule.By == language.Package && slices.Contains(rule.Suffixes, "/"+path.Base(f.path)) {
		if got := q.paths.under(rule, path.Dir(f.path), name); !got.none() {
			return q.found(f, name, got)
		}
	}
	return unknown(absent)
}

// dynamic reports whether a file or class declares a member that answers for
// names nobody declared.
func (f *file) dynamic(n syntax.Node) bool {
	return slices.ContainsFunc(f.rules.MemberDynamic, func(name string) bool { return len(f.named(n, name, anySpace)) > 0 })
}

// among finds a member along the lineage of a class.
func (q *query) among(steps []step, name string, r role, at syntax.Node) Identity {
	ds, open := q.search(steps, name, r)
	switch {
	case len(open) == 0 && len(ds) > 0:
		return q.pick(ds, asking{file: q.fileOf(at), name: name, at: at, role: r})
	case len(open) == 0:
		for _, s := range steps {
			if slices.ContainsFunc(s.parts, func(p part) bool { return p.file.dynamic(p.node) }) {
				return unknown(unsure)
			}
		}
		return unknown(absent)
	}
	f := q.fileOf(steps[0].at)
	if id, ok := q.listed(f, open[0].Identity, name); ok {
		return id
	}
	if f.rules.MemberPromotes == language.Embedded && len(open) == 1 && len(ds) == 0 && open[0].Outcome == External {
		return open[0].member(name)
	}
	id := unknown(fromBase)
	for _, d := range ds {
		id.Candidates = append(id.Candidates, d.node)
	}
	return id
}

// own lists what a class itself declares for a name: in its body, in another
// declaration that adds to it, or by an assignment to its object.
func (q *query) own(parts []part, name string, r role) []*decl {
	var out []*decl
	at := func(d *decl, home syntax.Node) {
		one := *d
		one.home = home
		out = append(out, &one)
	}
	for _, p := range parts {
		for _, d := range p.file.named(p.node, name, r) {
			if d.kind != typeParameter {
				out = append(out, d)
			}
		}
		for _, c := range p.node.All(syntax.PartMembers) { // an object that lends its members to the class
			if c.Kind() == syntax.Class && c.Attr(syntax.AttrForm) == "object" && c.Has(syntax.IsStatic) && len(out) == 0 {
				out = append(out, p.file.named(c, name, r)...)
			}
		}
		for _, d := range p.file.members[name] {
			if d.said.Kind() == syntax.Member && q.selfClass(p.file, d.said.One(syntax.PartObject)) == p.node {
				at(d, p.node)
			}
		}
	}
	for _, a := range q.added(parts) {
		if a.kind == class {
			out = append(out, a.file.named(a.node, name, r)...)
		} else if a.name == name && a.file.holds(a.decl, r) {
			at(a.decl, parts[0].node)
		}
	}
	return out
}

// added lists the declarations elsewhere that add members to a class.
func (q *query) added(parts []part) []*added {
	if len(parts) == 0 {
		return nil
	}
	name := parts[0].file.splitName(parts[0].node.Name())
	if len(name) == 0 {
		return nil
	}
	var out []*added
	for _, a := range q.extends[name[len(name)-1]] {
		if id := q.identity(a.typ); slices.ContainsFunc(parts, func(p part) bool { return p.node == id.Decl }) {
			out = append(out, a)
		}
	}
	return out
}

// selfClass is the class whose object a name stands for inside a method, or
// not Valid.
func (q *query) selfClass(f *file, n syntax.Node) syntax.Node {
	if !n.Valid() || n.Kind() != syntax.Name {
		return syntax.Node{}
	}
	if f.isSelf(n) {
		return f.enclosingClass(n)
	}
	if !f.rules.MemberSelf.FirstParameter {
		return syntax.Node{}
	}
	ds := inSight(f, n.Name(), n)
	if len(ds) != 1 || ds[0].kind != parameter {
		return syntax.Node{} // or it was given another value
	}
	fn := ds[0].home
	if class := f.homeOf(fn); fn.Kind() == syntax.Function && class.Kind() == syntax.Class && !q.static(f, fn) &&
		first(fn.All(syntax.PartParameters)) == ds[0].from {
		return class
	}
	return syntax.Node{}
}

// static reports whether a function in a class body gets no object.
func (q *query) static(f *file, fn syntax.Node) bool {
	return fn.Has(syntax.IsStatic) || slices.ContainsFunc(fn.All(syntax.PartAnnotations), func(a syntax.Node) bool {
		return slices.Contains(f.rules.MemberSelf.Static, q.identity(a).FullName())
	})
}
