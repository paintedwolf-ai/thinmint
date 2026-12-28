package engine

import (
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func typeKind(domain graph.TypeDomain) string {
	switch domain {
	case graph.TextDomain:
		return "text"
	case graph.NumberDomain, graph.IntegerOrBoolDomain:
		return "number"
	case graph.FloatDomain:
		return "float"
	case graph.ListDomain:
		return "collection"
	case graph.ObjectDomain:
		return "object"
	case graph.BooleanDomain:
		return "bool"
	}
	return ""
}

func (p constraint) typeMatches(kind string) bool {
	return kind == p.want.Kind || p.boolIsNumber && kind == "bool" && p.want.Kind == "number"
}

// fraction reads a value of a type that is distinct from the integers.
func (x answer) fraction() float64 {
	f, _ := strconv.ParseFloat(x.Raw, 64)
	return f
}

// compareFraction orders a floating-point candidate against an integer that
// binary64 represents exactly.
func (p constraint) compareFraction(x float64, want answer) query.Truth {
	if n := want.int(); n > 1<<53-1 || n < -(1<<53-1) {
		return query.Unknown
	}
	n := float64(want.int())
	switch p.op {
	case "equal":
		return truth(x == n)
	case "not_equal":
		return truth(x != n)
	case "gt":
		return truth(x > n)
	case "ge":
		return truth(x >= n)
	case "lt":
		return truth(x < n)
	case "le":
		return truth(x <= n)
	}
	return query.Unknown
}
