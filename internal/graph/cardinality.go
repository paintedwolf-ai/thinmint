package graph

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Dynamic inputs have both symbolic successors. Opaque inputs have lost
// information during lowering, so neither successor proves a bypass.
type cardinality uint8

const (
	dynamic cardinality = iota
	opaque
	empty
	once
	multiple
)

// Iterates states how many elements a value has. most is negative if there is no
// known limit.
func (v *Value) Iterates(least, most int) {
	switch {
	case most == 0:
		v.iterationBound = empty
	case most == 1 && least == 1:
		v.iterationBound = once
	case least > 0:
		v.iterationBound = multiple
	default:
		v.iterationBound = opaque
	}
}

func isScalarAssignTarget(lhs *node) bool {
	if lhs == nil {
		return false
	}
	switch kind(lhs) {
	case "identifier", "simple_identifier", "variable_name":
		return true
	}
	return false
}

func rhsTerms(s source, lhs, rhs *node) []term {
	if isScalarAssignTarget(lhs) && rhs != nil {
		switch kind(rhs) {
		case "tuple":
			return []term{s.term(rhs, 0)}
		case "expression_list":
			if rhs.NamedChildCount() > 1 || (rhs.ChildCount() >= 2 && s.text(rhs.Child(rhs.ChildCount()-1)) == ",") {
				return []term{{at: s.span(rhs), kind: "collection", raw: s.text(rhs), args: s.terms(children(rhs), 0)}}
			}
		}
	}
	return s.terms(unpack(rhs), 0)
}

func sizeClass(n int64) cardinality {
	if n <= 0 {
		return empty
	}
	if n == 1 {
		return once
	}
	return multiple
}

// A helper with an unconditional return or top-level yields can expose its
// result's bounds. Never infer a bound from an argument alone or pick a branch.
func captureLoopBound(v *Value, returns []*Value, body []event) {
	v.iterationBound = opaque
	if len(returns) == 1 && len(body) > 0 && body[len(body)-1].op == "return" {
		pure := true
		for _, e := range body[:len(body)-1] {
			if e.op != "bind" && e.op != "write" {
				pure = false
				break
			}
		}
		if pure && !valueMayDependOnAny(returns[0], v.Args, 0) {
			v.iterationBound = iterations(returns[0])
			return
		}
	}
	var yields int64
	for _, e := range body {
		if e.op == "return" || e.op == "throw" {
			break
		}
		if e.op == "yield" {
			yields++
		}
	}
	if yields > 0 {
		v.iterationBound = sizeClass(yields)
	}
}

// valueMayDependOnAny reports whether v depends on any target value, or
// whether the traversal depth budget is exhausted (conservatively returning
// true so callers never mistake budget exhaustion for proven independence).
func valueMayDependOnAny(v *Value, targets []*Value, depth int) bool {
	if v == nil || len(targets) == 0 {
		return false
	}
	if depth > 16 {
		return true
	}
	if slices.Contains(targets, v) {
		return true
	}
	for _, d := range v.Deps {
		if valueMayDependOnAny(d, targets, depth+1) {
			return true
		}
	}
	for _, a := range v.Args {
		if valueMayDependOnAny(a, targets, depth+1) {
			return true
		}
	}
	return false
}

// ParseInt parses a decimal, binary, octal or hexadecimal integer literal,
// ignoring digit-grouping underscores. Leading zeros without a radix prefix
// stay base 10.
func ParseInt(raw string) (int64, bool) {
	s := strings.ReplaceAll(raw, "_", "")
	if s == "" {
		return 0, false
	}
	base := 10
	switch {
	case strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X"):
		base, s = 16, s[2:]
	case strings.HasPrefix(s, "0b") || strings.HasPrefix(s, "0B"):
		base, s = 2, s[2:]
	case strings.HasPrefix(s, "0o") || strings.HasPrefix(s, "0O"):
		base, s = 8, s[2:]
	}
	n, err := strconv.ParseInt(s, base, 64)
	return n, err == nil
}

func integer(v *Value) (int64, bool) {
	return evalInteger(v, 0)
}

