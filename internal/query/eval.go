package query

import (
	"fmt"
	"slices"
	"strconv"
	"sync"
)

type frame [8]any

// Compact comparable keys avoid allocating interface tuples on every
// predicate invocation. Signatures fix one type per position.
type key struct {
	pred   *expression
	args   [8]*Node
	counts [8]int32
}

func callKey(body *expression, args []any) (key, bool) {
	k := key{pred: body}
	for i, arg := range args {
		switch x := arg.(type) {
		case *Node:
			k.args[i] = x
		case int:
			if x < 0 || x > 2147483647 {
				return k, false
			}
			k.counts[i] = int32(x)
		default:
			return k, false
		}
	}
	return k, true
}

var memoPool = sync.Pool{New: func() any { return make(map[key]memo) }}

type memo struct {
	truth Truth
	cost  int
	open  *expression // what the first unknown answer inside asked for
}

type completeKey struct {
	scope string
	owner *Node
}

type evaluation struct {
	plan      *Plan
	roots     map[string]any
	fact      func(string, []any) Truth
	cache     map[key]memo
	complete  map[completeKey]Truth
	proof     []Step
	budget    int
	remaining *Visits
	tracing   bool
	truncated bool
	trace     *traceNode
	scratch   *frame
	open      []*expression // what left the answer unknown so far, see unknown
}

// maxOpen bounds how much of one unknown answer is named.
const maxOpen = 8

// unknown is the only way to an unknown answer: it keeps what was asked. test
// drops it again when the answer around it is known without it.
func (e *evaluation) unknown(x *expression) Truth {
	if len(e.open) < maxOpen && !slices.Contains(e.open, x) {
		e.open = append(e.open, x)
	}
	return Unknown
}

func (e *evaluation) release() {
	if e.cache != nil {
		clear(e.cache) // drop all references to this graph before returning storage
		memoPool.Put(e.cache)
		e.cache = nil
	}
	e.complete = nil
}

type traceNode struct {
	op       string
	span     Span
	args     []string
	truth    Truth
	children []*traceNode
}

const maxVisits = 10000
const maxSteps = 256

// UsesScope reports whether evaluating this scope can run any rules.
func (p *Plan) UsesScope(scope string) bool {
	return slices.ContainsFunc(p.Rules, func(r Rule) bool { return r.Scope == scope })
}

// Eval runs an immutable plan on a single root. The host must supply stable,
// snapshot-local nodes and side-effect-free relations for the duration of Eval.
// The fact callback consumes a borrowed argument slice valid for one call only.
// Graph IDs must be unique per type and each identity has one canonical pointer.
func (p *Plan) Eval(scope string, roots map[string]any, fact func(string, []any) Truth) Result {
	result, _ := p.EvalWithin(scope, roots, fact, nil)
	return result
}

// Visits is a caller's remaining allowance across roots, rules and proof
// replay. It is independent of local budgets that restart within a rule.
type Visits int

// EvalWithin uses the same rule limits as Eval. If the shared allowance runs
// out, it returns no partial matches. A nil allowance imposes no extra limit.
func (p *Plan) EvalWithin(scope string, roots map[string]any, fact func(string, []any) Truth, remaining *Visits) (Result, bool) {
	e := evaluation{plan: p, roots: roots, fact: fact, remaining: remaining}
	defer e.release()
	var res Result
	for i := range p.Rules {
		r := &p.Rules[i]
		if r.Scope != scope {
			continue
		}
		p.evalRule(&e, r, &res)
		if remaining != nil && *remaining < 0 {
			return Result{}, false
		}
	}
	return res, true
}

func (e *evaluation) charge(cost int) bool {
	if e.remaining != nil {
		if *e.remaining < Visits(cost) {
			*e.remaining = -1
			e.budget = -1
			return false
		}
		*e.remaining -= Visits(cost)
	}
	e.budget -= cost
	return e.budget >= 0
}

