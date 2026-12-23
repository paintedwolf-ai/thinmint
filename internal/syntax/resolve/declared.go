package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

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
		if id = q.stated(f, parts, n); id.Outcome != External {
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
	return q.top.children[f.spaceKey(name)] != nil || slices.ContainsFunc(f.rules.ImportImplicit.Modules, starts) ||
		slices.ContainsFunc(f.imports, func(d *decl) bool {
			parts := f.split(d.from.One(syntax.PartPath))
			return len(parts) > 0 && parts[0] == name
		})
}

// stated resolves a path whose parts are packages and types that files declare,
// wherever those files are.
func (q *query) stated(f *file, parts []string, at syntax.Node) Identity {
	for i := len(parts); i > 0; i-- {
		s := q.top.find(f, parts[:i])
		if s == nil || len(s.parts) == 0 {
			continue
		}
		id := s.identity()
		for _, name := range parts[i:] {
			id = q.memberOf(id, name, anySpace, at)
		}
		return id
	}
	if q.unreadFor(f, parts) {
		return unknown(unloaded)
	}
	return f.outside(parts)
}
