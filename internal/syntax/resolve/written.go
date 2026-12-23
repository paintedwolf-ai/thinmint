package resolve

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// replacements lists the values, apart from those its class declares, that a member
// can have where a node reads it. The assignment can stand in a class below, in
// a base or in any file. known is false if an object that nothing identifies
// gets a member of this name.
func (q *naming) replacements(n syntax.Node, b Binding) (out []*decl, known bool) {
	if !b.Scope.Valid() || b.Scope.Kind() != syntax.Class && b.Scope.Kind() != syntax.Module {
		return nil, true
	}
	f := q.fileOf(b.Scope)
	if b.Scope.Kind() == syntax.Module {
		return nil, f.rules.ImportPath.By != language.Package || len(q.setOnUnknown(b)) == 0 // a module is a value there
	}
	of := Identity{Outcome: Definite, Decl: b.Scope, itself: f.ordered()}
	if n.Kind() == syntax.Member {
		if of = q.holder(n.One(syntax.PartObject)); of.Outcome != Definite || of.Decl.Kind() != syntax.Class {
			of = Identity{Outcome: Definite, Decl: b.Scope}
		}
	}
	h := q.heirs()
	object := []syntax.Node{of.Decl} // the classes that it can have
	known = true
	if !of.itself && of.from != made {
		object = append(object, h.of[of.Decl]...)
		known = !h.loose[q.fileOf(of.Decl).tree.Surface()]
	}
	sees := func(class syntax.Node) bool { // the value that a class itself has
		return slices.ContainsFunc(object, func(o syntax.Node) bool { return o == class || slices.Contains(h.of[class], o) })
	}
	for _, class := range object {
		if class != b.Scope {
			out = append(out, q.kinship.own(q.partsOf(class), b.Name, valueSpace, f)...)
		}
		if of.itself {
			continue
		}
		for _, s := range q.kinship.lineage(class) {
			for _, p := range s.parts {
				if p.node != b.Scope {
					out = append(out, q.kinship.assignedTo(p, b.Name)...)
				}
			}
		}
	}
	for _, w := range q.members[b.Name] {
		on := w.said.One(syntax.PartObject)
		if !q.fileOf(w.said).sees(f) || q.kinship.selfClass(q.fileOf(w.said), on).Valid() {
			continue
		}
		switch to := q.holder(on); {
		case to.Outcome == Unknown:
			known = false
		case to.Outcome != Definite || to.Decl.Kind() != syntax.Class:
		case to.itself:
			if sees(to.Decl) && (to.Decl == b.Scope || slices.Contains(h.of[b.Scope], to.Decl)) {
				out = append(out, w)
			}
		case of.itself: // the object gets a value, and the class keeps its own
		case slices.Contains(object, to.Decl), to.from != made && sees(to.Decl):
			out = append(out, w)
		}
	}
	return out, known
}

// setOnUnknown lists the assignments of a member of this name to an object that
// nothing identifies. The object can be the module or one of the class.
func (q *naming) setOnUnknown(b Binding) []syntax.Node {
	var out []syntax.Node
	for _, w := range q.members[b.Name] {
		on := w.said.One(syntax.PartObject)
		if on.Valid() && q.fileOf(w.said).sees(q.fileOf(b.Scope)) && q.holder(on).Outcome == Unknown {
			out = append(out, w.said)
		}
	}
	return out
}

// replaceable adds to a function, a class or an import the places that may put
// something else under its name in a module or class.
func (q *naming) replaceable(f *file, id Identity) Identity {
	var at []syntax.Node
	if home := id.Binding.Scope; home.Valid() && home.Kind() == syntax.Module {
		at = saidBy(q.outsideWrites(home, id.Binding.Name))
	}
	return q.unplaced(f, id.rewritten(at))
}

