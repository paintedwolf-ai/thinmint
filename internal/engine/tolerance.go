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
	absolute, ok := parseFloatLiteral(c.Operands[2])
	known = known && ok
	var relative float64
	if len(c.Operands) == 4 {
		relative, ok = parseFloatLiteral(c.Operands[3])
		known = known && ok
	}
	if absolute < 0 || relative < 0 {
		return query.False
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
	result := query.False
	within := func(distance, limit float64, included *bool) bool {
		if distance != limit {
			return distance < limit
		}
		if included == nil {
			result = query.Unknown
			return false
		}
		return *included
	}
	accepts := func(candidate float64) bool {
		if candidate == expected {
			return false
		}
		d := math.Abs(candidate - expected)
		return within(d, absolute, c.Limits.Absolute) ||
			len(c.Operands) == 4 && within(d, relative*math.Abs(expected), c.Limits.Relative)
	}
	if accepts(0) {
		return query.True
	}
	for _, arg := range actual.Origin.Arguments {
		if f, ok := parseFloatLiteral(arg); ok && accepts(f) {
			return query.True
		}
	}
	return result
}
