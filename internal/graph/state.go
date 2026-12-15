package graph

import "go/token"

// RecordFields accepts only explicitly named fields. Spreads, computed
// names and repeated keys can change which binding is read.
func RecordFields(record *Value) (map[string]*Value, bool) {
	if record.Unknown || record.Killed || record.ShapeKind != RecordLiteral || len(record.Args) == 0 || len(record.Args) > 64 {
		return nil, false
	}
	fields := make(map[string]*Value, len(record.Args))
	for _, p := range record.Args {
		if p.Kind != "pair" || len(p.Args) != 2 {
			return nil, false
		}
		key := p.Args[0]
		name, ok := key.StringValue()
		if !ok {
			// JS property names and Rust field identifiers are syntax, not
			// evaluated variables. Python identifier keys are expressions.
			if key.Kind != "" || Language(record.Path) == "py" || !(token.IsIdentifier(p.Name) || token.IsKeyword(p.Name)) || p.Name != key.Raw {
				return nil, false
			}
			name = p.Name
		}
		if name == "" || name == "__proto__" || fields[name] != nil {
			return nil, false
		}
		fields[name] = p.Args[1]
	}
	return fields, true
}

// RecordField requires the same receiver binding even through aliases.
func RecordField(v, receiver *Value) (string, bool) {
	if v.Unknown || len(v.Args) == 0 || v.Args[0] != receiver {
		return "", false
	}
	if v.ShapeKind == IndexAccess && len(v.Args) == 2 {
		return v.Args[1].StringValue()
	}
	if v.Kind == "member" && len(v.Args) == 1 && Language(v.Path) != "py" {
		return v.Name, true
	}
	return "", false
}
