package engine

import (
	"math"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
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

// approximation is a comparison that accepts a range of values around expected.
type approximation struct {
	actual   *graph.Value
	expected float64
	accepts  func(float64) bool
}

func withinDelta(expected, delta float64) func(float64) bool {
	return func(v float64) bool { return math.Abs(v-expected) <= delta }
}

// allcloseSpec reads an approximate check. The variant gives the unit of its
// tolerance: a distance, a percentage of expected, or decimal places.
func allcloseSpec(c *graph.Check) (approximation, query.Truth) {
	a := approximation{actual: c.Operands[0]}
	if len(c.Operands) < 3 {
		return a, query.Unknown
	}
	expected, ok1 := parseFloatLiteral(c.Operands[1])
	tol, ok2 := parseFloatLiteral(c.Operands[2])
	if !ok1 || !ok2 {
		return a, query.Unknown
	}
	a.expected = expected
	if tol < 0 {
		return a, query.False
	}
	switch c.Variant {
	case "":
		a.accepts = withinDelta(expected, tol)
	case frameworks.Percent:
		a.accepts = withinDelta(expected, math.Abs(expected)*tol/100)
	case frameworks.DecimalPlaces:
		if tol != math.Trunc(tol) || tol > 15 {
			return a, query.Unknown
		}
		scale := math.Pow(10, tol)
		a.accepts = func(v float64) bool {
			return math.RoundToEven(v*scale) == math.RoundToEven(expected*scale)
		}
	default:
		return a, query.Unknown
	}
	return a, query.True
}

func approxSpec(t *graph.Test, c *graph.Check) (approximation, query.Truth) {
	if c == nil || t.IsIdle(c) || c.Kind == "inert" || len(c.Operands) < 2 {
		return approximation{}, query.False
	}
	if c.Kind == "allclose" {
		return allcloseSpec(c)
	}
	if c.Kind != "equal" {
		return approximation{}, query.False
	}
	act, expVal := c.Operands[0], c.Operands[1]
	if expVal.Kind != "call" || expVal.ApproxKind == graph.ApproxNone {
		if act.Kind == "call" && act.ApproxKind != graph.ApproxNone {
			act, expVal = expVal, act
		} else {
			return approximation{}, query.False
		}
	}
	a := approximation{actual: act}
	if expVal.ApproxKind == graph.ApproxUnknown || len(expVal.Args) != 3 {
		return a, query.Unknown
	}
	exp, ok1 := parseFloatLiteral(expVal.Args[0])
	if !ok1 {
		return a, query.Unknown
	}
	a.expected = exp
	relArg, absArg := expVal.Args[1], expVal.Args[2]
	hasRel := relArg != nil && relArg.Kind != "null"
	hasAbs := absArg != nil && absArg.Kind != "null"
	if !hasRel && !hasAbs {
		return a, query.Unknown
	}
	var absTol, relTol float64
	if hasRel {
		f, ok := parseFloatLiteral(relArg)
		if !ok {
			return a, query.Unknown
		}
		if f < 0 {
			return a, query.False
		}
		relTol = f
	}
	if hasAbs {
		f, ok := parseFloatLiteral(absArg)
		if !ok {
			return a, query.Unknown
		}
		if f < 0 {
			return a, query.False
		}
		absTol = f
	} else if hasRel {
		// pytest.approx retains its default abs=1e-12 when rel is supplied and abs is omitted.
		absTol = 1e-12
	}
	a.accepts = withinDelta(exp, math.Max(absTol, relTol*math.Abs(exp)))
	return a, query.True
}

func wideTolerance(t *graph.Test, c *graph.Check) query.Truth {
	// An unmodeled assertion may apply a tolerance of its own.
	if c != nil && c.Kind == "condition" && !t.IsIdle(c) {
		return query.Unknown
	}
	a, state := approxSpec(t, c)
	if state == query.False {
		return query.False
	}
	if a.actual == nil || a.actual.Unknown {
		return query.Unknown
	}
	if a.actual.Origin == nil || !a.actual.Origin.Production {
		return query.False
	}
	if state == query.Unknown {
		return query.Unknown
	}
	candidates := []float64{0}
	for _, arg := range a.actual.Origin.Arguments {
		if f, ok := parseFloatLiteral(arg); ok {
			candidates = append(candidates, f)
		}
	}
	for _, cand := range candidates {
		if cand != a.expected && a.accepts(cand) {
			return query.True
		}
	}
	return query.False
}
