package graph

import "strings"

// MessageOf recognizes projections on the same binding, not similarly
// spelled expressions from other invocations.
func MessageOf(v, source *Value) bool {
	switch Language(v.Path) {
	case "go":
		return v.Kind == "call" && strings.HasSuffix(v.Name, ".Error") && len(v.Args) == 0 && len(v.Deps) == 1 && v.Deps[0] == source
	case "ts", "tsx", "js":
		return v.Kind == "member" && v.Name == "message" && len(v.Args) == 1 && v.Args[0] == source
	case "py":
		return v.Kind == "call" && v.Name == "str" && len(v.Args) == 1 && v.Args[0] == source
	case "rs":
		return v.Kind == "call" && strings.HasSuffix(v.Name, ".to_string") && len(v.Args) == 0 && len(v.Deps) == 1 && v.Deps[0] == source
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
	switch Language(v.Path) {
	case "js", "ts", "tsx":
		for _, method := range []string{".querySelector", ".getElementById", ".closest", ".getAttribute"} {
			if strings.HasSuffix(v.Name, method) {
				return true
			}
		}
	case "py":
		return strings.HasSuffix(v.Name, ".get")
	}
	return false
}