// EvalRule runs a single rule from an immutable plan on a single root using
// the exact production evaluation path, 32-match cap, visit budget, and bounded
// diagnostics shared with Eval.
func (p *Plan) EvalRule(id, scope string, roots map[string]any, fact func(string, []any) Truth) (Result, error) {
	var target *Rule
	for i := range p.Rules {
		if p.Rules[i].ID == id {
			target = &p.Rules[i]
			break
		}
	}
	if target == nil {
		return Result{}, fmt.Errorf("unknown rule %q", id)
	}
	if target.Scope != scope {
		return Result{}, fmt.Errorf("rule %q has scope %q, not %q", id, target.Scope, scope)
	}
	e := evaluation{plan: p, roots: roots, fact: fact}
	defer e.release()
	var res Result
	p.evalRule(&e, target, &res)
	return res, nil
}

// withheld reports whether the guard for about: checks already leaves every
// candidate unknown. Running out of budget then hides no finding.
func (e *evaluation) withheld(sel *expression, f *frame) bool {
	e.budget = maxVisits
	guard := sel.args[1].args[1]
	return e.completeness(guard, f) != True && e.budget >= 0
}

func (p *Plan) evalRule(e *evaluation, r *Rule, res *Result) {
	sel := p.rules[r.ID]
	e.budget = maxVisits
	var f frame
	values, missing := e.ref(sel.args[0], &f)
	set, ok := values.([]*Node)
	if missing || !ok {
		res.undecided(r, refName(sel.args[0]))
	}
	hits := 0
	var seen map[*Node]bool
	for _, v := range set {
		if !e.visit() {
			break
		}
		if v == nil {
			res.undecided(r, refName(sel.args[0]))
			continue
		}
		e.proof, e.open = e.proof[:0], e.open[:0]
		f[sel.slot] = v
		t := e.test(sel.args[1], &f)
		if e.budget < 0 {
			break
		}
		if t == Unknown {
			res.undecided(r, names(e.open)...)
			continue
		}
		if t != True || seen[v] {
			continue
		}
		if seen == nil {
			seen = map[*Node]bool{}
		}
		seen[v] = true
		hits++
		if hits <= 32 {
			// Only replay reportable matches to materialize evidence. Keep the
			// original tuple budget independent of proof construction.
			trace := evaluation{plan: p, roots: e.roots, fact: e.fact, budget: maxVisits, tracing: true, scratch: e.scratch, remaining: e.remaining}
			if trace.test(sel.args[1], &f) != True || trace.budget < 0 {
				res.undecided(r, "proof replay")
				limit := ProofReplay
				if trace.budget < 0 {
					limit = ProofBudget
				}
				res.Cuts = append(res.Cuts, Cut{Rule: r, Limit: limit})
				continue
			}
			if trace.truncated {
				res.Cuts = append(res.Cuts, Cut{Rule: r, Limit: ProofDisplay})
			}
			res.Matches = append(res.Matches, Match{*r, v, trace.proof})
		}
	}
	if hits > 32 {
		res.Cuts = append(res.Cuts, Cut{Rule: r, Limit: WitnessLimit, Omitted: hits - 32})
	}
	if e.budget < 0 {
		res.undecided(r, "tuple budget")
		if r.About == "checks" && e.withheld(sel, &f) {
			return
		}
		res.Cuts = append(res.Cuts, Cut{Rule: r, Limit: TupleBudget})
	}
}

// NoReason stands for a missing name. An answer that has it is a fault of the
// evaluation.
const NoReason = "no reason recorded"

// undecided counts a candidate without an answer and names what left it open.
func (res *Result) undecided(r *Rule, open ...string) {
	res.Unknown++
	if len(open) == 0 {
		open = []string{NoReason}
	}
	for _, name := range open {
		if gap := (Gap{r.ID, name}); !slices.Contains(res.Open, gap) {
			res.Open = append(res.Open, gap)
		}
	}
}

