package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

const (
	byArgument = "an argument can bring a function of its own namespace"
	inText     = "each use of the macro decides"
	lent       = "the macro makes its block a member of this class"
	unseen     = "a file that includes this one may declare it"
	byMacro    = "a macro of the tree opens the namespace, or stands in front of the name"
)

// unit looks in the namespaces around a name, as the text before it shows them
// with every include in its place.
func (c *climb) unit(s syntax.Node) (Identity, bool) {
	f := c.file
	path := f.fullOf(s)
	if fn := receiving(c.at, s); fn.Valid() {
		of, in, known := c.receiver(f, fn)
		switch {
		case !known:
			return unknown("the class that the function belongs to is not known"), true
		case of.Valid():
			for class := of; class.Kind() == syntax.Class && !isNamespace(class); class = c.fileOf(class).homeOf(class) {
				if id, ok := c.inherits(class); ok {
					return id, true
				}
			}
		}
		path = in
	}
	if within(c.at, macroAround(c.at)) {
		first, ok := c.levels(view{file: f, at: c.at}, path)
		last, also := c.levels(view{file: f, at: c.at, whole: true}, path)
		if ok != also || ok && !first.same(last) {
			return unknown(inText), true
		}
		return first, ok
	}
	id, ok := c.levels(view{file: f, at: c.at}, path)
	if class, member := c.lentMember(); class.Valid() {
		if ok {
			return unknown(several, id.Decl, member.Decl), true
		}
		return member.assuming([]Assumption{{Reason: lent, Name: class.Name(), At: class}}), true
	}
	return id, ok
}

// macroAround is the definition of a macro whose text holds a node.
func macroAround(n syntax.Node) syntax.Node {
	for ; n.Valid(); n = n.Parent() {
		if n.Kind() == syntax.Function && isMacro(n) {
			return n
		}
		if n.Kind() == syntax.Binding {
			if target := first(n.All(syntax.PartTargets)); isMacro(target) {
				return n
			}
		}
	}
	return n
}

// receiving is the function around a name, inside a node, that is defined by
// its full name, unless the name stands in that name or in the result before it.
func receiving(n, inside syntax.Node) syntax.Node {
	var out syntax.Node
	for from, up := n, n.Parent(); up.Valid() && from != inside; from, up = up, up.Parent() {
		if up.Kind() == syntax.Function && up.One(syntax.PartReceiver).Valid() &&
			from != up.One(syntax.PartReceiver) && from != up.One(syntax.PartResult) {
			out = up
		}
	}
	return out
}

// receiver is what a function belongs to that is defined by its full name: a
// class and the namespace around it, or only a namespace.
func (q *query) receiver(f *file, fn syntax.Node) (class syntax.Node, space []string, known bool) {
	name := fn.One(syntax.PartReceiver).One(syntax.PartType).One(syntax.PartName)
	if !name.Valid() {
		return class, nil, false
	}
	if parts, in, ok := q.spaceOf(f, name); ok && in {
		return class, parts, true
	}
	id := q.identity(name)
	if id.Outcome != Definite || id.Decl.Kind() != syntax.Class {
		return class, nil, false
	}
	home := id.Decl
	of := q.fileOf(home)
	for home.Kind() == syntax.Class && !isNamespace(home) {
		home = of.homeOf(home)
	}
	return id.Decl, of.fullOf(home), true
}

// lentMember finds a name in a class that a macro takes as an argument, if the
// name stands in the block of the macro.
func (c *climb) lentMember() (class syntax.Node, member Identity) {
	for from, up := c.at, c.at.Parent(); up.Valid(); from, up = up, up.Parent() {
		if up.Kind() != syntax.Call || up.One(syntax.PartBlock) != from || up.Attr(syntax.AttrForm) != "macro" {
			continue
		}
		for _, given := range up.All(syntax.PartArguments) {
			if given.Kind() != syntax.Argument || given.One(syntax.PartValue).Kind() != syntax.Name {
				continue
			}
			id := c.identity(given.One(syntax.PartValue))
			if id.Outcome != Definite || id.Decl.Kind() != syntax.Class || isNamespace(id.Decl) {
				continue
			}
			steps := c.lineage(id.Decl)
			if ds, _ := c.search(steps, c.name, c.role, c.file); len(ds) > 0 {
				return id.Decl, c.among(steps, c.name, c.role, c.at, true)
			}
		}
	}
	return syntax.Node{}, Identity{}
}

