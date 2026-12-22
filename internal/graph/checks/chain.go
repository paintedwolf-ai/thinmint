package checks

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// names is what a reader asks the resolver.
type names interface {
	Identity(syntax.Node) resolve.Identity
	Member(of resolve.Identity, member syntax.Node) resolve.Identity
	Kinds(syntax.Node) []string
	Functions(syntax.Node) ([]syntax.Node, bool)
	Constant(syntax.Node) (resolve.Constant, bool)
}

type reader struct {
	names   names
	set     *frameworks.Set
	known   Known
	surface string
}

// find gives the rows of a name that starts an expression.
type find func(surface string, id resolve.Identity) (frameworks.Match, bool)

// link is one name of a chain, with the arguments it is given.
type link struct {
	node, object syntax.Node // object is what the name is reached through
	name         string
	arguments    []syntax.Node
}

// links takes an expression apart, from the innermost name outward. x.f(1) is
// one link, and so is an operator with what stands on its right.
func links(n syntax.Node) []link {
	var out []link
	for n.Valid() {
		l := link{node: n}
		switch n.Kind() {
		case syntax.Call:
			l.arguments = n.All(syntax.PartArguments)
			switch callee := n.One(syntax.PartCallee); {
			case callee.Valid() && callee.Kind() == syntax.Member:
				l.object, l.name = callee.One(syntax.PartObject), callee.One(syntax.PartName).Name()
			case callee.Valid() && callee.Kind() == syntax.Call:
				l.object, l.name = callee, "()"
			}
		case syntax.Member:
			l.object, l.name = n.One(syntax.PartObject), n.One(syntax.PartName).Name()
		case syntax.OperatorNode:
			operands := n.All(syntax.PartOperands)
			if len(operands) != 2 {
				return reversed(out)
			}
			l.object, l.name, l.arguments = operands[0], string(n.Ops()[0]), operands[1:]
		case syntax.Name:
		default:
			return reversed(out)
		}
		out = append(out, l)
		n = l.object
	}
	return reversed(out)
}

func reversed(l []link) []link {
	slices.Reverse(l)
	return l
}

// chain is an expression that has been read up to some link.
type chain struct {
	Expression
	name    string // what the next link continues. It is empty when none can.
	words   []string
	subject Subject
	next    bool // the next check is negated
	rest    bool // every later check is
	joined  Join
	ended   bool // a link has no row
}

// read gives the meaning of an expression whose first name has rows in start.
func (r *reader) read(n syntax.Node, start find) (Expression, bool) {
	var c chain
	rest := links(n)
	for len(rest) > 0 && !c.ended {
		l := rest[0]
		if c.name != "" && slices.Contains(c.words, l.name) {
			rest = rest[1:]
			continue
		}
		if c.name != "" {
			m, ok := r.set.Link(r.surface, c.name, l.name)
			if !ok {
				c.stop(l.node, "the chain has no row for this link")
				break
			}
			rest = rest[r.step(&c, rest, m, nil):]
			continue
		}
		// What was read so far is an ordinary part of a longer expression.
		c = chain{}
		id := r.identity(l)
		m, ok := start(r.surface, id)
		if !ok {
			rest = rest[1:]
			continue
		}
		rest = rest[r.step(&c, rest, m, id.Assumed):]
	}
	return c.Expression, len(c.Steps)+len(c.Gaps) > 0
}

func (c *chain) stop(at syntax.Node, reason string) {
	c.Gaps, c.ended = append(c.Gaps, Gap{at, reason}), true
}

// identity resolves the name of a link, by what its object holds if the caller
// knows that.
func (r *reader) identity(l link) resolve.Identity {
	member := l.node
	if l.node.Kind() == syntax.Call {
		member = l.node.One(syntax.PartCallee)
	}
	if l.object.Valid() && member.Valid() && member.Kind() == syntax.Member {
		if of, ok := r.known(l.object); ok {
			return r.names.Member(of, member)
		}
	}
	return r.names.Identity(l.node)
}