func names(open []*expression) []string {
	out := make([]string, len(open))
	for i, x := range open {
		switch x.op {
		case "ref":
			out[i] = refName(x)
		case "complete":
			out[i] = "complete " + x.name
		default:
			out[i] = x.name
		}
	}
	return out
}

// TraceBinding records the bounded evaluation trace for one candidate subject
// tried by a rule selector, whether it matched, failed, or stayed unknown.
type TraceBinding struct {
	Subject         *Node
	Truth           Truth
	Decisive        *Step
	Steps           []Step
	ProofTruncated  bool // proof display step limit (maxSteps) reached
	BudgetExhausted bool // evaluation visit budget (maxVisits) exhausted
}

// TraceResult summarizes replaying one rule selector against a scope's roots.
type TraceResult struct {
	Bindings          []TraceBinding
	Incomplete        bool // selector reference was missing or incomplete
	BindingsTruncated bool // candidate binding display cap reached
	BudgetExhausted   bool // shared rule visit budget (maxVisits) exhausted
}

const maxTraceBindings = 64

// TraceRule replays one rule's selector against roots using the same shared
// maxVisits rule budget and memoization as Eval, and materializes a bounded
// structural trace and decisive cause for each candidate binding tried.
func (p *Plan) TraceRule(ruleID, scope string, roots map[string]any, fact func(string, []any) Truth) (TraceResult, error) {
	sel, ok := p.rules[ruleID]
	if !ok {
		return TraceResult{}, fmt.Errorf("unknown rule %q", ruleID)
	}
	var ruleScope string
	for _, r := range p.Rules {
		if r.ID == ruleID {
			ruleScope = r.Scope
			break
		}
	}
	if ruleScope != scope {
		return TraceResult{}, fmt.Errorf("rule %s has scope %s, expected %s", ruleID, ruleScope, scope)
	}
	e := evaluation{plan: p, roots: roots, fact: fact, budget: maxVisits}
	defer e.release()
	var res TraceResult
	var f frame
	values, missing := e.ref(sel.args[0], &f)
	set, ok := values.([]*Node)
	if missing || !ok {
		res.Incomplete = true
	}
	if !ok {
		return res, nil
	}
	for _, v := range set {
		if !e.visit() {
			res.BudgetExhausted = true
			break
		}
		if v == nil {
			res.Incomplete = true
			continue
		}
		f[sel.slot] = v
		truth := e.test(sel.args[1], &f)
		if e.budget < 0 {
			res.BudgetExhausted = true
			if len(res.Bindings) < maxTraceBindings {
				res.Bindings = append(res.Bindings, TraceBinding{
					Subject:         v,
					Truth:           Unknown,
					Decisive:        &Step{Op: "budget", Span: sel.span, Truth: Unknown},
					BudgetExhausted: true,
				})
			} else {
				res.BindingsTruncated = true
			}
			break
		}
		if len(res.Bindings) >= maxTraceBindings {
			res.BindingsTruncated = true
			continue
		}
		root := &traceNode{}
		tr := evaluation{plan: p, roots: roots, fact: fact, budget: maxVisits, tracing: true, trace: root, scratch: e.scratch}
		trTruth := tr.test(sel.args[1], &f)
		b := TraceBinding{
			Subject:         v,
			Truth:           truth,
			Steps:           tr.proof,
			ProofTruncated:  tr.truncated,
			BudgetExhausted: tr.budget < 0,
		}
		if tr.budget < 0 {
			b.Truth = Unknown
			res.BudgetExhausted = true
			b.Decisive = &Step{Op: "budget", Span: sel.span, Truth: Unknown}
		} else if truth == True && trTruth != True {
			b.Truth = Unknown
			if len(root.children) > 0 {
				b.Decisive = decisiveCause(root.children[0])
			}
		} else if truth != True && len(root.children) > 0 {
			b.Decisive = decisiveCause(root.children[0])
		}
		res.Bindings = append(res.Bindings, b)
	}
	return res, nil
}

