package lifecycle

import (
	"slices"
	"strings"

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
		object := on.One(syntax.PartObject)
		if !object.Valid() { // a name from the root, as ::Shop
			out = append(out, step{"", on, n})
			slices.Reverse(out)
			return out
		}
		out = append(out, step{on.One(syntax.PartName).Name(), on, n})
		n = object
	}
}

// callRoles reads the rows of a chain. It starts at the longest part that has a
// row and takes each further part as a link. open is the first link without a
// row.
func (e *reader) callRoles(n syntax.Node) (roles []role, open syntax.Node) {
	return e.chainRoles(n, steps(n), 0)
}

// made continues a held chain with its registration links intact. The
// initializer explains the wrapper, while the later call supplies the body.
func (e *reader) made(surface string, id resolve.Identity, depth int, member bool) (prefix []role, m frameworks.Match, ok, lost bool) {
	if id.Outcome != resolve.Definite || depth > maxRoleAliases {
		return nil, m, false, false
	}
	value := e.held(id)
	if !value.Valid() || value.Kind() != syntax.Call {
		return nil, m, false, false
	}
	roles, open := e.chainRoles(value, steps(value), depth+1)
	if len(roles) == 0 || open.Valid() {
		return nil, m, false, false
	}
	chain := ""
	for _, r := range roles {
		if next := yields(r); next != "" || r.unknownField("yields") {
			chain, lost = next, r.unknownField("yields")
		}
	}
	m, ok = e.Link(surface, chain, called)
	if !ok || lost {
		return nil, m, ok, lost
	}
	held, assumed := e.program.HoldsCall(id, value, member)
	roles[0] = roles[0].assuming(assumed...)
	return roles, m, ok, !held
}

func (e *reader) chainRoles(n syntax.Node, chain []step, depth int) (roles []role, open syntax.Node) {
	takesArguments := func(s step) bool { return s.node.Kind() != syntax.Member && s.node.Kind() != syntax.Name }
	// A bare chain can leave a registration open only through a held factory.
	if n.Kind() == syntax.Member && !slices.ContainsFunc(chain, takesArguments) && !e.project.scan.sight(n.Tree()).mayYield {
		return nil, open
	}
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
			if roles, m, ok, lost = e.made(surface(n), id, depth, chain[i].node.Kind() != syntax.Call); lost {
				missing := resolve.Identity{
					Binding: id.Binding, Candidates: []syntax.Node{id.Decl}, Assumed: id.Assumed,
					Outcome: resolve.Unknown, Reason: "the held registration cannot be established",
				}
				mayFocus := false
				if ok && len(roles) > 0 {
					if at := slices.IndexFunc(chain[i:], takesArguments); at >= 0 {
						mayFocus = lostChainFocus(e, n, roles, e.roleOf(m, chain[i+at].node, id), chain[i+1:])
					}
				}
				return []role{{at: n, id: missing, unknown: []string{"registers"}, mayFocus: mayFocus}}, open
			}
		}
		if !ok {
			continue
		}
		// The arguments belong to the call that ends the names.
		at := slices.IndexFunc(chain[i:], takesArguments)
		if at < 0 {
			return nil, open
		}
		return e.linkRoles(roles, e.roleOf(m, chain[i+at].node, id), chain[i+1:])
	}
	return nil, open
}

