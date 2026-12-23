package graph

import (
	"maps"
	"slices"
	"strings"
)

// The lowered control tree bounds the set of successor blocks. Route
// enumeration records a concrete path for each modeled transfer. A symbolic
// iteration represents the first iteration only.
type instruction struct {
	at                      Span
	op                      string
	expr                    string
	thrownBuiltin           string
	expectedVariant         string
	expectedFailures        []string
	guard                   *Value
	check                   *Check
	operation               *Operation
	loop                    *Loop
	region                  *Region
	otherRegion             *Region
	cleanupRegion           *Region
	exitObj                 *Exit
	body, other, cleanup    []instruction
	clauses                 []catchClause
	settleKeys              []string
	throwKind               throwKind
	unknown, throws         bool
	inThrowExpr             bool
	settled, settledUnknown bool
}
type route struct {
	failed bool
	Path
	exit                string
	thrownKind          throwKind
	thrown              *Value
	thrownBuiltin       string
	thrownCheck         *Check
	activeThrowKind     throwKind
	activeThrown        *Value
	activeThrownBuiltin string
	activeThrowCheck    *Check
	guards              map[*Value]bool
	loopNonempty        map[*Value]bool
	mergedGuards        bool
	defers              [][]instruction
	// throwSites counts the statements, calls and checks passed so far that
	// could have thrown instead of completing.
	throwSites int
	thrownAt   Span
	forkedAt   throwState
}

func (r route) fork() route {
	r.Steps = slices.Clone(r.Steps)
	r.Assumptions = slices.Clone(r.Assumptions)
	r.Checks = slices.Clone(r.Checks)
	r.Operations = slices.Clone(r.Operations)
	r.Visits = slices.Clone(r.Visits)
	r.Regions = slices.Clone(r.Regions)
	r.Exits = slices.Clone(r.Exits)
	r.guards = maps.Clone(r.guards)
	r.loopNonempty = maps.Clone(r.loopNonempty)
	r.defers = slices.Clone(r.defers)
	return r
}

type walker struct {
	lang    string
	work    int
	slots   int
	limited bool
	// throwScope identifies the innermost try whose clauses could catch, or
	// is zero when no handler observes where a call throws.
	throwScope, scopes int
	// assumed holds the calls that carry a call unknown.
	assumed map[*Operation]bool
}

func (w *walker) fork(r route) (route, bool) {
	if w.slots == 0 {
		w.limited = true
		return route{}, false
	}
	w.slots--
	return r.fork(), true
}

type loopRepeat uint8

const (
	repeatUncertain loopRepeat = iota
	repeatProven
	repeatSinglePass
)