func refName(x *expression) string {
	if x == nil {
		return "?"
	}
	name := x.name
	if name == "" {
		name = "$"
	}
	if len(x.fields) == 0 {
		return name
	}
	out := name
	for _, field := range x.fields {
		out += "." + field
	}
	return out
}

func describeArgs(args []any) []string {
	if len(args) == 0 {
		return nil
	}
	ids := make([]string, len(args))
	for i, v := range args {
		ids[i] = describeArg(v)
	}
	return ids
}

func decisiveCause(n *traceNode) *Step {
	if n == nil || n.truth == True {
		return nil
	}
	switch n.op {
	case "all", "any":
		if n.op == "all" && n.truth == Unknown {
			for _, c := range n.children {
				if c.op == "complete" && c.truth == Unknown {
					if s := decisiveCause(c); s != nil {
						return s
					}
				}
			}
		}
		for _, c := range n.children {
			if c.truth == n.truth {
				if s := decisiveCause(c); s != nil {
					return s
				}
			}
		}
	case "not":
		if n.truth == Unknown && len(n.children) > 0 {
			if s := decisiveCause(n.children[0]); s != nil {
				return s
			}
		}
		return &Step{Op: "not", Span: n.span, Args: n.args, Truth: n.truth}
	case "exists", "none", "every", "count":
		if n.truth == Unknown {
			for _, c := range n.children {
				if c.truth == Unknown {
					if s := decisiveCause(c); s != nil {
						return s
					}
				}
			}
		}
		if n.op == "every" && n.truth == False {
			for _, c := range n.children {
				if c.truth == False {
					if s := decisiveCause(c); s != nil {
						return s
					}
				}
			}
		}
		return &Step{Op: n.op, Span: n.span, Args: n.args, Truth: n.truth}
	case "complete":
		if n.truth == Unknown && len(n.children) > 0 {
			if s := completenessCause(n.children[0]); s != nil {
				return s
			}
		}
		return &Step{Op: n.op, Span: n.span, Args: n.args, Truth: n.truth}
	default:
		for _, c := range n.children {
			if c.truth == n.truth {
				if s := decisiveCause(c); s != nil {
					return s
				}
			}
		}
	}
	return &Step{Op: n.op, Span: n.span, Args: n.args, Truth: n.truth}
}

// A true fact can refute completeness. Keep its own truth distinct from the
// unknown conclusion of the guard.
func completenessCause(n *traceNode) *Step {
	if n == nil {
		return nil
	}
	for _, c := range n.children {
		if c.truth == Unknown || (n.op == "none" && c.truth == True) || (n.op != "none" && c.truth == n.truth) {
			if s := completenessCause(c); s != nil {
				return s
			}
		}
	}
	if n.op != "none" && n.op != "any" && n.op != "exists" && n.op != "all" {
		return &Step{Op: n.op, Span: n.span, Args: n.args, Truth: n.truth}
	}
	return nil
}

func (e *evaluation) visit() bool { return e.charge(1) }
func (e *evaluation) ref(x *expression, f *frame) (any, bool) {
	var v any
	if x.slot < 0 {
		v = e.roots[x.name]
	} else {
		v = f[x.slot]
	}
	incomplete := false
	for _, field := range x.fields {
		n, ok := v.(*Node)
		if !ok || n == nil {
			return nil, true
		}
		incomplete = incomplete || n.Incomplete[field]
		v = n.Fields[field]
	}
	if n, ok := v.(*Node); ok && n == nil {
		return nil, true
	}
	return v, incomplete || v == nil
}

func describeArg(x any) string {
	switch v := x.(type) {
	case *Node:
		return v.ID
	case []*Node:
		return fmt.Sprintf("[%d]", len(v))
	case int:
		return strconv.Itoa(v)
	case string:
		return v
	}
	return "?"
}
func (e *evaluation) record(op string, at Span, args []any, t Truth) Truth {
	if !e.tracing {
		return t
	}
	if len(e.proof) >= maxSteps {
		e.truncated = true
		return t
	}
	ids := make([]string, len(args))
	for i, v := range args {
		ids[i] = describeArg(v)
	}
	e.proof = append(e.proof, Step{op, at, ids, t})
	return t
}
func negate(v Truth) Truth {
	switch v {
	case True:
		return False
	case False:
		return True
	}
	return Unknown
}
func (e *evaluation) test(x *expression, f *frame) Truth {
	before := len(e.open)
	t := e.decide(x, f)
	if t != Unknown {
		e.open = e.open[:before]
	}
	return t
}