func (e *reader) linkRoles(prefix []role, start role, links []step) (roles []role, open syntax.Node) {
	roles = append(prefix, start)
	chain := yields(start)
	for _, l := range links {
		m, ok := e.Link(surface(l.node), chain, l.name)
		// Looking up a shorter prefix must not restore a replaced member.
		if !ok || l.expr.Kind() == syntax.Member && len(e.Identity(l.expr).Writes) != 0 {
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

func lostChainFocus(e *reader, n syntax.Node, prefix []role, start role, links []step) bool {
	if n.Kind() != syntax.Call {
		return false
	}
	roles := append(slices.Clone(prefix), start)
	chain := yields(start)
	for _, l := range links {
		m, ok := e.Link(surface(l.node), chain, l.name)
		if !ok {
			break
		}
		r := e.roleOf(m, l.node, resolve.Identity{})
		roles = append(roles, r)
		if next := yields(r); next != "" || l.name == called {
			chain = next
		}
	}
	return slices.ContainsFunc(roles, func(r role) bool { return r.registers("suite") || r.registers("test") }) &&
		slices.ContainsFunc(roles, func(r role) bool { return r.row != nil && slices.Contains(r.row.Modifies, "focus") })
}

// A choice of callees shares the arguments of the enclosing call. A possible
// focus can affect siblings even when the call itself cannot be classified.
func (e *engine) conditionalCall(n, branch syntax.Node, m mark) ([]role, syntax.Node) {
	arms := e.arms(branch, m)
	if len(arms) != 2 || !arms[0].node.One(syntax.PartTest).Valid() || arms[1].node.One(syntax.PartTest).Valid() {
		return nil, syntax.Node{}
	}
	for _, a := range arms {
		if a.mark.never {
			continue
		}
		body := a.node.One(syntax.PartBody)
		if !body.Valid() || body.Kind() != syntax.Block {
			continue
		}
		items := body.All(syntax.PartItems)
		if len(items) != 1 || items[0].Kind() != syntax.Name && items[0].Kind() != syntax.Member {
			continue
		}
		chain := steps(items[0])
		if len(chain) == 0 {
			continue
		}
		chain[len(chain)-1].node = n
		roles, open := e.chainRoles(n, chain, 0)
		if a.mark.verdict().Runs && len(a.mark.assumed) == 0 {
			return roles, open
		}
		if slices.ContainsFunc(roles, func(r role) bool { return r.mayFocus }) ||
			slices.ContainsFunc(roles, func(r role) bool { return r.registers("suite") || r.registers("test") }) &&
				slices.ContainsFunc(roles, func(r role) bool { return r.row != nil && slices.Contains(r.row.Modifies, "focus") }) {
			e.focused = append(e.focused, &focus{unsure: true})
			break
		}
	}
	return nil, syntax.Node{}
}

// walkCall handles a call that a row explains. It is false for any other.
func (e *engine) walkCall(n syntax.Node, p place) bool {
	// Only a running test can pass a handle or instance to a helper.
	if p.parent == nil && n.Tree() == e.noCalls {
		return false
	}
	roles, open := e.callRoles(n)
	if len(roles) == 0 && n.Kind() == syntax.Call && !p.inBody && !p.mark.never {
		if callee := n.One(syntax.PartCallee); callee.Valid() && callee.Kind() == syntax.Branch {
			roles, open = e.conditionalCall(n, callee, p.mark)
		}
	}
	if len(roles) == 0 {
		e.looksRegistering(n, p)
		e.follow(n, p)
		return false
	}
	if of := roles[0].origin.Bind; p.parent == nil && (ofHandle(of) || ofInstance(of) && roles[0].registers("test")) {
		return false // only a test that runs can register what its handle or object offers
	}
	i := len(roles) - 1 // the last one registers, as with each(rows)(name, body)
	for i >= 0 && (roles[i].row == nil || roles[i].row.By != "call" || roles[i].registers("rows")) {
		i--
	}
	if i < 0 {
		e.mayRegister(n, p, roles)
		if !p.inBody && !p.mark.never && slices.ContainsFunc(roles, func(r role) bool { return r.mayFocus }) {
			e.focused = append(e.focused, &focus{unsure: true})
		}
		return false
	}
	// A link taking its own arguments does not supply those same arguments
	// to a registration. A separate earlier registration still stands.
	for _, link := range roles[i+1:] {
		if !open.Valid() && link.at == roles[i].at && link.row != nil && (link.registers("rows") ||
			link.row.Registers == "" && (link.row.Rows != nil || len(link.row.Condition) != 0 || yields(link) != "")) {
			return true
		}
	}
	r, others := roles[i], slices.Delete(slices.Clone(roles), i, i+1)
	switch {
	case e.mayRegister(n, p, []role{r}):
		return false
	case (p.inBody || ofInstance(r.origin.Bind)) && (r.registers("hook") || r.registers("provider")):
		return false // a hook that a test or another hook registers is part of its body
	case r.registers("test") || r.registers("factory"):
		if _, stated, known := e.bodyOf(&r); p.parent != nil && known && !stated {
			return false // a statement of the test around it
		}
		e.callTest(n, r, others, open, p)
	case r.registers("suite"):
		e.callSuite(n, r, others, open, p)
	case r.registers("hook") || r.registers("provider"):
		body, _, known := e.bodyOf(&r)
		p.scope.add(declared{role: r, decl: n, body: body, names: e.names(r, n), mark: p.mark, scope: p.scope})
		if !known {
			p.scope.gaps = append(p.scope.gaps, Gap{At: n, Reason: "what a hook or provider runs is not known"})
		}
	default:
		return false
	}
	return true
}

// looksRegistering keeps a call that registers a test if the name it calls is
// the one that a row means, where the source does not settle that. A member
// counts only if the call holds code to run, since any type can have a member
// with that name.
func (e *engine) looksRegistering(n syntax.Node, p place) {
	if n.Kind() != syntax.Call {
		return
	}
	if up := n.Parent(); up.Kind() == syntax.Call && up.One(syntax.PartCallee) == n || up.Kind() == syntax.Member {
		return // the whole chain has been asked
	}
	chain := steps(n)
	for i, s := range slices.Backward(chain) {
		name := s.name
		if i == 0 && s.expr.Kind() == syntax.Name {
			name = s.expr.Name()
		}
		if name == called || !e.registering(surface(n))[name] || i > 0 && !holdsCode(n) {
			continue
		}
		if id := e.Identity(s.expr); id.Outcome == resolve.Unknown {
			e.unclassified = append(e.unclassified, Unclassified{Declaration: n, Parent: p.owner(), Via: p.via, At: s.expr, Missing: id})
			return
		}
	}
}

func holdsCode(n syntax.Node) bool {
	return slices.ContainsFunc(n.All(syntax.PartArguments), func(a syntax.Node) bool { return callableOf(argumentValue(a)).valid() })
}

// registering lists the last parts of the names whose call registers a test or
// a suite.
func (e *reader) registering(surface string) map[string]bool {
	if out, ok := e.calls[surface]; ok {
		return out
	}
	out := map[string]bool{}
	for _, t := range e.Tables() {
		if !slices.Contains(t.Surfaces, surface) {
			continue
		}
		for name, rows := range t.Lifecycle {
			if slices.ContainsFunc(rows, func(r *frameworks.LifecycleRow) bool {
				return r.By == "call" && slices.Contains([]string{"test", "suite", "factory"}, r.Registers)
			}) {
				out[name[strings.LastIndexAny(name, ".:")+1:]] = true
			}
		}
	}
	e.calls[surface] = out
	return out
}

const unknownLink = "a link on the registration is not known"

func (e *engine) callTest(n syntax.Node, r role, others []role, open syntax.Node, p place) {
	r = e.assuming(r)
	body, stated, known := e.bodyOf(&r)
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
	body, _, known := e.bodyOf(&r)
	if !known || !body.valid() {
		p.scope.gaps = append(p.scope.gaps, Gap{At: n, Reason: "the tests of a suite are not known"})
		return
	}
	r = e.assuming(r)
	s := &scope{kind: inSuite, node: n, name: joined(e.names(r, syntax.Node{})), outer: p.scope, suite: r, body: body}
	for _, o := range append([]role{r}, others...) {
		s.annotate(e, o)
	}
	if open.Valid() {
		s.mark.unsure = true
		s.gaps = append(s.gaps, Gap{At: open, Reason: unknownLink})
	}
	inside := place{scope: s, mark: p.mark.and(s.mark), loops: p.loops, parent: p.parent, provisional: p.provisional, direct: true}
	e.walkAll(body.body().All(syntax.PartItems), inside)
}

// A project can select tests by registration arguments no row explains.
func (e *reader) assuming(r role) role {
	if r.at.Kind() != syntax.Call {
		return r
	}
	places := slices.Concat(r.row.Title, r.row.Body, r.row.Within, r.row.Condition, r.row.Asks, r.chosen)
	if r.row.Rows != nil {
		places = slices.Concat(places, r.row.Rows.At, r.row.Rows.Names)
	}
	explained := map[syntax.Node]bool{}
	for _, at := range places {
		nodes, _ := e.source(r.at, r.row.Takes, at)
		for _, n := range nodes {
			explained[n] = true
		}
	}
	if r.check != nil {
		for _, o := range r.check.Operands {
			for _, at := range o.At {
				nodes, _ := e.source(r.at, r.check.Takes, at)
				for _, n := range nodes {
					explained[n] = true
				}
			}
		}
	}
	r.id.Assumed = slices.Clone(r.id.Assumed)
	for _, a := range r.at.All(syntax.PartArguments) {
		r.id.Assumed = append(r.id.Assumed, e.unexplained(argumentValue(a), a.Label(), explained)...)
	}
	return r
}

// unexplained lists the parts of an argument that no row reads: the argument, or
// the entries of one that holds options by name.
func (e *reader) unexplained(n syntax.Node, label string, explained map[syntax.Node]bool) []resolve.Assumption {
	if explained[n] {
		return nil
	}
	if n.Kind() == syntax.Collection {
		var out []resolve.Assumption
		named := true
		for _, entry := range n.All(syntax.PartEntries) {
			key := syntax.Node{}
			if entry.Kind() == syntax.Entry {
				key = entry.One(syntax.PartKey)
			}
			if named = named && key.Valid(); !named {
				break
			}
			if !explained[entry.One(syntax.PartValue)] {
				out = append(out, assumedOf(entry.One(syntax.PartValue), e.title(key)))
			}
		}
		if named {
			return out
		}
	}
	if label == "" {
		label = e.title(n)
	}
	return []resolve.Assumption{assumedOf(n, label)}
}

func assumedOf(n syntax.Node, name string) resolve.Assumption {
	return resolve.Assumption{Reason: NothingSelects, Name: name, At: n}
}
