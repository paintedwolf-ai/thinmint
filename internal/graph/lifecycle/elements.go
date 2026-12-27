package lifecycle

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// elements lists the items of a list that is written out, through a variable
// that nothing else changes, or a call whose row says that it makes one.
func (e *reader) elements(n syntax.Node) ([]syntax.Node, bool) {
	switch n.Kind() {
	case syntax.Collection:
		entries := n.All(syntax.PartEntries)
		if len(entries) == 0 || len(entries) > maxRows {
			return nil, false
		}
		items := make([]syntax.Node, len(entries))
		for i, x := range entries {
			if x.Kind() != syntax.Entry || x.Attr(syntax.AttrSpread) != "" {
				return nil, false
			}
			items[i] = x.One(syntax.PartValue)
		}
		return e.ordered(n, items)
	case syntax.Call:
		return e.packed(n, "value")
	}
	c, ok := e.Constant(n)
	switch {
	case !ok:
		return e.variable(n)
	case c.Literal.Form != "":
		return []syntax.Node{n}, true // one value where a list may stand
	case slices.ContainsFunc(c.Shared, e.mayChange) || len(c.Items) == 0 || len(c.Items) > maxRows:
		return nil, false
	}
	var out []syntax.Node
	for _, item := range c.Items {
		out = append(out, item.At)
	}
	return e.ordered(c.At, out)
}

// ordered lists typed sequences in iteration order. A missing slot would
// supply an implicit value for which there is no row in the source.
func (e *reader) ordered(n syntax.Node, items []syntax.Node) ([]syntax.Node, bool) {
	if !n.Valid() || n.Kind() != syntax.Collection {
		return items, true
	}
	form := n.Attr(syntax.AttrForm)
	if form != "" && (form != "list" || !n.One(syntax.PartType).Valid()) {
		return items, true
	}
	t, _ := resolve.CollectionShape(n, func(at syntax.Node) resolve.Identity {
		id := e.Identity(at)
		e.relied = append(e.relied, id.Assumed...)
		return id
	})
	if !t.Valid() {
		return nil, false
	}
	switch t.Attr(syntax.AttrForm) {
	case "array":
		if length, written := resolve.ArrayBound(t, e.Constant); written && length != len(items) {
			return nil, false
		}
	case "list":
	case "map", "record":
		return items, true
	default:
		return nil, false
	}
	entries := n.All(syntax.PartEntries)
	if len(entries) != len(items) {
		return nil, false
	}
	ordered := make([]syntax.Node, len(items))
	var at resolve.Position
	for i, entry := range entries {
		if key := entry.One(syntax.PartKey); key.Valid() {
			c, ok := e.Constant(key)
			if !ok {
				return nil, false
			}
			at = resolve.IndexPosition(&c.Literal)
		}
		if at < 0 || int(at) >= len(items) || ordered[at].Valid() || !items[i].Valid() {
			return nil, false
		}
		ordered[at] = items[i]
		at = at.Next()
	}
	return ordered, true
}

// mayChange reports whether a call may change the list that it is given. One that
// a row reads as a part of a registration only takes the values from it.
func (e *reader) mayChange(call syntax.Node) bool {
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() {
		return true
	}
	id := e.Identity(callee)
	var row *frameworks.LifecycleRow
	if m, ok := e.Row(surface(call), id); ok {
		row, _ = m.Lifecycle(frameworks.Call{})
	} else if roles, open := e.callRoles(call); len(roles) > 0 && !open.Valid() {
		id, row = roles[0].id, roles[len(roles)-1].row
	}
	if row == nil || row.Registers == "" && row.Modifies == nil {
		return true
	}
	e.relied = append(e.relied, id.Assumed...)
	return false
}

