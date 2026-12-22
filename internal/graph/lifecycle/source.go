package lifecycle

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// source returns what a call holds at a place. open is set if something there
// cannot be placed.
func (e *engine) source(call syntax.Node, s frameworks.Source) (nodes []syntax.Node, open bool) {
	switch call.Kind() {
	case syntax.Call:
		return checks.At(e.context(), call, s)
	case syntax.Template:
		return nil, true // a tag takes the text apart in its own way
	}
	return nil, false
}

// first returns what the first of the places that a call has holds.
func (e *engine) first(call syntax.Node, places []frameworks.Source) (n syntax.Node, open bool) {
	for _, s := range places {
		if nodes, open := e.source(call, s); open || len(nodes) > 0 {
			return only(nodes), open
		}
	}
	return n, false
}

func (e *engine) context() checks.Context { return checks.Context{Program: e.program, Set: e.Set} }

// only returns the first of some nodes, or none.
func only(nodes []syntax.Node) syntax.Node {
	if len(nodes) == 0 {
		return syntax.Node{}
	}
	return nodes[0]
}

// names lists the names a role gives a declaration, or its own name.
func (e *engine) names(r role, decl syntax.Node) []string {
	var out []string
	for _, s := range r.row.Title {
		if s.From == "value" {
			out = append(out, s.Value.Text)
		}
		nodes, _ := e.source(r.at, s)
		for _, n := range nodes {
			out = append(out, e.title(n))
		}
	}
	if name := declaredName(decl); len(out) == 0 && name != "" {
		out = append(out, name)
	}
	return slices.DeleteFunc(out, func(s string) bool { return s == "" })
}

// title is the text of a constant, or the source of anything else.
func (e *engine) title(n syntax.Node) string {
	if c, ok := e.Constant(n); ok && c.Literal.Form != "" && c.Literal.Complete {
		return c.Literal.Value
	}
	return strings.TrimSpace(n.Tree().Source(n.Span()))
}

// held is the value that a resolved variable was given, if there is one.
func (e *engine) held(id resolve.Identity) syntax.Node {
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
