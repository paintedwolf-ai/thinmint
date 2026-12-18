package graph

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