func evalInteger(v *Value, depth int) (int64, bool) {
	if v == nil || v.Unknown || depth > 8 {
		return 0, false
	}
	if v.Kind == "number" {
		return ParseInt(v.Raw)
	}
	if v.Kind != "expression" {
		return 0, false
	}
	if len(v.Args) == 1 {
		a, ok := evalInteger(v.Args[0], depth+1)
		if !ok {
			return 0, false
		}
		switch v.Name {
		case "+":
			return a, true
		case "-":
			if a == -1<<63 {
				return 0, false
			}
			return -a, true
		}
		return 0, false
	}
	if len(v.Args) != 2 {
		return 0, false
	}
	a, okA := evalInteger(v.Args[0], depth+1)
	b, okB := evalInteger(v.Args[1], depth+1)
	if !okA || !okB {
		return 0, false
	}
	switch v.Name {
	case "+":
		if (b > 0 && a > (1<<63-1)-b) || (b < 0 && a < (-1<<63)-b) {
			return 0, false
		}
		return a + b, true
	case "-":
		if (b < 0 && a > (1<<63-1)+b) || (b > 0 && a < (-1<<63)+b) {
			return 0, false
		}
		return a - b, true
	case "*":
		if a == 0 || b == 0 {
			return 0, true
		}
		res := a * b
		if res/a != b {
			return 0, false
		}
		return res, true
	case "**":
		if b < 0 || b > 62 {
			return 0, false
		}
		res := int64(1)
		for range b {
			if a != 0 && res != 0 {
				next := res * a
				if next/a != res {
					return 0, false
				}
				res = next
			} else {
				res = 0
			}
		}
		return res, true
	case "<<":
		if b < 0 || b > 62 || a < 0 {
			return 0, false
		}
		res := a << uint(b)
		if res>>uint(b) != a {
			return 0, false
		}
		return res, true
	case "//":
		if b == 0 || (a == -1<<63 && b == -1) {
			return 0, false
		}
		q := a / b
		if (a^b) < 0 && a%b != 0 {
			q--
		}
		return q, true
	}
	return 0, false
}

// Compare endpoints instead of subtracting them. Even a full machine-word
// interval needs only two comparisons to distinguish zero, one and many.
func interval(first, last int64, inclusive bool) cardinality {
	if first > last {
		return empty
	}
	if inclusive {
		if first == last {
			return once
		}
		return multiple
	}
	if first == last {
		return empty
	}
	if first+1 == last {
		return once
	}
	return multiple
}

func iterations(v *Value) cardinality {
	if v == nil || v.Unknown {
		return opaque
	}
	if v.iterationBound != dynamic {
		return v.iterationBound
	}
	ad := adapterForPath(v.Path)
	switch v.Kind {
	case "collection":
		if ad != nil && ad.collectionCardinality != nil {
			if c, ok := ad.collectionCardinality(v); ok {
				return c
			}
		}
		var known int64
		spread := false
		for _, arg := range v.Args {
			if arg.Unknown && (strings.HasPrefix(arg.Raw, "...") || strings.HasPrefix(arg.Raw, "*")) {
				spread = true
			} else {
				known++
			}
		}
		if spread && known == 0 {
			return opaque
		}
		return sizeClass(known)
	case "number":
		if ad != nil && ad.numberCardinality {
			if n, ok := integer(v); ok {
				return sizeClass(n)
			}
		}
		return opaque
	case "text":
		if text, ok := v.StringValue(); ok {
			return sizeClass(int64(utf8.RuneCountInString(text)))
		}
		return opaque
	case "interval":
		if len(v.Args) != 2 {
			return opaque
		}
		first, a := integer(v.Args[0])
		last, b := integer(v.Args[1])
		if !a || !b {
			return opaque
		}
		if v.Name != ".." && v.Name != "..=" {
			return opaque
		}
		return interval(first, last, v.Name == "..=")
	case "call":
		if v.Origin != nil && v.Origin.Target != "" {
			return opaque
		}
		if ad != nil && ad.callCardinality != nil {
			if c, ok := ad.callCardinality(v); ok {
				return c
			}
		}
		return dynamic
	case "id":
		if v.Name == "captured" {
			return opaque
		}
		return dynamic
	}
	return opaque
}

// A captured array declaration is outside the callback's local flow graph.
// Its contents can change before the callback, so suppress an assumed empty
// path instead of inventing either a mutation or a fixed iteration count.
func (s source) enclosingBound(loop *node, name string) string {
	for child, scope := loop, loop.Parent(); scope != nil; child, scope = scope, scope.Parent() {
		switch kind(scope) {
		case "statement_block", "program":
			for _, stmt := range children(scope) {
				if stmt.StartByte() >= child.StartByte() {
					break
				}
				if kind(stmt) != "lexical_declaration" && kind(stmt) != "variable_declaration" {
					continue
				}
				for _, decl := range children(stmt) {
					if s.text(field(decl, "name")) != name {
						continue
					}
					return "captured"
				}
			}
		}
	}
	return ""
}

// Resolve cardinality-preserving Rust iterator views on a named fixture,
// constant range, array literal or string literal. Leave the call itself
// intact for dependency and effect analysis.
func (s source) rustIter(n *node) (string, cardinality) {
	seen := false
	for depth := 0; depth < 8 && kind(n) == "call_expression"; depth++ {
		fn := field(n, "function")
		if kind(fn) != "field_expression" {
			break
		}
		method := s.text(field(fn, "field"))
		argc := len(children(field(n, "arguments")))
		switch method {
		case "copied", "cloned", "enumerate", "rev", "iter", "into_iter", "chars":
			if argc != 0 {
				return "", dynamic
			}
		case "map":
			if argc != 1 {
				return "", dynamic
			}
		default:
			return "", dynamic
		}
		seen = true
		n = unwrapExpr(field(fn, "value"))
	}
	if !seen {
		return "", dynamic
	}
	switch kind(n) {
	case "identifier":
		return s.text(n), dynamic
	case "range_expression":
		if ends := children(n); len(ends) == 2 {
			first, a := ParseInt(s.text(ends[0]))
			last, b := ParseInt(s.text(ends[1]))
			op := s.text(n.Child(1))
			if a && b && (op == ".." || op == "..=") {
				return "", interval(first, last, op == "..=")
			}
		}
		return "", opaque
	case "array_expression":
		return "", sizeClass(int64(len(children(n))))
	case "string_literal", "raw_string_literal":
		if text, ok := (&Value{Kind: "text", Raw: s.text(n)}).StringValue(); ok {
			return "", sizeClass(int64(utf8.RuneCountInString(text)))
		}
	}
	return "", dynamic
}

