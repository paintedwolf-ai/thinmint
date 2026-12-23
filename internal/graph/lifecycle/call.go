package lifecycle

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

const called = "()" // the link that calls what a row yields

// step is one part of a chain such as a.b(1).c: a name, a member, or a call.
type step struct {
	name string
	expr syntax.Node // what is resolved to find the row of the chain up to here
	node syntax.Node // the call of that part, or the part itself if nothing calls it
}

// steps splits a chain, the start first.
func steps(n syntax.Node) []step {
	var out []step
	for {
		on := n
		if n.Kind() == syntax.Call {
			on = n.One(syntax.PartCallee)
		}
		if on.Valid() && on.Kind() == syntax.Template {
			if n.Kind() == syntax.Call {
				out = append(out, step{called, n, n})
			}
			n, on = on, on.One(syntax.PartTag)
		}
		switch {
		case !on.Valid():
			return nil
		case on.Kind() == syntax.Call:
			out = append(out, step{called, n, n})
			n = on
			continue
		case on.Kind() != syntax.Member:
			out = append(out, step{"", on, n})
			slices.Reverse(out)
			return out
		}
		out = append(out, step{on.One(syntax.PartName).Name(), on, n})
		n = on.One(syntax.PartObject)
	}
}

// callRoles reads the rows of a chain. It starts at the longest part that has a
// row and takes each further part as a link. open is the first link without a
// row.
func (e *reader) callRoles(n syntax.Node) (roles []role, open syntax.Node) { return e.chainRoles(n, 0) }

// made gives the rows for calling a variable that holds what a chain yields, as
// in const test = base.extend(options). It is lost if what the chain yields is
// not known.
func (e *reader) made(surface string, id resolve.Identity, depth int) (m frameworks.Match, ok, lost bool) {
	if id.Outcome != resolve.Definite || depth > maxComposed {
		return m, false, false
	}
	value := e.held(id)
	if !value.Valid() || value.Kind() != syntax.Call {
		return m, false, false
	}
	roles, open := e.chainRoles(value, depth+1)
	if len(roles) == 0 || open.Valid() {
		return m, false, false
	}
	chain := ""
	for _, r := range roles {
		if next := yields(r); next != "" || r.unknownField("yields") {
			chain, lost = next, r.unknownField("yields")
		}
	}
	m, ok = e.Link(surface, chain, called)
	return m, ok, lost
}

func (e *reader) chainRoles(n syntax.Node, depth int) (roles []role, open syntax.Node) {
	chain := steps(n)
	for i := len(chain) - 1; i >= 0; i-- {
		if chain[i].name == called {
			continue
		}
		id := e.Identity(chain[i].expr)
		m, ok := e.Row(surface(n), id)
		if ok {
			m, ok = m.By("call")
		}
		if !ok {
			var lost bool
			if m, ok, lost = e.made(surface(n), id, depth); lost {
				return []role{{at: n, id: id, unknown: []string{"registers"}}}, open
			}
		}
		if !ok {
			continue
		}
		// The arguments belong to the call that ends the names.
		at := slices.IndexFunc(chain[i:], func(s step) bool { return s.node.Kind() != syntax.Member && s.node.Kind() != syntax.Name })
		if at < 0 {
			return nil, open
		}
		return e.linkRoles(e.roleOf(m, chain[i+at].node, id), chain[i+1:])
	}
	return nil, open
}

func (e *reader) linkRoles(start role, links []step) (roles []role, open syntax.Node) {
	roles = append(roles, start)
	chain := yields(start)
	for _, l := range links {
		m, ok := e.Link(surface(l.node), chain, l.name)
		if !ok {
			return roles, l.node
		}
		r := e.roleOf(m, l.node, resolve.Identity{})
		roles = append(roles, r)
		// A plain link goes on with the same chain. A call makes something new.
		if next := yields(r); next != "" || l.name == called {
			chain = next
		}
	}
	return roles, open
}

func yields(r role) string {
	if r.row == nil {
		return ""
	}
	return r.row.Yields
}

