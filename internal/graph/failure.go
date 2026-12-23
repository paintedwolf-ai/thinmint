package graph

import "slices"

// GoResult returns the declared kind of this exact result position. A
// non-nil assertion on its own cannot distinguish an error from a pointer.
func GoResult(v *Value) string {
	if v == nil || v.Origin == nil {
		return ""
	}
	o := v.Origin
	i := slices.Index(o.Results, v)
	if i < 0 || i >= len(o.ResultTypes) {
		return ""
	}
	return o.ResultTypes[i]
}
