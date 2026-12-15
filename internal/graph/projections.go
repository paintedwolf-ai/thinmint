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
