package lower

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// verdict answers whether something holds: no, perhaps or yes.
type verdict int

const (
	no verdict = iota
	perhaps
	yes
)

// failure is what is known of something thrown: it is an instance of one of the
// types, or of one of the types with these full names, or anything.
type failure struct {
	types   []resolve.Identity
	names   []string
	unknown bool
	chosen  bool         // each of the types may be one that the language lists below it
	value   *graph.Value // what was thrown, if that is one value
}

// raised is the failure of a check whose row names the type, if it does.
func raised(name string) failure {
	if name == "" {
		return failure{unknown: true}
	}
	return failure{names: []string{name}}
}

func (f failure) or(g failure) failure {
	out := failure{types: slices.Concat(f.types, g.types), names: slices.Concat(f.names, g.names), unknown: f.unknown || g.unknown, chosen: f.chosen || g.chosen}
	if f.value == g.value {
		out.value = f.value
	}
	return out
}

// kinds judges which failures a handler takes.
type kinds struct {
	names   meanings
	rules   *language.Rules
	surface string
}

// accepts says whether a handler for these types takes a failure. Without a
// type it takes every failure.
func (k kinds) accepts(types []syntax.Node, f failure) verdict {
	if len(types) == 0 {
		return yes
	}
	best := no
	for _, t := range types {
		best = max(best, k.takes(k.names.Identity(t), f))
	}
	return best
}

// acceptsNamed also takes the types that a row names in full.
func (k kinds) acceptsNamed(names []string, types []syntax.Node, f failure) verdict {
	if len(names) == 0 {
		return k.accepts(types, f)
	}
	best := no
	for _, name := range names {
		best = max(best, k.each(f, name == k.rules.FailureTypes.Root,
			func(t resolve.Identity) verdict {
				return k.orBelow(f, t, func(t resolve.Identity) verdict { return k.isNamed(t, name) })
			},
			func(n string) verdict { return k.below(n, name) }))
	}
	return best
}

// isType says that an identity is a type, as far as that can be seen. A name can
// also stand for a value or a function.
func isType(id resolve.Identity) bool {
	return id.Outcome == resolve.External || id.Outcome == resolve.Definite && id.Decl.Kind() == syntax.Class
}

// typed is an identity as the type of a failure, or none.
func typed(id resolve.Identity) resolve.Identity {
	if isType(id) {
		return id
	}
	return resolve.Identity{}
}

func (k kinds) takes(handler resolve.Identity, f failure) verdict {
	name := handler.FullName()
	if !isType(handler) {
		return perhaps
	}
	return k.each(f, name != "" && name == k.rules.FailureTypes.Root,
		func(t resolve.Identity) verdict {
			return k.orBelow(f, t, func(t resolve.Identity) verdict { return k.isKind(t, handler) })
		},
		func(n string) verdict {
			if handler.Outcome == resolve.Definite {
				return no
			}
			return k.below(n, name)
		})
}

// each asks for every type that a failure can have. The answer is certain if it
// is the same for all of them.
func (k kinds) each(f failure, all bool, is func(resolve.Identity) verdict, named func(string) verdict) verdict {
	if all {
		return yes
	}
	if f.unknown {
		return perhaps
	}
	least, most := yes, no
	for _, t := range f.types {
		v := is(t)
		least, most = min(least, v), max(most, v)
	}
	for _, n := range f.names {
		v := named(n)
		least, most = min(least, v), max(most, v)
	}
	if least == most {
		return least
	}
	return perhaps
}

// orBelow answers for a type, and for those below it if the failure may be one
// of them.
func (k kinds) orBelow(f failure, t resolve.Identity, is func(resolve.Identity) verdict) verdict {
	answer := is(t)
	if !f.chosen || t.Outcome != resolve.External {
		return answer
	}
	for name := range k.rules.FailureTypes.Parents {
		one := t
		one.Members = strings.Split(strings.TrimPrefix(name, t.Module+"."), ".")
		if k.below(name, t.FullName()) == yes && is(one) != answer {
			return perhaps
		}
	}
	return answer
}

// canonical resolves a language-level failure type alias (e.g. Python's IOError -> OSError).
func (k kinds) canonical(name string) string {
	if target, ok := k.rules.FailureTypes.Aliases[name]; ok {
		return target
	}
	return name
}