func loopRepeatability(v *Value) loopRepeat {
	if v == nil || v.Unknown {
		return repeatUncertain
	}
	switch v.IterKind {
	case IteratorPreserving, IteratorShortest, IteratorStrictZip:
		return repeatSinglePass
	case IteratorUnknown:
		return repeatUncertain
	}
	switch v.Kind {
	case "collection", "text", "interval", "number":
		return repeatProven
	}
	return repeatUncertain
}
func (w *walker) execute(block []instruction, states []route, catch bool) []route {
	for _, i := range block {
		w.work += len(states)
		if w.work > 20000 {
			w.limited = true
			return nil
		}
		var next []route
		for _, r := range states {
			if r.exit != "" {
				next = append(next, r)
				continue
			}
			r.Unknown = r.Unknown || i.unknown
			r.Construct = r.Construct || i.unknown
			if i.operation != nil {
				r.Operations = append(r.Operations, i.operation)
				if !i.operation.Pure {
					r.loopNonempty = nil
				}
				if w.assumed[i.operation] {
					r.Assumptions = append(r.Assumptions, i.operation)
				}
				if !i.inThrowExpr && i.operation.mayThrow() {
					next = append(next, w.forkThrow(&r, i.at)...)
				}
				next = append(next, r)
				continue
			}
			if i.op == "may_throw" {
				next = append(next, w.forkThrow(&r, i.at)...)
				next = append(next, r)
				continue
			}
			r.Steps = append(r.Steps, i.at)
			switch i.op {
			case "nonfatal":
				r.failed = true
				r.Exits = append(r.Exits, &Exit{Kind: "fail", Span: i.at})
			case "check":
				if i.throws {
					r.throwSites++
				}
				if !r.Construct {
					r.Checks = append(r.Checks, i.check)
				}
				if i.check.Kind == "constant" && len(i.check.Operands) > 0 {
					if v, ok := guardValue(w.lang, i.check.Operands[0]); ok && v == (i.check.Variant == "negated") {
						if i.throws {
							r.exit = "throw"
							r.thrownKind = throwAssertion
							r.thrownCheck = i.check
							r.Exits = append(r.Exits, &Exit{Kind: "throw", Check: i.check, Region: i.region, Span: i.at})
						} else {
							r.failed = true
							r.Exits = append(r.Exits, &Exit{Kind: "fail", Span: i.at})
							if i.check.Fatal {
								r.exit = "fail"
							}
						}
					}
				} else if catch && i.throws {
					if failed, ok := w.fork(r); ok {
						failed.exit = "throw"
						failed.thrownKind = throwAssertion
						failed.thrownCheck = i.check
						failed.Exits = append(failed.Exits, &Exit{Kind: "throw", Check: i.check, Region: i.region, Span: i.at})
						next = append(next, failed)
					}
				}
			case "return", "fail", "skip", "throw", "break", "continue":
				r.exit = i.op
				if i.exitObj != nil {
					r.Exits = append(r.Exits, i.exitObj)
				}
				if i.op == "fail" && i.throws {
					r.exit = "throw"
					r.thrownKind = throwAssertion
					r.thrown = nil
					r.thrownBuiltin = ""
					r.thrownCheck = nil
				} else if i.op == "throw" {
					if i.throwKind == throwRethrow {
						r.thrownKind = r.activeThrowKind
						r.thrown = r.activeThrown
						r.thrownBuiltin = r.activeThrownBuiltin
						r.thrownCheck = r.activeThrowCheck
						if r.activeThrowCheck != nil && len(r.Exits) > 0 {
							cp := *r.Exits[len(r.Exits)-1]
							cp.Check = r.activeThrowCheck
							r.Exits[len(r.Exits)-1] = &cp
						}
					} else {
						r.thrownKind = i.throwKind
						r.thrown = i.guard
						r.thrownBuiltin = i.thrownBuiltin
						r.thrownCheck = nil
					}
				}
			case "defer":
				r.defers = append(r.defers, i.body)
			case "uninvoked":
				next = append(next, r)
				continue
			case "detached":
				if i.region != nil {
					r.Regions = append(r.Regions, i.region)
				}
				prevFailed := r.failed
				beforeExits := len(r.Exits)
				// The enclosing handlers have returned before a detached body throws.
				scope := w.throwScope
				w.throwScope = 0
				branches := w.execute(i.body, []route{r}, false)
				w.throwScope = scope
				for _, branch := range branches {
					branch.failed = prevFailed
					if branch.exit != "" {
						branch.exit = ""
						branch.thrownKind = throwUnknown
						branch.thrown = nil
						branch.thrownCheck = nil
					}
					if len(branch.Exits) > beforeExits {
						branch.Exits = branch.Exits[:beforeExits]
					}
					next = append(next, branch)
				}
				continue
			case "expected_failure":
				if i.region != nil {
					r.Regions = append(r.Regions, i.region)
				}
				beforeThrows := r.throwSites
				beforeExits := len(r.Exits)
				for _, branch := range w.execute(i.body, []route{r}, catch) {
					switch branch.exit {
					case "throw":
						switch matchExpectedFailure(i.expectedVariant, i.expectedFailures, branch.thrownBuiltin, branch.thrownKind) {
						case clauseDefinite:
							branch.exit = ""
							branch.thrownKind = throwUnknown
							branch.thrown = nil
							branch.thrownBuiltin = ""
							branch.thrownCheck = nil
							if len(branch.Exits) > beforeExits {
								branch.Exits = branch.Exits[:beforeExits]
							}
						case clauseUncertain:
							branch.Unknown = true
							branch.Construct = true
						}
					case "call_throw":
						if i.expectedVariant == "root_failure" {
							// The region absorbs it, as the completing route already assumes.
							continue
						}
						if i.expectedVariant != "warning" {
							branch.Unknown = true
							branch.Construct = true
						}
					case "":
						// A missing expected throw (no throwing call and no unknown) cannot
						// justify successful continuation past an expected_failure block.
						if i.expr == "block" && i.expectedVariant != "warning" && !branch.Unknown && branch.throwSites == beforeThrows && !hasThrowsCheckWithArgs(i.body) {
							branch.failed = true
							branch.exit = "fail"
							branch.Exits = append(branch.Exits, &Exit{Kind: "fail", Region: i.region, Span: i.at})
						}
					}
					next = append(next, branch)
				}
				continue
			case "helper":
				if i.region != nil {
					r.Regions = append(r.Regions, i.region)
				}
				beforeExits := len(r.Exits)
				for _, branch := range w.execute(i.body, []route{r}, catch) {
					if branch.exit == "return" {
						branch.exit = ""
						// Helper returns resume the caller rather than exiting the test.
						if len(branch.Exits) > beforeExits && branch.Exits[len(branch.Exits)-1].Kind == "return" {
							branch.Exits = branch.Exits[:len(branch.Exits)-1]
						}
					}
					next = append(next, branch)
				}
				continue
			case "if":
				actual, known := guardValue(w.lang, i.guard)
				if !known {
					actual, known = r.guards[i.guard]
				}
				if !known {
					if alt, ok := w.fork(r); ok {
						alt.guards[i.guard] = false
						if i.otherRegion != nil {
							alt.Regions = append(alt.Regions, i.otherRegion)
						}
						next = append(next, w.execute(i.other, []route{alt}, catch)...)
					}
					r.guards[i.guard] = true
				}
				sub := i.body
				reg := i.region
				if known && !actual {
					sub = i.other
					reg = i.otherRegion
				}
				if reg != nil {
					r.Regions = append(r.Regions, reg)
				}
				next = append(next, w.execute(sub, []route{r}, catch)...)
				continue
			case "loop":
				if i.region != nil {
					r.Regions = append(r.Regions, i.region)
				}
				bound := iterations(i.guard)
				r.Unknown = r.Unknown || bound == opaque
				knownNonempty, hasKnown := false, false
				if i.guard != nil && r.loopNonempty != nil {
					knownNonempty, hasKnown = r.loopNonempty[i.guard]
				}
				rep := loopRepeatability(i.guard)
				canForkEmpty := bound != once && bound != multiple
				emptyUncertain := false
				if hasKnown && knownNonempty {
					switch rep {
					case repeatProven:
						canForkEmpty = false
					case repeatUncertain:
						emptyUncertain = true
					}
				}
				if canForkEmpty {
					if empty, ok := w.fork(r); ok {
						if emptyUncertain {
							empty.Unknown = true
						}
						if i.guard != nil {
							if empty.loopNonempty == nil {
								empty.loopNonempty = map[*Value]bool{}
							}
							empty.loopNonempty[i.guard] = false
						}
						empty.Visits = append(empty.Visits, &Visit{Loop: i.loop})
						next = append(next, empty)
					}
				}
				canEnterNonempty := bound != empty
				nonemptyUncertain := false
				if hasKnown && !knownNonempty {
					switch rep {
					case repeatProven, repeatSinglePass:
						canEnterNonempty = false
					case repeatUncertain:
						nonemptyUncertain = true
					}
				}
				if canEnterNonempty {
					if nonemptyUncertain {
						r.Unknown = true
					}
					if i.guard != nil {
						if r.loopNonempty == nil {
							r.loopNonempty = map[*Value]bool{}
						}
						r.loopNonempty[i.guard] = true
					}
					r.Visits = append(r.Visits, &Visit{Loop: i.loop, Iterations: 1})
					if bound == multiple {
						r.Unknown = true
					}
					for _, branch := range w.execute(i.body, []route{r}, catch) {
						if branch.exit == "break" || branch.exit == "continue" {
							branch.exit = ""
						}
						next = append(next, branch)
					}
				}
				continue
			case "try":
				next = append(next, w.executeTry(i, r, catch)...)
				continue
			}
			next = append(next, r)
		}
		states = w.mergeOpaque(next)
	}
	return states
}

