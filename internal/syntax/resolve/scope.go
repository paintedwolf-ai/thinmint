package resolve

import (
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
}

func (d *decl) binding(rules *language.Rules) Binding {
	home := d.home
	if rules.ScopeRedeclares == language.New && d.from.Kind() == syntax.Binding {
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
	added    []*decl               // functions and classes that add members to another type
	assigned map[string][]*decl    // assignments to names, where assigning does not declare
	members  map[string][]*decl    // assignments to members, by the member's name
	globals  []*decl
	classes  []syntax.Node

	late     []func() // names whose owner is known only once the whole file is read
	excluded bool     // no build has the file

	exportList func() (names []string, constant bool)
}

// place is where a node stands.
type place struct{ block, function, class syntax.Node }

type walker struct{ *file }

func newFile(t *syntax.Tree) *file {
	f := &file{
		tree: t, path: t.Path(), rules: &t.Surface().Rules, root: t.Root(),
		scopes: map[syntax.Node]*scope{}, exports: map[string]*decl{}, said: map[syntax.Node]*decl{}, assigned: map[string][]*decl{}, members: map[string][]*decl{},
	}
	walker{f}.visit(f.root, place{f.root, f.root, syntax.Node{}})
	for _, add := range f.late {
		add()
	}
	f.excluded = f.left()
	f.exportList = sync.OnceValues(f.readExports)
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
		for _, e := range n.All(syntax.PartCaptures) {
			if key := e.One(syntax.PartKey); key.Valid() { // [n = f()] is a variable of its own
				w.targets(key, &decl{from: e, home: n, value: e.One(syntax.PartValue), header: true})
			}
		}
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
		if at.block.Kind() == syntax.Branch && at.block.Attr(syntax.AttrDecided) == "build" {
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
		w.targets(n.One(syntax.PartPattern), &decl{from: n, home: w.home("", at), compares: true})
		w.children(n, at)
	case syntax.Call:
		if callee := n.One(syntax.PartCallee); callee.Valid() && callee.Kind() == syntax.Name && w.rules.ImportCalls[callee.Name()] != "" {
			w.loads = append(w.loads, n)
		}
		w.children(n, at)
	default:
		w.children(n, at)
	}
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
		(w.rules.ImportPath.By == language.Declared || w.textual() || !w.isSelf(receiver.One(syntax.PartTarget)))
	if extends {
		d.typ = receiver.One(syntax.PartType)
		w.added = append(w.added, d)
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
		w.added = append(w.added, d)
	} else {
		w.add(d)
	}
	w.classes = append(w.classes, n)
	inner := place{n, n, n}
	w.parameters(n, inner)
	w.children(n, inner)
	if n.Has(syntax.IsUnscoped) && !isNamespace(n) && w.scopes[n] != nil {
		around := w.scope(w.home("", at))
		for name, ds := range w.scopes[n].names {
			around.names[name] = append(around.names[name], ds...)
		}
	}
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
	for _, arm := range n.All(syntax.PartArms) {
		inner := w.nested(arm, at)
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
