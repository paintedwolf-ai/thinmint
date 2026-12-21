package engine

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// A candidate is admitted only after replay against the complete set of
// relevant predicates. Inability to construct one is not a refutation.
type answer struct {
	Kind string `json:"type"`
	Raw  string `json:"value"`
}

func literal(v *graph.Value) (answer, bool) {
	if v == nil || v.Unknown {
		return answer{}, false
	}
	if s, ok := v.StringValue(); ok {
		return answer{"text", s}, true
	}
	switch v.Kind {
	case "number":
		i, ok := graph.ParseInt(v.Raw)
		return number(i), ok
	case "bool":
		s := strings.ToLower(v.Raw)
		return answer{"bool", s}, s == "true" || s == "false"
	}
	return answer{}, false
}
func number(v int64) answer { return answer{"number", strconv.FormatInt(v, 10)} }
func (x answer) value() *graph.Value {
	raw := x.Raw
	if x.Kind == "text" {
		raw = strconv.Quote(x.Raw)
	}
	return &graph.Value{Kind: x.Kind, Raw: raw, Type: x.Kind}
}
func (x answer) int() int64 { n, _ := strconv.ParseInt(x.Raw, 10, 64); return n }
func (x answer) empty() bool {
	return x.Raw == "" || x == number(0) || x == (answer{"bool", "false"}) || x == (answer{"collection", "[]"})
}

type constraint struct {
	op   string
	want answer
}

func (p constraint) eval(x answer) query.Truth {
	switch p.op {
	case "present":
		return query.True
	case "nonempty":
		switch x.Kind {
		case "text":
			return truth(x.Raw != "")
		case "collection":
			var items []json.RawMessage
			if json.Unmarshal([]byte(x.Raw), &items) == nil {
				return truth(len(items) > 0)
			}
		}
		return query.Unknown
	case "falsy":
		switch x.Kind {
		case "bool", "number", "text":
			return truth(x.empty())
		}
		return query.Unknown
	case "truthy":
		switch x.Kind {
		case "bool", "number", "text":
			return truth(!x.empty())
		}
		return query.Unknown
	case "length":
		if p.want.Kind != "number" {
			return query.Unknown
		}
		switch x.Kind {
		case "text":
			// ASCII has identical byte, code point and UTF-16 lengths.
			for _, ch := range x.Raw {
				if ch > 127 {
					return query.Unknown
				}
			}
			return truth(int64(len(x.Raw)) == p.want.int())
		case "collection":
			var items []string
			if json.Unmarshal([]byte(x.Raw), &items) == nil {
				return truth(int64(len(items)) == p.want.int())
			}
		}
		return query.Unknown
	case "prefix", "not_prefix", "suffix", "not_suffix":
		if x.Kind != "text" || p.want.Kind != "text" {
			return query.Unknown
		}
		test := strings.HasPrefix
		if strings.HasSuffix(p.op, "suffix") {
			test = strings.HasSuffix
		}
		return truth(test(x.Raw, p.want.Raw) != strings.HasPrefix(p.op, "not_"))
	case "contains", "excludes":
		hit := false
		switch x.Kind {
		case "collection":
			var items []string
			if p.want.Kind != "text" || json.Unmarshal([]byte(x.Raw), &items) != nil {
				return query.Unknown
			}
			for _, item := range items {
				if item == p.want.Raw {
					hit = true
				}
			}
		case "text":
			if p.want.Kind != "text" {
				return query.Unknown
			}
			hit = strings.Contains(x.Raw, p.want.Raw)
		default:
			return query.Unknown
		}
		return truth(hit == (p.op == "contains"))
	}
	if x.Kind != p.want.Kind {
		return query.Unknown
	}
	switch p.op {
	case "equal":
		return truth(x == p.want)
	case "not_equal":
		return truth(x != p.want)
	}
	if x.Kind != "number" {
		return query.Unknown
	}
	switch p.op {
	case "gt":
		return truth(x.int() > p.want.int())
	case "ge":
		return truth(x.int() >= p.want.int())
	case "lt":
		return truth(x.int() < p.want.int())
	case "le":
		return truth(x.int() <= p.want.int())
	}
	return query.Unknown
}
func lower(c *graph.Check) (*graph.Value, constraint, bool) {
	if len(c.Operands) == 0 {
		return nil, constraint{}, false
	}
	v := c.Operands[0]
	if len(c.Operands) == 1 && (c.Kind == "falsy" || c.Kind == "present" || c.Kind == "nonempty" || c.Kind == "truthy") {
		return v, constraint{op: c.Kind}, true
	}
	if len(c.Operands) != 2 {
		return nil, constraint{}, false
	}
	want, ok := literal(c.Operands[1])
	op := c.Kind
	if !ok {
		switch op {
		case "equal", "not_equal":
		case "gt", "ge", "lt", "le":
			op = map[string]string{"gt": "lt", "ge": "le", "lt": "gt", "le": "ge"}[op]
		default:
			return nil, constraint{}, false
		}
		want, ok = literal(v)
		v = c.Operands[1]
	}
	return v, constraint{op, want}, ok
}
func implies(a, b *graph.Check) query.Truth {
	x, l, ok := lower(a)
	y, r, ok2 := lower(b)
	if !ok || !ok2 || x != y || x.Unknown || a.State != b.State || len(a.Controls)+len(b.Controls) > 0 {
		return query.Unknown
	}
	if l.op == "equal" {
		if x.Type != "" && x.Type != l.want.Kind {
			return query.Unknown
		}
		return r.eval(l.want)
	}
	if l.op == r.op && l.op == "contains" && x.Type == "text" {
		return r.eval(l.want)
	}
	if l.op == r.op && l.op == "excludes" && x.Type == "text" && l.want.Kind == "text" && r.want.Kind == "text" && l.want.Raw != "" {
		return truth(strings.Contains(r.want.Raw, l.want.Raw))
	}
	if l.want.Kind == "number" && r.want.Kind == "number" && l.op != "length" && r.op != "length" {
		// These representatives partition the entire signed integer line at
		// each predicate boundary, including singleton equality classes.
		sat := false
		for _, n := range boundaries(l.want.int(), r.want.int()) {
			p, q := l.eval(n), r.eval(n)
			if p == query.Unknown || q == query.Unknown {
				return query.Unknown
			}
			if p == query.True {
				sat = true
				if q == query.False {
					return query.False
				}
			}
		}
		if sat {
			return query.True
		}
	}
	return query.Unknown
}
func boundaries(values ...int64) []answer {
	out := []answer{number(0)}
	for _, v := range values {
		out = append(out, number(v))
		if v > math.MinInt64 {
			out = append(out, number(v-1))
		}
		if v < math.MaxInt64 {
			out = append(out, number(v+1))
		}
	}
	return out
}