func (w *walker) finish(cleanup []instruction, r route, catch, deferred bool) []route {
	prev, beforeExits := r.exit, len(r.Exits)
	r.exit = ""
	states := w.execute(cleanup, []route{r}, catch)
	for i := range states {
		if states[i].exit == "" || prev == "fail" || prev == "skip" {
			states[i].exit = prev
		} else if prev == "throw" && !deferred && states[i].exit != "throw" && states[i].exit != "call_throw" {
			// A return, break or continue in finally discards the exception.
			discardThrow(&states[i], beforeExits)
		}
	}
	return states
}

// buildRegions emits typed Regions and Exits from the lowered instruction tree
// across all surfaces.
func (t *Test) buildRegions(block []instruction) {
	order := len(t.Regions)
	if t.checkOrder == nil {
		t.checkOrder = map[*Check]int{}
	}
	root := &Region{Kind: "body", Span: t.Span, Order: order}
	order++
	t.Regions = append(t.Regions, root)

	var walk func(reg *Region, ins []instruction, unconditional bool)
	walk = func(reg *Region, ins []instruction, unconditional bool) {
		stopped := false
		for idx := range ins {
			i := &ins[idx]
			if i.operation != nil {
				if !stopped {
					reg.Operations = append(reg.Operations, i.operation)
					if reg.Kind == "expected_failure" && i.operation.AlwaysThrows {
						stopped = true
					}
				}
				continue
			}
			switch i.op {
			case "check":
				i.region = reg
				if i.check != nil {
					t.checkOrder[i.check] = order
					order++
					reg.Checks = append(reg.Checks, i.check)
				}
			case "return", "fail", "skip", "throw", "break", "continue":
				ex := &Exit{
					Kind:          i.op,
					Region:        reg,
					Span:          i.at,
					Order:         order,
					Unconditional: unconditional,
				}
				order++
				i.exitObj = ex
				reg.Exits = append(reg.Exits, ex)
				t.Exits = append(t.Exits, ex)
			case "if":
				br := &Region{Kind: "branch", Parent: reg, Span: i.at, Order: order}
				order++
				i.region = br
				t.Regions = append(t.Regions, br)
				if len(i.body) > 0 {
					walk(br, i.body, false)
				}
				oth := &Region{Kind: "branch", Parent: reg, Span: i.at, Order: order}
				order++
				i.otherRegion = oth
				t.Regions = append(t.Regions, oth)
				if len(i.other) > 0 {
					walk(oth, i.other, false)
				}
			case "loop":
				lp := &Region{Kind: "loop", Parent: reg, Span: i.at, Order: order}
				order++
				i.region = lp
				t.Regions = append(t.Regions, lp)
				walk(lp, i.body, false)
			case "try":
				tr := &Region{Kind: "body", Parent: reg, Span: i.at, Order: order}
				order++
				i.region = tr
				t.Regions = append(t.Regions, tr)
				walk(tr, i.body, unconditional)
				for idx := range i.clauses {
					cl := &i.clauses[idx]
					h := &Region{Kind: "handler", Parent: reg, Span: cl.at, Order: order}
					order++
					cl.region = h
					t.Regions = append(t.Regions, h)
					walk(h, cl.body, false)
				}
				if len(i.cleanup) > 0 {
					cl := &Region{Kind: "cleanup", Parent: reg, Span: i.at, Order: order}
					order++
					i.cleanupRegion = cl
					t.Regions = append(t.Regions, cl)
					walk(cl, i.cleanup, unconditional)
				}
			case "defer":
				if len(i.body) > 0 {
					cl := &Region{Kind: "cleanup", Parent: reg, Span: i.at, Order: order}
					order++
					i.region = cl
					t.Regions = append(t.Regions, cl)
					walk(cl, i.body, unconditional)
				}
			case "helper":
				if len(i.body) > 0 {
					hp := &Region{Kind: "helper", Parent: reg, Span: i.at, Order: order}
					order++
					i.region = hp
					t.Regions = append(t.Regions, hp)
					walk(hp, i.body, unconditional)
				}
			case "expected_failure":
				ef := &Region{Kind: "expected_failure", Variant: i.expr, Parent: reg, Span: i.at, Order: order}
				order++
				i.region = ef
				t.Regions = append(t.Regions, ef)
				walk(ef, i.body, unconditional)
			case "detached":
				dt := &Region{Kind: "detached", Variant: i.expr, Settled: i.settled, SettledUnknown: i.settledUnknown, Parent: reg, Span: i.at, Order: order}
				order++
				i.region = dt
				t.Regions = append(t.Regions, dt)
				walk(dt, i.body, false)
			case "uninvoked":
				un := &Region{Kind: "uninvoked", Parent: reg, Span: i.at, Order: order}
				order++
				i.region = un
				t.Regions = append(t.Regions, un)
				walk(un, i.body, false)
			}
		}
	}
	walk(root, block, true)
}

