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
	return p.query().memberOf(of, member.One(syntax.PartName).Name(), p.fileOf(member).memberRole(member), member).usedAt(member)
}

// Named is Member for a name that no node states, such as a constructor.
func (p *Program) Named(of Identity, name string) Identity {
	return p.query().memberOf(of, name, anySpace, of.Decl).runtime()
}

func (f *file) memberRole(n syntax.Node) role {
	if f != nil && slices.Contains(f.rules.Construct.By, language.Keyword) {
		return f.role(n)
	}
	if up := n.Parent(); up.Valid() && up.Kind() == syntax.Call && up.One(syntax.PartCallee) == n && up.Attr(syntax.AttrForm) != "construct" {
		return functionSpace
	}
	return anySpace
}

func (q *query) memberNode(f *file, n syntax.Node) Identity {
	if imp, entry := f.importAround(n); imp.Valid() {
		return q.inImport(f, imp, entry, n)
	}
	object, name := n.One(syntax.PartObject), n.One(syntax.PartName).Name()
	if !object.Valid() {
		return q.absolute(f, n, name)
	}
	if class := q.baseOf(f, object); class.Valid() {
		if steps := q.sided(class, f.staticAt(n)); len(steps) > 1 {
			return q.among(steps[1:], name, f.memberRole(n), n, false)
		}
		return unknown(absent)
	}
	of := q.holder(object)
	r := f.memberRole(n)
	if r == anySpace && !n.Has(syntax.IsStatic) && slices.Contains(f.rules.ScopeSpaces, language.Method) {
		r = valueSpace
	}
	id := q.memberOf(of, name, r, n)
	if of.Outcome != External && id.names() && !q.stays(id) {
		id = id.rewritten(slices.DeleteFunc(q.rewrites(n, of, name), func(at syntax.Node) bool { return at == id.Decl || q.gave(at, id) }))
	}
	return id
}

