package graph

import "strings"

// Normalize the standard binary boundary predicates. Extra arguments can
// select an offset or range, so a two-argument relation would be unsound.
func (s source) textBoundary(v term, neg bool) (event, bool) {
	if s.adapter.textBoundary == nil {
		return event{}, false
	}
	return s.adapter.textBoundary(v, neg)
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
	if quote == 96 {
		if ad := adapterForPath(v.Path); ad != nil && ad.rawBacktickStrings {
			return body, true
		}
	}
	if quote != 34 && quote != 39 && quote != 96 {
		return "", false
	}
	s := strings.ReplaceAll(body, "\\n", "\n")
	return s, !strings.Contains(s, "\\")
}
