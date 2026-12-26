package resolve

import (
	"slices"
	"strings"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

type declKind uint8

const (
	variable declKind = iota
	constant
	parameter
	typeParameter
	field
	function
	class
	imported
	removal
	alias   // another name for a function of the class
	reworks // a call that may put something else in place of a function
)

// decl is one place that gives a name a meaning. A variable has one for each
// assignment, if assigning declares.
type decl struct {
	kind    declKind
	name    string
	node    syntax.Node // what an identity reports
	said    syntax.Node // the node that states the name
	from    syntax.Node // the construct that declares it
	home    syntax.Node // the node that owns the name
	value   syntax.Node // what the whole name is given; not Valid if it is only a part or not known
	typ     syntax.Node // the type it states
	whole   syntax.Node // the value that this name gets a part of
	keys    []string    // the names that lead to that part
	entered syntax.Node // the resource whose opening gives the value
	nth     int         // or its place among several results, from 1
	entry   syntax.Node // for an import that lists names
	macro   bool
	// compares says that a pattern may compare with a constant of this name.
	compares bool
	// header says that the name is seen in the whole declaration and is no member.
	header bool
	// both says that a function belongs to the objects and to the class itself.
	both bool
}

func (d *decl) binding(rules *language.Rules) Binding {
	home := d.home
	if rules.ScopeRedeclares == language.New && (d.from.Kind() == syntax.Binding || d.from.Has(syntax.IsBindsAfter)) {
		home = d.from
	}
	return Binding{Scope: home, Name: d.name}
}

// scope holds what one node declares.
type scope struct {
	names map[string][]*decl
	wilds []*decl                    // wildcard imports, in order
	moved map[string]language.Choice // names that live in the module or an enclosing function
}

// file is a tree with what it declares. Nothing in it depends on other files.
type file struct {
	tree     *syntax.Tree
	path     string
	rules    *language.Rules
	root     syntax.Node
	scopes   map[syntax.Node]*scope
	said     map[syntax.Node]*decl // the declaration that a name or pattern makes
	imports  []*decl               // every import, in order
	loads    []syntax.Node         // calls to a function that may load a file
	exports  map[string]*decl      // names that the file only passes on
	passes   []*decl               // wildcard imports that the file only passes on
	whole    []*decl               // assignments to what the file gives as a whole
	apart    bool                  // the short name of that object was given another value
	joined   bool                  // both names were given the same value
	added    []*decl               // functions and classes that add members to another type
	assigned map[string][]*decl    // assignments to names, where assigning does not declare
	blocked  map[string][]*decl    // functions of blocks, where a script gives them to the names around as well
	members  map[string][]*decl    // assignments to members, by the member's name
	globals  []*decl
	classes  []syntax.Node
	mixes    map[syntax.Node][]mix // types whose members a class takes in
	singles  map[string]bool       // names of objects that get members of their own
	refined  []string              // members that a file changes for those that ask for it
	refines  bool                  // it asks for them

	late     []func() // names whose owner is known only once the whole file is read
	excluded bool     // no build has the file

	tables     map[syntax.Node]bool // modules and classes that may get names which no source states
	exportList func() (names []string, constant bool)
	calls      func() callList
	owned      func() map[owner][]*decl
}

// place is where a node stands.
type place struct{ block, function, class syntax.Node }

type walker struct{ *file }

func newFile(t *syntax.Tree) *file {
	f := &file{
		tree: t, path: t.Path(), rules: &t.Surface().Rules, root: t.Root(),
		scopes: map[syntax.Node]*scope{}, mixes: map[syntax.Node][]mix{}, singles: map[string]bool{}, exports: map[string]*decl{}, said: map[syntax.Node]*decl{}, assigned: map[string][]*decl{}, blocked: map[string][]*decl{}, members: map[string][]*decl{}, tables: map[syntax.Node]bool{},
	}
	walker{f}.visit(f.root, place{f.root, f.root, syntax.Node{}})
	for _, add := range f.late {
		add()
	}
	f.assigns()
	if f.excluded = builds(f.rules.BuildNames).leaves(f.root) || f.ignored(); !f.excluded && len(f.rules.BuildNames) > 0 {
		f.prune()
	}
	f.exportList = sync.OnceValues(f.readExports)
	f.calls = sync.OnceValue(func() callList { return listCalls(f.root, f.rules) })
	f.owned = sync.OnceValue(f.listOwned)
	return f
}

func (f *file) scope(n syntax.Node) *scope {
	s := f.scopes[n]
	if s == nil {
		s = &scope{names: map[string][]*decl{}}
		f.scopes[n] = s
	}
	return s
}

// add declares a name in its scope, or in the one that the scope says it lives in.
func (w walker) add(d *decl) {
	if s := w.scopes[d.home]; s != nil {
		switch home := d.home; s.moved[d.name] {
		case language.Module:
			d.home = w.root
		case language.Function:
			w.late = append(w.late, func() {
				d.home = w.declaring(d.name, home.Parent(), home, class)
				w.file.add(d)
			})
			return
		}
	}
	w.file.add(d)
}

func (f *file) add(d *decl) {
	if d.name == "" {
		return
	}
	if d.said.Valid() {
		f.said[d.said] = d
	}
	if d.kind == function && d.home.Kind() == syntax.Block && len(f.rules.ScopeHoists.Owns) > 0 {
		f.blocked[d.name] = append(f.blocked[d.name], d)
	}
	s := f.scope(d.home)
	s.names[d.name] = append(s.names[d.name], d)
	if key := f.folded(d.kind, d.name); key != d.name {
		s.names[key] = append(s.names[key], d)
	}
}

// folded is the key of a name in a space that ignores case. No source can write it.
func (f *file) folded(kind declKind, name string) string {
	word := map[declKind]language.Choice{function: language.Function, class: language.Class}[kind]
	for _, c := range f.rules.NameCase {
		if c == word || kind == function && c == language.Method {
			return "\x00" + strings.ToLower(name)
		}
	}
	return name
}

func (w walker) children(n syntax.Node, at place) {
	for _, c := range n.Children() {
		w.visit(c, at)
	}
}

func (w walker) visit(n syntax.Node, at place) {
	switch n.Kind() {
	case syntax.Function:
		w.function(n, at)
	case syntax.Lambda:
		inner := place{n, n, at.class}
		if own := n.One(syntax.PartName); own.Valid() {
			w.add(&decl{kind: function, name: own.Name(), node: n, from: n, home: n, header: true})
		}
		w.parameters(n, inner)
		w.children(n, inner)
	case syntax.Class:
		w.class(n, at)
	case syntax.Field:
		if at.class.Valid() && (at.block == at.class || w.ordered() && at.function == at.class) {
			w.add(&decl{kind: field, name: n.Name(), node: n, from: n, home: at.class, value: n.One(syntax.PartValue), typ: n.One(syntax.PartType)})
		}
		w.children(n, at)
	case syntax.Import:
		w.imported(n, at)
	case syntax.Binding:
		w.binding(n, at)
		w.children(n, at)
	case syntax.Loop:
		w.loop(n, at)
	case syntax.Comprehension, syntax.Resource:
		w.children(n, w.nested(n, at))
	case syntax.Block:
		if up := n.Parent(); w.rules.ScopeRedeclares == language.Reuses && at.block == up && at.function == up && up.One(syntax.PartBody) == n {
			w.children(n, at) // the parameters and the body share one scope
			return
		}
		if up := at.block; up.Kind() == syntax.Branch && (up.Attr(syntax.AttrDecided) == "build" || n.Parent().Kind() == syntax.Arm && n.Parent().Parent() == up) {
			w.children(n, at)
			return
		}
		w.children(n, w.nested(n, at))
	case syntax.Branch:
		w.branch(n, at)
	case syntax.Handler:
		inner := w.nested(n, at)
		w.targets(n.One(syntax.PartTarget), &decl{from: n, home: w.home("", inner), typ: only(n.All(syntax.PartTypes))})
		w.children(n, inner)
	case syntax.Conversion:
		from := n
		// A fresh binding after the branch cannot be read by its initializer or its alternative.
		if arm := n.Parent(); w.rules.ScopeRedeclares == language.New && arm.Valid() && arm.Kind() == syntax.Arm && arm.Parent().Has(syntax.IsBindsAfter) {
			from = arm.Parent()
		}
		w.targets(n.One(syntax.PartPattern), &decl{from: from, home: w.home("", at), compares: true})
		w.children(n, at)
	case syntax.Name:
		if w.reopens() && w.rules.MemberCalls[n.Name()] == language.Both && at.function.Kind() == syntax.Class && n.Parent().Kind() != syntax.Call {
			w.late = append(w.late, func() { w.shared(at.function, n, nil) })
		}
	case syntax.Call:
		if callee := n.One(syntax.PartCallee); callee.Valid() && callee.Kind() == syntax.Name && w.rules.ImportCalls[callee.Name()] != "" {
			w.loads = append(w.loads, n)
		}
		w.table(n, at)
		w.reshapes(n, at)
		w.children(n, at)
	default:
		w.children(n, at)
	}
}

// table notes a call that gives the names around it as a table, unless it is only
// read there, or that runs a text. The names that they add can be any.
func (w walker) table(n syntax.Node, at place) {
	of, rule := at.function, w.rules.ScopeTable
	name, given := lastName(n.One(syntax.PartCallee)), len(n.All(syntax.PartArguments))
	switch {
	case slices.Contains(rule.File, name) && given == 0:
		of = w.root
	case slices.Contains(rule.Around, name) && given == 0:
	case slices.Contains(rule.Runs, name) && given == 1:
	default:
		return
	}
	switch up := n.Parent(); up.Kind() {
	case syntax.OperatorNode:
		if ops := up.Ops(); len(ops) == 1 && (ops[0] == syntax.OpIn || ops[0] == syntax.OpNotIn || ops[0] == syntax.OpEq || ops[0] == syntax.OpNe) {
			return
		}
	case syntax.Index:
		if by, _ := target(up); !by.Valid() {
			return
		}
	}
	w.tables[of] = true
}

func only(nodes []syntax.Node) syntax.Node {
	if len(nodes) == 1 {
		return nodes[0]
	}
	return syntax.Node{}
}

// nested gives a node names of its own.
func (w walker) nested(n syntax.Node, at place) place {
	at.block = n
	return at
}

// home is the node that owns a name declared at a place.
func (w walker) home(scope string, at place) syntax.Node {
	switch {
	case scope == "module":
		return w.root
	case scope == "function", scope == "" && w.rules.ScopeLocals == language.Function:
		return at.function
	}
	return at.block
}

func (w walker) function(n syntax.Node, at place) {
	d := &decl{kind: function, name: n.Name(), node: n, from: n, home: w.home("", at), macro: n.Attr(syntax.AttrSpace) == "macro"}
	receiver := n.One(syntax.PartReceiver)
	extends := receiver.Valid() && receiver.One(syntax.PartType).Valid() &&
		(w.rules.ImportPath.By == language.Declared || !w.isSelf(receiver.One(syntax.PartTarget)))
	if extends {
		d.typ = receiver.One(syntax.PartType)
		w.added = append(w.added, d)
	}
	if at.function.Kind() == syntax.Function && w.reopens() {
		d.home = w.instance(at)
	}
	if !extends || at.class.Valid() || w.rules.ImportPath.By == language.Declared {
		w.add(d)
	}
	inner := place{n, n, at.class}
	if receiver.Valid() {
		w.targets(receiver.One(syntax.PartTarget), &decl{kind: parameter, node: receiver, from: receiver, home: n, typ: receiver.One(syntax.PartType)})
		if w.rules.ScopeReceiver == language.Declares {
			w.receiver(receiver.One(syntax.PartType), n)
		}
	}
	w.parameters(n, inner)
	w.children(n, inner)
}

// receiver declares the type parameters that the type of a receiver names.
func (w walker) receiver(t, fn syntax.Node) {
	if t.Valid() && t.Attr(syntax.AttrForm) == "pointer" {
		t = first(t.All(syntax.PartArguments))
	}
	if !t.Valid() {
		return
	}
	for _, a := range t.All(syntax.PartArguments) {
		if name := a.One(syntax.PartName); name.Valid() && name.Kind() == syntax.Name {
			w.add(&decl{kind: typeParameter, name: name.Name(), node: name, said: name, from: name, home: fn, header: true})
		}
	}
}

func (f *file) isSelf(n syntax.Node) bool {
	if !n.Valid() || n.Kind() != syntax.Name {
		return false
	}
	for _, name := range f.rules.MemberSelf.Names {
		if n.Name() == name {
			return true
		}
	}
	return false
}

func (w walker) parameters(n syntax.Node, at place) {
	for _, p := range n.All(syntax.PartTypeParameters) {
		if p.Kind() == syntax.Parameter {
			w.targets(p.One(syntax.PartTarget), &decl{kind: typeParameter, node: p, from: p, home: n, typ: p.One(syntax.PartType), header: true})
		}
	}
	for _, p := range n.All(syntax.PartParameters) {
		if p.Kind() != syntax.Parameter {
			continue
		}
		d := &decl{kind: parameter, node: p, from: p, home: n, typ: p.One(syntax.PartType), header: true}
		if n.Kind() == syntax.Class && p.Has(syntax.IsMember) {
			d.kind, d.header = field, false
		}
		w.targets(p.One(syntax.PartTarget), d)
	}
}

func (w walker) class(n syntax.Node, at place) {
	d := &decl{kind: class, name: n.Name(), node: n, from: n, home: w.home("", at)}
	if n.Attr(syntax.AttrForm) == "extension" {
		d.typ = n.One(syntax.PartExtends)
		if w.reopens() && at.class.Valid() && w.isSelf(d.typ.One(syntax.PartName)) {
			w.children(n, place{n, at.class, at.class})
			return
		}
		if name := lastName(d.typ); w.reopens() && !capital(name) {
			w.singles[name] = true
		}
		w.added = append(w.added, d)
	} else {
		w.add(d)
	}
	w.classes = append(w.classes, n)
	inner := place{n, n, n}
	w.parameters(n, inner)
	w.children(n, inner)
}

func (w walker) loop(n syntax.Node, at place) {
	inner := w.nested(n, at)
	home := w.home("", inner)
	if at.block.Kind() == syntax.Comprehension {
		inner, home = at, at.block
	}
	target := n.One(syntax.PartTarget)
	switch {
	case !target.Valid() || target.Kind() == syntax.Binding:
	case target.Kind() == syntax.Entry: // a key and an item
		w.targets(target.One(syntax.PartKey), &decl{from: n, home: home})
		w.targets(target.One(syntax.PartValue), &decl{from: n, home: home})
	default:
		w.targets(target, &decl{from: n, home: home})
	}
	w.children(n, inner)
}

// branch gives each arm its names. The arms of a branch that the build decides
// declare names around it.
func (w walker) branch(n syntax.Node, at place) {
	if n.Attr(syntax.AttrDecided) == "build" {
		for _, arm := range n.All(syntax.PartArms) {
			body := arm.One(syntax.PartBody)
			if arm.Kind() != syntax.Arm || body.Kind() != syntax.Block {
				w.visit(arm, at)
				continue
			}
			w.optional(arm.One(syntax.PartTest), at)
			w.children(body, at)
		}
		return
	}
	outer := w.nested(n, at)
	w.optional(n.One(syntax.PartSubject), outer)
	// Arms that all run on into the next share one scope.
	one := all(n.All(syntax.PartArms), func(a syntax.Node) bool { return a.Has(syntax.IsFalls) })
	for _, arm := range n.All(syntax.PartArms) {
		inner := w.nested(arm, at)
		if one {
			inner = w.nested(n, at)
		}
		tests := inner
		if n.Has(syntax.IsBindsAfter) {
			tests = at
		}
		for _, p := range arm.All(syntax.PartPatterns) {
			w.targets(p, &decl{from: arm, home: w.home("", tests), compares: true})
		}
		for _, c := range arm.Children() {
			if c == arm.One(syntax.PartBody) {
				w.visit(c, inner)
			} else {
				w.visit(c, tests)
			}
		}
	}
	for _, c := range n.All(syntax.PartUnread) {
		w.visit(c, at)
	}
}

func (w walker) optional(n syntax.Node, at place) {
	if n.Valid() {
		w.visit(n, at)
	}
}

// InstanceField reports whether every declaration of the binding is an
// instance field that requires a receiver.
func (p *Program) InstanceField(b Binding) bool {
	if !b.Scope.Valid() || b.Scope.Kind() != syntax.Class {
		return false
	}
	f := p.fileOf(b.Scope)
	if f.rules.ScopeMembers != language.Qualified {
		return false
	}
	scope := f.scopes[b.Scope]
	if scope == nil {
		return false
	}
	ds := scope.names[b.Name]
	return len(ds) > 0 && all(ds, func(d *decl) bool { return d.kind == field && d.node.Kind() == syntax.Field && !f.static(d) })
}
