package engine

import (
	"encoding/json"
	"math"
	"slices"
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
	op    string
	field string
	want  answer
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
	case "type":
		return truth(x.Kind == p.want.Kind)
	case "not_type":
		return truth(x.Kind != p.want.Kind)
	case "field_type", "not_field_type":
		if x.Kind != "object" || p.field == "" {
			if p.op == "not_field_type" {
				return query.Unknown
			}
			return query.False
		}
		var obj map[string]any
		if json.Unmarshal([]byte(x.Raw), &obj) != nil {
			return query.Unknown
		}
		val, exists := obj[p.field]
		if !exists {
			return truth(p.op == "not_field_type")
		}
		var matched bool
		switch p.want.Kind {
		case "text":
			_, matched = val.(string)
		case "number":
			_, matched = val.(float64)
		case "bool":
			_, matched = val.(bool)
		case "collection":
			_, matched = val.([]any)
		case "object":
			_, matched = val.(map[string]any)
		default:
			return query.Unknown
		}
		return truth(matched == (p.op == "field_type"))
	case "length", "length_ne", "length_gt", "length_ge", "length_lt", "length_le":
		if p.want.Kind != "number" {
			return query.Unknown
		}
		var n int64
		switch x.Kind {
		case "text":
			// ASCII has identical byte, code point and UTF-16 lengths.
			for _, ch := range x.Raw {
				if ch > 127 {
					return query.Unknown
				}
			}
			n = int64(len(x.Raw))
		case "collection":
			var items []json.RawMessage
			if json.Unmarshal([]byte(x.Raw), &items) != nil {
				return query.Unknown
			}
			n = int64(len(items))
		default:
			return query.Unknown
		}
		want := p.want.int()
		switch p.op {
		case "length":
			return truth(n == want)
		case "length_ne":
			return truth(n != want)
		case "length_gt":
			return truth(n > want)
		case "length_ge":
			return truth(n >= want)
		case "length_lt":
			return truth(n < want)
		case "length_le":
			return truth(n <= want)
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
		if c.Kind == "present" && c.Variant == "unwrap" {
			return nil, constraint{}, false
		}
		return v, constraint{op: c.Kind}, true
	}
	if len(c.Operands) != 2 || c.Kind == "type" {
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
	return v, constraint{op: op, want: want}, ok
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
	for _, p := range d.checks {
		if result := p.eval(x); result != query.True {
			return result
		}
	}
	return query.True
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

const maxReplayCandidateLen = 16

func normalizedTypeKind(raw string) string {
	cleaned := strings.Trim(strings.TrimSpace(raw), "\"'`")
	switch strings.ToLower(cleaned) {
	case "str", "string":
		return "text"
	case "int", "float", "number", "i32", "i64", "u32", "u64":
		return "number"
	case "list", "array", "vec", "slice":
		return "collection"
	case "dict", "map", "object":
		return "object"
	case "bool", "boolean":
		return "bool"
	}
	return ""
}

func concreteValueType(v *graph.Value) string {
	if v == nil || v.Unknown {
		return ""
	}
	if v.Type != "" {
		return v.Type
	}
	switch v.StdKind {
	case graph.StdText:
		return "text"
	case graph.StdArray, graph.StdCollection:
		return "collection"
	}
	switch v.Kind {
	case "collection", "text", "number", "bool", "object":
		return v.Kind
	}
	return ""
}

func subjectType(subject *graph.Value) string {
	if subject == nil {
		return ""
	}
	if k := concreteValueType(subject); k != "" {
		return k
	}
	if subject.Origin != nil && subject.Origin.Returned != nil {
		if k := concreteValueType(subject.Origin.Returned); k != "" {
			return k
		}
	}
	return ""
}

func sizeConstraintOp(kind string) (string, bool) {
	switch kind {
	case "equal":
		return "length", true
	case "not_equal":
		return "length_ne", true
	case "gt":
		return "length_gt", true
	case "ge":
		return "length_ge", true
	case "lt":
		return "length_lt", true
	case "le":
		return "length_le", true
	}
	return "", false
}

func flipComparison(kind string) string {
	switch kind {
	case "gt":
		return "lt"
	case "ge":
		return "le"
	case "lt":
		return "gt"
	case "le":
		return "ge"
	default:
		return kind
	}
}

func lowerCheckOnSubject(c *graph.Check, subject *graph.Value) (constraint, bool) {
	if c == nil || subject == nil || len(c.Controls) > 0 || len(c.Operands) == 0 {
		return constraint{}, false
	}
	if c.Kind == "type" {
		if len(c.Operands) < 2 {
			return constraint{}, false
		}
		k := normalizedTypeKind(c.Operands[1].Raw)
		if k == "" {
			return constraint{}, false
		}
		if graph.SameView(c.Operands[0], subject) {
			op := "type"
			if c.Variant == "negated" {
				op = "not_type"
			}
			return constraint{op: op, want: answer{Kind: k}}, true
		}
		if c.Operands[0] != nil && c.Operands[0].Kind == "member" && c.Operands[0].Name != "" &&
			len(c.Operands[0].Args) > 0 && graph.SameView(c.Operands[0].Args[0], subject) {
			op := "field_type"
			if c.Variant == "negated" {
				op = "not_field_type"
			}
			return constraint{op: op, field: c.Operands[0].Name, want: answer{Kind: k}}, true
		}
		return constraint{}, false
	}
	if len(c.Operands) == 2 {
		if s0 := graph.SizeOf(c.Operands[0]); s0 != nil && graph.SameView(s0, subject) {
			if op, ok := sizeConstraintOp(c.Kind); ok {
				if n, ok := literal(c.Operands[1]); ok && n.Kind == "number" {
					return constraint{op: op, want: n}, true
				}
			}
			return constraint{}, false
		}
		if s1 := graph.SizeOf(c.Operands[1]); s1 != nil && graph.SameView(s1, subject) {
			if op, ok := sizeConstraintOp(flipComparison(c.Kind)); ok {
				if n, ok := literal(c.Operands[0]); ok && n.Kind == "number" {
					return constraint{op: op, want: n}, true
				}
			}
			return constraint{}, false
		}
	}
	v, p, ok := lower(c)
	if !ok || !graph.SameView(v, subject) {
		return constraint{}, false
	}
	return p, true
}

func boundedCandidatesForKind(kind string, checks []constraint) []answer {
	switch kind {
	case "collection":
		out := make([]answer, 0, maxReplayCandidateLen+1)
		out = append(out, answer{Kind: "collection", Raw: "[]"})
		for n := 1; n <= maxReplayCandidateLen; n++ {
			elems := make([]string, n)
			for i := range elems {
				elems[i] = `""`
			}
			out = append(out, answer{Kind: "collection", Raw: "[" + strings.Join(elems, ", ") + "]"})
		}
		return out
	case "text":
		out := make([]answer, 0, maxReplayCandidateLen+1)
		for n := 0; n <= maxReplayCandidateLen; n++ {
			out = append(out, answer{Kind: "text", Raw: strings.Repeat("a", n)})
		}
		return out
	case "number":
		out := []answer{number(0), number(1), number(-1)}
		for _, p := range checks {
			if p.want.Kind == "number" {
				out = append(out, boundaries(p.want.int())...)
			}
		}
		return out
	case "bool":
		return []answer{{Kind: "bool", Raw: "false"}, {Kind: "bool", Raw: "true"}}
	case "object":
		obj := map[string]any{}
		for _, p := range checks {
			if p.op == "field_type" && p.field != "" {
				if _, exists := obj[p.field]; exists {
					continue
				}
				switch p.want.Kind {
				case "text":
					obj[p.field] = ""
				case "number":
					obj[p.field] = 0
				case "bool":
					obj[p.field] = false
				case "collection":
					obj[p.field] = []any{}
				case "object":
					obj[p.field] = map[string]any{}
				}
			}
		}
		raw, err := json.Marshal(obj)
		if err != nil {
			return nil
		}
		return []answer{{Kind: "object", Raw: string(raw)}}
	}
	return nil
}

// replayConstraintObservation constructs a bounded candidate and replays it
// against EVERY check and control-flow guard referencing or depending on
// v.result in the owning test. Withholds (false) when the result type is
// unresolved, when any check or control-flow guard depending on v.result is
// unmodeled, or when no bounded candidate passes all constraints.
func replayConstraintObservation(a *arena, v *constraintObservation) (answer, bool) {
	if a == nil || v == nil || v.uncertain || v.operation == nil || v.result == nil || v.result.Unknown || v.result.Killed {
		return answer{}, false
	}
	var owner *graph.Test
	for _, t := range a.fileTests {
		if t != nil && slices.Contains(t.Operations, v.operation) {
			owner = t
			break
		}
	}
	if owner == nil || owner.Skipped || !owner.ChecksClosed() || !owner.Supports(v.result) || len(owner.Checks) > 256 {
		return answer{}, false
	}
	return replayAlternativeForSubject(a, owner, v.result)
}

// hasUnmodeledInterpolation reports whether a text value may interpolate
// runtime expressions (e.g. Python f-strings, JS/TS template literals, Ruby
// #{} or Swift \()) whose dependencies are not represented in graph edges.
func hasUnmodeledInterpolation(v *graph.Value) bool {
	if v == nil || v.Kind != "text" || len(v.Raw) < 2 {
		return false
	}
	if _, ok := v.StringValue(); ok {
		return false
	}
	raw := v.Raw
	if raw[0] == '`' && strings.Contains(raw, "${") {
		return true
	}
	if strings.Contains(raw, "${") || strings.Contains(raw, "#{") || strings.Contains(raw, `\(`) {
		return true
	}
	for _, prefix := range []string{"f\"", "f'", "F\"", "F'", "rf\"", "rf'", "fr\"", "fr'", "RF\"", "RF'", "FR\"", "FR'", "rF\"", "rF'", "Rf\"", "Rf'", "fR\"", "fR'", "Fr\"", "Fr'", `$"`, `@$"`, `$@"`} {
		if strings.HasPrefix(raw, prefix) {
			return true
		}
	}
	return false
}

// valueHasOpaqueReach reports whether v or any value in its bounded backward
// slice may hide an unmodeled dependency on an arbitrary binding (interpolated
// strings, closures, unknown values, or unresolved calls).
func valueHasOpaqueReach(v *graph.Value) bool {
	if v == nil {
		return false
	}
	seen := map[*graph.Value]bool{}
	todo := []*graph.Value{v}
	for len(todo) > 0 {
		if len(seen) >= 4096 {
			return true
		}
		cur := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if cur == nil || seen[cur] {
			continue
		}
		seen[cur] = true
		if cur.Unknown || cur.Kind == "function" || hasUnmodeledInterpolation(cur) || (cur.Origin != nil && cur.Origin.Unknown) {
			return true
		}
		todo = append(todo, cur.Deps...)
		todo = append(todo, cur.Args...)
	}
	return false
}

func valueTouchesSubject(a *arena, v, subject *graph.Value) query.Truth {
	if v == nil || subject == nil {
		return query.False
	}
	if graph.SameView(v, subject) {
		return query.True
	}
	if sz := graph.SizeOf(v); sz != nil && graph.SameView(sz, subject) {
		return query.True
	}
	if a != nil {
		if dep := a.depends(v, subject); dep != query.False {
			return dep
		}
	}
	if valueHasOpaqueReach(v) {
		return query.Unknown
	}
	return query.False
}

func replayAlternativeForSubject(a *arena, owner *graph.Test, subject *graph.Value) (answer, bool) {
	if owner == nil || subject == nil || subject.Unknown || subject.Killed || !owner.ChecksClosed() || owner.HasWrites {
		return answer{}, false
	}
	// Withhold if any branch guard in the test depends on subject or any path
	// is unknown (e.g. unmodeled match or branch hiding a constraint on subject).
	for _, route := range owner.Paths {
		if route == nil {
			continue
		}
		if route.Unknown {
			return answer{}, false
		}
		if route.Guard != nil && valueTouchesSubject(a, route.Guard, subject) != query.False {
			return answer{}, false
		}
	}
	d := domain{subject: subject, kind: subjectType(subject)}
	for _, c := range owner.Checks {
		if c == nil || c.Kind == "inert" || owner.IsIdle(c) {
			continue
		}
		if c.Kind == "condition" {
			return answer{}, false
		}
		// Any control-dependent check whose control depends on subject cannot be
		// safely ignored by value-only replay (e.g. if x: fail()).
		for _, ctrl := range c.Controls {
			if valueTouchesSubject(a, ctrl, subject) != query.False {
				return answer{}, false
			}
		}
		touches := false
		for _, arg := range c.Operands {
			switch valueTouchesSubject(a, arg, subject) {
			case query.Unknown:
				return answer{}, false
			case query.True:
				touches = true
			}
		}
		if !touches {
			continue
		}
		p, ok := lowerCheckOnSubject(c, subject)
		if !ok {
			return answer{}, false
		}
		if p.op == "type" {
			if d.kind != "" && d.kind != p.want.Kind {
				return answer{}, false
			}
			d.kind = p.want.Kind
		}
		d.checks = append(d.checks, p)
	}
	if len(d.checks) == 0 || d.kind == "" {
		// Unresolved type or no lowered constraints: withhold rather than guessing.
		return answer{}, false
	}
	for _, cand := range boundedCandidatesForKind(d.kind, d.checks) {
		if d.replay(cand) == query.True {
			return cand, true
		}
	}
	return answer{}, false
}
