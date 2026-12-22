package lifecycle

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

const called = "()" // the link that calls what a row yields

// link is one step of a chain: a member read, or a call of one.
type link struct {
	node syntax.Node // the call, or the member if nothing calls it
	name string
}

// unchain splits a.b(1).c into the call or name it starts from and its links.
func unchain(n syntax.Node) (syntax.Node, []link) {
	var links []link
	for {
		on, l := n, link{node: n}
		if n.Kind() == syntax.Call {
			on = n.One(syntax.PartCallee)
			if !on.Valid() {
				break
			}
			if on.Kind() == syntax.Call {
				l.name = called
				links, n = append(links, l), on
				continue
			}
		}
		if on.Kind() != syntax.Member || !holdsCall(on) {
			break
		}
		l.name = on.One(syntax.PartName).Name()
		links, n = append(links, l), on.One(syntax.PartObject)
	}
	slices.Reverse(links)
	return n, links
}

// holdsCall reports whether a member is reached through a call.
func holdsCall(member syntax.Node) bool {
	for n := member.One(syntax.PartObject); n.Valid(); n = n.One(syntax.PartObject) {
		if n.Kind() == syntax.Call {
			return true
		}
		if n.Kind() != syntax.Member {
			return false
		}
	}
	return false
}

// callRoles reads the rows of a call and of the links on what it yields. open
// is the first link without a row.
func (e *engine) callRoles(n syntax.Node) (roles []role, open syntax.Node) {
	start, links := unchain(n)
	if start.Kind() != syntax.Call {
		return nil, open
	}
	callee := start.One(syntax.PartCallee)
	if !callee.Valid() {
		return nil, open
	}
	m, ok := e.Row(surface(n), e.Identity(callee))
	if !ok {
		return nil, open
	}
	at := e.roleOf(m, start)
	roles = append(roles, at)
	chain := yields(at)
	for _, l := range links {
		m, ok := e.Link(surface(n), chain, l.name)
		if !ok {
			return roles, l.node
		}
		at = e.roleOf(m, l.node)
		roles = append(roles, at)
		// A plain link goes on with the same chain. A call makes something new.
		if next := yields(at); next != "" || l.name == called {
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
		return false
	}
	i := slices.IndexFunc(roles, func(r role) bool { return r.row != nil && r.row.Registers != "" && r.row.Registers != "rows" })
	if i < 0 {
		return e.walkCallback(n, roles, p)
	}
	r, others := roles[i], slices.Delete(slices.Clone(roles), i, i+1)
	switch {
	case p.scope.kind == inFile && r.registers("hook") && p.parent != nil:
		return false // a hook inside a test is part of its body
	case r.registers("test") || r.registers("factory"):
		e.callTest(n, r, others, open, p)
	case r.registers("suite"):
		e.callSuite(n, r, others, p)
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

func (e *engine) callTest(n syntax.Node, r role, others []role, open syntax.Node, p place) {
	body, stated, known := e.bodyOf(r)
	f := &found{role: r, decl: n, body: body, others: others, place: p}
	switch {
	case !known:
		f.gaps = append(f.gaps, Gap{At: r.at, Reason: "the function that the test runs is not known"})
	case !stated:
		f.mark.never = true // there is nothing to run
	}
	if open.Valid() {
		f.mark.unsure = true
		f.gaps = append(f.gaps, Gap{At: open, Reason: "a link on the registration is not known"})
	}
	e.register(f)
}

func (e *engine) callSuite(n syntax.Node, r role, others []role, p place) {
	body, _, known := e.bodyOf(r)
	s := &scope{kind: inSuite, node: n, name: joined(e.names(r, syntax.Node{})), outer: p.scope, suite: r}
	for _, o := range append([]role{r}, others...) {
		if o.row != nil {
			s.mark = s.mark.and(e.markOf(o))
		}
	}
	if !known || !body.valid() {
		s.gaps = append(s.gaps, Gap{At: n, Reason: "the body of a suite is not known"})
		return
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
