package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Write identifies a written binding within one linked program.
type Write struct{ binding *Binding }

func (w Write) Binding() Binding { return *w.binding }

// WriteBinding shares the same identity across touches and caller summaries.
func (p *linkedState) WriteBinding(b Binding) Write {
	if w, ok := p.writeBindings.Load(b); ok {
		return w.(Write)
	}
	value := b
	w, _ := p.writeBindings.LoadOrStore(b, Write{&value})
	return w.(Write)
}

func (t Touch) WritesTo(b Binding) bool {
	return slices.ContainsFunc(t.Writes, func(w Write) bool { return w.Binding() == b })
}

// Touches lists the bindings read, written and captured inside a node. A write
// to an item or a member of a variable counts as a write to the variable too.
// So does a write through another name for the same value, and one to a value
// that another variable may hold: b, after b = [a] or b = f(a). What calls do in
// turn is not part of it, so in stock.add(a) nothing says that stock holds a.
// The answer is not complete if a write reaches something that no variable here
// names, such as what a call returned.
func (p *Program) Touches(n syntax.Node) Touch {
	if !n.Valid() {
		return Touch{}
	}
	if cached, ok := p.touches.Load(n); ok {
		return cached.(Touch)
	}
	t := &touching{
		query: p.query(),
		root:  n,
		state: map[Binding]uint8{},
	}
	t.out.Complete = true
	t.walk(n, n.Kind() == syntax.Lambda || n.Kind() == syntax.Function)
	t.out.Assumed = t.relied.Items()
	p.touches.Store(n, t.out)
	return t.out
}

const (
	touchRead uint8 = 1 << iota
	touchWrite
	touchCapture

	// Traversal also visits locals that never enter the result. A binding
	// can lead to other names of the value and separately to its holders.
	touchChanged
	touchHolder
)

type touching struct {
	*query
	root  syntax.Node
	out   Touch
	state map[Binding]uint8
}

// walk visits a part. later says that it belongs to a function, which runs at
// another time than the code around it.
func (t *touching) walk(n syntax.Node, later bool) {
	switch n.Kind() {
	case syntax.Opaque, syntax.Loss:
		t.out.Complete = t.out.Complete && n.Has(syntax.IsComplete)
	case syntax.Lambda, syntax.Function:
		if n != t.root {
			t.declared(n, later)
		}
		later = true
	case syntax.Class, syntax.Import:
		t.declared(n, later)
	case syntax.Name, syntax.Pattern, syntax.Member:
		t.name(n, later)
	case syntax.Index, syntax.OperatorNode:
		if by, _ := target(n); by.Valid() {
			t.owner(n)
		}
	case syntax.Binding:
		if len(n.All(syntax.PartValues)) == 0 && !n.Has(syntax.IsDeclares) && !n.Has(syntax.IsRemoves) && n.Attr(syntax.AttrScope) != "" {
			return // it only says where a name lives
		}
	}
	for _, c := range n.Children() {
		t.walk(c, later)
	}
}

// declared notes a function, class or import that gives a name outside a value.
func (t *touching) declared(n syntax.Node, later bool) {
	if d := t.fileOf(n).declares(n); d != nil && !inScope(d.home, t.root) {
		t.add(d.binding(t.fileOf(n).rules), false, true, later)
	}
}

// declares is what a function, class or import that names itself declares.
func (f *file) declares(n syntax.Node) *decl {
	made := func(d *decl) bool { return d.node() == n }
	if i := slices.IndexFunc(f.imports, made); i >= 0 && f.imports[i].name != "" {
		return f.imports[i]
	}
	for at := n.Parent(); at.Valid(); at = at.Parent() {
		if s := f.scopes[at]; s != nil {
			ds := s.named(n.Name())
			if i := slices.IndexFunc(ds, made); i >= 0 {
				return ds[i]
			}
		}
	}
	return nil
}

// An alias of an instance member can still lead to the receiver it came from.
func (id Identity) namesStorage() bool { return id.names() && !id.onReceiver() }