// BuildFlows emits direct value-flow edges from the test's tracked values.
// Each ordered (from, to) pair receives at most one most-specific edge kind:
//   - receiver_member: explicit call receiver (v.Receiver -> v) or member base (v.Args[0] -> v)
//   - result_consumer: call result (u.Origin != nil) flowing into a downstream consumer v
//   - arg_param: actual call argument (arg in v.Args where v.Kind == "call") flowing into the call site value (does not imply a resolved formal parameter binding inside the callee)
//   - def_use: any other direct value dependency in v.Deps or v.Args
func (t *Test) BuildFlows() {
	if t == nil {
		return
	}
	t.Flows = nil
	type pair struct{ from, to *Value }
	seen := map[pair]bool{}
	add := func(from, to *Value, kind string) {
		if from == nil || to == nil || from == to {
			return
		}
		p := pair{from, to}
		if seen[p] {
			return
		}
		seen[p] = true
		t.Flows = append(t.Flows, &FlowEdge{From: from, To: to, Kind: kind})
	}
	// Collect all reachable Values in deterministic order so FlowEdges are the
	// complete single source of truth for direct value dependencies.
	visited := map[*Value]bool{}
	var all []*Value
	var enqueue func(v *Value)
	enqueue = func(v *Value) {
		if v == nil || visited[v] {
			return
		}
		visited[v] = true
		all = append(all, v)
		if v.Receiver != nil {
			enqueue(v.Receiver)
		}
		for _, a := range v.Args {
			enqueue(a)
		}
		for _, d := range v.Deps {
			enqueue(d)
		}
	}
	for _, v := range t.Values {
		enqueue(v)
	}
	for _, c := range t.Checks {
		if c == nil {
			continue
		}
		for _, op := range c.Operands {
			enqueue(op)
		}
		for _, ctrl := range c.Controls {
			enqueue(ctrl)
		}
		enqueue(c.Message)
		enqueue(c.Caught)
	}
	for _, op := range t.Operations {
		if op == nil {
			continue
		}
		for _, arg := range op.Arguments {
			enqueue(arg)
		}
		for _, res := range op.Results {
			enqueue(res)
		}
	}
	for _, v := range all {
		if v.Receiver != nil {
			add(v.Receiver, v, "receiver_member")
		}
		if v.Kind == "member" && len(v.Args) > 0 {
			add(v.Args[0], v, "receiver_member")
		}
		for i, arg := range v.Args {
			if arg == nil {
				continue
			}
			if v.Kind == "member" && i == 0 {
				continue
			}
			switch {
			case arg.Origin != nil:
				add(arg, v, "result_consumer")
			case v.Kind == "call":
				add(arg, v, "arg_param")
			default:
				add(arg, v, "def_use")
			}
		}
		for _, dep := range v.Deps {
			if dep == nil {
				continue
			}
			if dep.Origin != nil {
				add(dep, v, "result_consumer")
			} else {
				add(dep, v, "def_use")
			}
		}
	}
}

