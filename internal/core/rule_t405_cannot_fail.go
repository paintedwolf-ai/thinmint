package core

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// T405 (True constant) finds checks that cannot fail, such as
// `assert len(items) >= 0`, a truthy constant arm in a conditional, a truthy
// constant after `or`/`||`, a non-empty list/tuple (or empty `[]` in JS), or a
// truthy literal followed by a non-literal message argument.
// Quiet on `assert True`, literal-to-literal comparisons, dicts, sets, and shadowed `len`.
var ruleT405 = coreRule{
	id:     "T405",
	title:  "True constant",
	risk:   "The check passes without checking the behavior under test (for a conditional expression, always on the branch where the constant stands).",
	advice: "Replace the constant condition with a check on the computed result.",
	match: func(c *Check) (bool, string) {
		if !c.ConstantTrue {
			return false, ""
		}
		return true, c.ConstantReason
	},
}

// litVal represents the statically known value of a literal-only expression.
type litVal struct {
	ok    bool
	kind  string // "bool", "null", "int", "float", "text"
	b     bool
	i     int64
	f     float64
	s     string
	truth bool
}

// constantTrueForm implements four of the five T405 forms (non-negative len
// checks are handled separately by isNonNegativeLenComparison/isNegativeLenComparison):
//  1. Constant arm of a conditional not written as True/true.
//  2. Truthy constant after a non-constant in `or` / `||`.
//  3. Filled tuple or list (and empty `[]` in JS/TS/TSX). Dictionaries and sets are quiet.
//  4. Lone text or number followed by a non-literal further argument.
//
// Literal-to-literal comparisons are intentionally quiet.
// Returns (true, reason) when the expression matches T405.
func constantTrueForm(lang string, expr syntax.Node, hasNonLiteralFurtherArg bool) (bool, string) {
	if !expr.Valid() || expr.Kind() == syntax.Opaque || expr.Kind() == syntax.Loss || nodeHasLoss(expr) {
		return false, ""
	}
	if expr.Kind() == syntax.Literal {
		lv := expr.Literal()
		if !lv.Complete {
			return false, ""
		}
		if !literalTruthy(lang, expr) {
			return false, ""
		}
		if (lv.Form == "text" || lv.Form == "number") && hasNonLiteralFurtherArg {
			return true, fmt.Sprintf("the %s literal is checked directly before a non-literal message argument", lv.Form)
		}
		return false, ""
	}
	return exprConstantTrueForm(lang, expr)
}

// isNonNegativeLenComparison reports whether expr is `len(x) >= 0` or `0 <= len(x)`
// in Python or Go (caller must verify builtin `len` is not shadowed).
func isNonNegativeLenComparison(lang string, expr syntax.Node) (bool, string) {
	if (lang != "py" && lang != "go") || !expr.Valid() || expr.Kind() != syntax.OperatorNode {
		return false, ""
	}
	ops := expr.Ops()
	args := expr.All(syntax.PartOperands)
	if len(ops) != 1 || len(args) != 2 {
		return false, ""
	}
	if ops[0] == syntax.OpGe && isBuiltinLenCall(args[0]) && isZeroLiteral(args[1]) {
		return true, "len(...) is never negative, so >= 0 always passes"
	}
	if ops[0] == syntax.OpLe && isZeroLiteral(args[0]) && isBuiltinLenCall(args[1]) {
		return true, "len(...) is never negative, so 0 <= len(...) always passes"
	}
	return false, ""
}

func isNegativeLenComparison(lang string, expr syntax.Node) (bool, string) {
	if !expr.Valid() || expr.Kind() != syntax.OperatorNode {
		return false, ""
	}
	ops := expr.Ops()
	args := expr.All(syntax.PartOperands)
	if len(ops) != 1 || len(args) != 2 {
		return false, ""
	}
	if ops[0] == syntax.OpLt && isBuiltinLenCall(args[0]) && isZeroLiteral(args[1]) {
		return true, "len(...) is never negative, so len(...) < 0 can never fail the test"
	}
	if ops[0] == syntax.OpGt && isZeroLiteral(args[0]) && isBuiltinLenCall(args[1]) {
		return true, "len(...) is never negative, so 0 > len(...) can never fail the test"
	}
	return false, ""
}

func isBuiltinLenCall(n syntax.Node) bool {
	if !n.Valid() || n.Kind() != syntax.Call {
		return false
	}
	callee := n.One(syntax.PartCallee)
	return callee.Valid() && callee.Kind() == syntax.Name && callee.Name() == "len"
}

func isZeroLiteral(n syntax.Node) bool {
	if !n.Valid() || n.Kind() != syntax.Literal {
		return false
	}
	v := n.Literal()
	if !v.Complete || v.Form != "number" {
		return false
	}
	clean := strings.ReplaceAll(v.Value, "_", "")
	return clean == "0" || clean == "0.0"
}

func exprConstantTrueForm(lang string, expr syntax.Node) (bool, string) {
	if !expr.Valid() {
		return false, ""
	}
	isJS := isWebLang(lang)
	switch expr.Kind() {
	case syntax.Collection:
		form := expr.Attr(syntax.AttrForm)
		// Dictionaries (map) and sets are quiet. Only tuples and lists stay.
		if form != "list" && form != "tuple" {
			return false, ""
		}
		entries := expr.All(syntax.PartEntries)
		if len(entries) == 0 {
			if isJS && form == "list" {
				return true, "an empty array literal is always truthy in JavaScript"
			}
			return false, ""
		}
		for _, e := range entries {
			if e.Kind() == syntax.Entry && e.Attr(syntax.AttrSpread) == "" {
				return true, fmt.Sprintf("a non-empty %s literal is always truthy", form)
			}
		}
		return false, ""

	case syntax.Branch:
		arms := expr.All(syntax.PartArms)
		if len(arms) != 2 {
			return false, ""
		}
		for idx, arm := range arms {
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
				side := "else"
				if idx == 0 {
					side = "then"
				}
				return true, fmt.Sprintf("the %s side is a truthy constant (%s), so this branch always passes", side, body.Tree().Source(body.Span()))
			}
		}
		return false, ""

	case syntax.OperatorNode:
		ops := expr.Ops()
		operands := expr.All(syntax.PartOperands)
		if len(ops) == 1 && ops[0] == syntax.OpOr && len(operands) >= 2 {
			first := evalLiteral(lang, operands[0])
			if first.ok && first.truth {
				return false, ""
			}
			sawNonConst := !first.ok
			for _, op := range operands[1:] {
				lv := evalLiteral(lang, op)
				if lv.ok && lv.truth && sawNonConst {
					return true, fmt.Sprintf("the truthy constant %s after 'or'/'||' makes the whole condition pass", op.Tree().Source(op.Span()))
				}
				if !lv.ok {
					sawNonConst = true
				}
			}
			return false, ""
		}
	}
	return false, ""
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
		form := n.Attr(syntax.AttrForm)
		if form != "list" && form != "tuple" {
			return litVal{}
		}
		isJS := isWebLang(lang)
		entries := n.All(syntax.PartEntries)
		if len(entries) == 0 {
			if isJS && form == "list" {
				return litVal{ok: true, kind: "collection", truth: true}
			}
			return litVal{ok: true, kind: "collection", truth: false}
		}
		for _, e := range entries {
			if e.Kind() == syntax.Entry && e.Attr(syntax.AttrSpread) == "" {
				return litVal{ok: true, kind: "collection", truth: true}
			}
		}
		return litVal{}
	case syntax.OperatorNode:
		ops := n.Ops()
		args := n.All(syntax.PartOperands)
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
		}
	}
	return litVal{}
}
