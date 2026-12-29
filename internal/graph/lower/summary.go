package lower

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// summary is what calling a function can do, whatever it is given.
type summary struct {
	calls     bool // contains a call, even when that call is pure and resolved
	stores    bool // a parameter may be stored in the receiver or a returned record
	recovery  recovery
	acts      verdict // it checks, or ends or skips the test
	mayCheck  bool    // a throwing assertion may belong to a library
	callsBack bool    // it calls or hands on a parameter
	total     bool    // it always completes
	throws    bool    // a statement of it throws
	never     bool    // it never completes, since a statement of it throws at its end
	others    bool    // something besides its own statements may throw, or it may not end
	defers    bool    // it holds code that runs when it ends
	suspends  bool    // an await can interrupt the body
	generates bool
	sole      graph.CheckCoverage // a direct check spanning the body
	delegates bool                // a yield delegates to another iterable
	several   bool                // multiple yield sites in this function
	terminal  bool                // every yield ends its path
	writes    []*resolve.Binding  // variables outside it
	changes   []changing          // what is in other values
	open      bool                // it makes a call that is not resolved
	hides     bool                // it may change more than what is listed
	deep      bool                // summarization reached maxDepth
	height    uint8               // frames needed, zero if the call was not entered
	cyclic    bool                // depends on a back-edge through another function
	thrown    []thrown            // identities needed when every path throws
	evidence  *failureEvidence
	relies    resolve.Assumptions
}

// changing is a value that code changes something in.
type changing struct {
	name   *resolve.Binding // canonical within the summary table, only for aVariable
	at     syntax.Node      // the first place that does it
	of     holderOf
	param  int  // of an argument: which parameter takes it, from 1, or 0 for any
	inside bool // only what the value holds has changed, not which values it holds
	maybe  bool // it may not be this value, or nothing may change
}

// same says that two changes are of the same thing.
func (c changing) same(o changing) bool {
	return c.of == o.of && c.name == o.name && c.inside == o.inside && c.param == o.param
}

// holderOf says what has the value.
type holderOf int

const (
	aVariable  holderOf = iota // outside the code
	itself                     // the object that a method belongs to
	anArgument                 // any of them
)

// A helper can be reached under different frameworks and language rules.
type summarized struct {
	fn     syntax.Node
	runner string
	rules  *language.Rules
}

func summaryKey(fn syntax.Node, runners []string, rules *language.Rules) summarized {
	return summarized{fn, strings.Join(runners, " "), rules}
}

// A traversal keeps only its most deeply explored answer per function.
type partial struct {
	*summary
	depth int
}

type partials map[syntax.Node]partial

func (s *summary) fits(depth int) bool { return depth+int(s.height) <= maxDepth+1 }

func (w *state) summary(fn syntax.Node) *summary {
	if !fn.Valid() {
		return &summary{acts: perhaps, hides: true}
	}
	s := &summarizer{partial: partials{}, Lowerer: w.Lowerer, rules: w.rules, runners: w.runners}
	out := s.summarize(fn)
	w.relies.Add(out.relies.Items()...)
	return out
}

// summarizer makes the summary of one function.
type summarizer struct {
	*Lowerer
	rules      *language.Rules
	runners    []string
	fn         syntax.Node // the function, or other code that is read like one
	sources    map[resolve.Binding][]origin
	visited    map[visitedVar]bool
	seenWrites map[*resolve.Binding]bool
	within     *summarizer // the function whose call led here
	depth      int
	partial    partials
	at         syntax.Node // what is being read
	unsure     bool        // whether what is marked changes
	out        *summary
}

func (b *summarizer) summarize(fn syntax.Node) *summary {
	s := b.lookup(fn)
	// Even requests that only inspect one fact constrain the caller.
	if b.out != nil {
		b.out.cyclic = b.out.cyclic || s.cyclic
		if s.height == 0 && s.deep {
			b.out.height = maxDepth + 2
		} else {
			b.out.height = max(b.out.height, 1+s.height)
		}
	}
	return s
}

