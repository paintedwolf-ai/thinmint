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
	at                   Span
	op                   string
	guard                *Value
	check                *Check
	operation            *Operation
	loop                 *Loop
	body, other, cleanup []instruction
	catches, unknown     bool
}
type route struct {
	failed bool
	Path
	exit   string
	thrown *Value
	guards map[*Value]bool
	defers [][]instruction
}

func (r route) fork() route {
	r.Steps = slices.Clone(r.Steps)
	r.Assumptions = slices.Clone(r.Assumptions)
	r.Checks = slices.Clone(r.Checks)
	r.Operations = slices.Clone(r.Operations)
	r.Visits = slices.Clone(r.Visits)
	r.guards = maps.Clone(r.guards)
	r.defers = slices.Clone(r.defers)
	return r
}

type walker struct {
	work    int
	slots   int
	limited bool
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
func guardValue(v *Value) (bool, bool) {
	if v == nil || v.Unknown {
		return false, false
	}
	if v.Kind == "bool" {
		return strings.EqualFold(v.Raw, "true"), true
	}
	if v.Kind == "number" {
		return v.Raw != "0", true
	}
	if v.Kind == "text" {
		s, ok := v.StringValue()
		return s != "", ok
	}
	return false, false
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
				if w.assumed[i.operation] {
					r.Assumptions = append(r.Assumptions, i.operation)
				}
				next = append(next, r)
				continue
			}
			r.Steps = append(r.Steps, i.at)
			switch i.op {
			case "nonfatal":
				r.failed = true
			case "check":
				r.Checks = append(r.Checks, i.check)
				if i.check.Kind == "constant" && len(i.check.Operands) > 0 {
					if v, ok := guardValue(i.check.Operands[0]); ok && v == (i.check.Variant == "negated") {
						r.exit = "throw"
					}
				} else if catch {
					if failed, ok := w.fork(r); ok {
						failed.exit = "throw"
						next = append(next, failed)
					}
				}
			case "return", "fail", "skip", "throw", "break", "continue":
				r.exit = i.op
				if i.op == "return" {
					r.EarlyReturn = true
				}
				if i.op == "throw" {
					r.thrown = i.guard
				}
			case "defer":
				r.defers = append(r.defers, i.body)
			case "helper":
				for _, branch := range w.execute(i.body, []route{r}, catch) {
					if branch.exit == "return" {
						branch.exit = ""
						branch.EarlyReturn = false
					}
					next = append(next, branch)
				}
				continue
			case "if":
				actual, known := guardValue(i.guard)
				if !known {
					actual, known = r.guards[i.guard]
				}
				r.Conditional = true
				if !known {
					if alt, ok := w.fork(r); ok {
						alt.guards[i.guard] = false
						next = append(next, w.execute(i.other, []route{alt}, catch)...)
					}
					r.guards[i.guard] = true
				}
				sub := i.body
				if known && !actual {
					sub = i.other
				}
				next = append(next, w.execute(sub, []route{r}, catch)...)
				continue
			case "loop":
				bound := iterations(i.guard)
				r.Unknown = r.Unknown || bound == opaque
				if bound != once && bound != multiple {
					if empty, ok := w.fork(r); ok {
						empty.Visits = append(empty.Visits, &Visit{Loop: i.loop})
						next = append(next, empty)
					}
				}
				if bound != empty {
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
				for _, branch := range w.execute(i.body, []route{r}, i.catches || catch) {
					branches := []route{branch}
					if i.catches && branch.exit == "throw" {
						sentinelMsg, isSentinel := sentinelErrorMessage(branch.thrown)
						branch.CaughtFailure = true
						branch.HandlerPath = true
						branch.exit = ""
						branch.thrown = nil
						before := len(branch.Checks)
						branches = w.execute(i.other, []route{branch}, catch)
						if isSentinel && i.guard != nil {
							for k := range branches {
								if sentinelRefuted(branches[k].Checks[before:], i.guard, sentinelMsg) {
									branches[k].failed = true
								}
							}
						}
					} else if len(i.other) > 0 && branch.exit == "" && !hasCheckStep(i.body) && hasCheckStep(i.other) && hasCallStep(i.body) {
						if caught, ok := w.fork(branch); ok {
							caught.HandlerPath = true
							before := len(caught.Checks)
							for _, cb := range w.execute(i.other, []route{caught}, catch) {
								if len(cb.Checks) > before {
									branches = append(branches, cb)
								}
							}
						}
					}
					for _, b := range branches {
						next = append(next, w.finish(i.cleanup, b, catch)...)
					}
				}
				continue
			}
			next = append(next, r)
		}
		states = next
	}
	return states
}
func (w *walker) finish(cleanup []instruction, r route, catch bool) []route {
	prev := r.exit
	r.exit = ""
	states := w.execute(cleanup, []route{r}, catch)
	for i := range states {
		if states[i].exit == "" || prev == "fail" || prev == "skip" {
			states[i].exit = prev
		}
	}
	return states
}