type domain struct {
	subject *graph.Value
	kind    string
	checks  []constraint
}

func requirements(t *graph.Test) (domain, bool) {
	return requirementsWithType(t, "")
}

// For a paired revision, a previously established result type constrains the
// candidate even when the new checks (e.g. presence) no longer name a type.
func requirementsWithType(t *graph.Test, typHint string) (domain, bool) {
	d := domain{kind: typHint}
	if t == nil || t.Skipped || t.Widest() > graph.VariableExtent || len(t.Checks) == 0 || len(t.Checks) > 256 {
		return d, false
	}
	for _, route := range t.Paths {
		if route.Unknown || !t.IsPathSuccessful(route) || len(route.Checks) != len(t.Checks) || route.HasCaughtFailure() {
			return d, false
		}
	}
	for _, c := range t.Checks {
		if len(c.Controls) != 0 {
			return d, false
		}
		v, p, ok := lower(c)
		if !ok || v == nil || v.Unknown {
			return d, false
		}
		if _, isLit := literal(v); isLit {
			return d, false
		}
		if d.subject != nil && v != d.subject {
			return d, false
		}
		d.subject = v
		typ := v.Type
		if typ == "" && p.op != "contains" && p.op != "excludes" && p.op != "length" {
			typ = p.want.Kind
		}
		if typ != "" && d.kind != "" && typ != d.kind {
			return d, false
		}
		if typ != "" {
			d.kind = typ
		}
		d.checks = append(d.checks, p)
	}
	if d.kind == "" && len(d.checks) == 1 && (d.checks[0].op == "truthy" || d.checks[0].op == "falsy") {
		d.kind = "bool"
	}
	return d, d.kind != "" && t.Supports(d.subject)
}
func (d domain) replay(x answer) query.Truth {
	if x.Kind != d.kind {
		return query.Unknown
	}
	out := query.True
	for _, p := range d.checks {
		switch p.eval(x) {
		case query.False:
			return query.False
		case query.Unknown:
			out = query.Unknown
		}
	}
	return out
}
func candidates(ds ...domain) []answer {
	out := []answer{{"text", ""}, {"bool", "false"}, {"bool", "true"}, {"collection", "[]"}, number(0), number(1), number(2), {"text", "a"}, {"text", "b"}}
	var parts []string
	size := 0
	for _, d := range ds {
		for _, p := range d.checks {
			if len(out) > 250 || size > 4096 {
				return nil
			}
			switch p.want.Kind {
			case "text":
				size += len(p.want.Raw)
				if size > 4096 {
					return nil
				}
				out = append(out, p.want, answer{"text", p.want.Raw + "!"})
				if p.op == "contains" {
					parts = append(parts, p.want.Raw)
				}
			case "number":
				if p.op == "length" && p.want.int() >= 0 && p.want.int() <= 256 {
					out = append(out, answer{"text", strings.Repeat("a", int(p.want.int()))})
				} else {
					n := p.want.int()
					out = append(out, boundaries(n)...)
					// Two interior points distinguish an open interval from a singleton.
					if n < math.MaxInt64-1 {
						out = append(out, number(n+2))
					}
					if n > math.MinInt64+1 {
						out = append(out, number(n-2))
					}
				}
			}
		}
	}
	if len(parts) > 0 {
		b, _ := json.Marshal(parts)
		out = append(out, answer{"text", strings.Join(parts, "\n")}, answer{"collection", string(b)})
	}
	return out
}
func (d domain) booleanResult() bool {
	if d.kind != "bool" {
		return false
	}
	if d.subject.Type == "bool" {
		return true
	}
	for _, c := range d.checks {
		if c.want.Kind == "bool" {
			return true
		}
	}
	return false
}