// used is a namespace whose names a using directive shows at a level around the
// place.
type used struct {
	parts []string
	in    bool // the tree declares it
	level int
	d     *decl
}

// usings lists the namespaces whose names a place sees without their full name.
func (q *query) usings(v view, path []string, near []*decl) []used {
	f := v.file
	var out []used
	done := map[string]bool{}
	var follow func(f *file, d *decl, around []string)
	var enter func(space string, around []string)
	follow = func(from *file, d *decl, around []string) {
		parts, in, ok := q.spaceOf(from, d.from.One(syntax.PartPath))
		if !ok {
			return
		}
		level := 0
		for level < min(len(around), len(parts)) && around[level] == parts[level] {
			level++
		}
		out = append(out, used{parts, in, level, d})
		if in {
			enter(from.join(parts), around)
		}
	}
	enter = func(space string, around []string) {
		if done[space] {
			return
		}
		done[space] = true
		for _, s := range q.texts.usings[space] {
			if !within(v.at, s.d.from) && len(q.see(v, s)) > 0 {
				follow(s.file, s.d, around)
			}
		}
	}
	for _, d := range near {
		if path := d.from.One(syntax.PartPath); path.Valid() && path.Kind() != syntax.Literal && d.from.Span().End <= v.at.Span().Start {
			follow(f, d, f.spaceAt(d.from))
		}
	}
	for i := len(path); i >= 0; i-- {
		enter(f.join(path[:i]), path[:i])
	}
	return out
}

// spaceAt is the full name of the namespace around a node.
func (f *file) spaceAt(n syntax.Node) []string {
	for n = n.Parent(); n.Valid() && n.Kind() != syntax.Module && !isNamespace(n); {
		n = n.Parent()
	}
	return f.fullOf(n)
}

// spaceOf reads a name as that of a namespace. in is false if nothing in the tree
// declares one. ok is false if the name is something else.
func (q *query) spaceOf(f *file, n syntax.Node) (parts []string, in, ok bool) {
	if !n.Valid() {
		return nil, false, false
	}
	switch n.Kind() {
	case syntax.Type:
		return q.spaceOf(f, n.One(syntax.PartName))
	case syntax.Member:
		name := endOf(n).Name()
		var around []string
		if object := n.One(syntax.PartObject); object.Valid() {
			if around, in, ok = q.spaceOf(f, object); !ok {
				return nil, false, false
			}
			if !in {
				return append(around, name), false, true
			}
		}
		if parts, in, ok, hit := q.spaceIn(view{file: f, at: n}, around, name); hit {
			return parts, in, ok
		}
		return append(slices.Clone(around), name), false, len(q.beyond(view{file: f, at: n})) > 0
	case syntax.Name:
		v, path := view{file: f, at: n}, f.spaceAt(n)
		for i := len(path); i >= 0; i-- {
			if parts, in, ok, hit := q.spaceIn(v, path[:i], n.Name()); hit {
				return parts, in, ok
			}
		}
		for _, u := range q.usings(v, path, nil) {
			if parts, in, ok, hit := q.spaceIn(v, u.parts, n.Name()); u.in && hit {
				return parts, in, ok
			}
		}
		return []string{n.Name()}, false, true
	}
	return nil, false, false
}

// spaceIn looks for a namespace, or another name for one, in a namespace. hit is
// true if there is anything of that name.
func (q *query) spaceIn(v view, around []string, name string) (parts []string, in, ok, hit bool) {
	full := append(slices.Clone(around), name)
	seen := func(s *spot) bool { return len(q.see(v, s)) > 0 }
	if slices.ContainsFunc(q.texts.spaces[v.file.join(full)], seen) {
		return full, true, true, true
	}
	space := v.file.join(around)
	for _, s := range q.texts.names[name] {
		if s.space != space || s.d.kind != class || !seen(s) || within(v.at, s.d.from) {
			continue
		}
		if s.d.node.Attr(syntax.AttrForm) == "alias" {
			if parts, in, ok := q.spaceOf(s.file, first(s.d.node.All(syntax.PartBases))); ok && (in || isSpaceAlias(s.d.node)) {
				return parts, in, true, true
			}
		}
		return nil, false, false, true
	}
	return nil, false, false, false
}

