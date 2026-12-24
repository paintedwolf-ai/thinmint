package engine

import (
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// surfaceBoolIsNumber reports whether the surface's language rules classify
// booleans as members of an integer/numeric type (e.g. Python bool <: int).
func surfaceBoolIsNumber(surface *language.Surface) bool {
	if surface == nil {
		return false
	}
	for _, kinds := range surface.Rules.ValueTypes {
		if slices.Contains(kinds, "bool") && (slices.Contains(kinds, "integer") || slices.Contains(kinds, "number")) {
			return true
		}
	}
	return false
}

// surfaceUnifiedNumber reports whether the surface has a unified "number" type
// without a separate "float" type (e.g. JavaScript / TypeScript).
func surfaceUnifiedNumber(surface *language.Surface) bool {
	if surface == nil {
		return false
	}
	hasNumber, hasFloat := false, false
	for _, kinds := range surface.Rules.ValueTypes {
		if slices.Contains(kinds, "number") {
			hasNumber = true
		}
		if slices.Contains(kinds, "float") {
			hasFloat = true
		}
	}
	return hasNumber && !hasFloat
}

// normalizedTypeKind maps a type token to a candidate kind. A language with
// one numeric type accepts either form of number. Elsewhere an integer is not
// an instance of the floating-point type.
func normalizedTypeKind(surface *language.Surface, token *graph.Value) string {
	unifiedNum := surfaceUnifiedNumber(surface)
	cleaned := strings.Trim(strings.TrimSpace(token.Raw), "\"'`")
	name := strings.ToLower(cleaned)
	if unifiedNum && token.Kind == "id" {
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
		if unifiedNum {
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