func (b *summarizer) lookup(fn syntax.Node) *summary {
	for up := b; up != nil; up = up.within {
		if up.fn == fn {
			return &summary{acts: perhaps, callsBack: true, hides: true, cyclic: up != b}
		}
	}
	if b.depth > maxDepth {
		return &summary{acts: perhaps, callsBack: true, hides: true, deep: true}
	}
	key := summaryKey(fn, b.runners, b.rules)
	if cached, ok := b.summaries.Load(key); ok {
		s := cached.(*summary)
		if b.depth == 0 || !s.cyclic && s.fits(b.depth) {
			return s
		}
	}
	if prior, ok := b.partial[fn]; ok {
		if prior.depth == b.depth || prior.fits(b.depth) {
			return prior.summary
		}
		if b.depth > prior.depth {
			// Less room than before. Keep possible mutations, not proof
			// of any particular outcome from beyond this cutoff.
			return &summary{acts: perhaps, callsBack: true, hides: true, deep: true, open: true,
				writes: prior.writes, changes: prior.changes, relies: prior.relies}
		}
		// More room after a cut can reveal further effects.
	}
	in := &summarizer{partial: b.partial, Lowerer: b.Lowerer, rules: b.rules, runners: b.runners, fn: fn, within: b, depth: b.depth + 1, out: &summary{height: 1, generates: fn.Has(syntax.IsGenerator)}}
	in.Lowerer = b.noting(&in.out.relies)
	in.read()
	in.out.total = !in.out.others && !in.out.throws
	if b.depth == 0 || !in.out.cyclic && in.out.fits(0) {
		b.summaries.Store(key, in.out)
	} else {
		b.partial[fn] = partial{in.out, b.depth}
	}
	return in.out
}

func (b *summarizer) read() {
	body := b.fn.One(syntax.PartBody)
	if !body.Valid() {
		b.unclear()
		return
	}
	for _, a := range b.fn.All(syntax.PartAnnotations) {
		if id := b.Identity(a.One(syntax.PartValue)); id.Outcome != resolve.Definite || id.Decl.Kind() != syntax.Class {
			b.unclear()
			break
		}
	}
	for _, p := range b.fn.All(syntax.PartParameters) {
		b.visit(p)
	}
	b.visit(body)
	if b.out.generates {
		sites, terminal := b.out.handoffs(body, true)
		b.out.several = sites > 1
		b.out.terminal = terminal && !b.out.defers
	}
	thrown, leaves := b.throwing(body)
	b.out.never = leaves && ends(body)
	if b.out.never {
		b.out.thrown = thrown
	}
	b.out.evidence = failuresOf(thrown)
	// What is written in a member or an item is noted with the value that has it.
	for _, w := range b.Touches(b.fn).Writes {
		if b.external(w.Scope) {
			b.addWrite(b.summaries.binding(w))
		}
	}
}

// handoffs counts yield sites and checks whether each ends its path.
// Only plain branches and blocks can fold into the function's return join.
func (s *summary) handoffs(n syntax.Node, tail bool) (count int, terminal bool) {
	switch n.Kind() {
	case syntax.Function, syntax.Lambda, syntax.Class:
		return 0, true
	case syntax.Yield:
		count = 1
		s.delegates = s.delegates || n.Attr(syntax.AttrForm) != "one"
		terminal = tail && !s.delegates
	default:
		terminal = true
	}
	children := n.Children()
	for i, c := range children {
		var last bool
		switch n.Kind() {
		case syntax.Block:
			last = tail && i == len(children)-1
			if i+1 < len(children) {
				next := children[i+1]
				last = next.Kind() == syntax.Exit && next.Attr(syntax.AttrForm) == byReturn && !next.One(syntax.PartValue).Valid()
			}
		case syntax.Branch:
			last = tail && c.Kind() == syntax.Arm
		case syntax.Arm:
			last = tail && c == n.One(syntax.PartBody)
		}
		k, ok := s.handoffs(c, last)
		if k > 0 && n.Kind() != syntax.Block && n.Kind() != syntax.Arm && n.Kind() != syntax.Branch {
			ok = false
		}
		count += k
		terminal = terminal && ok
	}
	return count, terminal
}

