package lifecycle

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// walk finds the registrations in a node and in what it holds.
func (e *engine) walk(n syntax.Node, p place) {
	switch n.Kind() {
	case syntax.Class:
		e.walkClass(n, p)
	case syntax.Function:
		e.walkFunction(n, p)
	case syntax.Branch:
		e.walkBranch(n, p)
	case syntax.Loop:
		body, over := n.One(syntax.PartBody), n.One(syntax.PartOver)
		inside := p
		inside.loops = append(slices.Clip(p.loops), iteration{at: n})
		for _, child := range n.Children() {
			if over.Valid() && child != body {
				e.walk(child, p)
			} else {
				e.walk(child, inside)
			}
		}
	case syntax.Call, syntax.Member:
		if n.IsElement() {
			e.walkAll(n.Children(), p)
		} else if !e.walkCall(n, p) {
			if callee := n.One(syntax.PartCallee); p.direct && callee.Valid() {
				p.scope.gaps = append(p.scope.gaps, Gap{At: n, Missing: e.Identity(callee), Reason: "a call in the body of a suite may add to it"})
			}
			p.direct = false
			e.walkAll(n.Children(), p)
		}
	case syntax.Lambda:
		// A literal can be called here, registered elsewhere or never used.
		p.provisional = p.parent != nil
		p.mark.unsure, p.direct = true, false
		e.walkAll(n.Children(), p)
	default:
		p.direct = p.direct && n.Kind() == syntax.Block
		e.walkAll(n.Children(), p)
	}
}

func (e *engine) walkAll(nodes []syntax.Node, p place) {
	for _, n := range nodes {
		e.walk(n, p)
	}
}

func (e *engine) walkBranch(n syntax.Node, p place) {
	if s := n.One(syntax.PartSubject); s.Valid() {
		e.walk(s, p)
	}
	for _, arm := range e.arms(n, p.mark) {
		inside := p
		inside.mark = arm.mark
		e.walkAll(arm.node.Children(), inside)
	}
}

func (e *engine) walkClass(n syntax.Node, p place) {
	s := e.class(n, p.scope)
	if !inFunctionBody(n) {
		if !e.mayRegister(n, p, e.roles(n, s)) && s.suite.row == nil {
			e.supposed(n, s)
		}
	}
	inside := place{scope: s, mark: p.mark, parent: p.parent, provisional: p.provisional, direct: true}
	for _, c := range s.family() {
		inside.mark = inside.mark.and(c.mark)
	}
	inside.mark = inside.mark.and(s.flag)
	for _, base := range n.All(syntax.PartBases) {
		// A base can take the code that registers the tests.
		if s.suite.row != nil && s.suite.at == base {
			if body, _, _ := e.bodyOf(&s.suite); body.valid() {
				e.walk(body.body(), inside)
				continue
			}
		}
		e.walk(base, p)
	}
	for _, m := range n.All(syntax.PartMembers) {
		if m.Kind() == syntax.Function && m.Name() == "" {
			if body := m.One(syntax.PartBody); body.Valid() {
				e.walk(body, inside) // an initializer
			}
			continue
		}
		e.walk(m, inside)
	}
}

func (e *engine) walkFunction(n syntax.Node, p place) {
	body := n.One(syntax.PartBody)
	if !body.Valid() {
		return // a signature runs nothing
	}
	if receiver := n.One(syntax.PartReceiver); receiver.Valid() && p.scope.kind == inFile {
		if of := e.Identity(receiver.One(syntax.PartType)); of.Outcome == resolve.Definite && of.Decl.Kind() == syntax.Class {
			p.scope = e.class(of.Decl, p.scope)
			for _, c := range p.scope.family() {
				p.mark = p.mark.and(c.mark)
			}
			p.mark = p.mark.and(p.scope.flag)
		}
	}
	roles := e.roles(n, p.scope)
	i := slices.IndexFunc(roles, func(r role) bool { return r.registers("test") || r.registers("factory") })
	if i < 0 {
		if !inFunctionBody(n) && !e.mayRegister(n, p, roles) && !e.supposed(n, p.scope) {
			e.unexplained(n, roles)
		}
		p.mark.unsure, p.direct = true, false
		p.loops = nil
		e.walk(body, p)
		return
	}
	// A convention collects the final member through each enclosing class.
	if roles[i].row.Convention != nil && len(e.rebound) > 0 {
		// A decorator can publish its argument even if it returns it unchanged.
		exposed := false
		for s, item := p.scope, n; s != nil; item, s = s.node, s.outer {
			exposed = exposed || item.Valid() && item.One(syntax.PartAnnotations).Valid()
			if replaced, contested := e.rebound[item]; contested {
				replaced = replaced && !exposed
				p.mark.never = p.mark.never || replaced
				p.mark.unsure = p.mark.unsure || !replaced
			}
		}
	}
	others := slices.Delete(slices.Clone(roles), i, i+1)
	e.register(&found{role: roles[i], decl: n, body: callableOf(n), others: others, place: p})
}

