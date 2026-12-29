package resolve

import (
	"slices"
	"sort"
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
	name     string
	via      *projection
	from     syntax.Node     // the construct that declares it
	home     syntax.Node     // may belong to a different tree for an applied method
	nodePos  syntax.Position // what an identity reports
	saidPos  syntax.Position // the node that states the name
	valuePos syntax.Position // what the whole name is given, when known
	typPos   syntax.Position // the type it states
	kind     declKind
	macro    bool
	// compares says that a pattern may compare with a constant of this name.
	compares bool
	// header says that the name is seen in the whole declaration and is no member.
	header bool
}

// Local positions remain relative to the declaring construct even when
// a copy of the declaration acquires another owner.
func (d *decl) node() syntax.Node  { return d.from.Tree().At(d.nodePos) }
func (d *decl) said() syntax.Node  { return d.from.Tree().At(d.saidPos) }
func (d *decl) value() syntax.Node { return d.from.Tree().At(d.valuePos) }
func (d *decl) typ() syntax.Node   { return d.from.Tree().At(d.typPos) }

// A projection describes a name supplied indirectly by a value.
type projection struct {
	whole   syntax.Node // the value that this name gets a part of
	keys    []string    // the names that lead to that part
	entered syntax.Node // the resource whose opening gives the value
	nth     int         // or its place among several results, from 1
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
	small []*decl                    // local declarations grouped by name when names is nil
	wilds []*decl                    // wildcard imports, in order
	moved map[string]language.Choice // names that live in the module or an enclosing function
}

// Bound linear work by the number of declarations, even when all have the
// same name. Imports need the map because linking can rename them.
func (s *scope) insert(d *decl) {
	const smallLimit = 8
	if s.names == nil {
		if d.kind != imported && len(s.small) < smallLimit {
			i := len(s.small)
			for i > 0 && s.small[i-1].name > d.name {
				i--
			}
			s.small = slices.Insert(s.small, i, d)
			return
		}
		s.names = map[string][]*decl{}
		for _, prev := range s.small {
			s.names[prev.name] = append(s.names[prev.name], prev)
		}
		s.small = nil
	}
	s.names[d.name] = append(s.names[d.name], d)
}

func (s *scope) rename(d *decl, name string) {
	s.names[d.name] = slices.DeleteFunc(s.names[d.name], func(other *decl) bool { return other == d })
	d.name = name
	s.insert(d)
}

func (s *scope) named(name string) []*decl {
	if s.names != nil {
		return s.names[name]
	}
	for key, ds := range s.groups {
		if key == name {
			return ds
		}
	}
	return nil
}

// selectDecl adds declarations in index order. Until the first omission,
// borrow the prefix with no spare capacity so append cannot write into it.
func selectDecl(out, group []*decl, i int) []*decl {
	if len(out) == i {
		return slices.Clip(group[:i+1])
	}
	return append(out, group[i])
}

// Each group is borrowed in declaration order.
func (s *scope) groups(yield func(string, []*decl) bool) {
	for name, ds := range s.names {
		if !yield(name, ds) {
			return
		}
	}
	for rest := s.small; len(rest) > 0; {
		name := rest[0].name
		end := 1
		for end < len(rest) && rest[end].name == name {
			end++
		}
		if !yield(name, rest[:end:end]) {
			return
		}
		rest = rest[end:]
	}
}

func (s *scope) remove(skip func(*decl) bool) {
	s.small = slices.DeleteFunc(s.small, skip)
	for name, ds := range s.names {
		s.names[name] = slices.DeleteFunc(ds, skip)
	}
}

// file is a tree with what it declares. Nothing in it depends on other files.
type file struct {
	tree     *syntax.Tree
	path     string
	rules    *language.Rules
	root     syntax.Node
	scopes   map[syntax.Node]*scope
	sites    []*decl            // declarations indexed by the position of the name or pattern
	imports  []*decl            // every import, in order
	loads    []syntax.Node      // calls to a function that may load a file
	exports  map[string]*decl   // names that the file only passes on
	passes   []*decl            // wildcard imports that the file only passes on
	whole    []*decl            // assignments to what the file gives as a whole
	apart    bool               // the short name of that object was given another value
	joined   bool               // both names were given the same value
	added    []*decl            // functions and classes that add members to another type
	assigned map[string][]*decl // assignments to names, where assigning does not declare
	blocked  map[string][]*decl // functions of blocks, where a script gives them to the names around as well
	members  map[string][]*decl // assignments to members, by the member's name
	classes  []syntax.Node

	late     []func() // names whose owner is known only once the whole file is read
	excluded bool     // no build has the file

	tables         map[syntax.Node]bool // modules and classes that may get names which no source states
	exportList     func() (names []string, constant bool)
	calls          func() callList
	owned          func() map[owner][]*decl
	externalImport func(syntax.Node) bool
}

// place is where a node stands.
type place struct{ block, function, class syntax.Node }

type walker struct{ *file }

