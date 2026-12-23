package lifecycle

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// source returns what a call holds at a place, by the parameters that its row
// takes. open is set if something there cannot be placed.
func (e *reader) source(call syntax.Node, takes *frameworks.Takes, s frameworks.Source) (nodes []syntax.Node, open bool) {
	switch call.Kind() {
	case syntax.Call:
		return checks.At(e.context(), call, takes, s)
	case syntax.Field, syntax.Binding:
		if v := valueOf(call); s.From == "assigned" && v.Valid() {
			return []syntax.Node{v}, false
		}
	case syntax.Template:
		return nil, true // a tag takes the text apart in its own way
	}
	return nil, false
}

// first returns what the first of the places that a call has holds.
func (e *reader) first(call syntax.Node, takes *frameworks.Takes, places []frameworks.Source) (n syntax.Node, open bool) {
	for _, s := range places {
		if nodes, open := e.source(call, takes, s); open || len(nodes) > 0 {
			return only(nodes), open
		}
	}
	return n, false
}

func (e *reader) only(call syntax.Node, takes *frameworks.Takes, s frameworks.Source) syntax.Node {
	if s.From == "" {
		return syntax.Node{}
	}
	nodes, _ := e.source(call, takes, s)
	return only(nodes)
}

func (e *reader) context() checks.Context { return checks.Context{Program: e.program, Set: e.Set} }

// only returns the first of some nodes, or none.
func only(nodes []syntax.Node) syntax.Node {
	if len(nodes) == 0 {
		return syntax.Node{}
	}
	return nodes[0]
}

// names lists the names a role gives a declaration, or its own name.
func (e *reader) names(r role, decl syntax.Node) []string {
	var out []string
	for _, s := range r.row.Title {
		if s.From == "value" {
			out = append(out, s.Value.Text)
		}
		nodes, _ := e.source(r.at, r.row.Takes, s)
		for _, n := range nodes {
			if len(out) == 0 || !symbol(n) {
				out = append(out, e.title(n))
			}
		}
	}
	if name := declaredName(decl); len(out) == 0 && name != "" {
		out = append(out, name)
	}
	return slices.DeleteFunc(out, func(s string) bool { return s == "" })
}

// symbol reports whether a node is a symbol such as :slow. Beside a title it is
// a tag and no part of the name.
func symbol(n syntax.Node) bool { return n.Kind() == syntax.Literal && n.Literal().Form == "symbol" }

// title is the text of a constant, or the source of anything else.
func (e *reader) title(n syntax.Node) string {
	if text, ok := e.constantText(n); ok {
		return text
	}
	return strings.TrimSpace(n.Tree().Source(n.Span()))
}

// held is the value that a resolved variable was given, if there is one.
func (e *reader) held(id resolve.Identity) syntax.Node {
	n := id.Decl
	if p := n.Parent(); p.Valid() && n.Kind() != syntax.Field && p.Kind() == syntax.Binding {
		n = p
	}
	return valueOf(n)
}

// valueOf returns the one value of a binding or field.
func valueOf(n syntax.Node) syntax.Node {
	switch n.Kind() {
	case syntax.Field:
		return n.One(syntax.PartValue)
	case syntax.Binding:
		if len(n.All(syntax.PartValues)) == 1 && len(n.All(syntax.PartTargets)) == 1 {
			return n.One(syntax.PartValues)
		}
	}
	return syntax.Node{}
}

func entryValues(collection syntax.Node) []syntax.Node {
	var out []syntax.Node
	for _, entry := range collection.All(syntax.PartEntries) {
		if entry.Kind() == syntax.Entry {
			out = append(out, entry.One(syntax.PartValue))
		}
	}
	return out
}
