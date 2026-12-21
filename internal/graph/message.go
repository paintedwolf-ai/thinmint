package graph

import "strings"

// MessageOf recognizes projections on the same binding, not similarly
// spelled expressions from other invocations.
func MessageOf(v, source *Value) bool {
	if ad := adapterForPath(v.Path); ad != nil {
		return ad.messageOf(v, source)
	}
	return false
}

// SameView requires the same conversion, binding and effect epoch.
func SameView(x, y *Value) bool {
	return x == y || x.textView && y.textView && x.epoch == y.epoch && x.Args[0] == y.Args[0] && !x.Args[0].Unknown
}

// NullableLookup reports whether v is a proven standard nullable lookup
// (for example Python dict.get on a mapping receiver or a DOM query on an
// unshadowed document or DOM element). Unresolved receivers and custom
// user-defined methods abstain.
func NullableLookup(v *Value) bool {
	if v == nil || v.Kind != "call" || v.Origin == nil || len(v.Args) != 1 {
		return false
	}
	if v.Origin.Target != "" && !strings.HasPrefix(v.Origin.Target, "ambient:") {
		return false
	}
	if _, ok := v.Args[0].StringValue(); !ok {
		return false
	}
	return v.LookupKind == LookupNullable
}