func (p place) owner() *Test {
	if p.parent == nil {
		return nil
	}
	return p.parent.test
}

// mayRegister keeps a declaration or call for which the rows of a name do not
// agree on what it registers.
func (e *engine) mayRegister(n syntax.Node, p place, roles []role) bool {
	i := slices.IndexFunc(roles, func(r role) bool { return r.unknownField("registers") || r.unknownField("by") })
	if i >= 0 {
		e.unclassified = append(e.unclassified, Unclassified{Declaration: n, Parent: p.owner(), Via: p.via, At: roles[i].at, Missing: roles[i].id})
	}
	return i >= 0
}

// unexplained keeps a declaration whose annotations may make it a test.
func (e *engine) unexplained(n syntax.Node, roles []role) {
	if slices.ContainsFunc(roles, func(r role) bool { return r.row != nil }) {
		return
	}
	for _, r := range open(roles) {
		if r.id.Outcome == resolve.Definite || e.isPropertyAccessor(r.at) || e.onlyGetters(r) {
			continue // a function of the project's own registers nothing by itself
		}
		e.unclassified = append(e.unclassified, Unclassified{Declaration: n, At: r.at, Missing: r.id})
	}
}

// A descriptor applied directly has no registration role unless a table
// gives it one. Keep the gap on a test that was independently discovered.
func (e *engine) onlyGetters(r role) bool {
	if !r.id.OnlyGetters() || r.at.Kind() != syntax.Name || r.at.Parent().Kind() != syntax.Annotation {
		return false
	}
	for _, name := range r.at.Tree().Surface().Rules.MemberSelf.Getters {
		id := e.Path(r.at, name)
		if _, ok := e.Row(surface(r.at), id); ok || id.Outcome != resolve.External {
			return false
		}
	}
	return true
}

// isPropertyAccessor reports whether at is a Python property descriptor
// decorator (@prop.setter / @prop.deleter / @prop.getter) on a resolved
// @property declaration in the project.
func (e *engine) isPropertyAccessor(at syntax.Node) bool {
	if at.Kind() != syntax.Member {
		return false
	}
	name := at.One(syntax.PartName).Name()
	if name != "setter" && name != "deleter" && name != "getter" {
		return false
	}
	id := e.Identity(at.One(syntax.PartObject))
	if id.Outcome != resolve.Definite || !id.Decl.Valid() {
		return false
	}
	for _, a := range id.Decl.All(syntax.PartAnnotations) {
		if a.Kind() != syntax.Annotation {
			continue
		}
		if e.Identity(a.One(syntax.PartValue)).FullName() == "builtins.property" {
			return true
		}
	}
	return false
}

// supposed keeps a declaration that would be a test by a convention if a name
// that is not known were the one the convention asks for.
func (e *engine) supposed(n syntax.Node, s *scope) bool {
	for _, r := range e.provisions(surface(n)) {
		c := r.row.Convention
		if c == nil || (r.row.Registers != "test" && r.row.Registers != "suite") || !c.Fits(r.origin.Name, declaredName(n)) {
			continue
		}
		files := e.project.inConvention(n.Tree().Path(), r)
		if files == no {
			continue
		}
		at, missing := syntax.Node{}, resolve.Identity{}
		switch {
		case files == unsettled && standsAs(n, s, r):
			at, missing = n, resolve.Identity{Outcome: resolve.Unknown, Reason: "runner file selection is uncertain: " + c.FileOption}
		case c.Kind == "member" && len(r.bases) > 0 && s.kind == inClass && enclosing(n).Kind() == syntax.Class && !s.derives(r.bases):
			if i := slices.IndexFunc(s.family(), func(c *scope) bool { return c.unread.At.Valid() }); i >= 0 {
				at, missing = s.family()[i].unread.At, s.family()[i].unread.Identity
			}
		case c.Kind == "function" && c.Parameter != "" && standsAs(n, s, r) && len(n.All(syntax.PartParameters)) == 1:
			t := parameterType(n.All(syntax.PartParameters)[0])
			if t.Valid() && e.Identity(t).Outcome == resolve.Unknown {
				at, missing = t, e.Identity(t)
			}
		}
		if at.Valid() {
			e.unclassified = append(e.unclassified, Unclassified{Declaration: n, At: at, Missing: missing, Named: true})
			return true
		}
	}
	return false
}