// routes builds paths for every declaration whose body control flow is modeled.
func (t *Test) routes(block []instruction) {
	t.buildRegions(block)
	t.BuildFlows()
	if t.Skipped || t.bodyControlIncomplete() {
		return
	}
	w := walker{lang: t.Lang, slots: 255, assumed: map[*Operation]bool{}}
	for _, u := range t.Unknowns {
		if u.Extent == CallExtent && u.Call != nil {
			w.assumed[u.Call] = true
		}
	}
	initial := route{guards: map[*Value]bool{}}
	for _, r := range w.execute(block, []route{initial}, false) {
		paths := []route{r}
		for i := len(r.defers) - 1; i >= 0; i-- {
			var next []route
			for _, p := range paths {
				next = append(next, w.finish(r.defers[i], p, false, true)...)
			}
			paths = next
		}
		for _, p := range paths {
			if p.exit == "call_throw" {
				p.Exits = append(p.Exits, &Exit{Kind: "throw", Span: p.thrownAt, Implicit: true})
			}
			if len(p.guards) == 1 && !p.mergedGuards && len(p.Visits) == 0 && !p.HasCaughtFailure() {
				for g, taken := range p.guards {
					p.Guard, p.TookThen = g, taken
				}
			}
			if !slices.ContainsFunc(t.Paths, func(q *Path) bool { return sameOpaqueFailure(q, &p.Path) }) {
				t.Paths = append(t.Paths, &p.Path)
			}
		}
	}
	if w.limited {
		t.declarationUnknown("path budget", t.Span)
	}
}