func newFile(t *syntax.Tree) *file {
	f := &file{
		tree: t, path: t.Path(), rules: &t.Surface().Rules, root: t.Root(),
		scopes: map[syntax.Node]*scope{}, exports: map[string]*decl{}, assigned: map[string][]*decl{}, blocked: map[string][]*decl{}, members: map[string][]*decl{}, tables: map[syntax.Node]bool{},
	}
	walker{f}.visit(f.root, place{f.root, f.root, syntax.Node{}})
	for _, add := range f.late {
		add()
	}
	f.orderSites()
	f.assigns()
	if f.excluded = WithTests.leaves(f.root) || f.ignored(); !f.excluded && len(f.rules.BuildNames) > 0 {
		f.prune()
	}
	f.exportList = sync.OnceValues(f.readExports)
	f.calls = sync.OnceValue(f.listCalls)
	f.owned = sync.OnceValue(f.listOwned)
	return f
}

func (f *file) recordSite(d *decl) {
	if d.saidPos != (syntax.Position{}) {
		f.sites = append(f.sites, d)
	}
}

// Delayed bindings can arrive out of order. Keep the last declaration at a
// repeated site visible by preserving insertion order and searching past ties.
func (f *file) orderSites() {
	slices.SortStableFunc(f.sites, func(a, b *decl) int { return a.saidPos.Compare(b.saidPos) })
}

func (f *file) saidAt(n syntax.Node) *decl {
	pos := f.tree.Position(n)
	if pos == (syntax.Position{}) {
		return nil
	}
	i := sort.Search(len(f.sites), func(i int) bool { return f.sites[i].saidPos.Compare(pos) > 0 })
	if i > 0 && f.sites[i-1].saidPos == pos {
		return f.sites[i-1]
	}
	return nil
}

func (f *file) scope(n syntax.Node) *scope {
	s := f.scopes[n]
	if s == nil {
		s = &scope{}
		if !local(Binding{Scope: n}) {
			s.names = map[string][]*decl{}
		}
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
	f.recordSite(d)
	if d.kind == function && d.home.Kind() == syntax.Block && len(f.rules.ScopeHoists.Owns) > 0 {
		f.blocked[d.name] = append(f.blocked[d.name], d)
	}
	f.scope(d.home).insert(d)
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
			w.add(&decl{kind: function, name: own.Name(), nodePos: w.tree.Position(n), from: n, home: n, header: true})
		}
		w.parameters(n, inner)
		w.children(n, inner)
	case syntax.Class:
		w.class(n, at)
	case syntax.Field:
		if at.class.Valid() && (at.block == at.class || w.ordered() && at.function == at.class) {
			w.add(&decl{kind: field, name: n.Name(), nodePos: w.tree.Position(n), from: n, home: at.class, valuePos: w.tree.Position(n.One(syntax.PartValue)), typPos: w.tree.Position(n.One(syntax.PartType))})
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
		w.targets(n.One(syntax.PartTarget), &decl{from: n, home: w.home("", inner), typPos: w.tree.Position(only(n.All(syntax.PartTypes)))})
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
	case syntax.Call:
		if callee := n.One(syntax.PartCallee); callee.Valid() && callee.Kind() == syntax.Name && slices.Contains(w.rules.ImportCalls, callee.Name()) {
			w.loads = append(w.loads, n)
		}
		w.table(n, at)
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
	d := &decl{kind: function, name: n.Name(), nodePos: w.tree.Position(n), from: n, home: w.home("", at), macro: n.Attr(syntax.AttrSpace) == "macro"}
	receiver := n.One(syntax.PartReceiver)
	extends := receiver.Valid() && receiver.One(syntax.PartType).Valid() &&
		!w.isSelf(receiver.One(syntax.PartTarget))
	if extends {
		d.typPos = w.tree.Position(receiver.One(syntax.PartType))
		w.added = append(w.added, d)
	}
	if (!extends || at.class.Valid()) && !n.IsTypeSignature() {
		w.add(d)
	}
	inner := place{n, n, at.class}
	if receiver.Valid() {
		w.targets(receiver.One(syntax.PartTarget), &decl{kind: parameter, nodePos: w.tree.Position(receiver), from: receiver, home: n, typPos: w.tree.Position(receiver.One(syntax.PartType))})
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
			w.add(&decl{kind: typeParameter, name: name.Name(), nodePos: w.tree.Position(name), saidPos: w.tree.Position(name), from: name, home: fn, header: true})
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
			w.targets(p.One(syntax.PartTarget), &decl{kind: typeParameter, nodePos: w.tree.Position(p), from: p, home: n, typPos: w.tree.Position(p.One(syntax.PartType)), header: true})
		}
	}
	for _, p := range n.All(syntax.PartParameters) {
		if p.Kind() != syntax.Parameter {
			continue
		}
		d := &decl{kind: parameter, nodePos: w.tree.Position(p), from: p, home: n, typPos: w.tree.Position(p.One(syntax.PartType)), header: true}
		if n.Kind() == syntax.Class && p.Has(syntax.IsMember) {
			d.kind, d.header = field, false
		}
		w.targets(p.One(syntax.PartTarget), d)
	}
}

func (w walker) class(n syntax.Node, at place) {
	d := &decl{kind: class, name: n.Name(), nodePos: w.tree.Position(n), from: n, home: w.home("", at)}
	if n.Attr(syntax.AttrScope) == "self" {
		d.home, d.header = n, true
	}
	if n.Attr(syntax.AttrForm) == "extension" {
		d.typPos = w.tree.Position(n.One(syntax.PartExtends))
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
	scope := f.scopes[b.Scope]
	if scope == nil {
		return false
	}
	ds := scope.named(b.Name)
	return len(ds) > 0 && all(ds, func(d *decl) bool { return d.kind == field && d.node().Kind() == syntax.Field && !f.static(d) })
}
