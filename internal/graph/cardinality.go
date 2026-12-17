package graph

import (
	"strconv"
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

func sizeClass(n int64) cardinality {
	if n <= 0 {
		return empty
	}
	if n == 1 {
		return once
	}
	return multiple
}

// A helper with an unconditional return can expose its result's bounds.
// Never infer a bound from an argument alone or pick a branch at a join.
func captureLoopBound(v *Value, returns []*Value, body []event) {
	v.iterationBound = opaque
	if len(returns) != 1 || len(body) == 0 || body[len(body)-1].op != "return" {
		return
	}
	for _, e := range body[:len(body)-1] {
		if e.op != "bind" && e.op != "write" {
			return
		}
	}
	v.iterationBound = iterations(returns[0])
}

func integer(v *Value) (int64, bool) {
	return evalInteger(v, 0)
}

func evalInteger(v *Value, depth int) (int64, bool) {
	if v == nil || v.Unknown || depth > 8 {
		return 0, false
	}
	if v.Kind == "number" {
		n, err := strconv.ParseInt(v.Raw, 10, 64)
		return n, err == nil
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
	lang := Language(v.Path)
	switch v.Kind {
	case "collection":
		// A Go array can be nonempty without any initializer elements.
		if lang == "go" && v.Name != "" {
			if n, err := strconv.ParseInt(v.Name, 0, 64); err == nil {
				return sizeClass(n)
			}
			return opaque
		}
		return sizeClass(int64(len(v.Args)))
	case "number":
		if lang == "go" {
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
		// Opaque calls can use a range to select the visited elements.
		// Without a transfer, neither a missing bound nor a supplied
		// interval establishes the cardinality of that selection.
		if lang == "rs" && v.MemberCall {
			for _, arg := range v.Args {
				if arg.Unknown || arg.Kind == "interval" {
					return opaque
				}
			}
		}
		// A variadic expansion might supply no elements. Explicit append
		// arguments contribute one element each, even to an empty slice.
		if lang == "go" && v.Name == "append" && len(v.Args) > 1 {
			if v.Args[len(v.Args)-1].Unknown {
				return opaque
			}
			if len(v.Args) > 2 || iterations(v.Args[0]) != empty {
				return multiple
			}
			return once
		}
		if lang == "py" && v.Name == "range" {
			if len(v.Args) < 1 || len(v.Args) > 2 {
				return opaque
			}
			last, ok := integer(v.Args[len(v.Args)-1])
			if !ok {
				return dynamic
			}
			if len(v.Args) == 1 {
				return sizeClass(last)
			}
			first, ok := integer(v.Args[0])
			if !ok {
				return dynamic
			}
			return interval(first, last, false)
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

// Resolve only cardinality-preserving iterator views on a named fixture.
// Leave the call itself intact for dependency and effect analysis.
func (s source) iterSource(n *node) string {
	for depth := 0; depth < 8 && kind(n) == "call_expression"; depth++ {
		fn := field(n, "function")
		if kind(fn) != "field_expression" || len(children(field(n, "arguments"))) != 0 {
			break
		}
		n = field(fn, "value")
		switch s.text(field(fn, "field")) {
		case "copied", "cloned", "enumerate":
			continue
		case "iter", "chars":
			if kind(n) == "identifier" {
				return s.text(n)
			}
		}
		break
	}
	return ""
}
