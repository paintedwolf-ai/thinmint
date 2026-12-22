package lifecycle

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// source returns what a call holds at a place, or nothing.
func source(call syntax.Node, s frameworks.Source) []syntax.Node {
	if call.Kind() != syntax.Call || s.Member != "" {
		return nil
	}
	switch s.From {
	case "block":
		return present(call.One(syntax.PartBlock))
	case "receiver":
		if callee := call.One(syntax.PartCallee); callee.Valid() {
			return present(callee.One(syntax.PartObject))
		}
	case "type_argument":
		return single(call.All(syntax.PartTypeArguments), s.Position)
	case "argument":
		if s.Label != "" {
			return labeled(call, s.Label)
		}
		return single(positional(call), s.Position)
	case "rest":
		if args := positional(call); s.Position <= len(args) {
			return args[s.Position:]
		}
	}
	return nil
}

func labeled(call syntax.Node, label string) []syntax.Node {
	for _, a := range call.All(syntax.PartArguments) {
		if a.Kind() == syntax.Argument && a.Label() == label {
			return present(a.One(syntax.PartValue))
		}
	}
	return nil
}

// positional lists the arguments without a label, up to one whose number of
// values is not written.
func positional(call syntax.Node) []syntax.Node {
	var out []syntax.Node
	for _, a := range call.All(syntax.PartArguments) {
		if a.Kind() != syntax.Argument || a.Attr(syntax.AttrSpread) == "list" {
			break
		}
		if a.Label() == "" && a.Attr(syntax.AttrSpread) == "" {
			out = append(out, a.One(syntax.PartValue))
		}
	}
	return out
}

// spreads reports whether a call takes arguments that are not written out.
func spreads(call syntax.Node) bool {
	return call.Kind() == syntax.Call && slices.ContainsFunc(call.All(syntax.PartArguments), func(a syntax.Node) bool {
		return a.Kind() != syntax.Argument || a.Attr(syntax.AttrSpread) != ""
	})
}

func present(n syntax.Node) []syntax.Node {
	if !n.Valid() {
		return nil
	}
	return []syntax.Node{n}
}

func single(nodes []syntax.Node, i int) []syntax.Node {
	if i >= len(nodes) {
		return nil
	}
	return nodes[i : i+1]
}

func first(nodes []syntax.Node) syntax.Node {
	if len(nodes) == 0 {
		return syntax.Node{}
	}
	return nodes[0]
}

// firstSource returns what the first source that a call has holds.
func firstSource(call syntax.Node, sources []frameworks.Source) syntax.Node {
	for _, s := range sources {
		if nodes := source(call, s); len(nodes) > 0 {
			return nodes[0]
		}
	}
	return syntax.Node{}
}

// names lists the names a role gives a declaration, or its own name.
func (e *engine) names(r role, decl syntax.Node) []string {
	var out []string
	for _, s := range r.row.Title {
		if s.From == "value" {
			out = append(out, s.Value)
		}
		for _, n := range source(r.at, s) {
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