func (e *evaluation) decide(x *expression, f *frame) Truth {
	if e.budget < 0 {
		if e.trace != nil {
			e.trace.children = append(e.trace.children, &traceNode{op: "budget", span: x.span, truth: Unknown})
		}
		return Unknown
	}
	if x.op == "exists" || x.op == "none" || x.op == "every" {
		t, _ := e.quantify(x, f)
		return t
	}
	var parent, cur *traceNode
	if e.trace != nil {
		parent = e.trace
		cur = &traceNode{op: x.op, span: x.span}
		parent.children = append(parent.children, cur)
		e.trace = cur
	}
	switch x.op {
	case "all", "any":
		decisive := False
		if x.op == "any" {
			decisive = True
		}
		t := negate(decisive)
		start := len(e.proof)
		for _, arg := range x.args {
			at := len(e.proof)
			v := e.test(arg, f)
			if v == decisive {
				// A decisive branch alone proves the result.
				e.proof = e.proof[:start+copy(e.proof[start:], e.proof[at:])]
				if cur != nil {
					if len(cur.children) > 0 {
						cur.children = cur.children[len(cur.children)-1:]
					}
					cur.truth = v
					e.trace = parent
				}
				return v
			}
			if v == Unknown {
				t = Unknown
			}
		}
		if cur != nil {
			cur.truth = t
			e.trace = parent
		}
		return t
	case "not":
		t := negate(e.test(x.args[0], f))
		if cur != nil {
			cur.truth = t
			e.trace = parent
		}
		return e.record("not", x.span, nil, t)
	case "complete":
		if cur != nil {
			cur.args = []string{x.name}
		}
		t := e.completeness(x, f)
		if cur != nil {
			if t == True {
				cur.children = nil
			}
			cur.truth = t
			e.trace = parent
		}
		return e.record("complete", x.span, []any{x.name}, t)
	case "fact", "call":
		if cur != nil {
			cur.op = x.name
		}
		var child frame
		args := child[:len(x.args)]
		incomplete := false
		for i, a := range x.args {
			if a.op == "substitute" {
				args[i] = a.name
				continue
			}
			v, partial := e.ref(a, f)
			if v == nil {
				if cur != nil {
					cur.children = append(cur.children, &traceNode{op: "ref", span: a.span, args: []string{refName(a)}, truth: Unknown})
					cur.truth = Unknown
					e.trace = parent
				}
				return e.unknown(a)
			}
			if partial {
				if _, ok := v.([]*Node); !ok {
					if cur != nil {
						cur.children = append(cur.children, &traceNode{op: "ref", span: a.span, args: []string{refName(a)}, truth: Unknown})
						cur.truth = Unknown
						e.trace = parent
					}
					return e.unknown(a)
				}
				incomplete = true
			}
			args[i] = v
		}
		if cur != nil {
			cur.args = describeArgs(args)
		}
		if x.op == "call" {
			body := e.plan.predicates[x.name]
			if e.tracing {
				t := e.test(body, &child)
				if cur != nil {
					cur.truth = t
					e.trace = parent
				}
				return e.record(x.name, x.span, args, t)
			}
			k, ok := callKey(body, args)
			if !ok {
				if cur != nil {
					cur.truth = Unknown
					e.trace = parent
				}
				return e.unknown(x)
			}
			if m, ok := e.cache[k]; ok {
				if !e.charge(m.cost) {
					if cur != nil {
						cur.children = append(cur.children, &traceNode{op: "budget", span: x.span, truth: Unknown})
						cur.truth = Unknown
						e.trace = parent
					}
					return Unknown
				}
				if cur != nil {
					cur.truth = m.truth
					e.trace = parent
				}
				if m.truth == Unknown && m.open != nil {
					return e.unknown(m.open)
				}
				return m.truth
			}
			b, before := e.budget, len(e.open)
			t := e.test(body, &child)
			if e.budget >= 0 && len(e.cache) < 512 {
				if e.cache == nil {
					e.cache = memoPool.Get().(map[key]memo)
				}
				m := memo{truth: t, cost: b - e.budget}
				if t == Unknown && len(e.open) > 0 {
					// What was open before may be all that there is room for.
					m.open = e.open[min(before, len(e.open)-1)]
				}
				e.cache[k] = m
			}
			if cur != nil {
				cur.truth = t
				e.trace = parent
			}
			return e.record(x.name, x.span, args, t)
		}
		if e.scratch == nil {
			e.scratch = new(frame)
		}
		copy(e.scratch[:], args)
		t := e.fact(x.name, e.scratch[:len(args):len(args)])
		if t != True && t != False {
			t = Unknown
		}
		if incomplete && (x.name != "contains" || t != True) {
			t = Unknown
		}
		if t == Unknown {
			e.unknown(x)
		}
		if cur != nil {
			cur.truth = t
			e.trace = parent
		}
		return e.record(x.name, x.span, args, t)
	case "compare":
		if cur != nil {
			cur.op = x.name
		}
		var n [2]int
		for i, a := range x.args {
			switch a.op {
			case "literal":
				n[i] = a.number
			case "count":
				t, count := e.quantify(a, f)
				if t == Unknown {
					if cur != nil {
						cur.truth = Unknown
						e.trace = parent
					}
					return Unknown
				}
				n[i] = count
			case "ref":
				v, missing := e.ref(a, f)
				num, ok := v.(int)
				if missing || !ok || num < 0 {
					if cur != nil {
						cur.children = append(cur.children, &traceNode{op: "ref", span: a.span, args: []string{refName(a)}, truth: Unknown})
						cur.truth = Unknown
						e.trace = parent
					}
					return e.unknown(a)
				}
				n[i] = num
			}
		}
		a, b := n[0], n[1]
		t := False
		if x.name == "eq" && a == b || x.name == "ne" && a != b || x.name == "lt" && a < b || x.name == "le" && a <= b || x.name == "gt" && a > b || x.name == "ge" && a >= b {
			t = True
		}
		if cur != nil {
			cur.args = []string{strconv.Itoa(a), strconv.Itoa(b)}
			cur.truth = t
			e.trace = parent
		}
		return e.record(x.name, x.span, []any{a, b}, t)
	}
	if cur != nil {
		cur.truth = Unknown
		e.trace = parent
	}
	return Unknown
}

