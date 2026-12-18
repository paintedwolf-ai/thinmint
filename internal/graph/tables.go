package graph

import (
	"slices"
)

// Recognize a static range of named records with exactly one direct subtest.
// Unnamed fields, dynamic construction, and extra loop statements stay opaque.
func (b *builder) goTable(n *node, u *unit, setup []event) bool {
	if kind(n) != "for_statement" || n.NamedChildCount() == 0 || kind(n.NamedChild(0)) != "range_clause" {
		return false
	}
	r := n.NamedChild(0)
	names := unpack(field(r, "left"))
	if len(names) != 2 || b.text(names[0]) != "_" {
		return false
	}
	item := b.text(names[1])
	c := field(n, "body")
	for kind(c) == "block" || kind(c) == "statement_list" || kind(c) == "expression_statement" {
		if c.NamedChildCount() != 1 {
			return false
		}
		c = c.NamedChild(0)
	}
	if kind(c) != "call_expression" || !b.registersTest(u, b.text(field(c, "function"))) {
		return false
	}
	name, body, test := b.function(c)
	if !test || body == nil {
		return false
	}
	list := b.term(field(r, "right"), 0)
	if list.kind == "id" {
		for _, e := range setup {
			if e.op == "bind" && len(e.names) == 1 && e.names[0] == list.raw && len(e.args) == 1 {
				list = e.args[0]
			}
		}
	}
	if list.kind != "collection" || len(list.args) == 0 || len(list.args) > maxDeclaredRows {
		return false
	}
	var keys []string
	var rows [][]term
	for i, entry := range list.args {
		if entry.kind != "collection" || len(entry.args) == 0 {
			return false
		}
		var values []term
		for j, p := range entry.args {
			if p.kind != "pair" || len(p.args) != 2 || p.name == "" {
				return false
			}
			key := item + "." + p.name
			if i == 0 {
				keys = append(keys, key)
			}
			if j >= len(keys) || keys[j] != key {
				return false
			}
			values = append(values, p.args[1])
		}
		if len(values) != len(keys) {
			return false
		}
		rows = append(rows, values)
	}
	u.hasSubtests = true
	b.collect(c, body, u.name+"/"+name, true, slices.DeleteFunc(slices.Clone(setup), func(e event) bool { return e.op != "bind" }))
	child := &b.result[len(b.result)-1]
	b.attachDeclaredRows(child, nil, c, item, DeclaredRows{Params: keys, Rows: rows})
	return true
}
