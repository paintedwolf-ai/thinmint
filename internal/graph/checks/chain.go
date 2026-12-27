package checks

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// Names is what a reader asks the resolver.
type Names interface {
	Identity(syntax.Node) resolve.Identity
	Member(of resolve.Identity, member syntax.Node) resolve.Identity
	Kinds(syntax.Node) (names []string, assumed []resolve.Assumption)
	Functions(syntax.Node) (fns []syntax.Node, complete bool, assumed []resolve.Assumption)
	Type(syntax.Node) resolve.Identity
	Lineage(class syntax.Node) (classes []syntax.Node, outside []resolve.Base, assumed []resolve.Assumption)
	Declares(class syntax.Node) []syntax.Node
	Constant(syntax.Node) (resolve.Constant, bool)
}

type reader struct {
	names   Names
	set     *frameworks.Set
	runners []string
	known   Known
	surface string
	relied  []resolve.Assumption // what the answers used for the step being read assume
}

// find gives the rows of a name that starts an expression.
type find func(surface string, id resolve.Identity, runners ...string) (frameworks.Match, bool)

// equal finds the matchers that the equality of the language asks.
func (r *reader) equal(surface string, id resolve.Identity, runners ...string) (frameworks.Match, bool) {
	m, _, ok := r.set.Equal(surface, id, runners...)
	return m, ok
}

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
	for l, ok := linkOf(n); ok; l, ok = linkOf(l.object) {
		out = append(out, l)
	}
	return reversed(out)
}

// linkOf gives the last link of an expression. It is false if the expression is
// neither a name nor reached through one.
func linkOf(n syntax.Node) (link, bool) {
	l := link{node: n}
	if !n.Valid() {
		return l, false
	}
	switch n.Kind() {
	case syntax.Call:
		if n.IsElement() {
			return l, false
		}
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
			return l, false
		}
		l.object, l.name, l.arguments = operands[0], string(n.Ops()[0]), operands[1:]
	case syntax.Name:
	default:
		return l, false
	}
	return l, true
}

func reversed(l []link) []link {
	slices.Reverse(l)
	return l
}

// chain is an expression that has been read up to some link.
type chain struct {
	Expression
	Chain   // without a name, no link can continue
	subject Subject
	ended   bool // a link has no row
	expects int  // the place of the step that expects a call, counted from one
}

// read gives the meaning of an expression whose first name has rows in start.
func (r *reader) read(n syntax.Node, start find) (Expression, bool) {
	var c chain
	rest := links(n)
	for len(rest) > 0 && !c.ended {
		l := rest[0]
		if held, ok := r.held(l); ok && c.name == "" {
			c = chain{Chain: held, subject: Subject{Node: l.object}}
		}
		if c.name != "" && slices.Contains(strings.Fields(c.words), l.name) {
			rest = rest[1:]
			continue
		}
		if c.name != "" {
			m, ok := r.set.Link(r.surface, c.name, l.name)
			sets := ""
			if ok && m.Assigned() && !assigned(l.node).present && !assigned(l.node).open {
				ok = false // the value is only read
				if row, open := m.Check(frameworks.Call{}); row != nil && len(open) == 0 {
					sets = row.Sets
				}
			}
			if !ok && c.members {
				c.member(l)
				c.Value.Sets = sets
				rest = rest[1:]
				continue
			}
			if !ok {
				c.stop(l.node, "the chain has no row for this link")
				break
			}
			rest = rest[r.step(&c, rest, m, nil):]
			continue
		}
		// What was read so far is an ordinary part of a longer expression.
		c = chain{}
		rest = rest[r.longest(rest, start):]
		l = rest[0]
		id := r.identity(l)
		m, ok := start(r.surface, id, r.runners...)
		if !ok {
			rest = rest[1:]
			continue
		}
		rest = rest[r.step(&c, rest, m, slices.Concat(id.Assumed, id.Placed)):] // a row is found by the full name
	}
	c.expected()
	return c.Expression, len(c.Steps)+len(c.Gaps) > 0 || c.Path != ""
}

// held gives the chain that the object of a link holds.
func (r *reader) held(l link) (Chain, bool) {
	if !l.object.Valid() {
		return Chain{}, false
	}
	v, ok := r.known(l.object)
	if !ok || v.Chain.name != "" || v.Identity.Outcome != resolve.External {
		return v.Chain, ok && v.Chain.name != ""
	}
	m, _ := r.set.Instance(r.surface, v.Identity.FullName())
	row, _ := m.Check(frameworks.Call{})
	if row == nil || row.Yields == "" {
		return Chain{}, false
	}
	var c chain
	c.follow(row, Subject{})
	return c.Chain, true
}

// longest finds the longest name with rows, up to the first call: expect.soft(x)
// means its own row, and not a link on what expect gives.
func (r *reader) longest(rest []link, start find) int {
	best := 0
	for i, l := range rest {
		if l.node.Kind() == syntax.OperatorNode {
			break
		}
		if i > 0 {
			if _, ok := start(r.surface, r.identity(l), r.runners...); ok {
				best = i
			}
		}
		if l.node.Kind() == syntax.Call {
			break
		}
	}
	return best
}

// member moves the chain on to a member that is another value of it.
func (c *chain) member(l link) {
	name := l.name
	if l.node.Kind() == syntax.Call {
		name += "()"
	}
	if c.Path != "" {
		name = c.Path + "." + name
	}
	c.Path = name
	c.subject = Subject{Node: l.node}
	c.Value = Returned{Is: "chain", Step: len(c.Steps) - 1, Chain: c.Chain}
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
		if of, ok := r.instance(l.object); ok {
			return r.names.Member(of, member)
		}
	}
	return r.names.Identity(l.node)
}

// instance is what the caller knows of a value, or of a member of one, as of
// mocker.patch in mocker.patch.object(x, "save").
func (r *reader) instance(n syntax.Node) (resolve.Identity, bool) {
	if of, ok := r.known(n); ok || n.Kind() != syntax.Member || !n.One(syntax.PartObject).Valid() {
		return of.Identity, ok
	}
	of, ok := r.instance(n.One(syntax.PartObject))
	if !ok || of.Outcome != resolve.External {
		return resolve.Identity{}, false
	}
	return r.names.Member(of, n), true
}
