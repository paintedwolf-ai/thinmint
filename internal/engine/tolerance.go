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

func wideTolerance(t *graph.Test, c *graph.Check) query.Truth {
	if c == nil || t.IsIdle(c) {
		return query.False
	}
	// An unmodeled assertion may apply a tolerance of its own.
	if c.Kind == "condition" {
		return query.Unknown
	}
	if c.Kind != "allclose" {
		return query.False
	}
	if len(c.Operands) != 3 && len(c.Operands) != 4 {
		return query.Unknown
	}
	actual := c.Operands[0]
	expected, known := parseFloatLiteral(c.Operands[1])
	delta, ok := parseFloatLiteral(c.Operands[2])
	known = known && ok
	if delta < 0 {
		return query.False
	}
	if len(c.Operands) == 4 {
		relative, ok := parseFloatLiteral(c.Operands[3])
		if relative < 0 {
			return query.False
		}
		known = known && ok
		delta = math.Max(delta, relative*math.Abs(expected))
	}
	if actual == nil || actual.Unknown {
		return query.Unknown
	}
	if actual.Origin == nil || !actual.Origin.Production {
		return query.False
	}
	if !known {
		return query.Unknown
	}
	accepts := func(candidate float64) bool {
		return candidate != expected && math.Abs(candidate-expected) <= delta
	}
	if accepts(0) {
		return query.True
	}
	for _, arg := range actual.Origin.Arguments {
		if f, ok := parseFloatLiteral(arg); ok && accepts(f) {
			return query.True
		}
	}
	return query.False
}