// holder is the module or class that an expression names, or else its type.
func (q *naming) holder(object syntax.Node) Identity {
	switch object.Kind() {
	case syntax.Name, syntax.Member, syntax.Type:
		if id := q.identity(object); id.names() {
			id.flags |= flagItself
			return id
		}
	case syntax.Call:
		if id, ok := q.importing.loaded(q.fileOf(object), object); ok {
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
	if f.rules.ImportPath.By == language.Module {
		return q.crate(f, []string{name}, n)
	}
	return unknown("the object is not written")
}

// baseOf is the class around an expression that stands for its base, or not Valid.
func (q *query) baseOf(f *file, object syntax.Node) syntax.Node {
	name := object
	if object.Kind() == syntax.Call {
		name = object.One(syntax.PartCallee)
	}
	if !name.Valid() || name.Kind() != syntax.Name || !slices.Contains(f.rules.MemberSelf.Base, name.Name()) {
		return syntax.Node{}
	}
	if !f.rules.MemberSelf.FirstParameter {
		return f.enclosingClass(name)
	}
	// A callable base, unlike a keyword, can be shadowed.
	builtin, ok := q.implicit(f, name.Name())
	id := q.identity(name)
	if !ok || object.Kind() != syntax.Call || len(id.Writes) != 0 || !id.same(builtin) {
		return syntax.Node{}
	}
	for up := object.Parent(); up.Valid(); up = up.Parent() {
		switch up.Kind() {
		case syntax.Class, syntax.Lambda, syntax.Comprehension:
			return syntax.Node{}
		case syntax.Function:
			return q.baseReceiver(f, up, object)
		}
	}
	return syntax.Node{}
}

// Implicit and explicit base calls must start at the same method receiver.
func (q *query) baseReceiver(f *file, fn, call syntax.Node) syntax.Node {
	class := f.homeOf(fn)
	param := first(fn.All(syntax.PartParameters))
	if class.Kind() != syntax.Class || !within(call, fn.One(syntax.PartBody)) || q.unbound(f, fn) ||
		!param.Valid() || param.Attr(syntax.AttrVariadic) != "" || param.Attr(syntax.AttrBy) == "name" {
		return syntax.Node{}
	}
	args := call.All(syntax.PartArguments)
	switch len(args) {
	case 0:
		if target := param.One(syntax.PartTarget); target.Valid() {
			if ds := inSight(f, target.Name(), call); len(ds) == 1 && ds[0].from == param {
				return class
			}
		}
	case 2:
		for _, a := range args {
			if a.Kind() != syntax.Argument || a.Label() != "" || a.Attr(syntax.AttrSpread) != "" {
				return syntax.Node{}
			}
		}
		start := q.identity(args[0].One(syntax.PartValue))
		if start.Outcome == Definite && start.Decl == class && q.selfClass(f, args[1].One(syntax.PartValue)) == class {
			return class
		}
	}
	return syntax.Node{}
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
		return id.rewritten(q.rewrites(at, of, name))
	case of.Outcome == Unknown:
		return unknown("what it belongs to is not known")
	case of.space != nil:
		return q.inSpace(of.space, asking{file: q.fileOf(at), name: name, at: at, role: r})
	}
	switch of.Decl.Kind() {
	case syntax.Module:
		other := q.fileOf(of.Decl)
		switch other.rules.ImportPath.By {
		case language.Directory:
			return q.inSpace(q.folder(other), asking{file: other, name: name, at: at, role: r})
		case language.Relative:
			return q.provides(other, name, r, at)
		case language.Module:
			return q.inModule(of.Decl, name, r, at)
		}
		return q.attribute(other, name, q.exported(other, name, r), at)
	case syntax.Class:
		if of.Decl.Attr(syntax.AttrForm) == "namespace" && q.fileOf(of.Decl).rules.ImportPath.By == language.Module {
			return q.inModule(of.Decl, name, r, at)
		}
		steps := q.sided(of.Decl, of.flags&flagItself != 0)
		if f := q.fileOf(at); f.private(name) {
			class := f.enclosingClass(at)
			steps = slices.DeleteFunc(slices.Clone(steps), func(s step) bool { return !s.has(class) })
			if len(steps) == 0 {
				return unknown(absent)
			}
		}
		return q.among(steps, name, r, at, of.flags&flagItself == 0 && (of.from == made || of.from == current && q.alone(of.Decl)))
	}
	return unknown(noMembers)
}

func (q *importing) inSpace(s *space, a asking) Identity {
	var ds []*decl
	for _, p := range s.parts {
		for _, d := range p.file.named(p.node, a.name, a.role) {
			if p.file.shows(d, q.fileOf(a.at)) {
				ds = append(ds, d)
			}
		}
	}
	if len(ds) > 0 {
		return q.naming.pick(ds, a)
	}
	if len(s.parts) > 0 && q.lacks(s.parts[0].file) {
		return unknown(unloaded)
	}
	return unknown(absent)
}

// lacks reports whether a file of the directory of f was not read.
func (p *Program) lacks(f *file) bool {
	return f.rules.ImportPath.By == language.Directory && slices.ContainsFunc(p.unread, func(name string) bool {
		return path.Dir(name) == path.Dir(f.path) && slices.Contains(f.tree.Surface().Extensions, path.Ext(name))
	})
}

// suffixed reports whether an import path can mean a file, going by its suffix.
func suffixed(rule language.ImportPath, name string) bool {
	return slices.ContainsFunc(rule.Suffixes, func(s string) bool { return s != "" && strings.HasSuffix(name, s) })
}

// exported is what a file gives to those that import it.
func (q *importing) exported(f *file, name string, r role) Identity {
	return solve(q.solver, visit{file: f, name: name, role: r, at: f.root}, q.before(f, name), func() Identity { return q.foundIn(f, name, r) })
}

// before is what a file gives for a name while its imports are still followed.
// from . import tax, in the package that holds tax, gives the file.
func (q *importing) before(f *file, name string) Identity {
	id := q.submodule(f, name)
	id.flags &^= flagCertain | flagSilent
	if id.Reason == absent {
		id.flags |= flagSilent
	}
	return id
}

func (q *importing) foundIn(f *file, name string, r role) Identity {
	id, silent := q.lookedUp(f, name, r)
	id.flags &^= flagCertain | flagSilent
	if id.Reason != absent && id.Reason != unsure && q.certainly(f, name, r) {
		id.flags |= flagCertain
	}
	if silent && q.unwritten(f, name) {
		id.flags |= flagSilent
	}
	return id
}

// lookedUp also reports whether all files whose names this one takes are silent
// on the name, or do not have it.
func (q *importing) lookedUp(f *file, name string, r role) (id Identity, silent bool) {
	var wilds, ds []*decl
	if own := f.scopes[f.root]; own != nil {
		for _, d := range own.named(name) {
			if f.holds(d, r) {
				ds = append(ds, d)
			}
		}
		wilds = append(wilds, own.wilds...)
	}
	end := f.final(f.root, name, r)
	if f.ordered() && f.runsBetween(ds) {
		id := q.naming.pick(ds, asking{file: f, name: name, at: f.root, role: r})
		return q.overtaken(f, id, f.lastWilds(wilds, ds), name, r, !end.maybe), false
	}
	if end.spent {
		if sub := q.submodule(f, name); sub.Reason != absent {
			candidates := sub.Candidates
			if sub.Decl.Valid() {
				candidates = []syntax.Node{sub.Decl}
			}
			return unknown(unsure, candidates...), false
		}
		wilds = f.lastWilds(wilds, ds)
	} else if len(end.ds) > 0 {
		id := q.naming.pick(end.ds, asking{file: f, name: name, at: f.root, role: r})
		return q.overtaken(f, id, f.lastWilds(wilds, end.ds), name, r, !end.maybe), false
	} else if id := q.submodule(f, name); id.Reason != absent {
		return id, false
	}
	got := q.supplied(f, wilds, name, r, syntax.Node{})
	if got.ok {
		return got.id, false
	}
	silent = all(got.open, func(s supply) bool { return s.in != nil && s.id.flags&flagSilent != 0 })
	switch {
	case f.tree.HasLoss(), f.dynamic(f.root):
		return unknown(unsure), silent
	case len(got.open) > 0:
		id := q.only(f, got.open, name)
		if id.Outcome != Unknown {
			return id, false
		}
		return unknown(unsure, id.Candidates...), silent
	}
	return unknown(absent), silent
}

// submodule is a file or directory inside a package, if f is the file that
// stands for the package.
func (p *Program) submodule(f *file, name string) Identity {
	rule := f.rules.ImportPath
	if rule.By == language.Package && slices.Contains(rule.Suffixes, "/"+path.Base(f.path)) {
		if got := p.paths.under(rule, path.Dir(f.path), name); !got.none() {
			return p.found(f, name, got)
		}
	}
	return unknown(absent)
}

// holdsAny reports whether a name without an object can have a value that no
// declaration in the file gives it. A function that computes the members of a
// module answers m.name, and not the name inside the module.
func (q *importing) holdsAny(f *file) bool {
	return f.tables[f.root]
}

// dynamic reports whether a file or class can have names that nobody declared.
func (f *file) dynamic(n syntax.Node) bool {
	return f.tables[n] || slices.ContainsFunc(f.rules.MemberDynamic, func(name string) bool { return len(f.named(n, name, anySpace)) > 0 })
}

// private reports whether only the class around a name can use it.
func (f *file) private(name string) bool {
	mark := f.rules.MemberPrivate
	return mark != "" && strings.HasPrefix(name, mark) && !strings.HasSuffix(name, mark)
}

// among finds a member along the lineage of a class. An object can also hold
// one that a method assigns.
func (q *kinship) among(steps []step, name string, r role, at syntax.Node, object bool) Identity {
	f := q.fileOf(at)
	ds, open := q.search(steps, name, r, at)
	switch {
	case len(open) == 0 && len(ds) > 0:
		assumed := leaning(steps, ds[0].home)
		ds, writes := q.replacedBy(steps, ds, name, object)
		return q.naming.pick(ds, asking{file: f, name: name, at: at, role: r}).rewritten(writes).assuming(assumed)
	case len(open) == 0:
		for _, s := range steps {
			if slices.ContainsFunc(s.parts, func(p part) bool { return p.file.dynamic(p.node) }) {
				return unknown(unsure)
			}
		}
		return unknown(absent)
	}
	f = q.fileOf(steps[0].at)
	if id, ok := q.listed(f, open[0].Identity, name); ok {
		// An inherited member can change on the external base itself.
		return id.rewritten(q.naming.rewrites(at, open[0].Identity, name))
	}
	if f.rules.MemberPromotes == language.Embedded && len(open) == 1 && len(ds) == 0 && open[0].Outcome == External {
		return open[0].member(name)
	}
	id := unknown(fromBase)
	for _, d := range ds {
		id.Candidates = append(id.Candidates, d.node())
	}
	return id
}

// replacedBy separates what a class declares from what methods assign to their
// object. One of exactly this class gets the value that the constructor always
// gives it, and one of a class below can have another constructor. Any
// other assignment may have replaced what the class declares.
func (q *kinship) replacedBy(steps []step, ds []*decl, name string, object bool) (kept []*decl, writes []syntax.Node) {
	var body []*decl
	for _, d := range ds {
		if !d.said().Valid() || d.said().Kind() != syntax.Member {
			body = append(body, d)
		}
	}
	if len(body) == 0 || slices.ContainsFunc(body, func(d *decl) bool { return d.holdsValue() || d.kind == field }) {
		return ds, nil
	}
	if !q.fileOf(body[0].node()).swaps() {
		return body, nil
	}
	var set []*decl
	for _, s := range steps {
		for _, p := range s.parts {
			set = append(set, q.assignedTo(p, name)...)
		}
	}
	if object && slices.ContainsFunc(set, func(d *decl) bool { return !d.conditional(syntax.Node{}) }) &&
		all(set, func(d *decl) bool { return q.constructs(steps, d.said()) }) &&
		all(body, func(d *decl) bool { return len(d.node().All(syntax.PartAnnotations)) == 0 }) {
		return set, nil
	}
	return body, saidBy(set)
}

// constructs reports whether a node is in the constructor that runs for a class.
func (q *kinship) constructs(steps []step, n syntax.Node) bool {
	for n = n.Parent(); n.Valid() && n.Kind() != syntax.Function && n.Kind() != syntax.Lambda; {
		n = n.Parent()
	}
	by := q.fileOf(steps[0].at).rules.Construct.Constructor
	if !n.Valid() || by == "" || n.Name() != by {
		return false
	}
	ds, open := q.search(steps, by, functionSpace, n)
	return len(open) == 0 && len(ds) == 1 && ds[0].node() == n
}

// assignedTo lists the assignments to a member of the object of a class.
func (q *kinship) assignedTo(p part, name string) []*decl {
	var out []*decl
	for _, d := range p.file.members[name] {
		if d.said().Kind() == syntax.Member && q.selfClass(p.file, d.said().One(syntax.PartObject)) == p.node {
			out = append(out, d.at(p.node))
		}
	}
	return out
}

func (d *decl) at(home syntax.Node) *decl {
	one := *d
	one.home = home
	return &one
}

// own lists what a class itself declares for a name and a file can see: in its
// body, in another declaration that adds to it, or by an assignment to its object.
// open reports uncertain applicability or a possible unseen default.
func (q *kinship) own(parts []part, name string, r role, at syntax.Node) (out []*decl, open bool) {
	for _, p := range parts {
		for _, d := range p.file.named(p.node, name, r) {
			if d.kind != typeParameter && !(d.kind == class && d.header) {
				out = append(out, d)
			}
		}
		out = append(out, q.assignedTo(p, name)...)
	}
	// Keep all competing implementations at the same priority. Source order
	// cannot establish which base is in scope or which type arguments apply.
	var supplied []*decl
	var uncertain bool
	for _, a := range q.added(parts, name) {
		if a.kind == class {
			ds := a.file.named(a.node(), name, r)
			if base := a.node().One(syntax.PartBases); base.Valid() {
				// Each implementation overrides only its own base's default.
				if len(ds) == 0 {
					if id := q.identity(base); id.Outcome == Definite && id.Decl.Valid() && id.Decl.Kind() == syntax.Class {
						ds = q.fileOf(id.Decl).named(id.Decl, name, r)
					} else if id.Outcome != External || id.onReceiver() || len(id.Assumed)+len(id.Writes) != 0 ||
						!slices.Contains(a.file.rules.MemberSelf.RequiredOnly, id.FullName()) {
						open = true
					}
				}
				supplied = append(supplied, ds...)
			} else {
				for _, d := range ds {
					if d.kind == function && !q.accessible(d, at) {
						uncertain = true
					}
				}
				out = append(out, ds...)
			}
			if len(ds) != 0 && !a.applies(parts) {
				uncertain = true
			}
		} else if a.name == name && a.file.holds(a.decl, r) {
			out = append(out, a.decl.at(parts[0].node))
		}
	}
	if len(supplied) != 0 || open {
		if !uncertain && directWins(out, supplied, at, open) {
			open = false
		} else {
			out = append(out, supplied...)
		}
	}
	to := q.fileOf(at)
	return slices.DeleteFunc(out, func(d *decl) bool { return !q.fileOf(d.node()).shows(d, to) }), open || uncertain
}

// Resolving the owner does not prove the implementation's type arguments
// or bounds. A specialization can also hide behind a non-generic alias.
func (a *added) applies(parts []part) bool {
	return !a.typ().One(syntax.PartArguments).Valid() && !slices.ContainsFunc(parts, func(p part) bool {
		return p.node.One(syntax.PartTypeParameters).Valid()
	})
}

// An accessible direct method wins at the same receiver step.
func directWins(direct, supplied []*decl, at syntax.Node, open bool) bool {
	if len(direct) != 1 {
		return false
	}
	d := direct[0]
	if d.kind != function {
		return true
	}
	if !d.home.One(syntax.PartExtends).Valid() || d.conditional(at) {
		return false
	}
	if at.Kind() == syntax.Member && at.Has(syntax.IsStatic) {
		return true // An associated path has no receiver adjustments.
	}
	step := func(fn syntax.Node) string {
		receiver := fn.One(syntax.PartReceiver)
		if !receiver.Valid() || receiver.One(syntax.PartType).Valid() {
			return ""
		}
		return receiver.Attr(syntax.AttrBy)
	}
	by := step(d.node())
	return !open && by != "" && all(supplied, func(other *decl) bool { return step(other.node()) == by })
}

// added lists declarations elsewhere that extend a class. A named lookup
// needs only that member and declarations that can add a whole set of members.
func (q *kinship) added(parts []part, member string) []*added {
	if len(parts) == 0 || len(q.extends) == 0 {
		return nil
	}
	name := parts[0].file.style().lastComponent(parts[0].node.Name())
	if name == "" {
		return nil
	}
	var out []*added
	for _, a := range q.extends[name] {
		if member != "" && a.kind != class && a.name != member {
			continue
		}
		if id := q.identity(a.typ()); slices.ContainsFunc(parts, func(p part) bool { return p.node == id.Decl }) {
			out = append(out, a)
		}
	}
	return out
}

// selfClass is the class whose object a name stands for inside a method, or
// not Valid.
func (q *kinship) selfClass(f *file, n syntax.Node) syntax.Node {
	if !n.Valid() || n.Kind() != syntax.Name {
		return syntax.Node{}
	}
	if f.isSelf(n) {
		class := f.enclosingClass(n)
		if class.Valid() && class.One(syntax.PartExtends).Valid() {
			of := q.identity(class.One(syntax.PartExtends))
			if of.Outcome != Definite || of.Decl.Kind() != syntax.Class {
				return syntax.Node{}
			}
			return of.Decl
		}
		return class
	}
	if !f.rules.MemberSelf.FirstParameter {
		return syntax.Node{}
	}
	ds := inSight(f, n.Name(), n)
	if len(ds) != 1 || ds[0].kind != parameter {
		return syntax.Node{} // or it was given another value
	}
	fn := ds[0].home
	if class := f.homeOf(fn); fn.Kind() == syntax.Function && class.Kind() == syntax.Class && !q.unbound(f, fn) &&
		first(fn.All(syntax.PartParameters)) == ds[0].from {
		return class
	}
	return syntax.Node{}
}

// StaticAnnotation reports whether annotation a resolves to a static-method
// annotation declared in rules.MemberSelf.Static (such as builtins.staticmethod).
func StaticAnnotation(rules *language.Rules, identity func(syntax.Node) Identity, a syntax.Node) bool {
	value := a.One(syntax.PartValue)
	return value.Valid() && value.Kind() != syntax.Call &&
		slices.Contains(rules.MemberSelf.Static, identity(value).FullName())
}

// unbound reports whether a function in a class body gets no object.
func (q *kinship) unbound(f *file, fn syntax.Node) bool {
	return fn.Has(syntax.IsStatic) || slices.ContainsFunc(fn.All(syntax.PartAnnotations), func(a syntax.Node) bool {
		return StaticAnnotation(f.rules, q.identity, a)
	})
}

// static reports whether a declaration in a class belongs to the class itself
// and not to its objects.
func (f *file) static(d *decl) bool {
	if d.said().Valid() && d.said().Kind() == syntax.Member {
		return f.staticAt(d.said())
	}
	return d.from.Has(syntax.IsStatic) || d.node().Has(syntax.IsStatic)
}

// staticAt reports whether the current object at a node is the class itself.
func (f *file) staticAt(n syntax.Node) bool {
	for n = n.Parent(); n.Valid() && n.Kind() != syntax.Module; n = n.Parent() {
		switch n.Kind() {
		case syntax.Function:
			return n.Has(syntax.IsStatic)
		case syntax.Field:
			return n.Has(syntax.IsStatic)
		case syntax.Class:
			return true
		}
	}
	return false
}