// levels looks for a name in the namespaces of a path, from the inside out.
func (c *climb) levels(v view, path []string) (Identity, bool) {
	f := v.file
	var ids []Identity
	var looked []string
	var forward *decl
	sure := false
	usings := c.usings(v, path, c.wilds)
	reached := 0
	for i := len(path); i >= 0 && !sure; i-- {
		spaces := []string{f.join(path[:i])}
		for _, u := range usings {
			if u.level == i && u.in {
				spaces = append(spaces, f.join(u.parts))
			}
		}
		looked = append(looked, spaces...)
		got, certain := c.shows(v, spaces, c.name, c.role)
		if len(got) == 0 {
			if d := c.forward(spaces[0]); d != nil && forward == nil {
				forward = d
			}
			continue
		}
		reached = i
		ids = append(ids, c.pick(got, c.asking))
		sure = certain
	}
	others := c.byArguments(v, looked)
	open := c.beyond(v)
	switch {
	case len(ids) > 0 && (others || forward != nil):
		if forward != nil {
			return unknown(several, ids[0].Decl, forward.node), true
		}
		return unknown(byArgument, ids[0].Decl), true
	case len(ids) > 0:
		id := agree(ids, several)
		if !sure {
			id = id.assuming([]Assumption{{Reason: notRun, Name: c.name, At: c.at}})
		}
		return c.overloaded(v, id, reached, usings, open), true
	case others:
		return unknown(byArgument), true
	case forward != nil:
		return c.declared(c.fileOf(forward.node), forward), true
	}
	if id, ok := c.suppliedBy(v, path, usings); ok {
		return id, true
	}
	if id, ok := c.unitsAround(f, path); ok {
		return id, true
	}
	if len(open) > 0 || slices.ContainsFunc(usings, func(u used) bool { return !u.in }) {
		return unknown(maySupply), false
	}
	if len(c.texts.of[f].by) > 0 {
		return unknown(unseen), false
	}
	return unknown(undeclared), false
}

// shows lists what a place sees of a name in several namespaces. sure is false
// if the build may leave all of it out.
func (q *query) shows(v view, spaces []string, name string, r role) (ds []*decl, sure bool) {
	var got []sighted
	for _, s := range q.texts.names[name] {
		if slices.Contains(spaces, s.space) && s.file.holds(s.d, r) && !within(v.at, s.d.from.One(syntax.PartPath)) {
			got = append(got, q.see(v, s)...)
		}
	}
	slices.SortStableFunc(got, func(a, b sighted) int { return slices.Compare(a.key, b.key) })
	for _, one := range got {
		if !slices.Contains(ds, one.d) {
			ds = append(ds, one.d)
		}
		sure = sure || !one.maybe
	}
	return ds, sure
}

// forward is the one class of the tree that a type can name before its members
// are listed. Something the tree does not keep must have declared it.
func (c *climb) forward(space string) *decl {
	if c.role != typeSpace {
		return nil
	}
	var out *decl
	for _, s := range c.texts.names[c.name] {
		if s.space != space || s.d.kind != class || within(c.at, s.d.from) && s.d.node.Attr(syntax.AttrForm) == "alias" {
			continue
		}
		if out != nil && out != s.d {
			return nil
		}
		out = s.d
	}
	return out
}

