package graph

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

// NullableLookup models standard lookup contracts. A user-defined method
// with the same signature may have a stronger guarantee.
func NullableLookup(v *Value) bool {
	if v.Kind != "call" || v.Origin == nil || v.Origin.Target != "" || len(v.Args) != 1 {
		return false
	}
	if _, ok := v.Args[0].StringValue(); !ok {
		return false
	}
	if ad := adapterForPath(v.Path); ad != nil && ad.nullableLookup != nil {
		return ad.nullableLookup(v)
	}
	return false
}