// routes builds paths for every declaration without a declaration unknown.
func (t *Test) routes(block []instruction) {
	if t.Skipped || t.Widest() == DeclarationExtent {
		return
	}
	w := walker{slots: 255, assumed: map[*Operation]bool{}}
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
				next = append(next, w.finish(r.defers[i], p, false)...)
			}
			paths = next
		}
		for _, p := range paths {
			if len(p.guards) == 1 && len(p.Visits) == 0 && !p.CaughtFailure {
				for g, taken := range p.guards {
					p.Guard, p.TookThen = g, taken
				}
			}
			p.Successful = !p.failed && !t.Skipped && !p.Unknown && (p.exit == "" || p.exit == "return")
			t.Paths = append(t.Paths, &p.Path)
		}
	}
	if w.limited {
		t.declarationUnknown("path budget", t.Span)
	}
}

// sentinelErrorMessage extracts the literal message of a directly constructed
// sentinel error such as `new Error()` or `AssertionError("boom")`.
func sentinelErrorMessage(v *Value) (string, bool) {
	if v == nil || v.Unknown {
		return "", false
	}
	if v.Kind != "new" && v.Kind != "call" {
		return "", false
	}
	switch v.Name {
	case "Error", "TypeError", "RangeError", "AssertionError", "Exception", "RuntimeError", "ValueError":
	default:
		return "", false
	}
	if len(v.Args) == 0 {
		return "", true
	}
	if len(v.Args) == 1 {
		return v.Args[0].StringValue()
	}
	return "", false
}

// sentinelRefuted reports whether any check in a catch block cannot pass for
// a caught sentinel error with the given literal message.
func sentinelRefuted(checks []*Check, caught *Value, msg string) bool {
	isCaughtMsg := func(v *Value) bool {
		if v == nil {
			return false
		}
		if v.Kind == "member" && v.Name == "message" && len(v.Args) > 0 && v.Args[0] == caught {
			return true
		}
		if v.Kind == "call" && v.Name == "str" && len(v.Args) == 1 && v.Args[0] == caught {
			return true
		}
		return false
	}
	isJSONParseOfCaughtMsg := func(v *Value) bool {
		return v != nil && v.Kind == "call" && v.Name == "JSON.parse" && len(v.Args) == 1 && isCaughtMsg(v.Args[0])
	}
	isCustomPropOfCaught := func(v *Value) bool {
		if v == nil || v.Kind != "member" || len(v.Args) == 0 || v.Args[0] != caught {
			return false
		}
		switch v.Name {
		case "message", "name", "stack", "cause", "toString":
			return false
		}
		return v.Name != ""
	}
	// Match `e.message.includes("x")`, `startsWith`, `endsWith` when checked true.
	refutesStringCall := func(v *Value) bool {
		if v == nil || v.Kind != "call" {
			return false
		}
		var recv, arg *Value
		var method string
		if strings.HasPrefix(v.Name, ".") && len(v.Args) == 2 {
			method, recv, arg = v.Name[1:], v.Args[0], v.Args[1]
		} else if i := strings.LastIndex(v.Name, "."); i >= 0 && len(v.Args) == 1 && len(v.Deps) >= 2 {
			method, recv, arg = v.Name[i+1:], v.Deps[len(v.Deps)-1], v.Args[0]
		} else {
			return false
		}
		if !isCaughtMsg(recv) {
			return false
		}
		want, ok := arg.StringValue()
		if !ok {
			return false
		}
		switch method {
		case "includes", "contains":
			return !strings.Contains(msg, want)
		case "startsWith", "startswith":
			return !strings.HasPrefix(msg, want)
		case "endsWith", "endswith":
			return !strings.HasSuffix(msg, want)
		}
		return false
	}
	for _, c := range checks {
		if len(c.Operands) == 0 {
			continue
		}
		subj := c.Operands[0]
		if msg == "" && isJSONParseOfCaughtMsg(subj) {
			return true
		}
		if isCustomPropOfCaught(subj) {
			switch c.Kind {
			case "truthy", "present", "contains", "pattern":
				return true
			case "equal":
				if len(c.Operands) >= 2 && c.Operands[1].Kind != "null" {
					return true
				}
			}
		}
		if refutesStringCall(subj) {
			if c.Kind == "truthy" || (c.Kind == "equal" && len(c.Operands) >= 2 && c.Operands[1].Kind == "bool" && strings.EqualFold(c.Operands[1].Raw, "true")) {
				return true
			}
		}
		if !isCaughtMsg(subj) {
			continue
		}
		switch c.Kind {
		case "truthy":
			if msg == "" {
				return true
			}
		case "contains":
			if len(c.Operands) >= 2 {
				if want, ok := c.Operands[1].StringValue(); ok && !strings.Contains(msg, want) {
					return true
				}
			}
		case "prefix":
			if len(c.Operands) >= 2 {
				if want, ok := c.Operands[1].StringValue(); ok && !strings.HasPrefix(msg, want) {
					return true
				}
			}
		case "suffix":
			if len(c.Operands) >= 2 {
				if want, ok := c.Operands[1].StringValue(); ok && !strings.HasSuffix(msg, want) {
					return true
				}
			}
		case "equal":
			if len(c.Operands) >= 2 {
				if want, ok := c.Operands[1].StringValue(); ok && msg != want {
					return true
				}
			}
		}
	}
	return false
}

