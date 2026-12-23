package resolve

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// supply is what one wildcard import says about a name. Without has, id is what
// it gives if it gives the name, or unknown.
type supply struct {
	from *decl
	id   Identity
	has  bool
}

const (
	mayComeLater = "a later wildcard import may supply it too"
	maySupply    = "a wildcard import whose names are not known may supply it"
	mustSupply   = "a wildcard import whose names are not known supplies it"
)

// wildcards looks among the imports that bring every name of a module, and
// then among what a file sees without an import.
func (c *climb) wildcards() (Identity, bool) {
	id, open, ok := c.supplied(c.file, c.wilds, c.name, c.role, c.at)
	if ok {
		return id, true
	}
	if c.role == macroSpace && c.modules.macros[c.name] {
		return unknown("another file declares a macro of this name"), true
	}
	id, ok = c.implicit(c.file, c.name)
	if ok {
		id = id.rewritten(c.replaced(c.file, id))
	}
	switch {
	case ok && c.file.rules.ImportImplicit.Conflicts:
		return id, true
	case ok && slices.ContainsFunc(open, func(s supply) bool { return s.id.Outcome == Definite }):
		return unknown(maySupply), true
	case ok:
		for _, s := range open {
			id.Assumed = append(id.Assumed, s.assumption(c.name))
		}
		return id, true
	case len(open) > 0:
		id = c.only(c.file, open, c.name, c.at)
		return id, id.Outcome != Unknown
	}
	return unknown(undeclared), false
}

// only settles a name that nothing but these imports can supply. If none does,
// the program fails there, so what all of them would give is the answer.
func (p *Program) only(f *file, open []supply, name string, at syntax.Node) Identity {
	if f.rules.ImportConflict.Value != language.Last || f.dynamic(f.root) || len(f.tree.Losses()) > 0 {
		return unknown(maySupply)
	}
	id, ok := would(open)
	if !ok || id.Outcome == Unknown {
		return unknown(maySupply, id.Candidates...)
	}
	return id.assuming([]Assumption{{Reason: mustSupply, Name: name, At: at}})
}

// would is what imports give if they give a name at all. ok is false if that is
// not known for one of them.
func would(open []supply, more ...Identity) (id Identity, ok bool) {
	for _, s := range open {
		if s.id.Outcome == Unknown {
			return Identity{}, false
		}
		more = append(more, s.id)
	}
	return agree(more, mayComeLater), true
}

func (s supply) assumption(name string) Assumption {
	return Assumption{Reason: "this import does not supply the name as well", Name: name, At: s.from.node}
}

// supplied asks each wildcard for a name and settles a conflict by the rule of
// the language. open lists those whose names are not known.
func (q *query) supplied(f *file, wilds []*decl, name string, r role, at syntax.Node) (id Identity, open []supply, ok bool) {
	var ids []Identity
	macro := r == macroSpace
	last := f.conflict(r, macro) == language.Last
	for _, w := range slices.Backward(wilds) {
		s, sure := q.supply(f, w, name, r)
		if !s.has {
			if !sure {
				open = append(open, s)
			}
			continue
		}
		ids = append(ids, s.id)
		if last && !w.conditional(at) {
			if len(open) > 0 {
				return later(open, ids), nil, true
			}
			return agree(ids, "several imports supply it"), nil, true
		}
		macro = macro || s.id.Outcome == Definite && s.id.Decl.Attr(syntax.AttrSpace) == "macro"
	}
	switch {
	case len(ids) == 0:
		return Identity{}, open, false
	case last && len(open) > 0:
		return later(open, ids), nil, true
	case last: // only imports that may not run supply it
		if other, ok := q.implicit(f, name); ok {
			ids = append(ids, other)
		}
	}
	id = agree(ids, "several imports supply it")
	if f.conflict(r, macro) == language.Overloads {
		for _, s := range open {
			id = id.assuming([]Assumption{s.assumption(name)})
		}
	}
	return id, nil, true
}

// later settles a name that some imports supply and that others may supply too.
func later(open []supply, ids []Identity) Identity {
	if id, ok := would(open, ids...); ok {
		return id
	}
	return unknown(mayComeLater)
}

func (f *file) conflict(r role, macro bool) language.Choice {
	c := f.rules.ImportConflict
	switch {
	case macro:
		return c.Macro
	case r == functionSpace:
		return c.Function
	case r == typeSpace:
		return c.Type
	}
	return c.Value
}