// byArguments reports whether an argument of a call may bring a function that
// the lookup of its name does not find.
func (c *climb) byArguments(v view, looked []string) bool {
	if c.role != functionSpace || c.at.Parent().Kind() != syntax.Call {
		return false
	}
	var spaces []string
	header := len(c.texts.of[v.file].by) > 0
	for _, s := range c.texts.names[c.name] {
		if s.d.kind == function && !slices.Contains(looked, s.space) && (header || len(c.see(view{v.file, v.at, true}, s)) > 0) {
			spaces = append(spaces, s.space)
		}
	}
	if len(spaces) == 0 {
		return false
	}
	return slices.ContainsFunc(c.at.Parent().All(syntax.PartArguments), func(a syntax.Node) bool {
		if a.Kind() != syntax.Argument || a.One(syntax.PartValue).Kind() == syntax.Literal {
			return false
		}
		t := c.typ(a.One(syntax.PartValue))
		switch {
		case t.Outcome == External:
			return false
		case t.Outcome != Definite || t.Decl.Kind() != syntax.Class:
			return true
		}
		f := c.fileOf(t.Decl)
		return len(t.Decl.All(syntax.PartBases)) > 0 || len(t.Decl.All(syntax.PartTypeParameters)) > 0 ||
			slices.Contains(spaces, f.join(f.spaceAt(t.Decl)))
	})
}

// overloaded records that a header outside the tree may add another function of
// the same name, where one could.
func (c *climb) overloaded(v view, id Identity, level int, usings []used, open []*way) Identity {
	if id.Outcome != Definite || id.Decl.Kind() != syntax.Function || level > 0 || id.Decl.Tree() == v.file.tree {
		return id
	}
	for _, u := range usings {
		if !u.in {
			return id.assuming([]Assumption{supply{from: u.d}.assumption(c.name)})
		}
	}
	if len(open) > 0 {
		return id.assuming([]Assumption{supply{from: open[0].last().d}.assumption(c.name)})
	}
	return id
}

// suppliedBy asks the tables for a name of a namespace that the tree does not
// declare, or that a header outside the tree adds to.
func (c *climb) suppliedBy(v view, path []string, usings []used) (Identity, bool) {
	if c.names == nil {
		return Identity{}, false
	}
	var ids []Identity
	ask := func(parts []string) {
		if len(parts) == 0 {
			return
		}
		if id, ok := c.listed(v.file, v.file.outside(parts), c.name); ok {
			ids = append(ids, id)
		}
	}
	for i := len(path); i > 0; i-- {
		ask(path[:i])
	}
	for _, u := range usings {
		ask(u.parts)
	}
	if len(ids) == 0 || len(c.beyond(v)) == 0 {
		if c.names.Ambient(v.file.tree.Surface().Name, c.name) {
			return Identity{Outcome: External, Members: []string{c.name}, style: v.file.style(), Binding: Binding{Name: c.name}}, true
		}
		return Identity{}, false
	}
	return agree(ids, "several imports supply it"), true
}

// unitsAround asks the files that include a header for a name that the header
// itself does not explain.
func (c *climb) unitsAround(f *file, path []string) (Identity, bool) {
	return c.contexts(f, func(from view) (Identity, bool) {
		rest := *c
		rest.wilds = nil
		return rest.levels(from, path)
	})
}

// qualified looks for a name in one namespace that is written in front of it.
func (q *query) qualified(v view, space []string, a asking) Identity {
	full := v.file.join(space)
	ds, sure := q.shows(v, []string{full}, a.name, a.role)
	usings := q.usings(v, space, nil)
	if len(ds) == 0 {
		var spaces []string
		for _, u := range usings {
			if u.in && u.d != nil {
				spaces = append(spaces, v.file.join(u.parts))
			}
		}
		ds, sure = q.shows(v, spaces, a.name, a.role)
	}
	c := &climb{query: q, asking: a}
	switch {
	case len(ds) > 0:
		id := q.pick(ds, a)
		if !sure {
			id = id.assuming([]Assumption{{Reason: notRun, Name: a.name, At: a.at}})
		}
		return id
	case a.role == typeSpace:
		if d := c.forward(full); d != nil {
			return q.declared(q.fileOf(d.node), d)
		}
	}
	if len(space) > 0 {
		if id, ok := q.listed(v.file, v.file.outside(space), a.name); ok && len(q.beyond(v)) > 0 {
			return id
		}
	}
	if id, ok := c.contexts(v.file, func(from view) (Identity, bool) {
		id := q.qualified(from, space, a)
		return id, id.Outcome != Unknown
	}); ok {
		return id
	}
	if len(q.beyond(v)) > 0 {
		return unknown(maySupply)
	}
	return unknown(absent)
}