// completeness evaluates a compiled guard. A failed obligation means evidence is
// missing, so it is unknown and stays unknown under negation. The walk over the
// owner's unknowns has a budget of its own and costs the rule one visit, so the
// answer cannot depend on which rule asked first. Exhausting that budget
// exhausts the rule, which reports it.
func (e *evaluation) completeness(x *expression, f *frame) Truth {
	v, missing := e.ref(x.args[0], f)
	target, ok := v.(*Node)
	if missing || !ok || !e.visit() {
		return e.unknown(x)
	}
	k := completeKey{x.name, target}
	if t, ok := e.complete[k]; ok {
		if t == Unknown {
			e.unknown(x)
		}
		return t
	}
	remaining, start, cut := e.budget, len(e.proof), e.truncated
	e.budget = maxVisits
	t := Unknown
	if e.test(x.args[1], &frame{target}) == True {
		t = True
		// Unknowns that do not matter are not evidence for the finding.
		e.proof, e.truncated = e.proof[:start], cut
	} else {
		e.unknown(x)
	}
	if e.budget < 0 {
		return Unknown
	}
	e.budget = remaining
	if !e.tracing {
		if e.complete == nil {
			e.complete = map[completeKey]Truth{}
		}
		e.complete[k] = t
	}
	return t
}

