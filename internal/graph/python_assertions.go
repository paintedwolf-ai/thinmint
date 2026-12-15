package graph

import "strings"

// Resolve only explicit NumPy imports. A second definition makes a module
// binding ambiguous even if the first import looked familiar.
func (s source) numpyImports(root *node) map[string]string {
	names := map[string]string{}
	bind := func(key, target string) {
		if _, seen := names[key]; seen {
			target = ""
		}
		names[key] = target
	}
	for _, stmt := range children(root) {
		switch kind(stmt) {
		case "import_statement", "import_from_statement":
			mod := s.text(field(stmt, "module_name"))
			for i := uint(0); i < stmt.ChildCount(); i++ {
				if stmt.FieldNameForChild(uint32(i)) != "name" {
					continue
				}
				v := stmt.Child(i)
				name, alias := s.text(v), s.text(field(v, "alias"))
				if kind(v) == "aliased_import" {
					name = s.text(field(v, "name"))
				}
				if alias == "" {
					alias = name
					if mod == "" {
						alias, _, _ = strings.Cut(name, ".")
						name = alias
					}
				}
				if mod != "" {
					name = mod + "." + name
				}
				bind(alias, name)
			}
		case "function_definition", "class_definition":
			bind(s.text(field(stmt, "name")), "")
		case "expression_statement":
			if a := stmt.NamedChild(0); kind(a) == "assignment" {
				for _, v := range unpack(field(a, "left")) {
					bind(s.text(v), "")
				}
			}
		}
	}
	return names
}

func (b *builder) numpyCheck(name string, args []*node) (event, bool) {
	base, suffix, _ := strings.Cut(name, ".")
	target := b.numpy[base]
	if target == "" || b.shadow[base] {
		return event{}, false
	}
	if suffix != "" {
		target += "." + suffix
	}
	var kindName string
	switch target {
	case "numpy.testing.assert_equal":
		kindName = "numpy_equal"
	case "numpy.testing.assert_array_equal":
		kindName = "array_equal"
	case "numpy.testing.assert_allclose":
		kindName = "allclose"
	default:
		return event{}, false
	}
	// Never substitute exact scalar equality for broadcast, NaN or tolerance
	// semantics. Additional options remain outside scalar replay.
	if len(args) < 2 {
		return event{op: "check", name: "condition"}, true
	}
	for _, a := range args[:2] {
		switch kind(a) {
		case "keyword_argument", "list_splat", "dictionary_splat":
			return event{op: "check", name: "condition"}, true
		}
	}
	return event{op: "check", name: kindName, args: b.terms(args[:2], 0)}, true
}

// A passing Python chain requires each adjacent comparison to succeed.
// Bind the middle expression only once, even if it is an impure call.
func (s source) comparisonChain(n *node) (event, bool) {
	if kind(n) != "comparison_operator" || n.ChildCount() < 5 || n.ChildCount()%2 == 0 || n.ChildCount() > 65 {
		return event{}, false
	}
	e := event{op: "check", name: "chain"}
	for i := uint(0); i < n.ChildCount(); i++ {
		v := n.Child(i)
		if i%2 == 0 {
			e.args = append(e.args, s.term(v, 0))
			continue
		}
		op := map[string]string{"<": "lt", "<=": "le", ">": "gt", ">=": "ge", "==": "equal", "!=": "not_equal"}[s.text(v)]
		if op == "" {
			return event{}, false
		}
		e.names = append(e.names, op)
	}
	return e, true
}
func (f *frame) chainedChecks(e event) {
	left := f.resolve(e.args[0])
	for i, name := range e.names {
		right := f.resolve(e.args[i+1])
		pair := e
		pair.args = e.args[i : i+2]
		pair.name = name
		f.recordCheck(pair, []*Value{left, right})
		left = right
	}
}

// Function-local bindings shadow module imports for the entire function,
// including references before an assignment. Ignore nested scopes.
func (b *builder) pythonLocals(body *node) {
	traverse(body, func(n *node) bool {
		switch kind(n) {
		case "function_definition", "class_definition":
			b.shadow[b.text(field(n, "name"))] = true
			return false
		case "lambda":
			return false
		case "assignment", "augmented_assignment", "for_statement", "named_expression":
			lhs := field(n, "left")
			if lhs == nil {
				lhs = field(n, "name")
			}
			for _, v := range unpack(lhs) {
				b.shadow[b.text(v)] = true
			}
		case "import_statement", "import_from_statement":
			for i := uint(0); i < n.ChildCount(); i++ {
				if n.FieldNameForChild(uint32(i)) != "name" {
					continue
				}
				item := n.Child(i)
				if alias := field(item, "alias"); alias != nil {
					item = alias
				}
				base, _, _ := strings.Cut(b.text(item), ".")
				b.shadow[base] = true
			}
			return false
		case "as_pattern":
			b.shadow[b.text(field(n, "alias"))] = true
		}
		return true
	})
}