// checkRecorder records assertion checks and idle checks onto a test frame.
type checkRecorder struct {
	f *frame
}

func (cr checkRecorder) check(e event) {
	f := cr.f
	if e.name == "chain" {
		f.chainedChecks(e)
		return
	}
	var ops []*Value
	for _, arg := range e.args {
		ops = append(ops, f.resolve(arg))
	}
	cr.recordCheck(e, ops)
}

func (cr checkRecorder) recordCheck(e event, ops []*Value) {
	f := cr.f
	if ad := adapterFor(f.u.lang); ad.validateCheck != nil {
		if reason, invalid := ad.validateCheck(f, e); invalid {
			f.test.declarationUnknown(reason, e.at)
			return
		}
	}
	c := &Check{Span: e.at, Controls: slices.Clone(f.controls), Kind: e.name, Expr: e.expr, Bare: e.bare, Variant: e.variant, Inert: e.name == "inert", Idle: e.idle, BroadFailure: e.broadFailure, AmbiguousFailure: e.ambiguousFailure, Unsettled: e.unsettled, Operands: ops}
	if e.competingFailure.Path != "" {
		sp := e.competingFailure
		c.CompetingFailure = &sp
		c.CompetingFailureLabel = e.competingFailureLabel
	}
	if len(e.names) == 1 && e.names[0] != "" {
		c.Caught = f.vars[e.names[0]]
	}
	if len(ops) >= 2 && ops[0] != nil && ops[1] != nil {
		if isValueCheckKind(c.Kind) && ops[1].Wildcard {
			c.Kind = "present"
			c.Variant = "wildcard"
		} else if c.Kind == "equal" && ops[0].Wildcard && !ops[1].Wildcard {
			c.Kind = "present"
			c.Variant = "wildcard"
			c.Operands = []*Value{ops[1], ops[0]}
		} else if c.Kind == "subset" && c.Variant == "object" && ops[1].Kind == "collection" && len(ops[1].Args) == 0 {
			c.Kind = "present"
			c.Variant = "empty_pattern"
		}
	}
	if e.hasMsg {
		c.Message = f.resolve(e.msg)
	}
	if f.caller != nil {
		c.CallSite = f.caller.Span
	}
	if e.fatal {
		c.Fatal = true
	}
	for _, arg := range e.args {
		c.Original = append(c.Original, arg.raw)
	}
	if e.name == "condition" {
		f.test.callUnknown("unmodeled assertion", e.at, nil, ops)
	}
	c.State = f.state
	f.test.Checks = append(f.test.Checks, c)
	if !e.idle {
		f.steps = append(f.steps, instruction{at: e.at, op: "check", check: c})
	}
}

