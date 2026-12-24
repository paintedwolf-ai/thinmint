package lifecycle

import "github.com/paintedwolf-ai/thinmint/internal/syntax"

// callable is code that the framework runs: a function, a lambda, or a block
// that takes nothing.
type callable struct{ node syntax.Node }

func callableOf(n syntax.Node) callable {
	if !n.Valid() {
		return callable{}
	}
	switch n.Kind() {
	case syntax.Function, syntax.Lambda, syntax.Block:
		return callable{n}
	}
	return callable{}
}

func (c callable) valid() bool { return c.node.Valid() }

func (c callable) body() syntax.Node {
	if !c.valid() || c.node.Kind() == syntax.Block {
		return c.node
	}
	return c.node.One(syntax.PartBody)
}

// parameters leaves out the one that names the current object.
func (c callable) parameters() []syntax.Node {
	if !c.valid() || c.node.Kind() == syntax.Block {
		return nil
	}
	params := c.node.All(syntax.PartParameters)
	member := c.node.Kind() == syntax.Function && enclosing(c.node).Kind() == syntax.Class
	if member && len(params) > 0 && c.node.Tree().Surface().Rules.MemberSelf.FirstParameter && !c.node.Has(syntax.IsStatic) {
		return params[1:]
	}
	return params
}

// enclosing is what a declaration stands in, past conditions around it.
func enclosing(n syntax.Node) syntax.Node {
	p := n.Parent()
	for {
		switch {
		case p.Kind() == syntax.Branch || p.Kind() == syntax.Arm:
		case p.Kind() == syntax.Block && p.Parent().Kind() == syntax.Arm:
		default:
			return p
		}
		p = p.Parent()
	}
}

// inFunctionBody reports whether n is nested inside a function or lambda body
// rather than at module or collected-class declaration scope.
func inFunctionBody(n syntax.Node) bool {
	for anc := n.Parent(); anc.Valid(); anc = anc.Parent() {
		if anc.Kind() == syntax.Function || anc.Kind() == syntax.Lambda {
			return true
		}
	}
	return false
}

// bodyOf finds the code a registering call runs. known is false if the call
// has something there that does not lead to one function. The role then relies on
// what finding that function does.
func (e *reader) bodyOf(r *role) (c callable, stated, known bool) {
	at, open := e.first(r.at, r.row.Takes, r.row.Body)
	if !at.Valid() {
		return callable{}, false, !open && !r.unknownField("body")
	}
	if c := callableOf(at); c.valid() {
		return c, true, true
	}
	fns, complete, assumed := e.Functions(at)
	if !complete || len(fns) != 1 {
		return callable{}, true, false
	}
	*r = r.assuming(assumed...)
	return callableOf(fns[0]), true, true
}

func parameterNamed(params []syntax.Node, name string) syntax.Node {
	for _, p := range params {
		if parameterName(p) == name {
			return p
		}
	}
	return syntax.Node{}
}

func parameterName(p syntax.Node) string {
	if target := p.One(syntax.PartTarget); target.Valid() {
		return target.Name()
	}
	return p.Label()
}