// Resolve cardinality-preserving .map chains on a JS/TS array literal, local
// binding or enclosing const.
func (s source) jsMapSource(n *node) (string, cardinality) {
	seen := false
	root := n
	for depth := 0; depth < 8 && kind(root) == "call_expression"; depth++ {
		fn := field(root, "function")
		if kind(fn) != "member_expression" || s.text(field(fn, "property")) != "map" {
			break
		}
		if argc := len(children(field(root, "arguments"))); argc < 1 || argc > 2 {
			return "", dynamic
		}
		seen = true
		root = unwrapExpr(field(fn, "object"))
	}
	if !seen {
		return "", dynamic
	}
	switch kind(root) {
	case "identifier":
		name := s.text(root)
		if s.enclosingBound(n, name) == "captured" {
			return "", opaque
		}
		return name, dynamic
	case "array":
		var known int64
		spread := false
		for _, c := range children(root) {
			if kind(c) == "spread_element" {
				spread = true
			} else {
				known++
			}
		}
		if spread && known == 0 {
			return "", opaque
		}
		return "", sizeClass(known)
	}
	return "", dynamic
}

func unwrapExpr(n *node) *node {
	for n != nil {
		switch kind(n) {
		case "parenthesized_expression", "as_expression", "satisfies_expression", "non_null_expression":
			if n.NamedChildCount() > 0 {
				n = n.NamedChild(0)
				continue
			}
		}
		return n
	}
	return n
}

func (f *frame) jsIteration(v *Value, x term) {
	if v.Origin.Target != "" {
		return
	}
	if x.receiver == "Object" && len(v.Args) == 1 && f.vars["Object"] == nil && !slices.Contains(f.u.params, "Object") {
		switch v.Name {
		case "Object.entries", "Object.keys", "Object.values":
			v.iterationBound = iterations(v.Args[0])
		}
	}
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

// RunsInAnother reports whether a test of the file other than t runs the place of
// c whenever it passes. The rows of a declaration are different tests,
// and so are those that call one helper. It is unknown where one of them may run
// it, and where c is in a helper that a test gives to other code, or that other files
// can call, and no test here runs it.
func (t *Test) RunsInAnother(c *Check, file []*Test) (runs, known bool) {
	within := func(o *Test) bool { return o.Path == c.Path && o.Start <= c.Start && c.End <= o.End }
	inTest := slices.ContainsFunc(file, within)
	open := !inTest && (c.ByFiles || t.Path != c.Path)
	for _, o := range file {
		// Other code may call it with arguments that no test shows.
		open = open || o != nil && !o.Skipped && slices.ContainsFunc(o.Handed, func(h Span) bool {
			return h.Path == c.Path && h.Start <= c.Start && c.End <= h.End
		})
		if o == nil || o == t || o.Skipped || inTest && !within(o) {
			continue
		}
		switch runs, known := o.runsPlace(c); {
		case runs:
			return true, true
		case !known:
			open = true
		}
	}
	return false, !open
}

// runsPlace reports whether t runs a check at the place of c each time it passes.
func (t *Test) runsPlace(c *Check) (runs, known bool) {
	if t.bodyControlIncomplete() || len(t.Paths) == 0 {
		return false, false
	}
	has, open := false, false
	for _, own := range t.Checks {
		if own.Span != c.Span {
			continue
		}
		has = true
		some, all := false, !t.MaySkip
		for _, p := range t.Paths {
			switch {
			case !p.passes():
			case !slices.Contains(p.Checks, own):
				all = false
			case p.Unknown || p.Construct || t.unresolvedThrowBefore(p, own):
				open = true
			default:
				some = true
			}
		}
		if some && all {
			return true, true
		}
		open = open || some // a condition that the source does not settle decides
		open = open || slices.ContainsFunc(t.Regions, func(r *Region) bool { return r.MayBe != "" && t.RegionEncloses(r, own) })
	}
	open = open || has && slices.ContainsFunc(t.Paths, func(p *Path) bool { return p.Unknown || p.Construct })
	return false, !open
}

// passes says that no exit of p fails or skips the test.
func (p *Path) passes() bool {
	return !slices.ContainsFunc(p.Exits, func(ex *Exit) bool {
		return ex.Kind == "skip" || (ex.Kind == "fail" || ex.Kind == "throw") && !ex.Caught
	})
}
