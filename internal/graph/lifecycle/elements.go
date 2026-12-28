package lifecycle

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// A resolved item can point outside its original entry. Keep the source
// to check ownership before taking a key from the surrounding syntax.
type entrySource struct {
	sequence, other syntax.Node
}

// elements lists the items of a list that is written out, through a variable
// that nothing else changes, or a call whose row says that it makes one.
// A framework can require a particular collection form at the source.
func (e *reader) elements(n syntax.Node, accept func(syntax.Node) bool) (items []syntax.Node, table entrySource, ok bool) {
	switch n.Kind() {
	case syntax.Collection:
		entries := n.All(syntax.PartEntries)
		if len(entries) > maxRows || accept != nil && !accept(n) {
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
			table.sequence = n
		} else {
			table.other = n
		}
		return items, table, true
	case syntax.Call:
		items, state := e.packed(n, "value")
		return items, table, state == packedValues
	}
	c, ok := e.program.Entries(n)
	if !ok || accept != nil && !accept(c.At) {
		return nil, table, false
	}
	e.relied = append(e.relied, c.Assumed...)
	if c.Items == nil || len(c.Items) > maxRows || e.mayChange(c) {
		return nil, table, false
	}
	sequence, complete := c.Iteration(e.entryIdentity, e.Constant)
	if !complete {
		return nil, table, false
	}
	if sequence {
		table.sequence = c.At
	} else {
		table.other = c.At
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

// Passing a row or part of one can change a table just as passing it whole can.
func (e *reader) mayChange(c resolve.Constant) bool {
	for _, use := range c.Shared {
		if e.mayWrite(use, c) {
			return true
		}
	}
	return slices.ContainsFunc(c.Keys, e.mayChange) || slices.ContainsFunc(c.Items, e.mayChange)
}

// A row may also read a sequence of labels. A callback at that place can run.
func (e *reader) mayWrite(use syntax.Node, c resolve.Constant) bool {
	if use.Kind() != syntax.Argument || use.Attr(syntax.AttrSpread) != "" {
		return true
	}
	call := use.Parent()
	var roles []role
	var open syntax.Node
	if p := call.Parent(); p.Valid() && p.Kind() == syntax.Annotation {
		roles = e.annotation(call, 0)
	} else {
		roles, open = e.callRoles(call)
	}
	if open.Valid() || len(roles) == 0 {
		return true
	}
	r := roles[len(roles)-1]
	if r.at != call || r.unfit || r.row == nil || r.row.Rows == nil || r.unknownField("rows") {
		return true
	}
	rows := r.row.Rows
	inputs := [][]frameworks.Source{rows.At, rows.Names, nil}
	if len(rows.Labels) > 0 && c.Items != nil && rowSequence(c.At) {
		inputs[2] = rows.Labels
	}
	for _, places := range inputs {
		n, unknown := e.first(call, r.row.Takes, places)
		if !unknown && n.Valid() && n == use.One(syntax.PartValue) {
			for _, role := range roles {
				e.relied = append(e.relied, role.id.Assumed...)
			}
			return false
		}
	}
	return true
}

func rowList(n syntax.Node) bool {
	return n.Valid() && n.Kind() == syntax.Collection && n.Attr(syntax.AttrForm) == "list"
}

func rowSequence(n syntax.Node) bool {
	if !n.Valid() || n.Kind() != syntax.Collection {
		return false
	}
	form := n.Attr(syntax.AttrForm)
	return form == "list" || form == "tuple"
}

// An item can come from a written sequence or a typed collection whose
// element type identifies its values. A record's fields are not loop items.
func (e *reader) loopSource(n syntax.Node) bool {
	if rowSequence(n) {
		return true
	}
	if !n.Valid() || n.Kind() != syntax.Collection {
		return false
	}
	typ, _ := resolve.CollectionShape(n, e.entryIdentity)
	return typ.ElementType().Valid()
}

// wholeRows decides once for the table. A single non-array proves that
// even array rows pass whole. Otherwise every row must be a known array.
func wholeRows(items []syntax.Node) (whole, known bool) {
	all := true
	for _, item := range items {
		switch item.Kind() {
		case syntax.Literal:
			// An array hole can read as undefined but be skipped by iteration.
			if v := item.Literal(); v.Form == "null" && v.Value == "undefined" {
				return false, false
			}
			whole = true
		case syntax.Collection:
			switch item.Attr(syntax.AttrForm) {
			case "list":
			case "map", "record":
				whole = true
			default:
				all = false
			}
		default:
			all = false
		}
	}
	return whole, whole || all
}

// unpack lists the arguments for one row under the table's binding convention.
func (e *reader) unpack(n syntax.Node, targets []syntax.Node, reach string, whole bool) ([]syntax.Node, bool) {
	if whole {
		return []syntax.Node{n}, true
	}
	if reach == "names" && !rowSequence(n) {
		return nil, false
	}
	switch n.Kind() {
	case syntax.Collection:
		if form := n.Attr(syntax.AttrForm); form != "map" && form != "record" {
			items, _, ok := e.elements(n, nil)
			return items, ok && len(items) != 0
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

type packing uint8

const (
	ordinaryItem packing = iota
	packedValues
	unreadPack
)

// A recognized row wrapper can carry marks even when its arguments
// cannot be unpacked. An ordinary call supplies only a value.
func (e *reader) packed(call syntax.Node, reach string) ([]syntax.Node, packing) {
	if call.Kind() != syntax.Call || !call.One(syntax.PartCallee).Valid() {
		return nil, ordinaryItem
	}
	id := e.Identity(call.One(syntax.PartCallee))
	m, ok := e.Row(surface(call), id)
	if !ok {
		return nil, ordinaryItem
	}
	r := e.roleOf(m, call, id)
	e.relied = append(e.relied, r.id.Assumed...)
	if !r.registers("rows") {
		return nil, ordinaryItem
	}
	rows := r.row.Rows
	if r.unfit || r.unknownField("rows") || rows == nil || rows.Reach != reach || len(rows.At) != 1 || rows.At[0].From != "rest" {
		return nil, unreadPack
	}
	values, ok := e.rest(call, r.row.Takes, rows.At[0])
	if !ok {
		return nil, unreadPack
	}
	return values, packedValues
}

// rest lists arguments, and is false if they are not all written out.
func (e *reader) rest(call syntax.Node, takes *frameworks.Takes, s frameworks.Source) ([]syntax.Node, bool) {
	nodes, open := e.source(call, takes, s)
	return nodes, !open && !slices.ContainsFunc(call.All(syntax.PartArguments), func(a syntax.Node) bool {
		return a.Kind() != syntax.Argument || a.Attr(syntax.AttrSpread) != ""
	})
}