// unplaced adds those that state no object that is known, or the name only as text.
func (q *naming) unplaced(f *file, id Identity) Identity {
	b := id.Binding
	var at []syntax.Node
	if b.Scope.Valid() && (b.Scope.Kind() == syntax.Module && f.rules.ImportPath.By == language.Package || b.Scope.Kind() == syntax.Class && f.swaps()) {
		at = q.setOnUnknown(b)
	}
	named, assumed := q.setByName(b, false)
	return id.rewritten(append(at, named...)).assuming(assumed)
}

// setByName lists the places that may give a member another value through its
// name, as setattr(shop, "LIMIT", 5) and globals()["LIMIT"] = 5 do. One that
// states neither the name nor the object could set any member, which the answer
// then assumes it does not. within also asks for those that may change what
// the value holds, as globals()["XS"].append(1) does.
func (q *naming) setByName(b Binding, within bool) (at []syntax.Node, assumed []Assumption) {
	if !b.Scope.Valid() || b.Scope.Kind() != syntax.Class && b.Scope.Kind() != syntax.Module {
		return nil, nil
	}
	rules := q.fileOf(b.Scope).rules
	names := rules.MemberNames
	for _, by := range []struct {
		names []string
		of    func(n syntax.Node, name string) (setting, bool)
	}{
		{rules.MemberSetters, func(n syntax.Node, _ string) (setting, bool) { return q.bySetter(n) }},
		{names.Module, func(n syntax.Node, name string) (setting, bool) { return q.byNames(n, name, moduleNames, names) }},
		{names.Scope, func(n syntax.Node, name string) (setting, bool) { return q.byNames(n, name, scopeNames, names) }},
		{names.Object, func(n syntax.Node, name string) (setting, bool) { return q.byNames(n, name, objectNames, names) }},
	} {
		for _, name := range by.names {
			for _, n := range q.mentions(name) {
				s, ok := by.of(n, name)
				switch {
				case !ok, s.name != "" && s.name != b.Name, s.within && !within:
				case s.of.Valid():
					if q.related(s.of, b.Scope) {
						at = append(at, n)
					}
				case s.elsewhere:
				case s.name != "":
					at = append(at, n)
				default:
					assumed = also(assumed, []Assumption{{Reason: SetsElsewhere, Name: b.Name, At: n}})
				}
			}
		}
	}
	return at, assumed
}

// setting is what may be set through a name.
type setting struct {
	name      string      // empty if it can be any
	within    bool        // only what the value holds may change
	of        syntax.Node // the module or class, not Valid if it is not known
	elsewhere bool        // it is something outside the tree, or no module or class
}

func (s setting) on(of Identity) setting {
	s.of, s.elsewhere = of.Decl, of.Outcome != Unknown && !of.Decl.Valid()
	return s
}

// mentions lists the nodes that mean a function of the library, or a member if
// the name states no module.
func (q *naming) mentions(name string) []syntax.Node {
	var out []syntax.Node
	for _, n := range q.words().all[name[strings.LastIndex(name, ".")+1:]] {
		up := n.Parent()
		member := up.Kind() == syntax.Member && up.One(syntax.PartName) == n
		if member {
			n = up
		}
		if isMember(name) && member || !isMember(name) && q.identity(n).FullName() == name {
			out = append(out, n)
		}
	}
	return out
}

// isMember reports whether a rule names a member, and no function of a module.
func isMember(name string) bool { return !strings.Contains(name, ".") }

// bySetter reads a call that is given an object and a name.
func (q *naming) bySetter(n syntax.Node) (setting, bool) {
	args, spread := argumentsOf(n)
	if len(args) == 0 {
		return setting{}, true
	}
	name := ""
	if len(args) > 1 {
		name = wordOf(args[1])
	} else if !spread {
		return setting{}, false
	}
	return setting{name: name}.on(q.holder(args[0])), true
}

type givenNames int

const (
	moduleNames givenNames = iota
	scopeNames
	objectNames
)

