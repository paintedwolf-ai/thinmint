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
	truth  Truth
	cost   uint16 // bounded by maxVisits
	limits Omission
	open   *expression // what the first unknown answer inside asked for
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
	complete  map[completeKey]memo
	proof     []Step
	budget    int
	remaining *Visits
	tracing   bool
	truncated bool
	limits    Omission // surviving bounds, independent of diagnostic capacity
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
		p.evalRule(&e, r, &res, nil)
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
// diagnostics shared with Eval. A non-nil relevant receives each undecided subject
// and its surviving bounds. Returning false excludes it from the result. Missing subjects and rule budgets always count.
func (p *Plan) EvalRule(id, scope string, roots map[string]any, fact func(string, []any) Truth, relevant func(*Node, Omission) bool) (Result, error) {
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
	p.evalRule(&e, target, &res, relevant)
	return res, nil
}

func (e *evaluation) withheld(sel *expression, f *frame) bool { return false }

func (p *Plan) evalRule(e *evaluation, r *Rule, res *Result, relevant func(*Node, Omission) bool) {
	sel := p.rules[r.ID]
	e.budget = maxVisits
	var f frame
	e.limits = 0
	values, missing := e.ref(sel.args[0], &f)
	set, ok := values.([]*Node)
	if missing || !ok {
		res.undecided(r, refName(sel.args[0]))
	}
	limits := e.limits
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
		e.proof, e.open, e.limits = e.proof[:0], e.open[:0], 0
		f[sel.slot] = v
		t := e.test(sel.args[1], &f)
		if e.budget < 0 {
			break
		}
		if t == Unknown {
			if relevant == nil || relevant(v, e.limits) {
				limits |= e.limits
				res.undecided(r, names(e.open)...)
			}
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
			res.Matches = append(res.Matches, Match{*r, v, nil})
		}
	}
	if limits&SliceBound != 0 {
		res.Cuts = append(res.Cuts, Cut{Rule: r, Limit: SliceLimit})
	}
	if limits&ObservationBound != 0 {
		res.Cuts = append(res.Cuts, Cut{Rule: r, Limit: ObservationLimit})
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
		gap := n.Gaps[field]
		e.limits |= gap
		incomplete = incomplete || gap != 0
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
	// Isolate this expression even when its parent already saw the same
	// limit. Memoized calls must retain only their own dependencies.
	before, outer := len(e.open), e.limits
	e.limits = 0
	t := e.decide(x, f)
	if t != Unknown {
		e.open = e.open[:before]
		e.limits = 0
	}
	e.limits |= outer
	return t
}

func (e *evaluation) decide(x *expression, f *frame) Truth {
	if e.budget < 0 {
		return Unknown
	}
	if x.op == "exists" || x.op == "none" || x.op == "every" {
		t, _ := e.quantify(x, f)
		return t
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
				return v
			}
			if v == Unknown {
				t = Unknown
			}
		}
		return t
	case "not":
		t := negate(e.test(x.args[0], f))
		return e.record("not", x.span, nil, t)
	case "fact", "call":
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
				return e.unknown(a)
			}
			if partial {
				if _, ok := v.([]*Node); !ok {
					return e.unknown(a)
				}
				incomplete = true
			}
			args[i] = v
		}
		if x.op == "call" {
			body := e.plan.predicates[x.name]
			if e.tracing {
				t := e.test(body, &child)
				return e.record(x.name, x.span, args, t)
			}
			k, ok := callKey(body, args)
			if !ok {
				return e.unknown(x)
			}
			if m, ok := e.cache[k]; ok {
				if !e.charge(int(m.cost)) {
					return Unknown
				}
				e.limits |= m.limits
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
				m := memo{truth: t, cost: uint16(b - e.budget), limits: e.limits}
				if t == Unknown && len(e.open) > 0 {
					// What was open before may be all that there is room for.
					m.open = e.open[min(before, len(e.open)-1)]
				}
				e.cache[k] = m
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
			if len(args) > 0 {
				if n, ok := args[0].(*Node); ok && n != nil {
					e.limits |= n.Gaps[factKey(x.name)]
				}
			}
			e.unknown(x)
		}
		return e.record(x.name, x.span, args, t)
	case "compare":
		var n [2]int
		for i, a := range x.args {
			switch a.op {
			case "literal":
				n[i] = a.number
			case "count":
				t, count := e.quantify(a, f)
				if t == Unknown {
					return Unknown
				}
				n[i] = count
			case "ref":
				v, missing := e.ref(a, f)
				num, ok := v.(int)
				if missing || !ok || num < 0 {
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
		return e.record(x.name, x.span, []any{a, b}, t)
	}
	return Unknown
}

func (e *evaluation) quantify(x *expression, f *frame) (Truth, int) {
	v, partial := e.ref(x.args[0], f)
	items, ok := v.([]*Node)
	if !ok {
		return e.unknown(x.args[0]), 0
	}
	start := len(e.proof)
	var matches map[*Node]bool
	if x.op == "count" {
		matches = map[*Node]bool{}
	}
	cut := e.truncated
	if partial {
		e.unknown(x.args[0])
	}
	for _, item := range items {
		if !e.visit() {
			return Unknown, 0
		}
		if item == nil {
			partial = true
			e.unknown(x.args[0])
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
		t := e.test(x.args[1], f)
		if t == Unknown {
			partial = true
			continue
		}
		if x.op == "count" {
			if t == True && item.Incomplete(multiplicity) {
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
			return e.record(x.op, x.span, []any{item}, t), 0
		}
	}
	if partial {
		return Unknown, 0
	}
	if x.op == "count" {
		return True, len(matches)
	}
	t := True
	if x.op == "exists" || x.op == "every" && len(items) == 0 {
		t = False
	}
	return e.record(x.op, x.span, []any{items}, t), 0
}

func refName(x *expression) string {
	if x == nil {
		return ""
	}
	if x.name != "" {
		return x.name
	}
	return x.op
}