// supply asks one wildcard. sure is false if the names of its module are not
// known in full.
func (q *query) supply(f *file, w *decl, name string, r role) (s supply, sure bool) {
	s = supply{from: w}
	key := visit{file: f, node: w.from}
	if level, ok := q.visits[key]; ok {
		q.cycle = min(q.cycle, level-1)
		return s, true // the name is a part of its own path
	}
	q.visits[key] = len(q.active)
	of := q.imports(f, w.from)
	delete(q.visits, key)
	switch of.Outcome {
	case External:
		if s.id, s.has = q.listed(f, of, name); !s.has {
			s.id = of.member(name)
		}
		return s, s.has
	case Unknown:
		return s, false
	}
	if other := q.fileOf(of.Decl); of.Decl.Kind() == syntax.Module && of.space == nil && other != nil {
		names, constant := other.exportList()
		if !constant {
			s.id = q.memberOf(of, name, r, w.node)
			return s, s.id.Reason == absent
		}
		hidden := f.rules.ImportExports.Hidden
		if names != nil && !slices.Contains(names, name) || names == nil && hidden != "" && strings.HasPrefix(name, hidden) {
			return s, true
		}
		if names == nil && len(other.final(other.root, name, r).ds) == 0 && q.submodule(other, name).Reason != absent {
			return s, false // a package has a module inside it as a name once something imports that
		}
	}
	if q.hides(of.Decl, name, w.from) {
		return s, true
	}
	s.id = q.memberOf(of, name, r, w.node)
	s.has = s.id.Reason != absent && s.id.Reason != unsure
	return s, s.id.Reason != unsure
}

// readExports reads the list of names that a file exports. names is nil if the
// file has none.
func (f *file) readExports() (names []string, constant bool) {
	list := f.rules.ImportExports.List
	own := f.scopes[f.root]
	if list == "" || own == nil || len(own.names[list]) == 0 {
		return nil, true
	}
	ds := own.names[list]
	value := ds[0].value
	if len(ds) > 1 || ds[0].conditional(syntax.Node{}) || !value.Valid() || value.Kind() != syntax.Collection {
		return nil, false
	}
	if changed(f.root, ds[0].said, list) {
		return nil, false
	}
	names = []string{}
	for _, e := range value.All(syntax.PartEntries) {
		v := e.One(syntax.PartValue)
		if e.Attr(syntax.AttrSpread) != "" || v.Kind() != syntax.Literal {
			return nil, false
		}
		names = append(names, v.Literal().Value)
	}
	return names, true
}

// changed reports whether a list is named anywhere but where it is given its
// value. Its names could be added to there.
func changed(n, said syntax.Node, list string) bool {
	if n.Kind() == syntax.Name && n.Name() == list && n != said {
		return true
	}
	return slices.ContainsFunc(n.Children(), func(c syntax.Node) bool { return changed(c, said, list) })
}

// implicit looks among the names that a file sees without an import.
func (p *Program) implicit(f *file, name string) (Identity, bool) {
	rule := f.rules.ImportImplicit
	for _, full := range rule.Ambient {
		parts := f.splitName(full)
		if len(parts) == 0 || parts[len(parts)-1] != name {
			continue
		}
		id := f.outside(parts)
		if len(parts) == 1 && len(rule.Modules) == 1 && f.rules.NamePath.Root == "" {
			id = Identity{Outcome: External, Module: rule.Modules[0], Members: parts, style: f.style()}
			if name == rule.Modules[0] {
				id.Members = nil
			}
		}
		id.Binding = Binding{Module: id.Module, Name: name}
		return id, true
	}
	if p.names != nil && p.names.Ambient(f.tree.Surface().Name, name) {
		return Identity{Outcome: External, Members: []string{name}, style: f.style(), Binding: Binding{Name: name}}, true
	}
	return Identity{}, false
}

// listed is a name that a table gives to a module or type outside the tree.
func (p *Program) listed(f *file, of Identity, name string) (Identity, bool) {
	if of.Outcome != External || p.names == nil {
		return Identity{}, false
	}
	if found, _ := p.names.Supplies(f.tree.Surface().Name, of.FullName(), name); !found {
		return Identity{}, false
	}
	return of.member(name), true
}

// member is a member of something outside the tree.
func (id Identity) member(name string) Identity {
	id.Binding = Binding{Module: id.FullName(), Name: name}
	id.Members = append(slices.Clone(id.Members), name)
	return id
}