// markCaughtThrow marks the most recent uncaught throw exit on r as caught
// without mutating shared Exit objects from buildRegions.
func markCaughtThrow(r *route, at Span) {
	for i := len(r.Exits) - 1; i >= 0; i-- {
		if r.Exits[i] != nil && (r.Exits[i].Kind == "throw" || r.Exits[i].Kind == "fail") && !r.Exits[i].Caught {
			cp := *r.Exits[i]
			cp.Caught = true
			r.Exits[i] = &cp
			return
		}
	}
	r.Exits = append(r.Exits, &Exit{Kind: "throw", Caught: true, Span: at})
}

func countMatchingUnsettled(steps []instruction, variant, key string) int {
	n := 0
	for i := range steps {
		if steps[i].op == "detached" && steps[i].expr == variant && !steps[i].settled && slices.Contains(steps[i].settleKeys, key) {
			n++
		}
		if len(steps[i].body) > 0 {
			n += countMatchingUnsettled(steps[i].body, variant, key)
		}
		if len(steps[i].other) > 0 {
			n += countMatchingUnsettled(steps[i].other, variant, key)
		}
		for _, cl := range steps[i].clauses {
			if len(cl.body) > 0 {
				n += countMatchingUnsettled(cl.body, variant, key)
			}
		}
		if len(steps[i].cleanup) > 0 {
			n += countMatchingUnsettled(steps[i].cleanup, variant, key)
		}
	}
	return n
}

func settleDetachedKey(steps []instruction, variant, key string) {
	for i := range steps {
		if steps[i].op == "detached" && steps[i].expr == variant && slices.Contains(steps[i].settleKeys, key) {
			steps[i].settled = true
		}
		if len(steps[i].body) > 0 {
			settleDetachedKey(steps[i].body, variant, key)
		}
		if len(steps[i].other) > 0 {
			settleDetachedKey(steps[i].other, variant, key)
		}
		for j := range steps[i].clauses {
			if len(steps[i].clauses[j].body) > 0 {
				settleDetachedKey(steps[i].clauses[j].body, variant, key)
			}
		}
		if len(steps[i].cleanup) > 0 {
			settleDetachedKey(steps[i].cleanup, variant, key)
		}
	}
}

func settleDetachedSteps(steps []instruction, variant string, keys []string) {
	for _, key := range keys {
		if strings.HasPrefix(key, "chan:") {
			// A single channel receive can only settle one unambiguous producer.
			if countMatchingUnsettled(steps, variant, key) == 1 {
				settleDetachedKey(steps, variant, key)
			}
			continue
		}
		settleDetachedKey(steps, variant, key)
	}
}

// frameControlFlow clones and joins frame bindings across control-flow branches.
type frameControlFlow struct {
	f *frame
}