func (t *touching) name(n syntax.Node, later bool) {
	f := t.fileOf(n)
	up := n.Parent()
	if n.Kind() == syntax.Name && up.Valid() && up.Kind() == syntax.Member && up.One(syntax.PartName) == n {
		return
	}
	if d := f.saidAt(n); d != nil && d.kind == imported {
		if !inScope(d.home, t.root) {
			t.add(d.binding(f.rules), false, true, later)
		}
		return
	}
	if n.Kind() == syntax.Pattern && f.saidAt(n) == nil {
		return
	}
	by, depth := target(n)
	id := t.identity(n)
	if id.Binding == (Binding{}) {
		if by.Valid() {
			t.out.Complete = false // it writes something, and nothing says what
			if id.onReceiver() {
				t.owner(n)
			}
		} else if later {
			// A closure may expose the value without proving a read.
			for b := range id.PossibleKeyReads(t.identity) {
				t.add(b, false, false, true)
			}
		}
		return
	}
	t.add(id.Binding, !by.Valid() || depth > 0 || by.Attr(syntax.AttrOp) != "", by.Valid(), later)
	switch {
	case n.Kind() == syntax.Member && by.Valid():
		t.owner(n)
	case !by.Valid() || depth == 0 || id.namesStorage():
	case depth > 1:
		t.out.Complete = false // a part of it can be known elsewhere too
		t.others(id.Binding, false)
		t.takers(id.Binding, false, true)
	default:
		t.others(id.Binding, up.Kind() == syntax.Member && t.identity(up).Binding != (Binding{}))
	}
}

func (t *touching) add(b Binding, read, write, later bool) {
	if inScope(b.Scope, t.root) || !b.Scope.Valid() && !write { // nothing in the tree changes a name from outside it
		return
	}
	flags := t.state[b]
	if read && flags&touchRead == 0 {
		flags |= touchRead
		t.out.Reads = append(t.out.Reads, b)
	}
	if write && flags&touchWrite == 0 {
		flags |= touchWrite
		t.out.Writes = append(t.out.Writes, t.WriteBinding(b))
	}
	if later && flags&touchCapture == 0 {
		flags |= touchCapture
		t.out.Captures = append(t.out.Captures, b)
	}
	t.state[b] = flags
}

// owner looks for the value that a write to an item or member changes, where
// no name states it.
func (t *touching) owner(n syntax.Node) {
	of := n.One(syntax.PartObject)
	if n.Kind() == syntax.OperatorNode {
		of = first(n.All(syntax.PartOperands))
	}
	if !of.Valid() {
		return
	}
	switch of.Kind() {
	case syntax.Name, syntax.Member, syntax.Index:
	default:
		t.changed(of)
	}
}

// others notes the other names of a value that something here changes: those
// that the variable got it from, and those that got it from the variable.
// named says that the part that is written has a binding of its own.
func (t *touching) others(b Binding, named bool) {
	if t.state[b]&touchChanged != 0 {
		return
	}
	t.state[b] |= touchChanged
	ds := t.declarations(b)
	if len(ds) == 0 {
		t.out.Complete = false
	}
	for _, d := range ds {
		switch {
		case d.kind == parameter:
			t.out.Complete = t.out.Complete && named
		case d.value().Valid():
			t.changed(d.value())
		case d.via != nil && d.via.whole.Valid():
			t.changed(d.via.whole)
		case d.from.Kind() == syntax.Loop:
			t.changed(d.from.One(syntax.PartOver))
		case d.from.Kind() == syntax.Binding && len(d.from.All(syntax.PartValues)) == 0:
		case d.kind == field && !d.node().One(syntax.PartValue).Valid():
		default:
			t.out.Complete = false
		}
	}
	t.takers(b, named, false)
}

// takers notes the variables that are given a value, or one that may hold it.
// With part, a part of the value changed, and those that were given a part count.
func (t *touching) takers(b Binding, named, part bool) {
	for _, use := range t.passes(b) {
		given, own := use.whole, len(use.whole)
		if part {
			given = slices.Concat(use.whole, use.parts)
		}
		for i, to := range given {
			one, other := to.node, t.bound(to.node)
			switch {
			case other == (Binding{}):
				t.out.Complete = t.out.Complete && one.Kind() == syntax.Name // one that declares nothing keeps nothing
				// Even an unnamed field can have a known owner.
			case to.whole && (!part || i < own):
				t.add(other, false, true, false)
				t.others(other, named)
			case t.state[other]&touchHolder == 0:
				t.state[other] |= touchHolder
				t.add(other, false, true, false)
				t.takers(other, named, false)
			}
			for of := one.One(syntax.PartObject); of.Valid(); of = of.One(syntax.PartObject) {
				if id := t.identity(of); id.Binding != (Binding{}) && !id.namesStorage() {
					t.add(id.Binding, false, true, false)
					if one.Kind() == syntax.Member && t.state[id.Binding]&touchHolder == 0 {
						t.state[id.Binding] |= touchHolder
						t.takers(id.Binding, named, false)
					}
				}
			}
		}
	}
}

