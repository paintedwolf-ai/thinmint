package lower

import (
	"slices"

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

// failure is what is known of something thrown.
type failure struct {
	types     []resolve.Identity // it is one of these, or something below them
	assertion bool               // a check or a failing call of the framework raised it
	unknown   bool               // it may be anything
}

func (f failure) or(g failure) failure {
	if len(f.types) == 0 && !f.unknown && !f.assertion {
		return g
	}
	return failure{append(slices.Clone(f.types), g.types...), f.assertion && g.assertion, f.unknown || g.unknown || f.assertion != g.assertion}
}

// kinds judges which failures a handler takes.
type kinds struct {
	names meanings
	rules *language.Rules
}

// accepts says whether a handler that names these types takes a failure.
func (k kinds) accepts(types []syntax.Node, f failure) verdict {
	if len(types) == 0 {
		return yes
	}
	best := no
	for _, t := range types {
		best = max(best, k.acceptsType(k.names.Identity(t), f))
	}
	return best
}

func (k kinds) acceptsType(handler resolve.Identity, f failure) verdict {
	tree := k.rules.FailureTypes
	name := handler.FullName()
	if name != "" && name == tree.Root {
		return yes
	}
	if handler.Outcome == resolve.Unknown || f.unknown {
		return perhaps
	}
	if f.assertion {
		if tree.Assertion == "" {
			return perhaps
		}
		return k.below(tree.Assertion, name)
	}
	least, most := yes, no
	for _, t := range f.types {
		v := k.isKind(t, handler)
		least, most = min(least, v), max(most, v)
	}
	if least == most {
		return least
	}
	return perhaps
}

// below says whether a failure type of the language is the other one or
// something under it. A name that the rules do not list may be either.
func (k kinds) below(name, above string) verdict {
	parents := k.rules.FailureTypes.Parents
	for at, ok := name, true; ok; at, ok = parents[at] {
		if at == above {
			return yes
		}
	}
	if _, known := parents[above]; !known {
		return perhaps
	}
	return no
}

// isKind says whether an instance of one type is an instance of another.
func (k kinds) isKind(t, of resolve.Identity) verdict {
	switch t.Outcome {
	case resolve.External:
		if of.Outcome == resolve.Definite {
			return no
		}
		if _, listed := k.rules.FailureTypes.Parents[t.FullName()]; !listed && t.FullName() != of.FullName() {
			return perhaps
		}
		return k.below(t.FullName(), of.FullName())
	case resolve.Definite:
		classes, outside := k.names.Lineage(t.Decl)
		if of.Outcome == resolve.Definite {
			if slices.Contains(classes, of.Decl) {
				return yes
			}
			for _, b := range outside {
				if b.Outcome == resolve.Unknown {
					return perhaps
				}
			}
			return no
		}
		best := no
		for _, b := range outside {
			best = max(best, k.isKind(b.Identity, of))
		}
		return best
	}
	return perhaps
}

// acceptsNamed also takes the types that a row names in full.
func (k kinds) acceptsNamed(names []string, types []syntax.Node, f failure) verdict {
	if len(names) == 0 {
		return k.accepts(types, f)
	}
	best := no
	for _, name := range names {
		switch {
		case name == k.rules.FailureTypes.Root:
			return yes
		case f.unknown:
			best = max(best, perhaps)
		case f.assertion:
			best = max(best, k.below(k.rules.FailureTypes.Assertion, name))
		default:
			for _, t := range f.types {
				best = max(best, k.isNamed(t, name))
			}
		}
	}
	return best
}

func (k kinds) isNamed(t resolve.Identity, name string) verdict {
	if t.Outcome == resolve.External {
		return k.below(t.FullName(), name)
	}
	return perhaps
}

// isFailureType says that an identity is a type that the language declares for
// failures. Making one does nothing else.
func (k kinds) isFailureType(id resolve.Identity) bool {
	name := id.FullName()
	_, ok := k.rules.FailureTypes.Parents[name]
	return name != "" && (ok || name == k.rules.FailureTypes.Root)
}