func (fc frameControlFlow) branch(body []event, guard *Value, binding string, element *Value) *frame {
	f := fc.f
	b := *f
	b.steps = nil
	b.vars = maps.Clone(f.vars)
	b.mocks = maps.Clone(f.mocks)
	b.reassigned = maps.Clone(f.reassigned)
	b.configuredDoubles = maps.Clone(f.configuredDoubles)
	b.configuredMockOps = maps.Clone(f.configuredMockOps)
	if guard != nil {
		b.controls = append(slices.Clone(f.controls), guard)
	}
	if binding != "" {
		b.vars[binding] = element
	}
	b.run(body)
	// A block-local declaration shadows the outer binding only inside the
	// branch. Function-scoped languages (such as Python) keep bindings across branches.
	if !adapterFor(f.u.lang).functionScopedBind {
		for _, e := range body {
			if e.declare {
				for _, name := range e.names {
					b.vars[name] = f.vars[name]
				}
			}
		}
		if binding != "" {
			b.vars[binding] = f.vars[binding]
		}
	}
	return &b
}

func (fc frameControlFlow) join(left, right *frame) {
	f := fc.f
	// Preserve the same visitation order when multiple names need joins.
	for _, key := range slices.Sorted(maps.Keys(f.vars)) {
		old := f.vars[key]
		a, b := left.vars[key], right.vars[key]
		if a == old && b == old {
			continue
		}
		if a == b {
			f.vars[key] = a
			continue
		}
		f.vars[key] = f.add(&Value{Span: old.Span, Kind: "join", Raw: key, Unknown: true, Deps: []*Value{a, b}})
	}
	for receiver, original := range f.mocks {
		if left.mocks[receiver] != original || right.mocks[receiver] != original {
			delete(f.mocks, receiver)
		}
	}
}

// throwState identifies what a handler could observe about the route that
// enters it. Two throws from one route with equal states reach the same
// handlers with the same checks, guards and exits, so one path covers both.
type throwState struct {
	scope                                            int
	checks, guards, visits, regions, exits, nonempty int
	defers                                           int
	unknown, construct, failed                       bool
}

func (r *route) throwState(scope int) throwState {
	return throwState{
		scope: scope, checks: len(r.Checks), guards: len(r.guards), visits: len(r.Visits), regions: len(r.Regions),
		exits: len(r.Exits), nonempty: len(r.loopNonempty), defers: len(r.defers),
		unknown: r.Unknown, construct: r.Construct, failed: r.failed,
	}
}

// forkThrow splits off the route on which the site at span throws. A later
// site with an unchanged throwState adds no observable path.
func (w *walker) forkThrow(r *route, at Span) []route {
	r.throwSites++
	if w.throwScope == 0 {
		return nil
	}
	state := r.throwState(w.throwScope)
	if r.forkedAt == state {
		return nil
	}
	thrown, ok := w.fork(*r)
	if !ok {
		return nil
	}
	r.forkedAt = state
	thrown.exit, thrown.thrownAt = "call_throw", at
	return []route{thrown}
}

// mergeOpaque folds together routes that already passed a construct unknown and
// that agree on every recorded check, exit, visit, region kind and exception.
// Such a route records no further check and can never prove success, so the
// survivor carries the same uncertainty. Guards on which the routes disagree
// return to unassumed, which keeps every later branch open.
func (w *walker) mergeOpaque(states []route) []route {
	out := states[:0:0]
	for _, r := range states {
		at := slices.IndexFunc(out, func(kept route) bool { return sameOpaque(&kept, &r) })
		if at < 0 {
			out = append(out, r)
			continue
		}
		kept := &out[at]
		for g, taken := range kept.guards {
			if other, ok := r.guards[g]; !ok || other != taken {
				delete(kept.guards, g)
				kept.mergedGuards = true
			}
		}
		kept.mergedGuards = kept.mergedGuards || r.mergedGuards || len(r.guards) != len(kept.guards)
		kept.loopNonempty = nil
		kept.throwSites = max(kept.throwSites, r.throwSites)
		w.slots++
	}
	return out
}

