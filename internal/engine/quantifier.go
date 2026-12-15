package engine

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func universal(c *graph.Check) query.Truth {
	if len(c.Operands) == 0 || c.Operands[0].Kind != "quantifier" {
		return query.False
	}
	v := c.Operands[0]
	if v.Unknown || len(c.Controls) > 0 {
		return query.Unknown
	}
	positive := true
	switch c.Kind {
	case "truthy":
	case "falsy":
		positive = false
	case "equal", "not_equal":
		if len(c.Operands) != 2 {
			return query.Unknown
		}
		expected, ok := literal(c.Operands[1])
		if !ok || expected.Kind != "bool" {
			return query.Unknown
		}
		positive = (expected.Raw == "true") == (c.Kind == "equal")
	default:
		return query.Unknown
	}
	return truth((v.Name == "all") == positive)
}

func emptyInput(c *graph.Check) query.Truth {
	if len(c.Operands) == 0 || c.Operands[0].Kind != "quantifier" || len(c.Operands[0].Args) != 2 {
		return query.Unknown
	}
	possible, known := graph.EmptyIteration(c.Operands[0].Args[0])
	if !known {
		return query.Unknown
	}
	return truth(possible)
}