// byNames reads what is done with the map of all names that a function or
// member gives. ok is false if it is only read.
func (q *naming) byNames(n syntax.Node, giver string, whose givenNames, rules language.Names) (s setting, ok bool) {
	if isMember(giver) {
		if s, ok = setThrough(n, rules, false); ok {
			s = s.on(q.holder(n.One(syntax.PartObject)))
		}
		return s, ok
	}
	call := n.Parent()
	if call.Kind() != syntax.Call || call.One(syntax.PartCallee) != n {
		return setting{}, true // whoever gets the function can call it
	}
	if s, ok = setThrough(call, rules, false); !ok {
		return s, false
	}
	args, spread := argumentsOf(n)
	switch whose {
	case moduleNames:
		s.of = q.fileOf(n).root
		return s, true
	case scopeNames:
		s.of = scopeAround(n)
		return s, len(args) == 0 && !spread && s.of.Valid()
	}
	if len(args) == 0 {
		return s, spread
	}
	return s.on(q.holder(args[0])), true
}

// setThrough reads what is done with a map of names, or with what was read out
// of one if held is set. ok is false if nothing can change.
func setThrough(names syntax.Node, rules language.Names, held bool) (s setting, ok bool) {
	up := names.Parent()
	switch up.Kind() {
	case syntax.Index:
		if up.One(syntax.PartObject) != names {
			break
		}
		if keys := up.All(syntax.PartKeys); len(keys) == 1 {
			s.name = wordOf(keys[0])
		}
		if by, depth := target(up); by.Valid() {
			s.within = depth > 0
			return s, true
		}
		_, s.within = setThrough(up, rules, true)
		return s, s.within
	case syntax.Member:
		name := up.One(syntax.PartName).Name()
		if !slices.Contains(rules.Values, name) {
			return s, !slices.Contains(rules.Reads, name)
		}
		s.within = true
		call := up.Parent()
		if call.Kind() != syntax.Call || call.One(syntax.PartCallee) != up {
			return s, true
		}
		then, used := setThrough(call, rules, true)
		if s.name = then.name; len(call.All(syntax.PartArguments)) > 0 {
			s.name = ""
			if args, _ := argumentsOf(up); len(args) > 0 {
				s.name = wordOf(args[0])
			}
		}
		return s, used
	case syntax.Call:
		return s, up.One(syntax.PartCallee) != names
	case syntax.OperatorNode:
		op := operator(up)
		return s, op == syntax.OpAnd || op == syntax.OpOr || op == syntax.OpCoalesce
	case syntax.Loop:
		return s, held || up.One(syntax.PartOver) != names
	case syntax.Block, syntax.Module, syntax.Template:
		return s, false
	}
	return s, true
}

// argumentsOf lists the arguments of the call of a function, up to one that
// stands for several. There are none if the function is only passed on.
func argumentsOf(callee syntax.Node) (args []syntax.Node, spread bool) {
	call := callee.Parent()
	if call.Kind() != syntax.Call || call.One(syntax.PartCallee) != callee {
		return nil, false
	}
	for _, arg := range call.All(syntax.PartArguments) {
		if arg.Attr(syntax.AttrSpread) != "" {
			return args, true
		}
		args = append(args, arg.One(syntax.PartValue))
	}
	return args, false
}

// wordOf is the text that a node writes out, or empty.
func wordOf(n syntax.Node) string {
	if n.Kind() != syntax.Literal || n.Literal().Form != "text" || !n.Literal().Complete {
		return ""
	}
	return n.Literal().Value
}

// scopeAround is the class or file whose names a place adds to. In a function
// it is not Valid.
func scopeAround(n syntax.Node) syntax.Node {
	for up := n.Parent(); up.Valid(); n, up = up, up.Parent() {
		switch up.Kind() {
		case syntax.Function, syntax.Lambda:
			if up.One(syntax.PartBody) == n {
				return syntax.Node{}
			}
		case syntax.Class, syntax.Module:
			return up
		}
	}
	return syntax.Node{}
}

// related reports whether two scopes are one, or one a class below the other.
func (q *naming) related(a, b syntax.Node) bool {
	return a == b || slices.Contains(q.heirs().of[a], b) || slices.Contains(q.heirs().of[b], a)
}