func (e *evaluation) quantify(x *expression, f *frame) (Truth, int) {
	var parent, cur *traceNode
	if e.trace != nil {
		parent = e.trace
		cur = &traceNode{op: x.op, span: x.span}
		parent.children = append(parent.children, cur)
		e.trace = cur
	}
	v, partial := e.ref(x.args[0], f)
	items, ok := v.([]*Node)
	if !ok {
		if cur != nil {
			cur.children = append(cur.children, &traceNode{op: "ref", span: x.args[0].span, args: []string{refName(x.args[0])}, truth: Unknown})
			cur.truth = Unknown
			e.trace = parent
		}
		return e.unknown(x.args[0]), 0
	}
	start := len(e.proof)
	var matches map[*Node]bool
	if x.op == "count" {
		matches = map[*Node]bool{}
	}
	cut := e.truncated
	hasUnknownChild := false
	if partial {
		e.unknown(x.args[0])
	}
	for _, item := range items {
		if !e.visit() {
			if cur != nil {
				cur.children = append(cur.children, &traceNode{op: "budget", span: x.span, truth: Unknown})
				cur.truth = Unknown
				e.trace = parent
			}
			return Unknown, 0
		}
		if item == nil {
			partial = true
			e.unknown(x.args[0])
			if cur != nil && !hasUnknownChild {
				cur.children = append(cur.children, &traceNode{op: "ref", span: x.args[0].span, args: []string{refName(x.args[0]) + "[nil]"}, truth: Unknown})
				hasUnknownChild = true
			}
			continue
		}
		f[x.slot] = item
		// A late existential match or universal refutation can supersede
		// thousands of irrelevant steps. Keep space for the decisive item.
		if e.tracing && len(e.proof)-start >= maxSteps/2 {
			e.proof = e.proof[:start+maxSteps/2]
			e.truncated = true
		}
		pos := len(e.proof)
		childStart := 0
		if cur != nil {
			childStart = len(cur.children)
		}
		t := e.test(x.args[1], f)
		if t == Unknown {
			partial = true
			if cur != nil {
				if hasUnknownChild {
					cur.children = cur.children[:childStart]
				} else {
					hasUnknownChild = true
				}
			}
			continue
		}
		if x.op == "count" {
			if cur != nil {
				cur.children = cur.children[:childStart]
			}
			if t == True && item.Incomplete[multiplicity] {
				partial = true
				e.unknown(x.args[0])
			} else if t == True {
				matches[item] = true
			}
			continue
		}
		if (x.op == "every" && t == False) || (x.op != "every" && t == True) {
			e.truncated = cut || len(e.proof) == maxSteps
			e.proof = e.proof[:start+copy(e.proof[start:], e.proof[pos:])]
			if x.op == "none" {
				t = False
			}
			if cur != nil {
				cur.children = cur.children[childStart:]
				cur.args = []string{item.ID}
				cur.truth = t
				e.trace = parent
			}
			return e.record(x.op, x.span, []any{item}, t), 0
		}
		if cur != nil {
			cur.children = cur.children[:childStart]
		}
	}
	if partial {
		if cur != nil {
			if !hasUnknownChild {
				cur.children = append(cur.children, &traceNode{op: "incomplete_ref", span: x.args[0].span, args: []string{refName(x.args[0])}, truth: Unknown})
			}
			cur.truth = Unknown
			e.trace = parent
		}
		return Unknown, 0
	}
	if x.op == "count" {
		if cur != nil {
			cur.truth = True
			e.trace = parent
		}
		return True, len(matches)
	}
	t := True
	if x.op == "exists" || x.op == "every" && len(items) == 0 {
		t = False
	}
	if cur != nil {
		cur.args = []string{describeArg(items)}
		cur.truth = t
		e.trace = parent
	}
	return e.record(x.op, x.span, []any{items}, t), 0
}