func (cr checkRecorder) recordIdleChecks(events []event) {
	for _, e := range events {
		if e.op == "check" && e.name != "inert" {
			e.idle = true
			cr.check(e)
		}
		if len(e.body) > 0 {
			cr.recordIdleChecks(e.body)
		}
		if len(e.other) > 0 {
			cr.recordIdleChecks(e.other)
		}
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

// callConfinement classifies call shapes and confines receiver-scoped state
// mutations on locally constructed production receivers.
type callConfinement struct {
	f *frame
}

func (cc callConfinement) callShape(v *Value, x term, discarded bool) *CallShape {
	f := cc.f
	shape := &CallShape{
		Result: "used",
	}
	if discarded {
		shape.Result = "discarded"
	}
	if v == nil {
		shape.Receiver = "none"
		return shape
	}
	if v.Origin != nil {
		shape.TargetResolved = v.Origin.Target != ""
		shape.CalleeTracked = v.Origin.Production || v.Origin.Summary != nil
	}
	recvName := x.receiver
	if recvName == "" {
		if i := strings.Index(v.Name, "->"); i > 0 {
			recvName = v.Name[:i]
		} else if i := strings.IndexByte(v.Name, '.'); i > 0 {
			recvName = v.Name[:i]
		} else if i := strings.Index(v.Name, "::"); i > 0 {
			recvName = v.Name[:i]
		}
	}
	if recvName == "" {
		shape.Receiver = "none"
		return shape
	}
	if rv := f.vars[recvName]; rv != nil {
		switch {
		case slices.Contains(f.test.Parameters, rv):
			shape.Receiver = "parameter"
		case rv.Kind == "collection" || rv.Kind == "object" || rv.Kind == "literal" ||
			(rv.Kind == "op" && rv.Name == "&") ||
			strings.HasPrefix(rv.Name, "new ") ||
			strings.HasSuffix(rv.Name, ".new") ||
			strings.HasSuffix(rv.Name, "::new") ||
			(rv.Origin != nil && (!rv.Origin.Unknown || rv.Origin.Production)):
			shape.Receiver = "local"
			if !shape.CalleeTracked && cc.receiverTypeTracked(rv) {
				shape.CalleeTracked = true
			}
		case rv.Kind == "call" && cc.receiverTypeTracked(rv):
			shape.Receiver = "local"
			shape.CalleeTracked = true
		default:
			shape.Receiver = "fixture"
		}
		return shape
	}
	if recvName == "self" || recvName == "this" {
		shape.Receiver = "fixture"
		return shape
	}
	if slices.Contains(f.u.params, recvName) {
		shape.Receiver = "parameter"
		return shape
	}
	shape.Receiver = "module"
	if !shape.CalleeTracked && f.p.resolve(f.u, recvName) != nil {
		shape.CalleeTracked = true
	}
	return shape
}

// confineReceiverStateChange records a resolved discarded production call on a
// locally constructed receiver as a receiver-scoped write effect instead of a
// declaration-wide unknown (RC05, D7/D8).
func (cc callConfinement) confineReceiverStateChange(e event, v *Value) bool {
	f := cc.f
	if f.caller != nil || v == nil {
		return false
	}
	targetVal := v
	if (targetVal.Name == ".unwrap" || targetVal.Name == ".expect") && len(targetVal.Args) >= 1 && targetVal.Args[0] != nil {
		targetVal = targetVal.Args[0]
	}
	if targetVal.Origin == nil || targetVal.Origin.Target == "" || !targetVal.Origin.Production {
		return false
	}
	alias, _, ok := splitMemberCall(targetVal.Name)
	if !ok || alias == "" || f.invalid[alias] || f.reassigned[alias] {
		return false
	}
	rv := f.vars[alias]
	if rv == nil || rv.Unknown || rv.Killed || f.mocks[rv] != nil || slices.Contains(f.test.Parameters, rv) {
		return false
	}
	ctor := constructedTypeName(f.u.lang, rv)
	if ctor == "" {
		return false
	}
	// Record the write effect on the receiver and on any locally constructed
	// mutable argument passed to the call.
	targetVal.Origin.Effects = append(targetVal.Origin.Effects, &Effect{Span: e.at, Kind: "write", Subject: rv})
	for _, arg := range targetVal.Origin.Arguments {
		if arg != nil && !literal(arg) && arg != rv && constructedTypeName(f.u.lang, arg) != "" {
			targetVal.Origin.Effects = append(targetVal.Origin.Effects, &Effect{Span: e.at, Kind: "write", Subject: arg})
		}
	}
	// Advance the receiver binding while preserving its constructed type so
	// subsequent method calls still resolve and depend on this production write.
	next := f.add(&Value{
		Span:        e.at,
		Kind:        rv.Kind,
		Name:        rv.Name,
		Raw:         rv.Raw,
		Constructed: ctor,
		Origin:      targetVal.Origin,
		Deps:        []*Value{rv, targetVal},
	})
	f.vars[alias] = next
	clear(f.mocks)
	f.state++
	return true
}

func (cc callConfinement) receiverTypeTracked(rv *Value) bool {
	f := cc.f
	if rv == nil {
		return false
	}
	if rv.Origin != nil && (rv.Origin.Production || rv.Origin.Summary != nil) {
		return true
	}
	name := strings.TrimPrefix(rv.Name, "new ")
	name = strings.TrimSuffix(name, ".new")
	name = strings.TrimSuffix(name, "::new")
	name = strings.TrimPrefix(name, "&")
	name = strings.TrimSuffix(name, "{}")
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	if f.p.resolve(f.u, name) != nil {
		return true
	}
	for _, u := range f.p.defs {
		if u != nil && (strings.HasPrefix(u.name, name+".") || strings.HasPrefix(u.name, name+"::") || strings.HasPrefix(u.name, "(*"+name+").") || strings.HasPrefix(u.name, "("+name+").")) {
			return true
		}
	}
	return false
}