// makes is what a constructor of a failure type gives for the arguments.
func (k kinds) makes(id resolve.Identity, arguments []syntax.Node) failure {
	several := len(arguments) > 1 || slices.ContainsFunc(arguments, func(a syntax.Node) bool { return a.Attr(syntax.AttrSpread) != "" })
	return failure{types: []resolve.Identity{id}, chosen: several && id.Outcome == resolve.External && slices.Contains(k.rules.FailureTypes.Chosen, k.canonical(id.FullName()))}
}

// broad says that a type takes what any code throws: it is the root, or one that
// also takes a failed assertion with other failures.
func (k kinds) broad(id resolve.Identity) bool {
	name, tree := k.canonical(id.FullName()), k.rules.FailureTypes
	if id.Outcome != resolve.External || name == "" {
		return false
	}
	return name == tree.Root || tree.Assertion != "" && name != tree.Assertion && k.below(tree.Assertion, name) == yes
}

// described says that the project declares a type, or that the language or a
// table does.
func (k kinds) described(id resolve.Identity) bool {
	if id.Outcome == resolve.External {
		_, listed := k.basesOf(id.FullName())
		return listed
	}
	return isType(id)
}

// below says whether a failure type is the other one or something under it. A
// type that the rules do not list may be either.
func (k kinds) below(name, above string) verdict {
	name, above = k.canonical(name), k.canonical(above)
	if name == above {
		return yes
	}
	bases, listed := k.basesOf(name)
	if _, known := k.basesOf(above); !listed || !known {
		return perhaps
	}
	best := no
	for _, b := range bases {
		best = max(best, k.below(b, above))
	}
	return best
}

// basesOf gives the direct bases of a failure type that the language or a table
// describes.
func (k kinds) basesOf(name string) ([]string, bool) {
	name = k.canonical(name)
	if parents, ok := k.rules.FailureTypes.Parents[name]; ok {
		return parents, true
	}
	if name == k.rules.FailureTypes.Root {
		return nil, true
	}
	return k.names.Bases(k.surface, name)
}

// passes says whether an expectation lets a failure be accepted although its row
// names types that pass through. They count again if the expected type is one
// of them.
func (k kinds) passes(never []string, expected []syntax.Node, f failure) verdict {
	if len(never) == 0 {
		return yes
	}
	asked := no
	for _, t := range expected {
		for _, n := range never {
			asked = max(asked, k.isNamed(typed(k.names.Identity(t)), n))
		}
	}
	return max(asked, yes-k.acceptsNamed(never, nil, f))
}

func (k kinds) lists(name string) bool {
	name = k.canonical(name)
	_, ok := k.rules.FailureTypes.Parents[name]
	return ok || name == k.rules.FailureTypes.Root
}

// isFailureType says that an identity is a type that the language declares for
// failures. Making one does nothing else.
func (k kinds) isFailureType(id resolve.Identity) bool {
	name := id.FullName()
	return name != "" && k.lists(name)
}

// isKind says whether an instance of one type is an instance of another.
func (k kinds) isKind(t, of resolve.Identity) verdict {
	switch {
	case t.Outcome == resolve.External && of.Outcome == resolve.Definite:
		return no
	case t.Outcome == resolve.Definite && of.Outcome == resolve.Definite:
		classes, outside, _ := k.names.Lineage(t.Decl)
		if slices.Contains(classes, of.Decl) {
			return yes
		}
		if slices.ContainsFunc(outside, func(b resolve.Base) bool { return b.Outcome == resolve.Unknown }) {
			return perhaps
		}
		return no
	}
	return k.isNamed(t, of.FullName())
}

// isNamed is isKind for a type outside the tree.
func (k kinds) isNamed(t resolve.Identity, name string) verdict {
	switch t.Outcome {
	case resolve.External:
		return k.below(t.FullName(), name)
	case resolve.Definite:
		best := no
		_, outside, _ := k.names.Lineage(t.Decl)
		for _, b := range outside {
			best = max(best, k.isNamed(b.Identity, name))
		}
		return best
	}
	return perhaps
}
