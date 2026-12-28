package checks

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// call is what one link holds, and which of it has a meaning.
type call struct {
	*reader
	link
	receiver   syntax.Node
	double     *Step  // the last one of the chain, which says what a check of its calls expects
	later      []link // the links after it that can belong to it
	claimed    map[syntax.Node]bool
	matchers   map[syntax.Node]bool // the operands that are matchers, or can be
	asked      []string             // the later links that the row asks for
	opened     map[syntax.Node]bool // the arguments of which the row asks for a member
	parameters []string             // their names, if the row lists them
	optional   []int                // the places where a null is no argument
}

func newCall(r *reader, l link) *call {
	return &call{reader: r, link: l, receiver: l.object, claimed: map[syntax.Node]bool{}, matchers: map[syntax.Node]bool{}, opened: map[syntax.Node]bool{}}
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
		var out found
		for _, a := range positional[s.Position:] {
			if a.Valid() {
				out.present, out.from, out.nodes = true, append(out.from, a), append(out.nodes, value(a))
			}
		}
		return out
	case "labeled":
		var out found
		for _, a := range c.arguments {
			if a.Kind() == syntax.Argument && a.Attr(syntax.AttrSpread) == "map" {
				return found{open: true}
			}
			if label(a) != "" && !c.claimed[a] {
				out.present, out.from, out.nodes = true, append(out.from, a), append(out.nodes, value(a))
			}
		}
		return out
	case "type_argument":
		if types := c.node.All(syntax.PartTypeArguments); c.node.Kind() == syntax.Call && s.Position < len(types) {
			return holds(types[s.Position])
		}
	case "receiver":
		return holds(c.receiver)
	case "replaced":
		if c.double != nil {
			return holds(c.double.replaced().Node)
		}
	case "block":
		return holds(resourceBody(c.node))
	case "link":
		return c.linked(s.Label)
	case "assigned":
		return assigned(c.node)
	case "stream":
		return c.linked(string(syntax.OpShl))
	case "value":
		return found{present: true}
	}
	return found{}
}

// assigned finds the value that is assigned to a name. An assignment to several
// names, or with an operator, leaves it open.
func assigned(n syntax.Node) found {
	p, parted := n.Parent(), false
	for p.Valid() && slices.Contains([]syntax.Kind{syntax.Pattern, syntax.Collection, syntax.Entry}, p.Kind()) {
		n, p, parted = p, p.Parent(), true
	}
	if !p.Valid() || p.Kind() != syntax.Binding || !slices.Contains(p.All(syntax.PartTargets), n) {
		return found{}
	}
	values := p.All(syntax.PartValues)
	if len(p.All(syntax.PartTargets)) != 1 || len(values) != 1 || len(p.Ops()) > 0 || parted {
		return found{open: true}
	}
	return holds(values[0])
}

func holds(n syntax.Node, from ...syntax.Node) found {
	if !n.Valid() {
		return found{}
	}
	return found{nodes: []syntax.Node{n}, from: from, present: true}
}

// A label in a positional macro operand may assign. Skipping it would
// move a later operand or message into its place.
func (c *call) mayAssign(at frameworks.Source) bool {
	if at.From != "argument" || at.Label != "" || at.Position >= len(c.arguments) {
		return false
	}
	name := label(c.arguments[at.Position])
	return name != "" && !slices.Contains(c.parameters, name) && c.node.Attr(syntax.AttrForm) == "macro"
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
	if !a.Valid() {
		return found{open: !whole}
	}
	if spread(a) {
		return found{open: true}
	}
	if s.Member != "" {
		return c.member(a, s.Member)
	}
	return holds(value(a), a)
}

// member finds a member of an object that is written as an argument. A constant
// has none. Of anything else, nothing is known.
func (c *call) member(a syntax.Node, name string) found {
	c.opened[a] = true
	n := value(a)
	if !written(n) {
		_, constant := c.names.Constant(n)
		return found{open: !constant}
	}
	var out found
	for _, e := range n.All(syntax.PartEntries) { // the last one counts
		key := e.One(syntax.PartKey)
		field, known := resolve.FieldKey(e, c.names.Identity)
		switch {
		case e.Attr(syntax.AttrSpread) != "" || !key.Valid() || !known:
			out = found{open: true}
		case field:
			if key.Name() == name {
				out = holds(e.One(syntax.PartValue), e)
			}
		default:
			k, ok := c.constant(key)
			label := k.Literal.AsKey(n.Tree().Surface().Rules.MemberKeys)
			if !ok || !label.Complete {
				out = found{open: true}
			} else if label.Value == name {
				out = holds(e.One(syntax.PartValue), e)
			}
		}
	}
	return out
}

// positional gives the arguments that have a position: those without a label up
// to the first that stands for several, and those with the name of a parameter.
// One that is left out is not valid. whole is false if one stands for several.
func (c *call) positional() (out []syntax.Node, whole bool) {
	out, whole, _ = c.placed()
	for _, at := range c.optional {
		if at >= len(out) || !out[at].Valid() {
			continue
		}
		if k, ok := c.constant(value(out[at])); ok && k.Literal.Form == "null" {
			c.claimed[out[at]] = true
			out[at] = syntax.Node{}
		}
	}
	return out, whole
}