// variable reads a list whose elements are not all constant themselves. The
// source must say that the variable keeps its value, and nothing else may touch
// the list in the file that declares it or in this one.
func (e *reader) variable(n syntax.Node) ([]syntax.Node, bool) {
	if n.Kind() != syntax.Name && n.Kind() != syntax.Member {
		return nil, false
	}
	id := e.Identity(n)
	if id.Outcome != resolve.Definite {
		return nil, false
	}
	decl := id.Decl
	if p := decl.Parent(); decl.Kind() != syntax.Field && p.Valid() {
		decl = p
	}
	value := valueOf(decl)
	if !value.Valid() || value.Kind() != syntax.Collection || !decl.Has(syntax.IsConst) && !decl.Has(syntax.IsConstant) {
		return nil, false
	}
	if e.touches(n.Tree().Root(), n, id.Decl) || id.Decl.Tree() != n.Tree() && e.touches(id.Decl.Tree().Root(), n, id.Decl) {
		return nil, false
	}
	return e.elements(value)
}

// touches reports whether something in a node, other than one use of a list, may
// change it.
func (e *reader) touches(in, one, decl syntax.Node) bool {
	if !in.Valid() || in == one || in == decl || in.Kind() == syntax.Import {
		return false
	}
	// An import can give the list another name.
	if name := lastName(in); (in.Kind() == syntax.Name || in.Kind() == syntax.Member) && (name == lastName(one) || name == decl.Name()) {
		if id := e.Identity(in); id.Decl == decl || id.Outcome == resolve.Unknown {
			up := in.Parent()
			return up.Kind() != syntax.Argument || up.Parent().Kind() != syntax.Call || e.mayChange(up.Parent())
		}
	}
	if in.Kind() == syntax.Member {
		return e.touches(in.One(syntax.PartObject), one, decl)
	}
	return slices.ContainsFunc(in.Children(), func(n syntax.Node) bool { return e.touches(n, one, decl) })
}

// lastName is a name, or the last part of a member.
func lastName(n syntax.Node) string {
	if n.Kind() == syntax.Member {
		n = n.One(syntax.PartName)
	}
	return n.Name()
}

// unpack lists the values of one row. A record is one value, unless a key could
// name one of the parameters.
func (e *reader) unpack(n syntax.Node, targets []syntax.Node) ([]syntax.Node, bool) {
	switch n.Kind() {
	case syntax.Collection:
		if form := n.Attr(syntax.AttrForm); form != "map" && form != "record" {
			return e.elements(n)
		}
		return []syntax.Node{n}, !slices.ContainsFunc(n.All(syntax.PartEntries), func(entry syntax.Node) bool {
			key := entry.One(syntax.PartKey)
			if entry.Has(syntax.IsComputed) {
				k, ok := e.Constant(key)
				label := k.Literal.AsKey(n.Tree().Surface().Rules.MemberKeys)
				return !ok || !label.Complete || parameterNamed(targets, label.Value).Valid()
			}
			return !key.Valid() || parameterNamed(targets, e.title(key)).Valid()
		})
	case syntax.Literal:
		return []syntax.Node{n}, true
	}
	return nil, false
}

// packed lists the arguments of a call that only holds them, as its row says.
func (e *reader) packed(call syntax.Node, reach string) ([]syntax.Node, bool) {
	if call.Kind() != syntax.Call || !call.One(syntax.PartCallee).Valid() {
		return nil, false
	}
	id := e.Identity(call.One(syntax.PartCallee))
	m, ok := e.Row(surface(call), id)
	if !ok {
		return nil, false
	}
	r := e.roleOf(m, call, id)
	e.relied = append(e.relied, r.id.Assumed...)
	if !r.registers("rows") || r.row.Rows == nil || r.row.Rows.Reach != reach || len(r.row.Rows.At) != 1 || r.row.Rows.At[0].From != "rest" {
		return nil, false
	}
	return e.rest(call, r.row.Takes, r.row.Rows.At[0])
}

// rest lists arguments, and is false if they are not all written out.
func (e *reader) rest(call syntax.Node, takes *frameworks.Takes, s frameworks.Source) ([]syntax.Node, bool) {
	nodes, open := e.source(call, takes, s)
	return nodes, !open && !slices.ContainsFunc(call.All(syntax.PartArguments), func(a syntax.Node) bool {
		return a.Kind() != syntax.Argument || a.Attr(syntax.AttrSpread) != ""
	})
}
