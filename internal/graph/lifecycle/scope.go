package lifecycle

import (
	"path"
	"slices"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// The kinds of scope a hook can belong to.
const (
	inFile  = "file"
	inClass = "class"
	inSuite = "suite"
)

// scope is a file, class or suite with what it declares for its tests.
type scope struct {
	kind           string
	node           syntax.Node
	name           string
	outer          *scope
	body           callable // of a suite that a call registers
	suite          role     // what makes a class or call a suite, if anything
	mark           mark
	flags          []declared // fields whose value says whether the tests run
	flag           mark       // what the flags of the scope and its bases come to
	fieldMarks     map[string]*fieldMarkState
	fieldMarkOrder []string
	marks          []role // all annotations of it
	rows           []role // annotations that supply rows to each test
	asks           []role // annotations that name providers
	gives          []role // annotations that fill a parameter of each test
	hooks          []declared
	providers      []declared
	members        []syntax.Node // read-only from class declaration onward
	lineage        []*scope      // a class and its bases, the outermost base first
	bases          []resolve.Base
	unread         resolve.Base         // the first base that nothing explains
	assumed        []resolve.Assumption // what finding its bases and what runs it relies on
	gaps           []Gap
}

// declared is a hook or provider in its scope.
type declared struct {
	role
	names []string
	body  callable
	decl  syntax.Node
	mark  mark
	scope *scope
}

// chain lists the scopes around a place from the file inward.
func (s *scope) chain() []*scope {
	var out []*scope
	for ; s != nil; s = s.outer {
		out = append(out, s)
	}
	slices.Reverse(out)
	return out
}

// family is the scope with its bases, the outermost base first.
func (s *scope) family() []*scope {
	if s.lineage == nil {
		return []*scope{s}
	}
	return s.lineage
}

// derives reports whether the class inherits from one of these outside bases.
func (s *scope) derives(from []string) bool {
	return slices.ContainsFunc(s.family(), func(c *scope) bool {
		return slices.ContainsFunc(c.bases, func(b resolve.Base) bool {
			return slices.ContainsFunc(from, func(name string) bool { return is(b.Identity, name) })
		})
	})
}

// file lists the hooks and providers beside the file before its own.
func (e *engine) file(t *syntax.Tree) *scope {
	s := e.fileScope(t)
	if s.lineage == nil && t.Surface().Rules.ImportPath.By == "directory" {
		beside := e.scan.sight(t).beside[path.Dir(t.Path())]
		family := make([]*scope, 0, len(beside))
		for _, other := range beside {
			if other != t {
				family = append(family, e.fileScope(other))
			}
		}
		s.lineage = append(family, s)
	}
	return s
}

// fileScope reads only what the file declares. A sibling contributes its
// declarations to the family without needing a family of its own.
func (e *engine) fileScope(t *syntax.Tree) *scope {
	root := t.Root()
	if s := e.scopes[root]; s != nil {
		return s
	}
	s := &scope{kind: inFile, node: root}
	e.scopes[root] = s
	e.declareAll(root.All(syntax.PartItems), s, mark{})
	e.settle(s)
	return s
}

// class returns the scope of a class with those of its bases.
func (e *engine) class(n syntax.Node, outer *scope) *scope {
	if s := e.scopes[n]; s != nil {
		if s.outer == nil {
			s.outer = outer
		}
		return s
	}
	s := &scope{kind: inClass, node: n, name: n.Name(), outer: outer}
	e.scopes[n] = s
	classes, outside, assumed := e.Lineage(n)
	for i := len(classes) - 1; i > 0; i-- {
		s.lineage = append(s.lineage, e.class(classes[i], nil))
	}
	s.lineage, s.bases, s.assumed = append(s.lineage, s), outside, assumed
	for _, b := range n.All(syntax.PartBases) {
		// A caller-supplied table can describe a base in the tree.
		id := e.Identity(b)
		if _, listed := e.Row(surface(n), id); listed && id.Outcome == resolve.Definite {
			s.bases = append(slices.Clip(s.bases), resolve.Base{At: b, Identity: id})
		}
	}
	for _, base := range s.bases {
		e.readBase(s, base)
	}
	roles := e.roles(n, s)
	missing, unsure := openGaps(roles)
	s.gaps, s.mark = append(s.gaps, missing...), s.mark.and(unsure)
	for _, r := range roles {
		if r.registers("suite") && s.suite.row == nil {
			s.suite = r
		}
		s.annotate(e, r)
	}
	if s.suite.registers("suite") && s.suite.row.By == "base" && !e.launched(s) {
		s.mark.unsure = true
		s.gaps = append(s.gaps, Gap{At: n, Reason: "nothing found in the tree runs this suite"})
	}
	s.members = e.members(s)
	e.declareAll(s.members, s, mark{})
	e.settle(s)
	return s
}

// fieldMarkState tracks the resolved state of one convention field mark
// (such as pytestmark) within a single scope.
type fieldMarkState struct {
	mark  mark
	roles []role
	gaps  []Gap
}

// settle reads the flags and resolved field marks of a scope. A class takes a
// flag of its bases that it does not set itself.
func (e *engine) settle(s *scope) {
	for _, name := range s.fieldMarkOrder {
		st := s.fieldMarks[name]
		s.gaps = append(s.gaps, st.gaps...)
		s.mark = s.mark.and(st.mark)
		for _, r := range st.roles {
			s.recordRole(r)
		}
	}
	var seen []string
	for _, c := range slices.Backward(s.family()) {
		for _, d := range slices.Backward(c.flags) {
			name := declaredName(d.decl)
			if d.mark.never || slices.Contains(seen, name) {
				continue
			}
			seen = append(seen, name)
			m := e.markOf(d.role)
			foreign := s.kind == inFile || s.suite.row != nil && len(shared(s.suite.frameworks, d.frameworks)) == 0
			if d.mark.unsure || len(d.mark.when) > 0 || foreign && m.never {
				m = mark{unsure: true} // or another runner takes the tests, and does not read the flag
			}
			s.flag = s.flag.and(m)
			s.gaps = append(s.gaps, unsureGap(m, d.role)...)
		}
	}
}

// readBase applies what a base outside the tree makes of a class.
func (e *engine) readBase(s *scope, base resolve.Base) {
	m, listed := e.Row(surface(s.node), base.Identity)
	var r role
	if listed {
		r = e.roleOf(m, base.At, base.Identity)
	}
	if r.row == nil {
		s.gaps = append(s.gaps, Gap{At: base.At, Missing: base.Identity, Reason: "a base class is outside the tree"})
		if !s.unread.At.Valid() {
			s.unread = base
		}
		return
	}
	switch {
	case r.registers("suite"):
		s.suite = r
	case r.registers("provider"):
		s.providers = append(s.providers, declared{role: r, decl: base.At, scope: s})
	}
}

// members lists what a class declares in its body and elsewhere.
func (e *reader) members(s *scope) []syntax.Node {
	if s.members != nil {
		return s.members
	}
	class := s.node
	out := class.All(syntax.PartMembers)
	if out == nil {
		out = []syntax.Node{} // distinguish an empty declaration from an early read
	}
	for _, m := range e.Declares(class) {
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

// declareAll reads the hooks, providers and marks among the items of a file or
// class. Tests are left to the walk.
func (e *engine) declareAll(items []syntax.Node, s *scope, m mark) {
	for _, n := range items {
		switch n.Kind() {
		case syntax.Branch:
			for _, arm := range e.arms(n, m) {
				e.declareAll(arm.node.One(syntax.PartBody).All(syntax.PartItems), s, arm.mark)
			}
		case syntax.Function, syntax.Field, syntax.Binding:
			e.declare(n, s, m)
			if n.Kind() == syntax.Binding {
				e.stopsInExpr(n, s, m)
			} else {
				e.stops(valueOf(n), s, m, false)
			}
		case syntax.Import:
			e.adopt(n, s, m)
		case syntax.Exit:
			e.stops(n.One(syntax.PartValue), s, m, true)
		case syntax.Call:
			e.stops(n, s, m, false)
		}
	}
}

// wildcard resolves a provider name in the importing module. Overlapping
// discovery walks ask the same top-level question. Keep only the declaration
// and certainty, leaving each import's own assumptions and ordering to adopt.
func (s *Scan) wildcard(module syntax.Node, name string) (syntax.Node, bool) {
	key := struct {
		module syntax.Node
		name   string
	}{module, name}
	lookup, ok := s.wildcards.Load(key)
	if !ok {
		lookup, _ = s.wildcards.LoadOrStore(key, sync.OnceValues(func() (syntax.Node, bool) {
			id := s.program.Named(resolve.Identity{Outcome: resolve.Definite, Decl: module}, name)
			return id.Decl, id.Outcome != resolve.Unknown
		}))
	}
	return lookup.(func() (syntax.Node, bool))()
}

// adopt adds the providers that an import binds in a file, where the framework
// looks for them among the names of the file.
func (e *engine) adopt(n syntax.Node, s *scope, m mark) {
	if s.kind != inFile {
		return
	}
	take := func(of syntax.Node, as string, relied []resolve.Assumption) {
		for _, d := range e.fileScope(of.Tree()).providers {
			if d.decl != of && of.Kind() != syntax.Module || !slices.Contains(d.row.Searched, inFile) {
				continue
			}
			if as != "" && slices.Equal(d.names, []string{declaredName(d.decl)}) {
				d.names = []string{as}
			}
			d.role, d.mark, d.scope = d.assuming(relied...), m.and(d.mark), s
			if as == "" { // a wildcard does not bring every name
				switch decl, known := e.scan.wildcard(s.node, declaredName(d.decl)); {
				case !known:
					d.mark.unsure = true
				case decl != d.decl:
					continue
				}
			}
			s.add(d)
		}
	}
	names := n.All(syntax.PartNames)
	for _, entry := range names {
		if value := entry.One(syntax.PartValue); value.Valid() && value.Kind() != syntax.Import {
			if id := e.Identity(value); id.Outcome == resolve.Definite && id.Decl.Kind() == syntax.Function {
				take(id.Decl, value.Name(), id.Assumed)
			}
		}
	}
	if n.Attr(syntax.AttrForm) == "wildcard" {
		if id := e.Identity(n); id.Outcome == resolve.Definite && id.Decl.Kind() == syntax.Module {
			take(id.Decl, "", id.Assumed)
		}
	}
}

// declare adds one declaration to its scope if a row gives it a part.
func (e *engine) declare(n syntax.Node, s *scope, m mark) {
	for _, r := range e.roles(n, s) {
		if r.row == nil {
			continue
		}
		if r.unknownField("registers") {
			s.gaps = append(s.gaps, Gap{At: r.at, Reason: "whether a declaration runs around the tests is not known"})
		}
		if c := r.row.Convention; c != nil && c.Kind == "field" && r.row.Condition != nil {
			s.flags = append(s.flags, declared{role: r, decl: n, mark: m})
			continue
		} else if c != nil && c.Kind == "field" {
			e.applyFieldMark(n, s, m)
			continue
		}
		s.add(declared{role: r, decl: n, body: callableOf(n), names: e.names(r, n), mark: m.and(e.markOf(r)), scope: s})
	}
}

// stops reads a skip that a file makes while it is loaded, which m says when it
// reaches. No test of the file runs then. Bare names are only accepted for
// exits (such as `raise SkipTest`), never for value bindings like `f = skip`.
func (e *engine) stops(n syntax.Node, s *scope, m mark, allowBare bool) {
	if s.kind != inFile || !n.Valid() || m.never {
		return
	}
	if n.IsElement() {
		for _, arg := range n.All(syntax.PartArguments) {
			e.stopsInExpr(arg.One(syntax.PartValue), s, m)
		}
		return
	}
	var name syntax.Node
	switch {
	case n.Kind() == syntax.Call:
		name = n.One(syntax.PartCallee)
	case allowBare:
		name = n
	default:
		return
	}
	if !name.Valid() || name.Kind() != syntax.Name && name.Kind() != syntax.Member {
		return
	}
	id := e.Identity(name)
	row, ok := e.Row(surface(n), id)
	if !ok {
		return
	}
	r := e.roleOf(row, n, id)
	if r.check == nil || r.check.Effect != "skip" {
		return
	}
	if !allowBare && r.check.Throws != "" && is(id, r.check.Throws) {
		return
	}
	switch {
	case m.unsure || len(m.when) > 1 || r.check.SkipWhen != "" || len(r.vague) > 0:
		s.mark.unsure = true
		s.gaps = append(s.gaps, Gap{At: n, Reason: "whether the file skips its tests is not known"})
	case len(m.when) == 1:
		s.mark = s.mark.and(mark{when: []Condition{{At: m.when[0].At, Is: !m.when[0].Is}}})
	default:
		s.mark.never = true
	}
}

// hasOptionalChain reports whether n or any step in its receiver/callee chain
// short-circuits via optional chaining (`?.`). Parentheses close the chain.
func hasOptionalChain(n syntax.Node) bool {
	for n.Valid() {
		if n.Has(syntax.IsClosed) {
			return false
		}
		if n.Has(syntax.IsOptional) {
			return true
		}
		switch n.Kind() {
		case syntax.Member, syntax.Index:
			n = n.One(syntax.PartObject)
		case syntax.Call:
			if n.IsElement() {
				return false
			}
			n = n.One(syntax.PartCallee)
		default:
			return false
		}
	}
	return false
}

func isShortCircuitOp(n syntax.Node) bool {
	ops := n.Ops()
	return len(ops) > 0 && (ops[0] == syntax.OpAnd || ops[0] == syntax.OpOr || ops[0] == syntax.OpCoalesce)
}

// stopsInExpr visits values evaluated immediately inside a top-level element
// without entering deferred callbacks, conditional branches, or optional chains.
func (e *engine) stopsInExpr(n syntax.Node, s *scope, m mark) {
	if !n.Valid() || m.never || s.mark.never {
		return
	}
	switch n.Kind() {
	case syntax.Function, syntax.Lambda, syntax.Class, syntax.Loop, syntax.Try, syntax.Comprehension:
		return
	case syntax.Branch:
		if arms := n.All(syntax.PartArms); len(arms) > 0 {
			e.stopsInExpr(arms[0].One(syntax.PartTest), s, m)
		}
		for _, arm := range e.arms(n, m) {
			if !arm.mark.never && !arm.mark.unsure && len(arm.mark.when) == len(m.when) {
				e.stopsInExpr(arm.node.One(syntax.PartBody), s, arm.mark)
			}
		}
		return
	case syntax.Call:
		if n.IsElement() {
			e.stops(n, s, m, false)
			return
		}
		callee := n.One(syntax.PartCallee)
		e.stopsInExpr(callee, s, m)
		if n.Has(syntax.IsOptional) || hasOptionalChain(callee) {
			return
		}
		e.stops(n, s, m, false)
		for _, arg := range n.All(syntax.PartArguments) {
			e.stopsInExpr(arg.One(syntax.PartValue), s, m)
		}
		return
	case syntax.Index:
		obj := n.One(syntax.PartObject)
		e.stopsInExpr(obj, s, m)
		if n.Has(syntax.IsOptional) || hasOptionalChain(obj) {
			return
		}
		for _, key := range n.All(syntax.PartKeys) {
			e.stopsInExpr(key, s, m)
		}
		return
	case syntax.Binding:
		if isShortCircuitOp(n) {
			for _, target := range n.All(syntax.PartTargets) {
				e.stopsInExpr(target, s, m)
			}
			return
		}
	case syntax.OperatorNode:
		if isShortCircuitOp(n) {
			if operands := n.All(syntax.PartOperands); len(operands) > 0 {
				e.stopsInExpr(operands[0], s, m)
			}
			return
		}
	}
	for _, c := range n.Children() {
		e.stopsInExpr(c, s, m)
	}
}

// add keeps a hook or provider. A provider with a time also runs unasked.
func (s *scope) add(d declared) {
	if d.registers("provider") {
		s.providers = append(s.providers, d)
	}
	if d.registers("hook") || d.registers("provider") && (d.row.When != "" || d.unknownField("when")) {
		s.hooks = append(s.hooks, d)
	}
}

// recordRole routes a scope annotation into its marks, rows, asks, and gives.
func (s *scope) recordRole(r role) {
	s.marks = append(s.marks, r)
	if r.row.Rows != nil || r.unknownField("rows") {
		s.rows = append(s.rows, r)
	}
	if r.row.Asks != nil {
		s.asks = append(s.asks, r)
	}
	if gives(r) {
		s.gives = append(s.gives, r)
	}
}

func (e *engine) roleEffect(r role) (mark, []Gap) {
	m := e.markOf(r)
	return m, slices.Concat(unsureGap(m, r), r.open())
}

func roleHasScopeEffect(r role) bool {
	return r.row != nil && (r.row.Rows != nil || r.unknownField("rows") || r.row.Asks != nil || gives(r))
}

// annotate applies an annotation of a scope to all its tests.
func (s *scope) annotate(e *engine, r role) {
	if r.row == nil {
		return
	}
	m, gaps := e.roleEffect(r)
	s.gaps, s.mark = append(s.gaps, gaps...), s.mark.and(m)
	s.recordRole(r)
}

func fieldMarkStateFor(s *scope, name string) *fieldMarkState {
	if s.fieldMarks == nil {
		s.fieldMarks = map[string]*fieldMarkState{}
	}
	st, exists := s.fieldMarks[name]
	if !exists {
		st = &fieldMarkState{}
		s.fieldMarks[name] = st
		s.fieldMarkOrder = append(s.fieldMarkOrder, name)
	}
	return st
}

// applyFieldMark updates one convention field mark (e.g. pytestmark) in s,
// distinguishing unconditional replacement, augmented append, and conditional
// branches while skipping unreachable assignments.
func (e *engine) applyFieldMark(n syntax.Node, s *scope, m mark) {
	name := declaredName(n)
	if m.never {
		// Unreachable assignment: never evaluate the RHS or introduce a new
		// effective mark, but preserve resolution assumptions that settled the
		// enclosing guard as false.
		if len(m.assumed) > 0 {
			st := fieldMarkStateFor(s, name)
			st.mark.assumed = mergeAssumed(st.mark.assumed, m.assumed)
		}
		return
	}
	listed := e.listed(n)
	missing, rhsMark := openGaps(listed)
	rhsGaps := missing
	var rhsRoles []role
	for _, lr := range listed {
		if lr.row == nil {
			continue
		}
		lm, lgaps := e.roleEffect(lr)
		rhsMark = rhsMark.and(lm)
		rhsGaps = append(rhsGaps, lgaps...)
		rhsRoles = append(rhsRoles, lr)
	}
	st := fieldMarkStateFor(s, name)
	ops := n.Ops()
	isReplace := len(ops) == 0
	isAppend := len(ops) == 1 && ops[0] == syntax.OpAdd
	conditional := m.unsure || len(m.when) > 0
	switch {
	case !conditional && isReplace:
		rhsMark.assumed = mergeAssumed(m.assumed, rhsMark.assumed)
		*st = fieldMarkState{mark: rhsMark, roles: rhsRoles, gaps: rhsGaps}
	case !conditional && isAppend:
		st.mark = st.mark.and(rhsMark)
		st.mark.assumed = mergeAssumed(st.mark.assumed, m.assumed)
		st.roles = append(st.roles, rhsRoles...)
		st.gaps = append(st.gaps, rhsGaps...)
	case conditional && isReplace:
		hadEffects := slices.ContainsFunc(st.roles, roleHasScopeEffect)
		rhsEffects := slices.ContainsFunc(rhsRoles, roleHasScopeEffect)
		hadExpects := len(st.mark.expects) > 0
		rhsExpects := len(rhsMark.expects) > 0
		st.roles = nil
		st.gaps = append(st.gaps, rhsGaps...)
		if hadEffects || rhsEffects {
			st.gaps = append(st.gaps, Gap{At: n, Reason: "whether a conditional field mark applies is not known"})
		}
		assumed := mergeAssumed(mergeAssumed(st.mark.assumed, rhsMark.assumed), m.assumed)
		if st.mark.never && rhsMark.never {
			st.mark = mark{never: true, assumed: assumed}
		} else {
			runUnsure := st.mark.never || rhsMark.never || st.mark.unsure || rhsMark.unsure ||
				len(st.mark.when) > 0 || len(rhsMark.when) > 0 || hadEffects || rhsEffects
			lenient := joinLenient(st.mark.lenient, rhsMark.lenient)
			if lenient == nil {
				assumed = mergeAssumed(assumed, lenientAssumed(st.mark.lenient))
				assumed = mergeAssumed(assumed, lenientAssumed(rhsMark.lenient))
			}
			if hadExpects || rhsExpects {
				// Conditional replacement of strict failure expectations leaves
				// failure behavior uncertain without conflating execution (Runs).
				lenient = &mark{unsure: true, assumed: lenientAssumed(lenient)}
			}
			st.mark = mark{unsure: runUnsure, lenient: lenient, assumed: assumed}
		}
	case conditional && isAppend:
		st.gaps = append(st.gaps, rhsGaps...)
		st.mark.assumed = mergeAssumed(mergeAssumed(st.mark.assumed, rhsMark.assumed), m.assumed)
		rhsEffects := slices.ContainsFunc(rhsRoles, roleHasScopeEffect)
		if rhsEffects {
			st.gaps = append(st.gaps, Gap{At: n, Reason: "whether a conditional field mark applies is not known"})
		}
		if !st.mark.never && (rhsMark.never || rhsMark.unsure || len(rhsMark.when) > 0 || rhsEffects) {
			st.mark.unsure = true
		}
		if rhsMark.lenient != nil {
			next := joinLenient(st.mark.lenient, addLenient(st.mark.lenient, rhsMark.lenient))
			if next == nil {
				st.mark.assumed = mergeAssumed(st.mark.assumed, rhsMark.lenient.assumed)
			}
			st.mark.lenient = next
		}
		if len(rhsMark.expects) > 0 {
			// Appending a conditional strict expectation makes failure behavior
			// uncertain (and may combine differing raises constraints) without
			// affecting whether the test executes.
			st.mark.expects = nil
			st.mark.lenient = &mark{unsure: true, assumed: lenientAssumed(st.mark.lenient)}
		}
	default:
		st.roles = nil
		st.mark.unsure = true
		st.mark.assumed = mergeAssumed(st.mark.assumed, m.assumed)
	}
}

func lenientAssumed(m *mark) []resolve.Assumption {
	if m == nil {
		return nil
	}
	return m.assumed
}

func joinLenient(prev, next *mark) *mark {
	if prev == nil && next == nil {
		return nil
	}
	assumed := mergeAssumed(lenientAssumed(prev), lenientAssumed(next))
	if prev == nil || next == nil {
		other := prev
		if other == nil {
			other = next
		}
		if other.never {
			return nil
		}
		return &mark{unsure: true, assumed: assumed}
	}
	if prev.never && next.never {
		return &mark{never: true, assumed: assumed}
	}
	if !prev.never && !prev.unsure && !next.never && !next.unsure && slices.Equal(prev.when, next.when) {
		return &mark{when: slices.Clone(prev.when), assumed: assumed}
	}
	return &mark{unsure: true, assumed: assumed}
}

// listed reads the value of a variable as annotations of its scope.
func (e *engine) listed(n syntax.Node) []role {
	value := valueOf(n)
	if !value.Valid() {
		return nil
	}
	items := []syntax.Node{value}
	if value.Kind() == syntax.Collection {
		items = entryValues(value)
	}
	var out []role
	for _, item := range items {
		out = append(out, e.annotation(item, 0)...)
	}
	return out
}

// outward returns the scopes of the files with this name, from the directory
// of t to the root.
func (e *engine) outward(t *syntax.Tree, name string) []*scope {
	var out []*scope
	for _, other := range around(e, t, name) {
		out = append(out, e.file(other))
	}
	return out
}