// placed is positional with every null that is written. twice is true if two
// arguments are for one parameter, which is no call that can be made.
func (c *call) placed() (out []syntax.Node, whole, twice bool) {
	whole = true
	for i, a := range c.arguments {
		at := len(out)
		switch l := label(a); {
		case spread(a):
			whole = false
			continue
		case l != "":
			if at = slices.Index(c.parameters, l); at < 0 {
				continue
			}
		case !whole:
			continue
		case c.parameters != nil: // a labelled one before it stands in its own place
			at = i
		}
		for len(out) <= at {
			out = append(out, syntax.Node{})
		}
		twice = twice || out[at].Valid()
		out[at] = a
	}
	return out, whole, twice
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

// resourceBody finds the body of the resource opened by this call.
func resourceBody(n syntax.Node) syntax.Node {
	if n.Kind() != syntax.Call {
		return syntax.Node{}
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
	var labels []string
	for _, a := range c.arguments {
		if l := label(a); l != "" {
			labels = append(labels, l)
		}
	}
	if slices.ContainsFunc(c.arguments, spread) {
		count = -1
	}
	return frameworks.Call{
		Count:  count,
		Labels: labels,
		Matcher: func(position int, group string) frameworks.Settled {
			if position >= len(positional) || !positional[position].Valid() {
				return frameworks.Open
			}
			return c.matches(value(positional[position]), group)
		},
		Assume: func(at frameworks.Source) {
			for _, n := range c.at(at).nodes {
				c.function(n)
			}
		},
		Named: func(names []string) frameworks.Call {
			in := *c
			in.parameters = names
			return in.facts()
		},
		Type: func(position int) frameworks.ArgumentType {
			if position >= len(positional) || !positional[position].Valid() {
				if whole && (c.parameters != nil || position < len(positional)) {
					return frameworks.NoArgument
				}
				return ""
			}
			n := value(positional[position])
			t := c.typeOf(n)
			if t == "" {
				if _, ok := c.read(c.origin(n), c.set.AnyMatcher); ok {
					return frameworks.MatcherType
				}
			}
			return t
		},
		Value: func(at frameworks.Source) frameworks.Value {
			f := c.at(at)
			c.claim(f) // the row says what it means here, if anything
			v := frameworks.Value{Present: f.present, Known: !f.present && !f.open && whole}
			if len(f.nodes) == 1 {
				v.Type, v.Failure = c.typeOf(f.nodes[0]), c.failure(f.nodes[0])
				origin := c.origin(f.nodes[0])
				made := []syntax.Kind{syntax.Collection, syntax.Comprehension, syntax.Lambda, syntax.Type}
				v.Made = slices.Contains(made, origin.Kind()) || v.Type == "class" || origin.Kind() == syntax.Template && !origin.One(syntax.PartTag).Valid()
				if k, ok := c.constant(f.nodes[0]); ok {
					v.Made = v.Made || k.Items != nil
					if k.Literal.Complete {
						v.Known, v.Constant = true, frameworks.Constant{Form: k.Literal.Form, Text: k.Literal.Value}
					}
				}
				if id := c.names.Identity(origin); id.Outcome == resolve.External {
					c.rely(id.Assumed)
					v.Name = id.FullName()
				}
			}
			return v
		},
	}
}

var argumentTypes = map[string]frameworks.ArgumentType{"float": "real", "number": "real", "tuple": "list"}

// typeOf is empty if the type is not established, or can be several. A type that
// no table can name is still known to be none of those.
func (r *reader) typeOf(n syntax.Node) frameworks.ArgumentType {
	if written(r.origin(n)) {
		return "object"
	}
	if r.class(n) {
		return "class"
	}
	if k, ok := r.names.Constant(n); ok && k.Literal.Form == "pattern" {
		r.rely(k.Assumed)
		return "pattern"
	}
	if n.Kind() == syntax.Lambda {
		return "callable"
	}
	if fns, complete, assumed := r.names.Functions(n); complete && len(fns) > 0 {
		r.rely(assumed)
		return "callable"
	}
	out := frameworks.ArgumentType("")
	for i, k := range r.kinds(n) {
		t := frameworks.ArgumentType(k)
		if known, ok := argumentTypes[k]; ok {
			t = known
		}
		if i > 0 && t != out {
			return ""
		}
		out = t
	}
	return out
}

// written reports whether an expression writes a value with its members: an
// object, or a map with keys.
func written(n syntax.Node) bool {
	return n.Kind() == syntax.Collection && slices.Contains([]string{"map", "record"}, n.Attr(syntax.AttrForm))
}

// class reports whether an expression names a class: one of the project, or a
// failure type of the language or of a framework.
func (r *reader) class(n syntax.Node) bool {
	if n.Kind() == syntax.Type {
		return true
	}
	if n.Kind() != syntax.Name && n.Kind() != syntax.Member {
		return false
	}
	id := r.names.Identity(n)
	is := id.Outcome == resolve.Definite && id.Decl.Kind() == syntax.Class || id.Outcome != resolve.Definite && r.listed(id.FullName(), n)
	if is {
		r.rely(id.Assumed)
	}
	return is
}
