package core

import (
	"math/big"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// litVal represents the statically known value of a literal-only expression.
type litVal struct {
	ok    bool
	kind  string // "bool", "null", "int", "float", "text", "collection"
	b     bool
	i     *big.Int
	f     float64
	s     string
	truth bool // truthiness in the expression's language
}

// pyIsConstantTrue implements T405 per 574 and 581 for Python.
func pyIsConstantTrue(expr syntax.Node, hasNonLiteralFurtherArg bool) bool {
	return isConstantTrue("py", expr, hasNonLiteralFurtherArg)
}

// isConstantTrue implements T405 per 574 and 581 across all five languages:
//  1. Only constants that make the check pass. Truth follows the language
//     (empty [] / {} are truthy in JS/TS/TSX, falsy in Python).
//  2. Conditional expression constant arm counts unless written as `True`/`true`.
//  3. Lone scalar literal is quiet (`assert True`, `assert "msg"`, `assert 1`),
//     EXCEPT lone text/number followed by a non-literal further argument.
//  4. `or` / `||` counts if a truthy constant stands after something that is not constant.
//  5. Non-empty literal collections and true comparisons of literals match.
func isConstantTrue(lang string, expr syntax.Node, hasNonLiteralFurtherArg bool) bool {
	if !expr.Valid() {
		return false
	}
	// Lone scalar literal rule (581.3).
	if expr.Kind() == syntax.Literal {
		lv := expr.Literal()
		if !lv.Complete {
			return false
		}
		if !literalTruthy(lang, expr) {
			return false
		}
		if (lv.Form == "text" || lv.Form == "number") && hasNonLiteralFurtherArg {
			return true
		}
		return false
	}
	return exprConstantTrue(lang, expr)
}

// literalEqual reports whether two literal expressions are definitely equal in lang.
func literalEqual(lang string, a, b syntax.Node) bool {
	la := evalLiteral(lang, a)
	lb := evalLiteral(lang, b)
	if !la.ok || !lb.ok {
		return false
	}
	eq, ok := pyLitEqual(la, lb)
	return ok && eq
}

// literalNotEqual reports whether two literal expressions are definitely unequal in lang.
func literalNotEqual(lang string, a, b syntax.Node) bool {
	la := evalLiteral(lang, a)
	lb := evalLiteral(lang, b)
	if !la.ok || !lb.ok {
		return false
	}
	eq, ok := pyLitEqual(la, lb)
	return ok && !eq
}

func exprConstantTrue(lang string, expr syntax.Node) bool {
	if !expr.Valid() {
		return false
	}
	emptyTruthy := lang == "js" || lang == "ts" || lang == "tsx"
	switch expr.Kind() {
	case syntax.Collection:
		entries := expr.All(syntax.PartEntries)
		if len(entries) == 0 {
			return emptyTruthy
		}
		for _, e := range entries {
			if e.Attr(syntax.AttrSpread) != "" {
				return false
			}
			if e.Kind() == syntax.Entry {
				if k := e.One(syntax.PartKey); k.Valid() && !evalLiteral(lang, k).ok {
					return false
				}
				if v := e.One(syntax.PartValue); !v.Valid() || !evalLiteral(lang, v).ok {
					return false
				}
			} else if !evalLiteral(lang, e).ok {
				return false
			}
		}
		return true

	case syntax.Branch:
		arms := expr.All(syntax.PartArms)
		if len(arms) != 2 {
			return false
		}
		for _, arm := range arms {
			body := arm.One(syntax.PartBody)
			if body.Valid() && body.Kind() == syntax.Block {
				items := body.All(syntax.PartItems)
				if len(items) == 1 {
					body = items[0]
				}
			}
			if !body.Valid() {
				continue
			}
			if isBoolTrueLiteral(body) {
				continue
			}
			if lv := evalLiteral(lang, body); lv.ok && lv.truth {
				return true
			}
		}
		return false

	case syntax.OperatorNode:
		ops := expr.Ops()
		operands := expr.All(syntax.PartOperands)
		if len(ops) == 1 && ops[0] == syntax.OpOr && len(operands) >= 2 {
			first := evalLiteral(lang, operands[0])
			if first.ok && first.truth {
				return false
			}
			sawNonConst := !first.ok
			for _, op := range operands[1:] {
				lv := evalLiteral(lang, op)
				if lv.ok && lv.truth && sawNonConst {
					return true
				}
				if !lv.ok {
					sawNonConst = true
				}
			}
			return false
		}
		lv := evalLiteral(lang, expr)
		return lv.ok && lv.truth
	}
	return false
}

func literalTruthy(lang string, n syntax.Node) bool {
	lv := evalLiteral(lang, n)
	return lv.ok && lv.truth
}

func evalLiteral(lang string, n syntax.Node) litVal {
	if !n.Valid() {
		return litVal{}
	}
	if n.Kind() == syntax.Collection {
		emptyTruthy := lang == "js" || lang == "ts" || lang == "tsx"
		entries := n.All(syntax.PartEntries)
		for _, e := range entries {
			if e.Attr(syntax.AttrSpread) != "" {
				return litVal{}
			}
			if e.Kind() == syntax.Entry {
				if k := e.One(syntax.PartKey); k.Valid() && !evalLiteral(lang, k).ok {
					return litVal{}
				}
				if v := e.One(syntax.PartValue); !v.Valid() || !evalLiteral(lang, v).ok {
					return litVal{}
				}
			} else if !evalLiteral(lang, e).ok {
				return litVal{}
			}
		}
		return litVal{ok: true, kind: "collection", truth: len(entries) > 0 || emptyTruthy}
	}
	if n.Kind() == syntax.OperatorNode {
		ops := n.Ops()
		args := n.All(syntax.PartOperands)
		if len(ops) == 1 && len(args) == 1 && ops[0] == syntax.OpNot {
			a := evalLiteral(lang, args[0])
			if !a.ok {
				return litVal{}
			}
			b := !a.truth
			return litVal{ok: true, kind: "bool", b: b, truth: b}
		}
		if len(ops) >= 1 && len(args) == len(ops)+1 && isComparisonOps(ops) {
			allTrue := true
			prev := evalLiteral(lang, args[0])
			if !prev.ok {
				return litVal{}
			}
			for idx, op := range ops {
				cur := evalLiteral(lang, args[idx+1])
				if !cur.ok {
					return litVal{}
				}
				normOp := op
				switch op {
				case syntax.OpSame, syntax.OpLooseEq:
					normOp = syntax.OpEq
				case syntax.OpNotSame, syntax.OpLooseNe:
					normOp = syntax.OpNe
				}
				ok, cmpRes := evalPyCmp(normOp, prev, cur)
				if !ok {
					return litVal{}
				}
				if !cmpRes {
					allTrue = false
				}
				prev = cur
			}
			return litVal{ok: true, kind: "bool", b: allTrue, truth: allTrue}
		}
	}
	return pyEvalLiteral(n)
}

func isBoolTrueLiteral(n syntax.Node) bool {
	if !n.Valid() || n.Kind() != syntax.Literal {
		return false
	}
	lv := n.Literal()
	return lv.Complete && lv.Form == "bool" && lv.Value == "true"
}

func pyLiteralTruthy(n syntax.Node) bool {
	lv := pyEvalLiteral(n)
	return lv.ok && lv.truth
}

func pyEvalLiteral(n syntax.Node) litVal {
	if !n.Valid() {
		return litVal{}
	}
	switch n.Kind() {
	case syntax.Literal:
		v := n.Literal()
		if !v.Complete {
			return litVal{}
		}
		switch v.Form {
		case "bool":
			b := v.Value == "true"
			return litVal{ok: true, kind: "bool", b: b, truth: b}
		case "null":
			return litVal{ok: true, kind: "null", truth: false}
		case "text":
			return litVal{ok: true, kind: "text", s: v.Value, truth: v.Value != ""}
		case "number":
			if v.Number == "float" || strings.ContainsAny(v.Value, ".eE") {
				f, err := strconv.ParseFloat(v.Value, 64)
				if err != nil {
					return litVal{}
				}
				return litVal{ok: true, kind: "float", f: f, truth: f != 0}
			}
			i, ok := parseBigInt(v.Value)
			if !ok {
				return litVal{}
			}
			return litVal{ok: true, kind: "int", i: i, truth: i.Sign() != 0}
		}
	case syntax.Collection:
		entries := n.All(syntax.PartEntries)
		for _, e := range entries {
			if e.Attr(syntax.AttrSpread) != "" {
				return litVal{}
			}
			if e.Kind() == syntax.Entry {
				if k := e.One(syntax.PartKey); k.Valid() && !pyEvalLiteral(k).ok {
					return litVal{}
				}
				if v := e.One(syntax.PartValue); !v.Valid() || !pyEvalLiteral(v).ok {
					return litVal{}
				}
			} else if !pyEvalLiteral(e).ok {
				return litVal{}
			}
		}
		return litVal{ok: true, kind: "collection", truth: len(entries) > 0}
	case syntax.OperatorNode:
		ops := n.Ops()
		args := n.All(syntax.PartOperands)
		if len(ops) == 1 && len(args) == 1 {
			a := pyEvalLiteral(args[0])
			if !a.ok {
				return litVal{}
			}
			switch ops[0] {
			case syntax.OpNot:
				b := !a.truth
				return litVal{ok: true, kind: "bool", b: b, truth: b}
			case syntax.OpNeg:
				if a.kind == "int" {
					neg := new(big.Int).Neg(a.i)
					return litVal{ok: true, kind: "int", i: neg, truth: neg.Sign() != 0}
				}
				if a.kind == "float" {
					f := -a.f
					return litVal{ok: true, kind: "float", f: f, truth: f != 0}
				}
			case syntax.OpPos:
				if a.kind == "int" || a.kind == "float" {
					return a
				}
			}
			return litVal{}
		}
		if len(ops) >= 1 && len(args) == len(ops)+1 && isComparisonOps(ops) {
			allTrue := true
			prev := pyEvalLiteral(args[0])
			if !prev.ok {
				return litVal{}
			}
			for idx, op := range ops {
				cur := pyEvalLiteral(args[idx+1])
				if !cur.ok {
					return litVal{}
				}
				ok, cmpRes := evalPyCmp(op, prev, cur)
				if !ok {
					return litVal{}
				}
				if !cmpRes {
					allTrue = false
				}
				prev = cur
			}
			return litVal{ok: true, kind: "bool", b: allTrue, truth: allTrue}
		}
	}
	return litVal{}
}

func isComparisonOps(ops []syntax.Operator) bool {
	for _, op := range ops {
		switch op {
		case syntax.OpEq, syntax.OpNe, syntax.OpSame, syntax.OpNotSame, syntax.OpLooseEq, syntax.OpLooseNe,
			syntax.OpLt, syntax.OpLe, syntax.OpGt, syntax.OpGe,
			syntax.OpIdentity, syntax.OpNotIdentity:
		default:
			return false
		}
	}
	return true
}

func evalPyCmp(op syntax.Operator, a, b litVal) (bool, bool) {
	// Reject collection equality/ordering here unless needed; keep simple scalars exact.
	if a.kind == "collection" || b.kind == "collection" {
		return false, false
	}
	switch op {
	case syntax.OpEq:
		eq, ok := pyLitEqual(a, b)
		return ok, eq
	case syntax.OpNe:
		eq, ok := pyLitEqual(a, b)
		return ok, !eq
	case syntax.OpIdentity:
		eq, ok := pyLitIdentical(a, b)
		return ok, eq
	case syntax.OpNotIdentity:
		eq, ok := pyLitIdentical(a, b)
		return ok, !eq
	case syntax.OpLt, syntax.OpLe, syntax.OpGt, syntax.OpGe:
		ord, ok := pyLitCompare(a, b)
		if !ok {
			return false, false
		}
		switch op {
		case syntax.OpLt:
			return true, ord < 0
		case syntax.OpLe:
			return true, ord <= 0
		case syntax.OpGt:
			return true, ord > 0
		case syntax.OpGe:
			return true, ord >= 0
		}
	}
	return false, false
}

func pyLitEqual(a, b litVal) (bool, bool) {
	if a.kind == "null" && b.kind == "null" {
		return true, true
	}
	if a.kind == "null" || b.kind == "null" {
		return false, true
	}
	if a.kind == "text" && b.kind == "text" {
		return a.s == b.s, true
	}
	if a.kind == "text" || b.kind == "text" {
		return false, true
	}
	ord, ok := pyLitCompare(a, b)
	return ord == 0, ok
}

func pyLitIdentical(a, b litVal) (bool, bool) {
	if a.kind == "null" && b.kind == "null" {
		return true, true
	}
	if a.kind == "bool" && b.kind == "bool" {
		return a.b == b.b, true
	}
	if a.kind != b.kind {
		return false, true
	}
	// Do not claim `is` for arbitrary ints/floats/strings due to interning rules.
	return false, false
}

func pyLitCompare(a, b litVal) (int, bool) {
	if a.kind == "text" && b.kind == "text" {
		return strings.Compare(a.s, b.s), true
	}
	toFloat := func(v litVal) (float64, bool) {
		switch v.kind {
		case "int":
			f, _ := new(big.Float).SetInt(v.i).Float64()
			return f, true
		case "float":
			return v.f, true
		case "bool":
			if v.b {
				return 1, true
			}
			return 0, true
		}
		return 0, false
	}
	if a.kind == "int" && b.kind == "int" {
		return a.i.Cmp(b.i), true
	}
	af, okA := toFloat(a)
	bf, okB := toFloat(b)
	if !okA || !okB {
		return 0, false
	}
	switch {
	case af < bf:
		return -1, true
	case af > bf:
		return 1, true
	default:
		return 0, true
	}
}

func parseBigInt(s string) (*big.Int, bool) {
	clean := strings.ReplaceAll(s, "_", "")
	i, ok := new(big.Int).SetString(clean, 0)
	return i, ok
}