// Child summaries already hold distinct bindings in encounter order. Share
// an unfiltered first batch until an append needs separate storage.
func (b *summarizer) inheritWrites(writes []*resolve.Binding) {
	if len(writes) == 0 {
		return
	}
	if len(b.out.writes) == 0 {
		if !slices.ContainsFunc(writes, func(w *resolve.Binding) bool { return !b.external(w.Scope) }) {
			b.out.writes = slices.Clip(writes)
			return
		}
	} else if len(writes) == len(b.out.writes) && &writes[0] == &b.out.writes[0] {
		return
	}
	for _, w := range writes {
		if b.external(w.Scope) {
			b.addWrite(w)
		}
	}
}

func (b *summarizer) external(scope syntax.Node) bool {
	return scope.Tree() != b.fn.Tree() || !within(scope, b.fn)
}

// addWrite records a binding written by b.fn without duplicates. Call-time
// lowering resolves each binding against active frames so inactive locals of
// unrelated functions are skipped while live caller aliases are preserved.
func (b *summarizer) addWrite(w *resolve.Binding) {
	if b.seenWrites == nil {
		b.seenWrites = make(map[*resolve.Binding]bool, len(b.out.writes)+1)
		for _, prior := range b.out.writes {
			b.seenWrites[prior] = true
		}
	}
	if b.seenWrites[w] {
		return
	}
	b.seenWrites[w] = true
	b.out.writes = append(b.out.writes, w)
}

// unclear leaves open what the code does and what it changes.
func (b *summarizer) unclear() { b.undecided(); b.out.hides = true }

// undecided leaves open whether the code checks something or completes.
func (b *summarizer) undecided() { b.out.acts, b.out.others = max(b.out.acts, perhaps), true }

// include adds what another function does when it may run inside this one.
func (b *summarizer) include(s *summary) {
	b.out.acts, b.out.others = max(b.out.acts, s.acts), b.out.others || !s.total
	b.out.callsBack, b.out.hides = b.out.callsBack || s.callsBack, b.out.hides || s.hides
	b.out.throws, b.out.open = b.out.throws || s.throws, b.out.open || s.open
	b.out.deep = b.out.deep || s.deep
	b.out.mayCheck = b.out.mayCheck || s.mayCheck
	b.out.relies.Add(s.relies.Items()...)
	if s.recovery != noRecovery && b.out.recovery == noRecovery {
		b.out.recovery = nestedRecovery
	}
}

func (b *summarizer) visit(n syntax.Node) {
	if b.out.sole >= graph.KnownSites {
		switch n.Kind() {
		case syntax.Name, syntax.Literal, syntax.Argument, syntax.OperatorNode:
		default:
			b.out.sole = graph.OpenChecks
		}
	}
	// An inline expansion can transfer control out of the caller.
	if (n.Kind() == syntax.Exit || n.Kind() == syntax.OperatorNode && n.Attr(syntax.AttrOps) == string(syntax.OpPropagate)) &&
		b.fn.Attr(syntax.AttrSpace) == "macro" {
		b.unclear()
	}
	switch n.Kind() {
	case syntax.Lambda, syntax.Function:
		// A type can contain method signatures. Only a call to one, not the
		// declaration of the type, can hide effects.
		if n.IsTypeSignature() {
			return
		}
		s := b.summarize(n)
		b.include(s)
		b.at = n
		b.possibly(func() { b.handed(s, n, syntax.Node{}, nil) }) // nothing says that it is called
		return
	case syntax.Binding:
		b.at = n
		for _, t := range n.All(syntax.PartTargets) {
			b.target(t, n)
			if t.Kind() == syntax.Member && !b.out.stores && b.isSelf(b.Identity(t.One(syntax.PartObject)).Binding) {
				b.out.stores = slices.ContainsFunc(n.All(syntax.PartValues), b.fromParameter)
			}
		}
	case syntax.Class:
		for _, m := range n.All(syntax.PartMembers) {
			if m.Kind() == syntax.Function && b.summarize(m).acts != no {
				b.unclear() // who calls it is not followed
			}
		}
		return
	case syntax.Import:
		b.out.open, b.out.others = true, true
	case syntax.Template:
		if tag := n.One(syntax.PartTag); tag.Valid() {
			// Include possible synchronous effects without binding normalized parts.
			fns, _, _ := b.Functions(tag)
			for _, fn := range fns {
				if !fn.Has(syntax.IsAsync) && !fn.Has(syntax.IsGenerator) {
					b.include(b.summarize(fn))
				}
			}
			b.at = n
			b.unclear()
			b.out.calls, b.out.open = true, true
			b.possibly(func() { b.roots(n, false) })
		}
	case syntax.Call:
		if !n.IsElement() {
			b.out.calls = true
			b.call(n)
		}
	case syntax.Opaque, syntax.Loss:
		if u := contents(n); u.mayCheck || u.jumps {
			b.unclear()
		}
		b.out.others = true
	case syntax.Defer:
		b.out.defers, b.out.others = true, true
	case syntax.Await:
		b.out.suspends = true
	case syntax.Yield:
		b.out.generates = true
	case syntax.Exit:
		if n.Attr(syntax.AttrForm) == byReturn && !b.out.stores {
			b.out.stores = b.returnsMember(n.One(syntax.PartValue))
		}
		if n.Attr(syntax.AttrForm) == byThrow {
			b.out.throws = true
		}
	case syntax.Loop:
		b.out.others = b.out.others || !n.One(syntax.PartOver).Valid()
	default:
		b.out.others = b.out.others || b.mayFail(n)
	}
	for _, c := range n.Children() {
		b.visit(c)
	}
}

