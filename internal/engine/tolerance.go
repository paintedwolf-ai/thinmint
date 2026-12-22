package engine

import (
	"math"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func parseFloatLiteral(v *graph.Value) (float64, bool) {
	if v == nil || v.Unknown {
		return 0, false
	}
	if v.Kind == "number" || v.Kind == "float" {
		f, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(v.Raw), "_", ""), 64)
		if err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f, true
		}
	}
	return 0, false
}

func approxSpec(t *graph.Test, c *graph.Check) (actual *graph.Value, expected, absTol, relTol float64, state query.Truth) {
	if c == nil || t.IsIdle(c) || c.Kind == "inert" || len(c.Operands) < 2 {
		return nil, 0, 0, 0, query.False
	}
	if c.Kind == "allclose" {
		if len(c.Operands) < 3 {
			return c.Operands[0], 0, 0, 0, query.Unknown
		}
		exp, ok1 := parseFloatLiteral(c.Operands[1])
		tol, ok2 := parseFloatLiteral(c.Operands[2])
		if !ok1 || !ok2 {
			return c.Operands[0], 0, 0, 0, query.Unknown
		}
		if tol < 0 {
			return c.Operands[0], exp, tol, 0, query.False
		}
		return c.Operands[0], exp, tol, 0, query.True
	}
	if c.Kind != "equal" {
		return nil, 0, 0, 0, query.False
	}
	act, expVal := c.Operands[0], c.Operands[1]
	if expVal.Kind != "call" || expVal.ApproxKind == graph.ApproxNone {
		if act.Kind == "call" && act.ApproxKind != graph.ApproxNone {
			act, expVal = expVal, act
		} else {
			return nil, 0, 0, 0, query.False
		}
	}
	if expVal.ApproxKind == graph.ApproxUnknown || len(expVal.Args) != 3 {
		return act, 0, 0, 0, query.Unknown
	}
	exp, ok1 := parseFloatLiteral(expVal.Args[0])
	if !ok1 {
		return act, 0, 0, 0, query.Unknown
	}
	relArg, absArg := expVal.Args[1], expVal.Args[2]
	hasRel := relArg != nil && relArg.Kind != "null"
	hasAbs := absArg != nil && absArg.Kind != "null"
	if !hasRel && !hasAbs {
		return act, exp, 0, 0, query.Unknown
	}
	if hasRel {
		f, ok := parseFloatLiteral(relArg)
		if !ok {
			return act, exp, 0, 0, query.Unknown
		}
		if f < 0 {
			return act, exp, 0, f, query.False
		}
		relTol = f
	}
	if hasAbs {
		f, ok := parseFloatLiteral(absArg)
		if !ok {
			return act, exp, 0, 0, query.Unknown
		}
		if f < 0 {
			return act, exp, f, relTol, query.False
		}
		absTol = f
	} else if hasRel {
		// pytest.approx retains its default abs=1e-12 when rel is supplied and abs is omitted.
		absTol = 1e-12
	}
	return act, exp, absTol, relTol, query.True
}

func wideTolerance(t *graph.Test, c *graph.Check) query.Truth {
	actual, expected, absTol, relTol, state := approxSpec(t, c)
	if state == query.False {
		return query.False
	}
	if actual == nil || actual.Unknown {
		return query.Unknown
	}
	if actual.Origin == nil || !actual.Origin.Production {
		return query.False
	}
	if state == query.Unknown {
		return query.Unknown
	}
	tol := math.Max(absTol, relTol*math.Abs(expected))
	if tol <= 0 {
		return query.False
	}
	candidates := []float64{0}
	for _, arg := range actual.Origin.Arguments {
		if f, ok := parseFloatLiteral(arg); ok {
			candidates = append(candidates, f)
		}
	}
	for _, cand := range candidates {
		if cand != expected && math.Abs(cand-expected) <= tol {
			return query.True
		}
	}
	return query.False
}
