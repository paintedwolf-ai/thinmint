package resolve

import (
	"regexp"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// binding declares or assigns the targets of a binding.
func (w walker) binding(n syntax.Node, at place) {
	if n.Has(syntax.IsRemoves) {
		for _, t := range n.All(syntax.PartTargets) {
			if t.Kind() == syntax.Name && w.rules.ScopeAssignment == language.Declares {
				w.add(&decl{kind: removal, name: t.Name(), nodePos: w.tree.Position(t), from: n, home: w.home("", at)})
			}
		}
		return
	}
	targets, values := n.All(syntax.PartTargets), n.All(syntax.PartValues)
	scope := n.Attr(syntax.AttrScope)
	declares := n.Has(syntax.IsDeclares)
	if !declares && len(values) == 0 && (scope == "module" || scope == "enclosing") {
		s := w.scope(at.function)
		if s.moved == nil {
			s.moved = map[string]language.Choice{}
		}
		for _, t := range targets {
			s.moved[t.Name()] = map[string]language.Choice{"module": language.Module, "enclosing": language.Function}[scope]
		}
		return
	}
	if len(targets) == 1 && targets[0].Kind() == syntax.Entry { // the key and the item of a loop
		targets = []syntax.Node{targets[0].One(syntax.PartKey), targets[0].One(syntax.PartValue)}
	}
	for i, t := range targets {
		d := &decl{from: n, typPos: w.tree.Position(n.One(syntax.PartType))}
		if len(values) == len(targets) && n.Attr(syntax.AttrOp) == "" {
			d.valuePos = w.tree.Position(values[i])
		} else if len(values) == 1 && len(targets) > 1 {
			d.via = &projection{whole: values[0], nth: i + 1}
		}
		if n.Has(syntax.IsConstant) {
			d.kind = constant
		}
		if n.Parent().Kind() == syntax.Resource && w.rules.MemberEnter != "" && len(values) == 1 {
			d.valuePos = syntax.Position{}
			p := d.project()
			p.entered, p.whole = values[0], syntax.Node{}
		}
		if declares {
			d.home = w.home(scope, at)
			w.targets(t, d)
			continue
		}
		w.assign(t, d, at)
	}
}

// A copied declaration can share a projection with a sibling. Detach
// before changing it, including when a pattern binds its own name.
func (d *decl) project() *projection {
	var p projection
	if d.via != nil {
		p = *d.via
	}
	d.via = &p
	return &p
}

// targets declares each name that a target or pattern binds, with what d says
// of all of them. A name inside a pattern gets only a part of the value.
func (w walker) targets(n syntax.Node, d *decl) {
	w.each(n, d, func(d *decl) { w.add(d) })
}

func (w walker) each(n syntax.Node, d *decl, found func(*decl)) {
	if !n.Valid() {
		return
	}
	give := func(name string) {
		if n.Attr(syntax.AttrSpace) == "keyword" || name == "" {
			return
		}
		own := *d
		own.name, own.saidPos = name, w.tree.Position(n)
		if !own.node().Valid() {
			own.nodePos = w.tree.Position(n)
		}
		found(&own)
	}
	if n.Kind() == syntax.Name {
		give(n.Name())
		return
	}
	part := *d
	if part.value().Valid() {
		part.project().whole = part.value()
	}
	part.valuePos, part.typPos = syntax.Position{}, syntax.Position{}
	if part.kind == parameter {
		part.nodePos = syntax.Position{}
	}
	switch n.Kind() {
	case syntax.Pattern:
		if name := n.Name(); name != "" {
			own := part
			own.typPos = w.tree.Position(n.One(syntax.PartType))
			own.compares = d.compares && n.Attr(syntax.AttrForm) == "bind" && len(n.All(syntax.PartParts)) == 0
			d = &own
			give(name)
		}
		if n.Attr(syntax.AttrForm) != "record" && part.via != nil {
			part.project().whole = syntax.Node{}
		}
		given := oneByOne(n, d.value())
		for i, c := range n.All(syntax.PartParts) {
			one := part
			if given != nil {
				one.valuePos = w.tree.Position(given[i])
			}
			w.each(c, &one, found)
		}
	case syntax.Entry:
		key := n.One(syntax.PartKey)
		if name := n.One(syntax.PartValue); !key.Valid() && name.Name() != "" && n.Parent().Attr(syntax.AttrForm) == "record" {
			key = name
		}
		var name string
		var known bool
		switch {
		case key.Valid() && key.Kind() == syntax.Literal:
			l := key.Literal().AsKey(n.Tree().Surface().Rules.MemberKeys)
			name, known = l.Value, l.Complete
		case key.Valid() && !n.Has(syntax.IsComputed):
			name, known = textOf(key), true
		}
		if known && n.Attr(syntax.AttrSpread) == "" {
			p := part.project()
			p.keys = append(slices.Clone(p.keys), name)
		} else if part.via != nil {
			part.project().whole = syntax.Node{}
		}
		w.each(n.One(syntax.PartValue), &part, found)
	case syntax.Parameter:
		w.each(n.One(syntax.PartTarget), &part, found)
	case syntax.Member:
		own := *d
		own.name, own.nodePos, own.saidPos = n.One(syntax.PartName).Name(), w.tree.Position(n), w.tree.Position(n)
		w.members[own.name] = append(w.members[own.name], &own)
	}
}

// oneByOne lists the values that the parts of a pattern get, where the source
// writes one for each, as in a, b = f, g. It is nil if it does not.
func oneByOne(pattern, value syntax.Node) (out []syntax.Node) {
	parts := pattern.All(syntax.PartParts)
	if pattern.Attr(syntax.AttrForm) != "list" || !value.Valid() || value.Kind() != syntax.Collection || value.One(syntax.PartType).Valid() ||
		value.Attr(syntax.AttrForm) != "list" && value.Attr(syntax.AttrForm) != "tuple" {
		return nil
	}
	for _, e := range value.All(syntax.PartEntries) {
		if e.Kind() != syntax.Entry || e.Attr(syntax.AttrSpread) != "" || e.One(syntax.PartKey).Valid() {
			return nil
		}
		out = append(out, e.One(syntax.PartValue))
	}
	if len(out) != len(parts) || slices.ContainsFunc(parts, func(p syntax.Node) bool { return p.Attr(syntax.AttrSpread) != "" }) {
		return nil
	}
	return out
}

// assign handles a target that no keyword declares.
func (w walker) assign(n syntax.Node, d *decl, at place) {
	w.each(n, d, func(d *decl) {
		if w.rules.ScopeAssignment == language.Declares {
			d.home = w.owner(d.name, at)
			w.add(d)
		} else {
			w.assigned[d.name] = append(w.assigned[d.name], d)
		}
	})
}

// owner is the node that owns a name which an assignment creates, unless an
// enclosing function has it.
func (w walker) owner(name string, at place) syntax.Node {
	own := at.function
	if s := w.scopes[own]; s != nil {
		if s.moved[name] != "" {
			return own
		}
		if len(s.named(name)) > 0 {
			return own
		}
	}
	if own.Kind() == syntax.Lambda && w.rules.ScopeClosure == language.Shares {
		return w.declaring(name, own.Parent(), own, parameter)
	}
	return own
}

// declaring finds the nearest function around a node that has the name, as a
// declaration of one of the first kinds.
func (w walker) declaring(name string, n, otherwise syntax.Node, last declKind) syntax.Node {
	for ; n.Valid(); n = n.Parent() {
		if s := w.scopes[n]; s != nil {
			if ds := s.named(name); len(ds) > 0 && ds[0].kind <= last {
				return n
			}
		}
		if n.Kind() == syntax.Class || n.Kind() == syntax.Function && w.rules.ScopeNested == language.None {
			break
		}
	}
	return otherwise
}

// imported declares what an import binds. A whole import without a name of its
// own is bound by the rule import.binds.
func (w walker) imported(n syntax.Node, at place) {
	home := at.block
	if w.rules.ScopeLocals == language.Function {
		home = at.function
	}
	one := &decl{kind: imported, nodePos: w.tree.Position(n), from: n, home: home}
	form := n.Attr(syntax.AttrForm)
	entries := n.All(syntax.PartNames)
	w.imports = append(w.imports, one)
	switch {
	case w.passesOn(n) && form == "wildcard":
		w.passes = append(w.passes, one)
	case form == "wildcard":
		s := w.scope(home)
		s.wilds = append(s.wilds, one)
	case len(entries) == 0:
		one.name = w.wholeName(n)
		w.add(one)
	default:
		w.entries(n, entries, home)
	}
}

func (w walker) entries(n syntax.Node, entries []syntax.Node, home syntax.Node) {
	for _, e := range entries {
		if e.Kind() != syntax.Entry {
			continue
		}
		value := e.One(syntax.PartValue)
		if value.Kind() == syntax.Import {
			w.imported(value, place{home, home, syntax.Node{}})
			continue
		}
		name := value.Name()
		if value.Kind() == syntax.Member {
			name = value.One(syntax.PartName).Name()
		}
		if name == w.rules.ImportAnchors.Self && name != "" {
			name = w.lastOf(n.One(syntax.PartPath))
		}
		d := &decl{kind: imported, name: name, nodePos: w.tree.Position(value), saidPos: w.tree.Position(value), from: n, home: home}
		if w.passesOn(n) {
			if key := e.One(syntax.PartKey); key.Valid() && !n.One(syntax.PartPath).Valid() {
				d.name = textOf(key) // the name that the file itself has for it
			}
			if home == w.root {
				w.exports[textOf(value)] = d
			}
			w.said()[value] = d
		} else {
			w.add(d)
		}
	}
}

// passesOn reports whether an import only exports names, so that the file
// itself does not see them. In a tree of modules, what a module exports it sees.
func (f *file) passesOn(n syntax.Node) bool {
	return n.Has(syntax.IsReexport) && f.rules.ImportPath.By != language.Module
}

var version = regexp.MustCompile(`(^|\.)v[0-9]+$`)

// wholeName is the local name of a whole import that states none.
func (f *file) wholeName(n syntax.Node) string {
	path := n.One(syntax.PartPath)
	if !path.Valid() {
		return ""
	}
	parts := f.split(path)
	if len(parts) == 0 {
		return ""
	}
	switch f.rules.ImportBinds {
	case language.First:
		return parts[0]
	case language.Last:
		name := parts[len(parts)-1]
		if !f.rules.ImportPath.Versioned {
			return name
		}
		if name = version.ReplaceAllString(name, ""); name == "" && len(parts) > 1 {
			return parts[len(parts)-2]
		}
		return name
	}
	return ""
}

func (f *file) lastOf(path syntax.Node) string {
	if parts := f.split(path); len(parts) > 0 {
		return parts[len(parts)-1]
	}
	return ""
}

// split gives the parts of an import path.
func (f *file) split(n syntax.Node) []string {
	if !n.Valid() {
		return nil
	}
	switch n.Kind() {
	case syntax.Literal:
		text := n.Literal().Value
		switch f.rules.ImportPath.By {
		case language.Package, language.Module:
			return f.splitName(text)
		}
		return strings.FieldsFunc(text, func(r rune) bool { return r == '/' })
	case syntax.Name:
		return f.splitName(n.Name())
	case syntax.Type:
		return f.split(n.One(syntax.PartName))
	case syntax.Member:
		return append(f.split(n.One(syntax.PartObject)), n.One(syntax.PartName).Name())
	}
	return nil
}
