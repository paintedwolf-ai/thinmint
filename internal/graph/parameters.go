package graph

type paramUse uint8

const (
	paramAbsent paramUse = iota
	paramReferenced
	paramOpaque
)

// Some references (template substitutions, deferred callbacks, composite
// receivers) don't produce value edges. Keep a conservative use summary
// before lowering discards that syntax. It never proves an assertion depends
// on a parameter.
func (s source) parameterUses(u *unit, root *node, record string) {
	u.paramUses = make([]paramUse, len(u.params))
	slots := make(map[string]int, len(u.params))
	// A decorator may supply a fixture instead of a named parameter.
	// Destructured and indirect bindings lack a single identifier slot.
	declared := map[string]bool{}
	if record == "" {
		fn := root.Parent()
		if p := field(fn, "parameter"); kind(p) == "identifier" {
			declared[s.text(p)] = true
		}
		for _, p := range children(field(fn, "parameters")) {
			switch kind(p) {
			case "required_parameter", "optional_parameter":
				p = field(p, "pattern")
			case "typed_parameter":
				p = p.NamedChild(0)
			}
			if kind(p) == "identifier" {
				declared[s.text(p)] = true
			}
		}
	}
	for i, name := range u.params {
		if name == "" || record == "" && !declared[name] {
			u.paramUses[i] = paramOpaque
			continue
		}
		if prev, ok := slots[name]; ok {
			u.paramUses[prev], u.paramUses[i] = paramOpaque, paramOpaque
		}
		slots[name] = i
	}
	escaped := false
	traverse(root, func(n *node) bool {
		if escaped {
			return false
		}
		switch kind(n) {
		case "selector_expression":
			if record != "" && kind(field(n, "operand")) == "identifier" && s.text(field(n, "operand")) == record {
				key := record + "." + s.text(field(n, "field"))
				if i, ok := slots[key]; ok {
					if u.paramUses[i] != paramOpaque {
						u.paramUses[i] = paramReferenced
					}
				} else {
					// A method may inspect any field of its receiver.
					escaped = true
				}
				return false
			}
		case "identifier", "shorthand_property_identifier":
			name := s.text(n)
			if record != "" {
				// A whole record passed to a helper, copied to another local,
				// or captured by address can expose every field.
				escaped = name == record
			} else if i, ok := slots[name]; ok && u.paramUses[i] != paramOpaque {
				u.paramUses[i] = paramReferenced
			}
		}
		return true
	})
	if escaped {
		for i := range u.paramUses {
			u.paramUses[i] = paramOpaque
		}
	}
}

// Jest and Vitest consume positional row values in the format string.
// Escaped percent signs and the two row counters consume no argument.
func (s source) titleUses(u *unit, args *node) {
	if s.lang != "js" && s.lang != "ts" && s.lang != "tsx" || args == nil || args.NamedChildCount() == 0 {
		return
	}
	title := args.NamedChild(0)
	if kind(title) != "string" && kind(title) != "template_string" {
		return
	}
	text := s.text(title)
	pos := 0
	for i := 0; i+1 < len(text) && pos < len(u.paramUses); i++ {
		if text[i] != '%' {
			continue
		}
		i++
		switch text[i] {
		case 's', 'd', 'i', 'f', 'j', 'o', 'p':
			if u.paramUses[pos] == paramAbsent {
				u.paramUses[pos] = paramReferenced
			}
			pos++
		}
	}
}
