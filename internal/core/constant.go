package core

import (
	"math"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// litVal represents the statically known value of a literal-only expression.
type litVal struct {
	ok    bool
	kind  string // "bool", "null", "int", "float", "text"
	b     bool
	i     int64
	f     float64
	s     string
	truth bool // truthiness in the expression's language
}

// pyIsConstantTrue implements T405 per 574, 581, 582.9, and 583 for Python.
func pyIsConstantTrue(expr syntax.Node, hasNonLiteralFurtherArg bool) bool {
	return isConstantTrue("py", expr, hasNonLiteralFurtherArg)
}

// isConstantTrue implements T405 per 574, 581, 582.9, and 583 across all five languages:
//  1. Only constants that make the check pass. Truth follows the language
//     (empty [] / {} are truthy in JS/TS/TSX, falsy in Python).
//  2. Conditional expression constant arm counts unless written as `True`/`true`.
//  3. Lone scalar literal is quiet (`assert True`, `assert "msg"`, `assert 1`),
//     EXCEPT lone text/number followed by a non-literal further argument.
//  4. `or` / `||` counts if a truthy constant stands after something that is not constant.
//  5. Any collection literal written out with at least one non-spread entry is true (582.9).
//  6. Literal comparisons match only when both sides have the same kind and are equal/not-equal (583).
func isConstantTrue(lang string, expr syntax.Node, hasNonLiteralFurtherArg bool) bool {
	if !expr.Valid() {
		return false
	}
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

// literalEqual reports whether two literals of the same kind are equal (583).
func literalEqual(lang string, a, b syntax.Node) bool {
	la := evalLiteral(lang, a)
	lb := evalLiteral(lang, b)
	if !la.ok || !lb.ok || la.kind != lb.kind {
		return false
	}
	eq, ok := sameKindEqual(la, lb)
	return ok && eq
}

// literalNotEqual reports whether two literals of the same kind are unequal (583).
func literalNotEqual(lang string, a, b syntax.Node) bool {
	la := evalLiteral(lang, a)
	lb := evalLiteral(lang, b)
	if !la.ok || !lb.ok || la.kind != lb.kind {
		return false
	}
	eq, ok := sameKindEqual(la, lb)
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
			if e.Attr(syntax.AttrSpread) == "" {
				return true
			}
		}
		return false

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
			if !body.Valid() || isBoolTrueLiteral(body) {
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

func isBoolTrueLiteral(n syntax.Node) bool {
	if !n.Valid() || n.Kind() != syntax.Literal {
		return false
	}
	lv := n.Literal()
	return lv.Complete && lv.Form == "bool" && lv.Value == "true"
}

func literalTruthy(lang string, n syntax.Node) bool {
	lv := evalLiteral(lang, n)
	return lv.ok && lv.truth
}

func evalLiteral(lang string, n syntax.Node) litVal {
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
			clean := strings.ReplaceAll(v.Value, "_", "")
			if v.Number == "float" || strings.ContainsAny(clean, ".eE") {
				f, err := strconv.ParseFloat(clean, 64)
				if err != nil || math.IsNaN(f) {
					return litVal{}
				}
				return litVal{ok: true, kind: "float", f: f, truth: f != 0}
			}
			i, err := strconv.ParseInt(clean, 0, 64)
			if err != nil {
				return litVal{}
			}
			return litVal{ok: true, kind: "int", i: i, truth: i != 0}
		}
	case syntax.Collection:
		emptyTruthy := lang == "js" || lang == "ts" || lang == "tsx"
		entries := n.All(syntax.PartEntries)
		if len(entries) == 0 {
			return litVal{ok: true, kind: "collection", truth: emptyTruthy}
		}
		for _, e := range entries {
			if e.Attr(syntax.AttrSpread) == "" {
				return litVal{ok: true, kind: "collection", truth: true}
			}
		}
		return litVal{}
	case syntax.OperatorNode:
		ops := n.Ops()
		args := n.All(syntax.PartOperands)
		// Unary plain minus on a literal number, or unary not on a literal (583).
		if len(ops) == 1 && len(args) == 1 {
			switch ops[0] {
			case syntax.OpNot:
				a := evalLiteral(lang, args[0])
				if !a.ok {
					return litVal{}
				}
				b := !a.truth
				return litVal{ok: true, kind: "bool", b: b, truth: b}
			case syntax.OpNeg:
				a := evalLiteral(lang, args[0])
				if !a.ok {
					return litVal{}
				}
				if a.kind == "int" && a.i != math.MinInt64 {
					return litVal{ok: true, kind: "int", i: -a.i, truth: a.i != 0}
				}
				if a.kind == "float" && !math.IsNaN(a.f) {
					return litVal{ok: true, kind: "float", f: -a.f, truth: a.f != 0}
				}
			}
			return litVal{}
		}
		// 583: Only binary equal or not-equal between two literals of the same kind.
		if len(ops) == 1 && len(args) == 2 {
			isNe := false
			switch ops[0] {
			case syntax.OpEq, syntax.OpSame, syntax.OpLooseEq:
			case syntax.OpNe, syntax.OpNotSame, syntax.OpLooseNe:
				isNe = true
			default:
				return litVal{}
			}
			a := evalLiteral(lang, args[0])
			b := evalLiteral(lang, args[1])
			if !a.ok || !b.ok || a.kind != b.kind || a.kind == "collection" {
				return litVal{}
			}
			eq, ok := sameKindEqual(a, b)
			if !ok {
				return litVal{}
			}
			res := eq
			if isNe {
				res = !eq
			}
			return litVal{ok: true, kind: "bool", b: res, truth: res}
		}
	}
	return litVal{}
}

func sameKindEqual(a, b litVal) (bool, bool) {
	if a.kind != b.kind {
		return false, false
	}
	switch a.kind {
	case "bool":
		return a.b == b.b, true
	case "null":
		return true, true
	case "text":
		return a.s == b.s, true
	case "int":
		return a.i == b.i, true
	case "float":
		if math.IsNaN(a.f) || math.IsNaN(b.f) {
			return false, false
		}
		return a.f == b.f, true
	default:
		return false, false
	}
}