// bound is the binding of a name or member. A member that no class declares, but
// that is given to an object of a known class, belongs to that class.
func (t *touching) bound(n syntax.Node) Binding {
	id := t.identity(n)
	if id.Binding != (Binding{}) || n.Kind() != syntax.Member || id.Reason != absent {
		return id.Binding
	}
	if of := t.typ(n.One(syntax.PartObject)); of.Outcome == Definite && of.Decl.Kind() == syntax.Class {
		return Binding{Scope: of.Decl, Name: n.One(syntax.PartName).Name()}
	}
	return Binding{}
}

// taker is a name or member that is given a value, or if whole is false
// something that may hold it.
type taker struct {
	node  syntax.Node
	whole bool
}

func (t *touching) takes(at syntax.Node, out *[]taker) (found bool) {
	whole := true
	give := func(target syntax.Node, whole bool) {
		if out == nil {
			found = true
			return
		}
		for _, n := range named(target) {
			*out = append(*out, taker{n, whole})
			found = true
		}
	}
	for up := at.Parent(); up.Valid(); at, up = up, up.Parent() {
		switch up.Kind() {
		case syntax.OperatorNode:
			switch operator(up) {
			case syntax.OpAnd, syntax.OpOr, syntax.OpCoalesce, syntax.OpAddress:
				continue
			}
		case syntax.Conversion:
			if up.One(syntax.PartValue) == at && !up.One(syntax.PartPattern).Valid() {
				continue
			}
		case syntax.Collection, syntax.Argument:
			whole = false
			continue
		case syntax.Entry:
			if up.One(syntax.PartValue) == at && up.Attr(syntax.AttrSpread) == "" {
				continue
			}
		case syntax.Member:
			if call := up.Parent(); call.Kind() == syntax.Call && call.One(syntax.PartCallee) == up {
				continue
			}
		case syntax.Call:
			if whole = false; up.One(syntax.PartCallee) != at || at.Kind() == syntax.Member {
				if out == nil || !t.plain(up) {
					continue
				}
			}
		case syntax.Loop:
			if up.One(syntax.PartOver) == at && !whole {
				give(up.One(syntax.PartTarget), false)
			}
		case syntax.Binding:
			values, targets := up.All(syntax.PartValues), up.All(syntax.PartTargets)
			i := slices.Index(values, at)
			if i < 0 {
				break
			}
			if len(values) == len(targets) {
				targets = targets[i : i+1]
			}
			for _, target := range targets {
				give(target, whole && up.Attr(syntax.AttrOp) == "" && target.Kind() != syntax.Index)
			}
			continue // it can be a value itself, as in c = b = a
		}
		break
	}
	return found
}

// plain reports whether a call gives a value that can hold no other.
func (t *touching) plain(call syntax.Node) bool {
	got := kinds{t.query, map[syntax.Node]bool{}}.of(call)
	return len(got) > 0 && all(got, func(kind string) bool {
		return slices.Contains([]string{"bool", "float", "integer", "null", "number", "text"}, kind)
	})
}

// named lists the names and members that a target gives a value, or whose item
// it gives one.
func named(target syntax.Node) (out []syntax.Node) {
	if !target.Valid() {
		return nil
	}
	switch target.Kind() {
	case syntax.Name, syntax.Member:
		return []syntax.Node{target}
	case syntax.Pattern:
		if target.Name() != "" {
			return []syntax.Node{target}
		}
	case syntax.Index:
		return named(target.One(syntax.PartObject))
	}
	for _, c := range target.Children() {
		out = append(out, named(c)...)
	}
	return out
}

