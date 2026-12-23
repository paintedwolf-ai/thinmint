package resolve

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// setting is a place that may set members through their names, as
// setattr(shop, "LIMIT", 5) and globals()["LIMIT"] = 5 do.
type setting struct {
	at     syntax.Node
	name   string      // empty if it can be any
	within bool        // only what the value holds may change
	object syntax.Node // whose member it is, not Valid if that is not stated
	scope  syntax.Node // the module or class, where the place itself tells it
}

// setByName lists the places that may give a member another value through its
// name. One that states neither the name nor the object could set any member,
// which the answer then assumes it does not. within also asks for those that
// may change what the value holds, as globals()["XS"].append(1) does.
func (q *naming) setByName(b Binding, within bool) (at []syntax.Node, assumed []Assumption) {
	if !b.Scope.Valid() || b.Scope.Kind() != syntax.Class && b.Scope.Kind() != syntax.Module {
		return nil, nil
	}
	if q.listing {
		q.rely(-1) // the places and the heirs are not known yet
		return nil, nil
	}
	by := q.settings(q.fileOf(b.Scope).rules)
	for _, s := range slices.Concat(by[b.Name], by[""]) {
		if s.within && !within {
			continue
		}
		of := s.scope
		if s.object.Valid() {
			id := q.holder(s.object)
			if of = id.Decl; id.Outcome != Unknown && !of.Valid() {
				continue // it is outside the tree, or no module or class
			}
		}
		switch {
		case of.Valid():
			if q.related(of, b.Scope) {
				at = append(at, s.at)
			}
		case s.name != "":
			at = append(at, s.at)
		default:
			assumed = also(assumed, []Assumption{{Reason: SetsElsewhere, Name: b.Name, At: s.at}})
		}
	}
	return at, assumed
}

// settings holds the places of a program by the name that they state. They are
// listed once for the rules of a language.
func (q *naming) settings(rules *language.Rules) map[string][]setting {
	if got, ok := q.sets.Load(rules); ok {
		return got.(map[string][]setting)
	}
	lists := q.query()
	lists.listing = true
	out := map[string][]setting{}
	list := func(names []string, read func(n syntax.Node, name string) (setting, bool)) {
		for _, name := range names {
			for _, n := range lists.mentions(name) {
				s, ok := setting{}, true // whoever gets the function itself can call it with anything
				if isMember(name) || called(n) {
					s, ok = read(n, name)
				}
				if ok {
					s.at = n
					out[s.name] = append(out[s.name], s)
				}
			}
		}
	}
	names := rules.MemberNames
	list(rules.MemberSetters, func(n syntax.Node, _ string) (setting, bool) { return bySetter(n) })
	list(names.Module, func(n syntax.Node, _ string) (setting, bool) {
		s, ok := lists.givenOut(n.Parent(), names)
		s.scope = q.fileOf(n).root
		return s, ok
	})
	list(names.Scope, func(n syntax.Node, _ string) (setting, bool) {
		s, ok := lists.givenOut(n.Parent(), names)
		args, spread := argumentsOf(n)
		s.scope = scopeAround(n)
		return s, ok && len(args) == 0 && !spread && s.scope.Valid()
	})
	list(names.Object, func(n syntax.Node, name string) (setting, bool) {
		if isMember(name) {
			s, ok := lists.givenOut(n, names)
			s.object = n.One(syntax.PartObject)
			return s, ok
		}
		s, ok := lists.givenOut(n.Parent(), names)
		args, spread := argumentsOf(n)
		if len(args) > 0 {
			s.object = args[0]
		}
		return s, ok && (len(args) > 0 || spread)
	})
	got, _ := q.sets.LoadOrStore(rules, out)
	return got.(map[string][]setting)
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

func called(callee syntax.Node) bool {
	call := callee.Parent()
	return call.Kind() == syntax.Call && call.One(syntax.PartCallee) == callee
}

// bySetter reads a call that is given an object and a name.
func bySetter(n syntax.Node) (s setting, ok bool) {
	args, spread := argumentsOf(n)
	if len(args) > 0 {
		s.object = args[0]
	}
	if len(args) > 1 {
		s.name = wordOf(args[1])
	}
	return s, len(args) > 1 || spread
}

// givenOut is setThrough for the map itself. A function that takes only the
// names from it changes nothing. A copy leaves the names alone, but what they hold
// can change through it.
func (q *naming) givenOut(names syntax.Node, rules language.Names) (setting, bool) {
	if up := names.Parent(); up.Kind() == syntax.Argument && up.Label() == "" && up.Attr(syntax.AttrSpread) == "" && up.Parent().Kind() == syntax.Call {
		if callee := up.Parent().One(syntax.PartCallee); callee.Valid() {
			switch id := q.identity(callee); {
			case id.Outcome != External:
			case slices.Contains(rules.Lists, id.FullName()):
				return setting{}, false
			case slices.Contains(rules.Values, id.FullName()):
				_, used := setThrough(up.Parent(), rules, true)
				return setting{within: true}, used
			}
		}
	}
	return setThrough(names, rules, false)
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
		if !called(up) {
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
	if !called(callee) {
		return nil, false
	}
	for _, arg := range callee.Parent().All(syntax.PartArguments) {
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
	if a == b || a.Kind() != syntax.Class || b.Kind() != syntax.Class {
		return a == b
	}
	return slices.Contains(q.heirs().of[a], b) || slices.Contains(q.heirs().of[b], a)
}
