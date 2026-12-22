package engine

import (
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// normalizedTypeKind maps a type token to a candidate kind. A language with
// one numeric type accepts either form of number. Elsewhere an integer is not
// an instance of the floating-point type.
func normalizedTypeKind(lang string, token *graph.Value) string {
	js := lang == "js" || lang == "ts" || lang == "tsx"
	cleaned := strings.Trim(strings.TrimSpace(token.Raw), "\"'`")
	name := strings.ToLower(cleaned)
	if js && token.Kind == "id" {
		switch name {
		case "string", "number", "boolean":
			// A primitive is not an instance of its wrapper class.
			return ""
		}
	}
	switch name {
	case "str", "string":
		return "text"
	case "int", "number", "i32", "i64":
		return "number"
	case "float", "double", "f32", "f64", "float32", "float64":
		if js {
			return ""
		}
		return "float"
	case "list", "array", "vec", "slice":
		return "collection"
	case "dict", "map", "object":
		return "object"
	case "bool", "boolean":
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