// changed notes the variables that hold a value, or something it is a part of.
func (t *touching) changed(v syntax.Node) {
	switch v.Kind() {
	case syntax.Literal, syntax.Collection, syntax.Comprehension, syntax.Template, syntax.Lambda, syntax.Function:
		return
	case syntax.Name, syntax.Member:
		id := t.identity(v)
		switch {
		case id.Binding == (Binding{}):
			t.out.Complete = t.out.Complete && id.namesStorage()
		default:
			t.add(id.Binding, false, true, false)
			if !id.namesStorage() {
				t.others(id.Binding, false)
			}
		}
		if of := v.One(syntax.PartObject); v.Kind() == syntax.Member && of.Valid() {
			t.changed(of)
		}
		return
	case syntax.Index:
		t.changed(v.One(syntax.PartObject))
		return
	case syntax.Binding:
		if inner := passedOn(v); inner.Valid() {
			for _, n := range v.All(syntax.PartTargets) {
				t.changed(n)
			}
			t.changed(inner)
			return
		}
	case syntax.OperatorNode:
		switch operator(v) {
		case syntax.OpAnd, syntax.OpOr, syntax.OpCoalesce, syntax.OpAddress, syntax.OpDereference:
			for _, o := range v.All(syntax.PartOperands) {
				t.changed(o)
			}
			return
		}
	case syntax.Conversion:
		if of := v.One(syntax.PartValue); of.Valid() {
			t.changed(of)
			return
		}
	case syntax.Call:
		if of := t.typ(v); of.Outcome != Unknown && of.from == made {
			return
		}
	}
	t.out.Complete = false
}

func inScope(scope, root syntax.Node) bool {
	for ; scope.Valid(); scope = scope.Parent() {
		if scope == root {
			return true
		}
	}
	return false
}

// target finds the construct that gives a name a value, and how many items and
// members lie between: none in n = 1, one in n.a = 1 and in *n = 1. It is not
// Valid if the name is only read.
func target(n syntax.Node) (by syntax.Node, depth int) {
	none := syntax.Node{}
	for at, up := n, n.Parent(); up.Valid(); at, up = up, up.Parent() {
		held := false
		switch up.Kind() {
		case syntax.Index, syntax.Member:
			if up.One(syntax.PartObject) != at {
				return none, 0
			}
			depth++
			continue
		case syntax.OperatorNode:
			if operator(up) != syntax.OpDereference {
				return none, 0
			}
			depth++
			continue
		case syntax.Pattern:
			if !slices.Contains(up.All(syntax.PartParts), at) {
				return none, 0
			}
			continue
		case syntax.Entry:
			if up.One(syntax.PartKey) == at && up.Parent().Kind() != syntax.Loop && up.Parent().Kind() != syntax.Binding {
				return none, 0
			}
			continue
		case syntax.Conversion:
			if up.One(syntax.PartValue) == at && !up.One(syntax.PartPattern).Valid() && depth > 0 {
				continue
			}
			held = up.One(syntax.PartPattern) == at && depth == 0
		case syntax.Binding:
			held = slices.Contains(up.All(syntax.PartTargets), at)
		case syntax.Loop, syntax.Handler, syntax.Parameter:
			held = up.One(syntax.PartTarget) == at
		case syntax.Arm:
			held = slices.Contains(up.All(syntax.PartPatterns), at)
		}
		if held {
			return up, depth
		}
		return none, 0
	}
	return none, 0
}

// operator is the one operator of a node, or empty.
func operator(n syntax.Node) syntax.Operator {
	if ops := n.Ops(); len(ops) == 1 {
		return ops[0]
	}
	return ""
}

// TestWrites collects what the bodies and the test functions they name
// can change. A reference may pass on a function without invoking it.
// If the writes rely on an assumption, a complete list is unavailable.
func (p *Program) TestWrites(bodies []syntax.Node) (map[Binding]bool, bool) {
	q := p.query()
	seen := map[syntax.Node]bool{}
	out := map[Binding]bool{}
	for len(bodies) > 0 {
		fn := bodies[0]
		bodies = bodies[1:]
		if seen[fn] {
			continue
		}
		seen[fn] = true
		t := p.Touches(fn)
		if !t.Complete || len(t.Assumed) > 0 {
			return nil, false
		}
		for _, w := range t.Writes {
			b := w.Binding()
			out[b] = true
		}
		for _, b := range t.Reads {
			// An external read-modify-write has a binding but no local declaration.
			if !b.Scope.Valid() {
				continue
			}
			if b.Scope.Kind() != syntax.Module && b.Scope.Kind() != syntax.Class {
				continue
			}
			for _, d := range q.declarations(b) {
				if d.kind == function && q.fileOf(d.node()).tests() {
					bodies = append(bodies, d.node())
				}
			}
		}
	}
	return out, q.relied.Len() == 0
}