// mayFail lists the operations of the language that a node stands for.
func (b *summarizer) mayFail(n syntax.Node) bool {
	var operations []string
	switch n.Kind() {
	case syntax.Member:
		operations = []string{"null_member", "member"}
	case syntax.Index:
		operations = []string{"index", "key"}
	case syntax.Conversion:
		operations = []string{"convert", "present"}
	case syntax.OperatorNode:
		if len(b.rules.OperatorUser) > 0 {
			return true
		}
		operations = []string{"divide", "overflow", "null_member"}
	case syntax.Pattern:
		operations = []string{"unpack", "match"}
	}
	return slices.ContainsFunc(operations, func(o string) bool { return slices.Contains(b.rules.FailureOperations, o) })
}

func (b *summarizer) call(n syntax.Node) {
	if namesBase(b.rules, n) {
		return
	}
	if e, ok := b.Read(b.runners, nil, n); ok {
		// Only a direct, fully resolved check can cover the whole body.
		// Visiting its arguments invalidates this proof for nested calls.
		body := n.Parent()
		if len(e.Steps) == 1 && len(e.Gaps) == 0 && body.Valid() && body.Kind() == syntax.Block && body.Parent() == b.fn && body.Span() == n.Span() {
			step := e.Steps[0]
			if step.At == n && step.Row.Effect == "check" && len(step.Unknown) == 0 && len(step.Gaps) == 0 {
				b.out.sole = graph.KnownSites
				if _, fixed := b.constantCheck(step); fixed && step.Subject.Node.Kind() == syntax.Literal && len(n.All(syntax.PartArguments)) == 1 {
					b.out.sole = graph.KnownChecks
				}
			}
		}
		b.row(e)
		return
	}
	callee := n.One(syntax.PartCallee)
	if !callee.Valid() {
		b.unclear()
		return
	}
	if (kinds{names: b, rules: b.rules}).isFailureType(b.Identity(callee)) {
		return
	}
	fns, complete, _ := b.Functions(callee)
	missing := false
	for _, fn := range fns {
		s := b.summarize(fn)
		b.at = n
		b.include(s)
		if parent := n.Parent(); s.recovery == localRecovery && parent.Valid() && parent.Kind() == syntax.Defer {
			b.out.recovery = localRecovery
		}
		b.inheritWrites(s.writes)
		// A back-edge or a tighter route can hide changes through a
		// different actual argument at this call.
		missing = missing || s.height == 0 && (s.cyclic || s.deep)
		if len(fns) > 1 || !complete || missing {
			b.possibly(func() { b.handed(s, fn, callee, n.All(syntax.PartArguments)) })
		} else {
			b.handed(s, fn, callee, n.All(syntax.PartArguments))
		}
	}
	b.at = n
	all := !complete || b.passesChanger(n)
	if all || missing {
		b.possibly(func() { b.given(n, all) })
	}
	if !complete {
		b.undecided()
		b.out.open = true
		b.out.callsBack = b.out.callsBack || b.usesParameter(n)
	}
}

