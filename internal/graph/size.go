package graph

import "strings"

// SizeOf models standard size projections, keeping the original binding.
func SizeOf(v *Value) *Value {
	if v == nil || v.Unknown || v.Origin != nil && v.Origin.Target != "" {
		return nil
	}
	switch Language(v.Path) {
	case "py", "go":
		if v.Kind == "call" && v.Name == "len" && len(v.Args) == 1 {
			input := v.Args[0]
			if Language(v.Path) == "go" && input.Kind == "call" && (input.Name == "[]rune" || input.Name == "[]byte") && len(input.Args) == 1 {
				return input.Args[0]
			}
			return input
		}
	case "js", "ts", "tsx":
		if v.Kind == "member" && v.Name == "length" && len(v.Args) == 1 {
			return v.Args[0]
		}
	case "rs":
		if v.Kind == "call" && v.Name == ".len" && len(v.Args) == 1 {
			return v.Args[0]
		}
		if v.Kind == "call" && strings.HasSuffix(v.Name, ".len") && len(v.Args) == 0 && len(v.Deps) == 1 {
			return v.Deps[0]
		}
	}
	return nil
}
