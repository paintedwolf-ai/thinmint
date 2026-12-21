package graph

// ProjectionBase follows only the selected receiver. The index expression
// may depend on a different operation and is not itself projected.
func ProjectionBase(v *Value) *Value {
	if v == nil || v.Unknown || v.Killed {
		return nil
	}
	if v.Kind == "member" && len(v.Args) == 1 || v.Kind == "expression" && v.ShapeKind == IndexAccess && v.Name == "index" && len(v.Args) == 2 {
		return v.Args[0]
	}
	return nil
}

// SizeOf models standard size projections, keeping the original binding.
func SizeOf(v *Value) *Value {
	if v == nil || v.Unknown || v.Origin != nil && v.Origin.Target != "" {
		return nil
	}
	if ad := adapterForPath(v.Path); ad != nil {
		return ad.sizeOf(v)
	}
	return nil
}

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
