package graph

import "strings"

// Normalize the standard binary boundary predicates. Extra arguments can
// select an offset or range, so a two-argument relation would be unsound.
func (s source) textBoundary(v term, neg bool) (event, bool) {
	if len(v.args) != 2 || s.lang != "go" && (v.name == "strings.HasPrefix" || v.name == "strings.HasSuffix") {
		return event{}, false
	}
	var kind string
	switch v.name {
	case "strings.HasPrefix", ".startswith", ".startsWith", ".starts_with":
		kind = "prefix"
	case "strings.HasSuffix", ".endswith", ".endsWith", ".ends_with":
		kind = "suffix"
	default:
		return event{}, false
	}
	if neg {
		kind = "not_" + kind
	}
	return event{op: "check", name: kind, args: v.args, expr: v.raw}, true
}
func (s source) boundaryMethod(name string) bool {
	switch s.lang {
	case "js", "ts", "tsx":
		return name == "startsWith" || name == "endsWith"
	case "py":
		return name == "startswith" || name == "endswith"
	case "rs":
		return name == "starts_with" || name == "ends_with"
	}
	return false
}

// TextArgument admits simple line feeds without interpreting other escapes.
// Language-specific raw and interpolated literals require separate handling.
func TextArgument(v *Value) (string, bool) {
	if v == nil || v.Unknown || v.Kind != "text" {
		return "", false
	}
	if s, ok := v.StringValue(); ok {
		return s, true
	}
	raw := v.Raw
	if len(raw) < 2 || len(raw) > 4096 {
		return "", false
	}
	quote := raw[0]
	body := raw[1 : len(raw)-1]
	if raw[len(raw)-1] != quote || strings.ContainsAny(body, "\r"+string(quote)) || strings.Contains(body, "${") {
		return "", false
	}
	if quote == 96 && Language(v.Path) == "go" {
		return body, true
	}
	if quote != 34 && quote != 39 && quote != 96 {
		return "", false
	}
	s := strings.ReplaceAll(body, "\\n", "\n")
	return s, !strings.Contains(s, "\\")
}