// open lists the roles of annotations that nothing explains. A name that the
// language itself supplies means nothing to a test.
func open(roles []role) []role {
	return slices.DeleteFunc(slices.Clone(roles), func(r role) bool {
		if r.row != nil || r.check != nil {
			return true
		}
		return slices.ContainsFunc(r.at.Tree().Surface().Rules.ImportImplicit.Modules, func(m string) bool {
			_, ok := r.id.In(m)
			return ok
		})
	})
}

// openGaps says what the unexplained annotations of a test leave open. Any of
// them could also skip it.
func openGaps(roles []role) ([]Gap, mark) {
	var out []Gap
	for _, r := range open(roles) {
		out = append(out, Gap{At: r.at, Missing: r.id, Reason: "what an annotation does to the test is not known"})
	}
	return out, mark{unsure: out != nil}
}

func unsureGap(m mark, r role) []Gap {
	if !m.unsure {
		return nil
	}
	return []Gap{{At: r.at, Reason: "whether a mark keeps the test from running is not known"}}
}

// deferred reports whether a call of a function only prepares its body to run.
func deferred(fn syntax.Node) bool {
	return fn.Valid() && fn.Has(syntax.IsAsync) && fn.Tree().Surface().Rules.CallAsync == "deferred"
}

// await looks for what runs the body of an async test: a row of the test, a mark on
// it or around it, or a mark that the settings of its runner put on it.
func (e *engine) await(f *found) {
	out := f.result()
	if !deferred(f.body.node) {
		return
	}
	reason := "nothing found runs the body of an async test"
	switch out {
	case "", ResultIgnored:
	case ResultUnknown:
		reason = "whether the runner waits for an async test is not known"
	default:
		return // it reads the result, so it waits for it
	}
	for _, t := range e.Tables() {
		if !slices.Contains(f.frameworks, t.Framework) || !slices.Contains(t.Surfaces, surface(f.decl)) {
			continue
		}
		for _, rows := range t.Lifecycle {
			for _, r := range rows {
				if r.Marks == nil || r.Marks.Given == nil || Result(r.Result) != ResultSettles {
					continue
				}
				switch is, alone := e.project.given(f.decl.Tree().Path(), t.Framework, r.Marks.Given); is {
				case yes:
					f.mark.settles = true
					if !alone {
						f.role = f.assuming(resolve.Assumption{Reason: StartedAtNearest, Name: declaredName(f.decl), At: f.decl})
					}
					return
				case unsettled:
					reason = "whether the configuration has something run async tests is not known"
				}
			}
		}
	}
	f.mark.unsure = true
	f.gaps = append(f.gaps, Gap{At: f.decl, Reason: reason})
}

// register keeps a test and finds the subtests in its body.
func (e *engine) register(f *found) {
	for i := range f.loops {
		if f.loops[i].empty(e.reader) {
			if parent := f.parent; parent != nil {
				if parent.excluded == nil {
					parent.excluded = make(excludedCalls)
				}
				parent.excluded[f.decl] = append(parent.excluded[f.decl], f.via)
			}
			return
		}
	}
	for _, r := range append([]role{f.role}, f.others...) {
		if r.row != nil {
			m := e.markOf(r)
			f.gaps, f.mark = append(f.gaps, unsureGap(m, r)...), f.mark.and(m)
		}
	}
	e.await(f)
	if f.unproven {
		f.mark.unsure = true
		f.gaps = append(f.gaps, Gap{At: f.decl, Reason: "whether the runner takes this declaration as a test is not known"})
	}
	missing, unsure := openGaps(f.others)
	f.gaps, f.mark = append(f.gaps, missing...), f.mark.and(unsure)
	// Both registered and unsettled children borrow this identity.
	f.test = new(Test)
	e.found = append(e.found, f)
	if !f.body.valid() || f.body.node.Tree() != f.decl.Tree() {
		return
	}
	e.walk(f.body.body(), place{scope: f.scope, mark: f.mark, parent: f, provisional: f.provisional, inBody: true})
}