// walkCall handles a call that a row explains. It is false for any other.
func (e *engine) walkCall(n syntax.Node, p place) bool {
	roles, open := e.callRoles(n)
	if len(roles) == 0 {
		e.follow(n, p)
		return false
	}
	if p.parent == nil && ofHandle(roles[0].origin.Bind) {
		return false // only a test that runs can register what its handle offers
	}
	i := len(roles) - 1 // the last one registers, as with each(rows)(name, body)
	for i >= 0 && (roles[i].row == nil || roles[i].row.By != "call" || roles[i].registers("rows")) {
		i--
	}
	if i < 0 {
		e.mayRegister(n, roles)
		return e.walkCallback(n, roles, p)
	}
	r, others := roles[i], slices.Delete(slices.Clone(roles), i, i+1)
	switch {
	case (p.inBody || ofInstance(r.origin.Bind)) && (r.registers("hook") || r.registers("provider")):
		return false // a hook that a test or another hook registers is part of its body
	case r.registers("test") || r.registers("factory"):
		if _, stated, known := e.bodyOf(r); p.parent != nil && known && !stated {
			return false // a statement of the test around it, such as RSpec's skip
		}
		e.callTest(n, r, others, open, p)
	case r.registers("suite"):
		e.callSuite(n, r, others, open, p)
	case r.registers("hook") || r.registers("provider"):
		body, _, known := e.bodyOf(r)
		p.scope.add(declared{role: r, decl: n, body: body, names: e.names(r, n), mark: p.mark, scope: p.scope})
		if !known {
			p.scope.gaps = append(p.scope.gaps, Gap{At: n, Reason: "what a hook or provider runs is not known"})
		}
	default:
		return false
	}
	return true
}

const unknownLink = "a link on the registration is not known"

func (e *engine) callTest(n syntax.Node, r role, others []role, open syntax.Node, p place) {
	body, stated, known := e.bodyOf(r)
	f := &found{role: r, decl: n, body: body, others: others, place: p}
	switch {
	case !known:
		f.gaps = append(f.gaps, Gap{At: r.at, Reason: "the function that the test runs is not known"})
	case !stated:
		f.mark.never = true // there is nothing to run
	}
	if r.unfit {
		f.mark.unsure = true
		f.gaps = append(f.gaps, Gap{At: n, Reason: "the arguments fit no documented form of the call"})
	}
	if open.Valid() {
		f.mark.unsure = true
		f.gaps = append(f.gaps, Gap{At: open, Reason: unknownLink})
	}
	e.register(f)
}

func (e *engine) callSuite(n syntax.Node, r role, others []role, open syntax.Node, p place) {
	if r.row.Within != nil {
		return // it runs a class that is found where it stands
	}
	body, _, known := e.bodyOf(r)
	if !known || !body.valid() {
		p.scope.gaps = append(p.scope.gaps, Gap{At: n, Reason: "the tests of a suite are not known"})
		return
	}
	s := &scope{kind: inSuite, node: n, name: joined(e.names(r, syntax.Node{})), outer: p.scope, suite: r, body: body}
	for _, o := range append([]role{r}, others...) {
		s.annotate(e, o)
	}
	if open.Valid() {
		s.mark.unsure = true
		s.gaps = append(s.gaps, Gap{At: open, Reason: unknownLink})
	}
	inside := place{scope: s, mark: p.mark.and(s.mark), loops: p.loops, parent: p.parent, direct: true}
	e.walkAll(body.body().All(syntax.PartItems), inside)
}

// walkCallback walks the function that a call runs for each element.
func (e *engine) walkCallback(n syntax.Node, roles []role, p place) bool {
	last := roles[len(roles)-1]
	if last.check == nil || last.check.CallsBack != "each" {
		return false
	}
	for _, child := range n.Children() {
		value := child
		if child.Kind() == syntax.Argument {
			value = child.One(syntax.PartValue)
		}
		if value.Kind() != syntax.Lambda {
			inside := p
			inside.direct = false
			e.walk(child, inside)
			continue
		}
		inside := p
		inside.loops = append(slices.Clip(p.loops), n)
		e.walk(value.One(syntax.PartBody), inside)
	}
	return true
}
