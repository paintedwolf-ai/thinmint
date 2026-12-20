package query

import (
	"fmt"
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

type factKey struct {
	name   string
	args   [8]*Node
	counts [8]int32
	strs   [2]string
	n      uint8
}

func makeFactKey(name string, args []any) (factKey, bool) {
	if len(args) > 8 {
		return factKey{}, false
	}
	k := factKey{name: name, n: uint8(len(args))}
	strIdx := 0
	for i, arg := range args {
		switch x := arg.(type) {
		case *Node:
			k.args[i] = x
		case int:
			if x < 0 || x > 2147483647 {
				return k, false
			}
			k.counts[i] = int32(x)
		case string:
			if strIdx >= len(k.strs) {
				return k, false
			}
			k.strs[strIdx] = x
			strIdx++
		default:
			return k, false
		}
	}
	return k, true
}

var memoPool = sync.Pool{New: func() any { return make(map[key]memo) }}
var factCachePool = sync.Pool{New: func() any { return make(map[factKey]Truth) }}

type memo struct {
	truth Truth
	cost  int
}

type evaluation struct {
	plan      *Plan
	roots     map[string]any
	fact      func(string, []any) Truth
	cache     map[key]memo
	factCache map[factKey]Truth
	proof     []Step
	budget    int
	tracing   bool
	truncated bool
	scratch   *frame
}

const maxVisits = 10000
const maxSteps = 256

// Eval runs an immutable plan on a single root. The host must supply stable,
// snapshot-local nodes and side-effect-free relations for the duration of Eval.
// The fact callback consumes a borrowed argument slice valid for one call only.
// Graph IDs must be unique per type and each identity has one canonical pointer.
func (p *Plan) Eval(scope string, roots map[string]any, fact func(string, []any) Truth) Result {
	e := evaluation{plan: p, roots: roots, fact: fact}
	var res Result
	for i := range p.Rules {
		r := &p.Rules[i]
		if r.Scope != scope {
			continue
		}
		sel := p.rules[r.ID]
		e.budget = maxVisits
		var f frame
		values, missing := e.ref(sel.args[0], &f)
		set, ok := values.([]*Node)
		if missing || !ok {
			res.Unknown++
		}
		hits := 0
		var seen map[*Node]bool
		for _, v := range set {
			if !e.visit() {
				break
			}
			if v == nil {
				res.Unknown++
				continue
			}
			e.proof = e.proof[:0]
			f[sel.slot] = v
			t := e.test(sel.args[1], &f)
			if e.budget < 0 {
				break
			}
			if t == Unknown {
				res.Unknown++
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
				trace := evaluation{plan: p, roots: roots, fact: fact, budget: maxVisits, tracing: true, scratch: e.scratch}
				if trace.test(sel.args[1], &f) != True || trace.budget < 0 {
					res.Unknown++
					res.Diagnostics = append(res.Diagnostics, r.ID+": proof replay failed")
					continue
				}
				if trace.truncated {
					res.Bounded = true
					res.Diagnostics = append(res.Diagnostics, r.ID+": proof display limit reached")
				}
				res.Matches = append(res.Matches, Match{*r, v, trace.proof})
			}
		}
		if hits > 32 {
			res.Bounded = true
			res.Diagnostics = append(res.Diagnostics, fmt.Sprintf("%s: %d additional witnesses omitted", r.ID, hits-32))
		}
		if e.budget < 0 {
			res.Unknown++
			res.Bounded = true
			res.Diagnostics = append(res.Diagnostics, r.ID+": tuple budget exhausted")
		}
	}
	if e.cache != nil {
		clear(e.cache) // drop all references to this graph before returning storage
		memoPool.Put(e.cache)
	}
	if e.factCache != nil {
		clear(e.factCache)
		factCachePool.Put(e.factCache)
	}
	return res
}

// TraceBinding records the bounded evaluation trace for one candidate subject
// tried by a rule selector, whether it matched, failed, or stayed unknown.
type TraceBinding struct {
	Subject   *Node
	Truth     Truth
	Steps     []Step
	Truncated bool
}

// TraceRule replays one rule's selector against roots and returns a bounded
// trace for every candidate binding tried (up to 64 bindings).
func (p *Plan) TraceRule(ruleID, scope string, roots map[string]any, fact func(string, []any) Truth) ([]TraceBinding, bool, error) {
	sel, ok := p.rules[ruleID]
	if !ok {
		return nil, false, fmt.Errorf("unknown rule %q", ruleID)
	}
	var ruleScope string
	for _, r := range p.Rules {
		if r.ID == ruleID {
			ruleScope = r.Scope
			break
		}
	}
	if ruleScope != scope {
		return nil, false, fmt.Errorf("rule %s has scope %s, expected %s", ruleID, ruleScope, scope)
	}
	e := evaluation{plan: p, roots: roots, fact: fact, budget: maxVisits}
	var f frame
	values, missing := e.ref(sel.args[0], &f)
	set, ok := values.([]*Node)
	if !ok {
		return nil, missing, nil
	}
	var out []TraceBinding
	for i, v := range set {
		if i >= 64 {
			return out, true, nil
		}
		if v == nil {
			continue
		}
		f[sel.slot] = v
		tr := evaluation{plan: p, roots: roots, fact: fact, budget: maxVisits, tracing: true}
		truth := tr.test(sel.args[1], &f)
		out = append(out, TraceBinding{
			Subject:   v,
			Truth:     truth,
			Steps:     tr.proof,
			Truncated: tr.truncated || tr.budget < 0,
		})
	}
	return out, missing, nil
}

func (e *evaluation) visit() bool { e.budget--; return e.budget >= 0 }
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
	if e.budget < 0 {
		return Unknown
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
	case "exists", "none", "every":
		t, _ := e.quantify(x, f)
		return t
	case "let":
		v, missing := e.ref(x.args[0], f)
		if v == nil || missing {
			return Unknown
		}
		f[x.slot] = v
		return e.test(x.args[1], f)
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
				return Unknown
			}
			if partial {
				if _, ok := v.([]*Node); !ok {
					return Unknown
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
				return Unknown
			}
			if m, ok := e.cache[k]; ok {
				e.budget -= m.cost
				if e.budget < 0 {
					return Unknown
				}
				return m.truth
			}
			b := e.budget
			t := e.test(body, &child)
			if e.budget >= 0 && len(e.cache) < 4096 {
				if e.cache == nil {
					e.cache = memoPool.Get().(map[key]memo)
				}
				e.cache[k] = memo{t, b - e.budget}
			}
			return e.record(x.name, x.span, args, t)
		}
		var t Truth
		var fk factKey
		cacheable := false
		if !e.tracing {
			fk, cacheable = makeFactKey(x.name, args)
		}
		if cacheable {
			if cached, ok := e.factCache[fk]; ok {
				t = cached
			} else {
				if e.scratch == nil {
					e.scratch = new(frame)
				}
				copy(e.scratch[:], args)
				t = e.fact(x.name, e.scratch[:len(args):len(args)])
				if t != True && t != False {
					t = Unknown
				}
				if len(e.factCache) < 8192 {
					if e.factCache == nil {
						e.factCache = factCachePool.Get().(map[factKey]Truth)
					}
					e.factCache[fk] = t
				}
			}
		} else {
			if e.scratch == nil {
				e.scratch = new(frame)
			}
			copy(e.scratch[:], args)
			t = e.fact(x.name, e.scratch[:len(args):len(args)])
			if t != True && t != False {
				t = Unknown
			}
		}
		if incomplete && (x.name != "contains" || t != True) {
			t = Unknown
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
					return Unknown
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
		return Unknown, 0
	}
	start := len(e.proof)
	var matches map[*Node]bool
	if x.op == "count" {
		matches = map[*Node]bool{}
	}
	cut := e.truncated
	for _, item := range items {
		if !e.visit() {
			return Unknown, 0
		}
		if item == nil {
			partial = true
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
			if t == True {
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
