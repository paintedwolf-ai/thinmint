package lifecycle

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// elements lists the items of a list that is written out, through a variable
// that nothing else changes, or a call whose row says that it makes one.
// For a dense typed sequence it also returns the literal owning the slots.
func (e *reader) elements(n syntax.Node) (items []syntax.Node, table syntax.Node, ok bool) {
	switch n.Kind() {
	case syntax.Collection:
		entries := n.All(syntax.PartEntries)
		if len(entries) == 0 || len(entries) > maxRows {
			return nil, table, false
		}
		entries, sequence, complete := resolve.IterationEntries(n, entries, e.entryIdentity, e.Constant)
		if !complete {
			return nil, table, false
		}
		items = make([]syntax.Node, len(entries))
		for i, x := range entries {
			if x.Kind() != syntax.Entry || x.Attr(syntax.AttrSpread) != "" {
				return nil, table, false
			}
			items[i] = x.One(syntax.PartValue)
		}
		if sequence {
			table = n
		}
		return items, table, true
	case syntax.Call:
		items, ok = e.packed(n, "value")
		return items, table, ok
	}
	c, ok := e.Constant(n)
	switch {
	case !ok:
		return e.variable(n)
	case c.Literal.Form != "":
		return []syntax.Node{n}, table, true // one value where a list may stand
	case slices.ContainsFunc(c.Shared, e.mayChange) || len(c.Items) == 0 || len(c.Items) > maxRows:
		return nil, table, false
	}
	sequence, complete := c.Iteration(e.entryIdentity, e.Constant)
	if !complete {
		return nil, table, false
	}
	if sequence {
		table = c.At
	}
	for _, item := range c.Items {
		items = append(items, item.At)
	}
	return items, table, true
}

func (e *reader) entryIdentity(at syntax.Node) resolve.Identity {
	id := e.Identity(at)
	e.relied = append(e.relied, id.Assumed...)
	return id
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
func (e *reader) variable(n syntax.Node) ([]syntax.Node, syntax.Node, bool) {
	if n.Kind() != syntax.Name && n.Kind() != syntax.Member {
		return nil, syntax.Node{}, false
	}
	id := e.Identity(n)
	if id.Outcome != resolve.Definite {
		return nil, syntax.Node{}, false
	}
	decl := id.Decl
	if p := decl.Parent(); decl.Kind() != syntax.Field && p.Valid() {
		decl = p
	}
	value := valueOf(decl)
	if !value.Valid() || value.Kind() != syntax.Collection || !decl.Has(syntax.IsConst) && !decl.Has(syntax.IsConstant) {
		return nil, syntax.Node{}, false
	}
	if e.touches(n.Tree().Root(), n, id.Decl) || id.Decl.Tree() != n.Tree() && e.touches(id.Decl.Tree().Root(), n, id.Decl) {
		return nil, syntax.Node{}, false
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
			items, _, ok := e.elements(n)
			return items, ok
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