// row takes over what the tables say of a call.
func (b *summarizer) row(e checks.Expression) {
	if len(e.Gaps) > 0 {
		b.unclear()
	}
	for _, s := range e.Steps {
		if s.Row.Evaluated == "compile" {
			continue
		}
		if s.Row.Failure == "throw" && s.Row.Effect == "failure" && b.production(b.fn) {
			b.out.throws = true
			if s.Row.RuntimeFailure {
				continue
			}
		}
		if s.Row.Failure == "throw" && s.Row.Effect == "check" {
			role := b.runtimeAssertion(b.fn)
			if role == perhaps {
				b.out.mayCheck = true
				b.out.acts = max(b.out.acts, perhaps)
			}
			if role != no {
				if holds, known := b.constantCheck(s); !known || !holds {
					b.out.throws = true
				}
				continue
			}
		}
		if s.Row.Effect == "protects" {
			b.out.others = true
			b.out.callsBack = b.out.callsBack || b.usesParameter(s.At)
			continue
		}
		if b.production(b.fn) {
			switch s.Row.Effect {
			case "recovers":
				b.out.recovery = localRecovery
				b.undecided()
				continue
			case "resource", "resource_factory":
				b.out.others = true
				continue
			case "scoped_state":
				if s.Row.ProcessState {
					b.out.others = true
					continue
				}
			}
		}
		if mayDispatch(s, nil) {
			b.out.open, b.out.others = true, true
			continue
		}
		if s.Row.MayFail {
			b.out.others = true
			continue
		}
		if !harmless(s.Row) {
			b.out.acts, b.out.others = yes, true
		}
	}
}

// constantCheck reports whether a truthy/falsy check step has a statically
// immutable boolean subject.
func (b *summarizer) constantCheck(s checks.Step) (holds, known bool) {
	if (s.Kind != frameworks.Truthy && s.Kind != frameworks.Falsy) || s.Negated || s.Subject.View != "" {
		return false, false
	}
	val, ok := b.immutableBool(s.Subject.Node)
	if !ok {
		return false, false
	}
	return val == (s.Kind == frameworks.Truthy), true
}

// harmless says that a row describes an effect that no test fails or ends by.
func harmless(r *frameworks.CheckRow) bool {
	switch r.Effect {
	case "none", "size", "text", "message", "quantifier", "reversible", "nullable", "pure", "output", "ambient", "wildcard", "comparison":
		return true
	}
	return false
}

// usesParameter says that a parameter of the function is called, or handed on.
func (b *summarizer) usesParameter(n syntax.Node) bool {
	if n.Kind() == syntax.Name {
		return b.Identity(n).Binding.Scope == b.fn
	}
	return slices.ContainsFunc(n.Children(), b.usesParameter)
}

func (b *summarizer) fromParameter(n syntax.Node) bool {
	return n.Valid() && n.Kind() == syntax.Name && b.parameter(b.Identity(n).Binding) > 0
}

func (b *summarizer) returnsMember(v syntax.Node) bool {
	if v.Valid() && v.Kind() == syntax.OperatorNode && slices.Equal(v.Ops(), []syntax.Operator{syntax.OpAddress}) {
		v = v.One(syntax.PartOperands)
	}
	if !v.Valid() || v.Kind() != syntax.Collection {
		return false
	}
	for _, entry := range v.All(syntax.PartEntries) {
		if entry.Kind() != syntax.Entry {
			continue
		}
		key := entry.One(syntax.PartKey)
		if key.Valid() && key.Kind() == syntax.Name && b.fromParameter(entry.One(syntax.PartValue)) {
			return true
		}
	}
	return false
}