func sameOpaque(a, b *route) bool {
	return a.Construct && b.Construct && a.exit == b.exit && a.failed == b.failed &&
		a.thrown == b.thrown && a.thrownKind == b.thrownKind && a.thrownBuiltin == b.thrownBuiltin && a.thrownCheck == b.thrownCheck &&
		len(a.defers) == 0 && len(b.defers) == 0 &&
		a.activeThrown == b.activeThrown && a.activeThrowKind == b.activeThrowKind && a.activeThrowCheck == b.activeThrowCheck &&
		slices.Equal(a.Checks, b.Checks) &&
		slices.EqualFunc(a.Exits, b.Exits, func(x, y *Exit) bool { return *x == *y }) &&
		slices.EqualFunc(a.Visits, b.Visits, func(x, y *Visit) bool { return *x == *y }) &&
		slices.Equal(regionKinds(a.Regions), regionKinds(b.Regions))
}

// sameOpaqueFailure reports whether two finished paths are both uncertain and
// both end at the same uncaught failure after the same checks. Neither can be
// successful, so the loop iterations that separate them support no claim.
func sameOpaqueFailure(a, b *Path) bool {
	fails := func(ex *Exit) bool { return (ex.Kind == "throw" || ex.Kind == "fail") && !ex.Caught }
	return a.Construct && b.Construct && slices.ContainsFunc(a.Exits, fails) && slices.Equal(a.Checks, b.Checks) &&
		slices.EqualFunc(a.Exits, b.Exits, func(x, y *Exit) bool { return *x == *y }) &&
		slices.Equal(regionKinds(a.Regions), regionKinds(b.Regions))
}

func regionKinds(regions []*Region) []string {
	var kinds []string
	for _, r := range regions {
		if !slices.Contains(kinds, r.Kind) {
			kinds = append(kinds, r.Kind)
		}
	}
	slices.Sort(kinds)
	return kinds
}

// discardThrow marks the exception in flight before a cleanup block, which is
// the last of the first n exits, as swallowed.
func discardThrow(r *route, n int) {
	head := *r
	head.Exits = slices.Clone(r.Exits[:n])
	markCaughtThrow(&head, Span{})
	r.Exits = append(head.Exits, r.Exits[n:]...)
}

func isTruncatingZip(guard *Value) (*Value, bool) {
	if guard == nil || guard.IterKind != IteratorShortest || len(guard.IterSources) < 2 {
		return nil, false
	}
	var dyns []*Value
	var lit *Value
	for _, arg := range guard.IterSources {
		if arg.ShapeKind == SequenceLiteral || arg.Kind == "collection" {
			if len(arg.Args) >= 2 {
				lit = arg
			}
			continue
		}
		dyns = append(dyns, arg)
	}
	if len(dyns) != 1 || lit == nil {
		return nil, false
	}
	return dyns[0], true
}

// MarkTruncatingLoops marks the loops that go through a value of the code under
// test side by side with written items, where no check looks at how many
// elements the value has. It needs the paths of the test.
func (t *Test) MarkTruncatingLoops() {
	for _, l := range t.Loops {
		dyn, ok := isTruncatingZip(l.Guard)
		if !ok {
			continue
		}
		constrained := false
		for _, c := range t.Checks {
			if t.IsIdle(c) || c.Kind == "inert" {
				continue
			}
			if onPath, known := t.OnModeledPath(c); known && !onPath {
				continue
			}
			if c.Kind == "length" && len(c.Operands) > 0 && SameView(c.Operands[0], dyn) {
				constrained = true
				break
			}
			if c.Kind == "equal" && c.Variant != "negated" && len(c.Operands) >= 2 &&
				!slices.Contains(l.Checks, c) && !SameView(c.Operands[0], c.Operands[1]) &&
				(SameView(c.Operands[0], dyn) || SameView(c.Operands[1], dyn)) {
				constrained = true
				break
			}
			for _, op := range c.Operands {
				if sz := SizeOf(op); sz != nil && SameView(sz, dyn) {
					constrained = true
					break
				}
			}
			if constrained {
				break
			}
		}
		if !constrained {
			l.Truncating = true
		}
	}
}
