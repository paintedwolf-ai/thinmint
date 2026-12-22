package checks

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// call is what one link holds, and which of it has a meaning.
type call struct {
	*reader
	link
	receiver syntax.Node
	later    []link // the links after it that can belong to it
	claimed  map[syntax.Node]bool
	matchers map[syntax.Node]bool // the operands that are matchers, or can be
	asked    []string             // the later links that the row asks for
}

// found is what a source holds. If open is set, something there cannot be
// placed.
type found struct {
	nodes   []syntax.Node
	from    []syntax.Node // the arguments that hold the nodes
	present bool
	open    bool
}

// claim marks what was found as understood.
func (c *call) claim(f found) {
	for _, n := range f.from {
		c.claimed[n] = true
	}
}

// at finds what a source names.
func (c *call) at(s frameworks.Source) found {
	switch s.From {
	case "argument":
		return c.argument(s)
	case "rest":
		positional, _ := c.positional()
		if s.Position >= len(positional) {
			return found{}
		}
		out := found{present: true, from: positional[s.Position:]}
		for _, a := range positional[s.Position:] {
			out.nodes = append(out.nodes, value(a))
		}
		return out
	case "type_argument":
		if types := c.node.All(syntax.PartTypeArguments); c.node.Kind() == syntax.Call && s.Position < len(types) {
			return holds(types[s.Position])
		}
	case "receiver":
		return holds(c.receiver)
	case "block":
		return holds(block(c.node), c.node.One(syntax.PartBlock))
	case "link":
		return c.linked(s.Label)
	case "stream":
		return c.linked(string(syntax.OpShl))
	case "value":
		return found{present: true}
	}
	return found{}
}

func holds(n syntax.Node, from ...syntax.Node) found {
	if !n.Valid() {
		return found{}
	}
	return found{nodes: []syntax.Node{n}, from: from, present: true}
}

// argument finds one argument. A position counts those without a label, and
// means nothing after an argument that stands for several.
func (c *call) argument(s frameworks.Source) found {
	positional, whole := c.positional()
	at := slices.IndexFunc(c.arguments, func(a syntax.Node) bool { return s.Label != "" && label(a) == s.Label })
	var a syntax.Node
	switch {
	case s.Label != "" && at >= 0:
		a = c.arguments[at]
	case s.Label != "" || s.Position >= len(positional):
		return found{open: !whole}
	default:
		a = positional[s.Position]
	}
	if spread(a) {
		return found{open: true}
	}
	return holds(value(a), a)
}

// positional gives the arguments that have a position: those without a label,
// up to the first that stands for several. whole is false if there is one.
func (c *call) positional() (out []syntax.Node, whole bool) {
	for _, a := range c.arguments {
		if label(a) != "" {
			continue
		}
		if spread(a) {
			return out, false
		}
		out = append(out, a)
	}
	return out, true
}

// linked finds the argument of a later link, or the link itself if it has none
// or the source takes a link of any name.
func (c *call) linked(name string) found {
	if !slices.Contains(c.asked, name) {
		c.asked = append(c.asked, name)
	}
	var out found
	for i, l := range c.later {
		switch {
		case name == "*" && i == 0:
			return holds(l.node, l.arguments...)
		case l.name != name:
		case len(l.arguments) == 0:
			out.nodes = append(out.nodes, l.node)
		default:
			out.from = append(out.from, l.arguments[0])
			out.nodes = append(out.nodes, value(l.arguments[0]))
		}
	}
	out.present = out.nodes != nil
	return out
}

func value(a syntax.Node) syntax.Node {
	if a.Kind() == syntax.Argument {
		return a.One(syntax.PartValue)
	}
	return a
}

func label(a syntax.Node) string {
	if a.Kind() == syntax.Argument {
		return a.Label()
	}
	return ""
}

func spread(a syntax.Node) bool {
	return a.Kind() == syntax.Argument && a.Attr(syntax.AttrSpread) != ""
}

// block is the trailing block of a call, or the body of the resource that the
// call opens.
func block(n syntax.Node) syntax.Node {
	if n.Kind() != syntax.Call {
		return syntax.Node{}
	}
	if b := n.One(syntax.PartBlock); b.Valid() {
		return b
	}
	p := n.Parent()
	if p.Valid() && p.Kind() == syntax.Binding {
		p = p.Parent()
	}
	if p.Valid() && p.Kind() == syntax.Resource {
		return p.One(syntax.PartBody)
	}
	return syntax.Node{}
}

// facts is what a table needs to know to choose the row for this call.
func (c *call) facts() frameworks.Call {
	count := len(c.arguments)
	positional, whole := c.positional()
	if slices.ContainsFunc(c.arguments, spread) {
		count = -1
	}
	return frameworks.Call{
		Count: count,
		Type: func(position int) frameworks.ArgumentType {
			if position >= len(positional) {
				return ""
			}
			return c.typeOf(value(positional[position]))
		},
		Value: func(at frameworks.Source) frameworks.Value {
			f := c.at(at)
			c.claim(f) // the row says what it means here, if anything
			v := frameworks.Value{Present: f.present, Known: !f.present && !f.open && whole}
			if len(f.nodes) == 1 {
				if k, ok := c.names.Constant(f.nodes[0]); ok && k.Literal.Complete {
					v.Known, v.Text = true, k.Literal.Value
				}
			}
			return v
		},
	}
}

var argumentTypes = map[string]frameworks.ArgumentType{"text": "text", "integer": "integer", "float": "real", "number": "real"}

// typeOf is empty if the type is not established, or can be several.
func (r *reader) typeOf(n syntax.Node) frameworks.ArgumentType {
	if fns, complete := r.names.Functions(n); complete && len(fns) > 0 {
		return "callable"
	}
	kinds := r.names.Kinds(n)
	if len(kinds) == 0 {
		return ""
	}
	out := argumentTypes[kinds[0]]
	for _, k := range kinds {
		if argumentTypes[k] != out {
			return ""
		}
	}
	return out
}
