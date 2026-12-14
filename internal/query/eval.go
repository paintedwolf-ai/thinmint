package query

import (
	"fmt"
	"strconv"
)

type frame [8]any
type key struct {
	pred *expression
	args frame // predicates accept only nodes and counts
}
type memo struct {
	truth Truth
	proof []Step
	cost  int
}

type evaluation struct {
	plan   *Plan
	roots  map[string]any
	fact   func(string, []any) Truth
	cache  map[key]memo
	proof  []Step
	budget int
}

const maxVisits = 10000
const maxSteps = 256

// Eval runs an immutable plan on a single root. The host must supply stable,
// snapshot-local nodes and side-effect-free relations for the duration of Eval.
func (p *Plan) Eval(scope string, roots map[string]any, fact func(string, []any) Truth) Result {
	e := evaluation{plan: p, roots: roots, fact: fact}
	var res Result
	for _, r := range p.Rules {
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
				proof := append([]Step(nil), e.proof...)
				res.Matches = append(res.Matches, Match{r, v, proof})
			}
		}
		if hits > 32 {
			res.Diagnostics = append(res.Diagnostics, fmt.Sprintf("%s: %d additional witnesses omitted", r.ID, hits-32))
		}
		if e.budget < 0 {
			res.Unknown++
			res.Diagnostics = append(res.Diagnostics, r.ID+": tuple budget exhausted")
		}
	}
	return res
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
	if len(e.proof) >= maxSteps {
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
	case "fact", "call":
		args := make([]any, len(x.args))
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
			var child frame
			copy(child[:], args)
			body := e.plan.predicates[x.name]
			k := key{body, child}
			if m, ok := e.cache[k]; ok {
				e.budget -= m.cost
				if e.budget < 0 {
					return Unknown
				}
				e.proof = append(e.proof, m.proof[:min(len(m.proof), maxSteps-len(e.proof))]...)
				return e.record(x.name, x.span, args, m.truth)
			}
			at, b := len(e.proof), e.budget
			t := e.test(body, &child)
			if t != Unknown && e.budget >= 0 && len(e.cache) < 512 && len(e.proof) < maxSteps && len(e.proof)-at <= 32 {
				if e.cache == nil {
					e.cache = map[key]memo{}
				}
				e.cache[k] = memo{t, append([]Step(nil), e.proof[at:]...), b - e.budget}
			}
			return e.record(x.name, x.span, args, t)
		}
		t := e.fact(x.name, args)
		if t != True && t != False || incomplete && (x.name != "contains" || t != True) {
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
	for _, item := range items {
		if !e.visit() {
			return Unknown, 0
		}
		if item == nil {
			partial = true
			continue
		}
		f[x.slot] = item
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
		if (x.op == "every") == (t == False) {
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
