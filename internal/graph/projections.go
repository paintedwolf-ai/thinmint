package graph

import "strings"

// SetDecodedText stores the decoded bytes between one pair of delimiters.
// Raw is the display form, not a string to unescape again.
func (v *Value) SetDecodedText(text string) {
	v.Raw = `"` + text + `"`
	v.decodedText = true
}

// DecodedText requires the adapter's proof, including for an empty literal.
func (v *Value) DecodedText() (string, bool) {
	if v == nil || !v.decodedText || len(v.Raw) < 2 {
		return "", false
	}
	return v.Raw[1 : len(v.Raw)-1], true
}

// ProjectionBase follows only the selected receiver. The index expression
// may depend on a different operation and is not itself projected.
func ProjectionBase(v *Value) *Value {
	if v == nil || v.Unknown || v.Killed || v.Mutated {
		return nil
	}
	if v.Kind == "member" && (len(v.Args) == 1 || v.IndexAccess && len(v.Args) == 2) || v.Kind == "expression" && v.IndexAccess && v.Name == "index" && len(v.Args) == 2 {
		return v.Args[0]
	}
	return nil
}

// SizeOf returns the underlying value of a lowered size projection.
func SizeOf(v *Value) *Value {
	if v == nil || v.Unknown || v.Origin != nil && v.Origin.Target != "" {
		return nil
	}
	return v.SizeInput()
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
	if quote != 34 && quote != 39 && quote != 96 {
		return "", false
	}
	s := strings.ReplaceAll(body, "\\n", "\n")
	return s, !strings.Contains(s, "\\")
}

// NamedField recognizes a record initializer with a field name rather than
// a computed key.
func (v *Value) NamedField() (string, *Value, bool) {
	if v == nil || v.Kind != "pair" || len(v.Args) != 1 || v.Args[0] == nil || v.Name == "" {
		return "", nil, false
	}
	return v.Name, v.Args[0], true
}

// IsASCII reports whether byte, code point and UTF-16 lengths agree.
func IsASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] > 127 {
			return false
		}
	}
	return true
}