// contexts asks something of every file that includes a header.
func (c *climb) contexts(f *file, ask func(view) (Identity, bool)) (Identity, bool) {
	key := visit{f, c.name}
	if _, busy := c.visits[key]; busy {
		return Identity{}, false
	}
	c.visits[key] = len(c.active)
	defer delete(c.visits, key)
	var ids []Identity
	for _, in := range c.texts.of[f].by {
		id, ok := ask(view{file: in.in, at: in.d.from})
		if !ok {
			return Identity{}, false
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return Identity{}, false
	}
	return agree(ids, unseen), true
}

// scoped resolves a name that is written with a namespace in front, or with the
// root. ok is false if what stands in front is no namespace.
func (q *query) scoped(f *file, n syntax.Node) (Identity, bool) {
	if !f.textual() || !n.Has(syntax.IsStatic) {
		return Identity{}, false
	}
	object, name := n.One(syntax.PartObject), endOf(n)
	if id, ok := q.macro(f, name); ok {
		return id, true
	}
	v, a := view{file: f, at: n}, asking{file: f, name: name.Name(), at: name, role: memberRole(n)}
	if n.Parent().Kind() == syntax.Type || n.Parent().Kind() == syntax.Class {
		a.role = typeSpace
	}
	if !object.Valid() {
		return q.qualified(v, nil, a), true
	}
	parts, in, ok := q.spaceOf(f, object)
	switch {
	case !ok:
		return Identity{}, false
	case in:
		return q.qualified(v, parts, a), true
	case q.namesOther(object):
		return Identity{}, false
	}
	return q.foreign(v, parts, a.name), true
}

// namesOther reports whether a name is known to be something else than a namespace.
func (q *query) namesOther(n syntax.Node) bool {
	id := q.identity(n)
	return id.Outcome != Unknown && !isSpaceAlias(id.Decl)
}

// isSpaceAlias holds for another name of a namespace. That of a type has a type.
func isSpaceAlias(n syntax.Node) bool {
	return n.Valid() && n.Kind() == syntax.Class && n.Attr(syntax.AttrForm) == "alias" && first(n.All(syntax.PartBases)).Kind() != syntax.Type
}

// endOf is the name at the end of a path, without the type arguments that it
// can have.
func endOf(n syntax.Node) syntax.Node {
	name := n.One(syntax.PartName)
	if name.Valid() && name.Kind() == syntax.Type {
		return name.One(syntax.PartName)
	}
	return name
}

// foreign is a name in a namespace that no declaration of the tree opens. A
// macro can open one too, and its text is no declaration.
func (q *query) foreign(v view, space []string, name string) Identity {
	switch {
	case len(q.beyond(v)) == 0:
		return unknown(undeclared)
	case q.texts.veiled[space[0]] || len(q.texts.macros[space[0]]) > 0:
		return unknown(byMacro)
	}
	return v.file.outside(append(slices.Clone(space), name))
}

// included is what an include or a using names.
func (q *query) included(f *file, imp, at syntax.Node) Identity {
	if at.Kind() == syntax.Literal {
		for _, in := range q.texts.of[f].includes {
			switch {
			case in.d.from != imp:
			case in.to != nil:
				return Identity{Outcome: Definite, Decl: in.to.root}
			case in.open != "":
				return unknown(in.open)
			default:
				return Identity{Outcome: External, Module: in.path, style: f.style()}
			}
		}
		return unknown(unloaded)
	}
	if at.Kind() != syntax.Member {
		return unknown("a namespace that a directive names")
	}
	name, object := endOf(at), at.One(syntax.PartObject)
	v, a := view{file: f, at: imp}, asking{file: f, name: name.Name(), at: at, role: anySpace}
	if !object.Valid() {
		return q.qualified(v, nil, a)
	}
	parts, in, ok := q.spaceOf(f, object)
	switch {
	case ok && in:
		return q.qualified(v, parts, a)
	case ok:
		return q.foreign(v, parts, a.name)
	}
	return unknown("what the name belongs to is not known")
}
