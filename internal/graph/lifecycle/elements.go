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
		if slices.ContainsFunc(n.All(syntax.PartEntries), func(x syntax.Node) bool { return x.Kind() != syntax.Entry || x.Attr(syntax.AttrSpread) != "" }) {
			return nil, false
		}
		items := entryValues(n)
		return items, len(items) > 0 && len(items) <= maxRows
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
	return out, true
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

// memberRows reads the function, field or property that a row names. A source
// without a name takes that of the test.
func (e *reader) memberRows(r role, params []syntax.Node, f *found) ([]Row, bool) {
	name := f.decl.Name()
	at, open := e.first(r.at, r.row.Takes, r.row.Rows.At)
	if open {
		return nil, false
	}
	if at.Valid() {
		text, ok := e.constantText(at)
		if !ok {
			return nil, false
		}
		name = text
	}
	var match []syntax.Node
	for _, s := range f.scope.chain() {
		if s.kind != inClass {
			continue
		}
		for _, c := range s.family() {
			for _, m := range e.members(c.node) {
				if m != f.decl && declaredName(m) == name {
					match = append(match, m)
				}
			}
		}
	}
	if len(match) != 1 {
		return nil, false
	}
	items, ok := e.supplied(match[0])
	if !ok {
		return nil, false
	}
	return e.eachRow(items, r, params)
}

// supplied lists what a member returns or yields, if its body does only that.
func (e *reader) supplied(member syntax.Node) ([]syntax.Node, bool) {
	if value := valueOf(member); value.Valid() {
		return e.elements(value)
	}
	if member.Kind() == syntax.Field {
		member = member.One(syntax.PartGetter)
	}
	if !member.Valid() || !callableOf(member).body().Valid() {
		return nil, false
	}
	body := callableOf(member).body()
	items := []syntax.Node{body}
	if body.Kind() == syntax.Block {
		items = body.All(syntax.PartItems)
	}
	if len(items) == 1 && items[0].Kind() != syntax.Yield {
		value := items[0]
		if value.Kind() == syntax.Exit && value.Attr(syntax.AttrForm) == "return" {
			value = value.One(syntax.PartValue)
		}
		if !value.Valid() {
			return nil, false
		}
		return e.elements(value)
	}
	var out []syntax.Node
	for _, item := range items {
		if item.Kind() != syntax.Yield || item.Attr(syntax.AttrForm) == "each" || !item.One(syntax.PartValue).Valid() {
			return nil, false
		}
		value := item.One(syntax.PartValue)
		if value.Kind() == syntax.Entry { // a row with a key, as in yield 'one' => [1]
			value = value.One(syntax.PartValue)
		}
		out = append(out, value)
	}
	return out, len(out) > 0
}