func replacement(t *graph.Test, v *graph.Value, mode string) (answer, bool) {
	ans, truth := replacementTruth(t, v, mode)
	return ans, truth == query.True
}

func emptyCandidate(kind string) (answer, bool) {
	switch kind {
	case "text":
		return answer{"text", ""}, true
	case "number":
		return number(0), true
	case "bool":
		return answer{"bool", "false"}, true
	case "collection":
		return answer{"collection", "[]"}, true
	}
	return answer{}, false
}

// replacementTruth evaluates whether mode's candidate replacements pass all
// modeled checks on v. For finite candidate sets ("argument", "success",
// "empty"), returns query.False when every in-domain candidate is definitively
// rejected and query.Unknown whenever any candidate is unavailable, unmodeled,
// or bounded.
func replacementTruth(t *graph.Test, v *graph.Value, mode string) (answer, query.Truth) {
	d, ok := requirements(t)
	if !ok || v != d.subject {
		return answer{}, query.Unknown
	}
	var values []answer
	exhaustive := false
	switch mode {
	case "argument":
		if len(v.Args) > 256 {
			return answer{}, query.Unknown
		}
		exhaustive = true
		for _, arg := range v.Args {
			if x, ok := literal(arg); ok {
				values = append(values, x)
			} else {
				exhaustive = false
			}
		}
	case "success":
		if !d.booleanResult() {
			return answer{}, query.False
		}
		exhaustive = true
		values = []answer{{"bool", "true"}}
	case "empty":
		x, ok := emptyCandidate(d.kind)
		if !ok {
			return answer{}, query.Unknown
		}
		exhaustive = true
		values = []answer{x}
	case "constant":
		values = candidates(d)
		if values == nil {
			return answer{}, query.Unknown
		}
		exhaustive = false
	default:
		return answer{}, query.Unknown
	}
	sawUnknown := false
	for _, x := range values {
		if len(x.Raw) > 4096 {
			sawUnknown = true
			continue
		}
		switch d.replay(x) {
		case query.True:
			return x, query.True
		case query.Unknown:
			sawUnknown = true
		}
	}
	if exhaustive && !sawUnknown {
		return answer{}, query.False
	}
	return answer{}, query.Unknown
}
func common(tests []*graph.Test) (answer, bool) {
	var ds []domain
	for _, t := range tests {
		d, ok := requirements(t)
		if !ok {
			return answer{}, false
		}
		ds = append(ds, d)
	}
	return commonAnswer(ds)
}
func commonAnswer(ds []domain) (answer, bool) {
outer:
	for _, x := range candidates(ds...) {
		if len(x.Raw) > 4096 {
			continue
		}
		for _, d := range ds {
			if d.replay(x) != query.True {
				continue outer
			}
		}
		return x, true
	}
	return answer{}, false
}

// Keep numeric replay exact across runtimes with binary64 numbers.
func scalarInput(v *graph.Value) (answer, bool) {
	x, ok := literal(v)
	if ok && x.Kind == "number" {
		ok = v.Raw == x.Raw && x.int() <= 1<<53-1 && x.int() >= -(1<<53-1)
	}
	return x, ok
}
