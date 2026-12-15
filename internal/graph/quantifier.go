package graph

// Quantifiers retain the collection and an opaque predicate. Captures and
// effects inside the predicate are not executed or assumed to be pure.
func (s source) quantifier(n, fn *node, depth int) (term, bool) {
	var input, predicate *node
	mode := "all"
	switch s.lang {
	case "py":
		name := s.text(fn)
		if name != "all" && name != "any" {
			return term{}, false
		}
		mode = name
		gen := field(n, "arguments")
		if kind(gen) == "argument_list" && gen.NamedChildCount() == 1 {
			gen = gen.NamedChild(0)
		}
		if kind(gen) != "generator_expression" && kind(gen) != "list_comprehension" {
			return term{}, false
		}
		parts := children(gen)
		if len(parts) != 2 || kind(parts[1]) != "for_in_clause" || kind(field(parts[1], "left")) != "identifier" {
			return term{}, false
		}
		predicate, input = parts[0], field(parts[1], "right")
	case "js", "ts", "tsx":
		if kind(fn) != "member_expression" {
			return term{}, false
		}
		switch s.text(field(fn, "property")) {
		case "every":
		case "some":
			mode = "any"
		default:
			return term{}, false
		}
		args := children(field(n, "arguments"))
		if len(args) != 1 || kind(args[0]) != "arrow_function" && kind(args[0]) != "function_expression" {
			return term{}, false
		}
		input, predicate = field(fn, "object"), args[0]
	case "rs":
		if kind(fn) != "field_expression" {
			return term{}, false
		}
		mode = s.text(field(fn, "field"))
		if mode != "all" && mode != "any" {
			return term{}, false
		}
		iter := field(fn, "value")
		iterFn := field(iter, "function")
		if kind(iterFn) != "field_expression" || len(children(field(iter, "arguments"))) != 0 {
			return term{}, false
		}
		method := s.text(field(iterFn, "field"))
		if method != "iter" && method != "into_iter" {
			return term{}, false
		}
		args := children(field(n, "arguments"))
		if len(args) != 1 || kind(args[0]) != "closure_expression" {
			return term{}, false
		}
		input, predicate = field(iterFn, "value"), args[0]
	case "go":
		if s.text(fn) != "slices.ContainsFunc" {
			return term{}, false
		}
		args := children(field(n, "arguments"))
		if len(args) != 2 || kind(args[1]) != "func_literal" {
			return term{}, false
		}
		mode, input, predicate = "any", args[0], args[1]
	}
	if input == nil || predicate == nil {
		return term{}, false
	}
	collection := s.term(input, depth+1)
	if collection.kind == "id" && (s.lang == "js" || s.lang == "ts" || s.lang == "tsx") {
		collection.name = s.enclosingBound(n, collection.raw)
	}
	return term{at: s.span(n), kind: "quantifier", typ: "bool", name: mode, raw: s.text(n),
		args: []term{collection, {at: s.span(predicate), raw: s.text(predicate)}}}, true
}

// EmptyIteration exposes the same cardinality abstraction as loop paths.
// A symbolic input admits the empty case conditionally.
func EmptyIteration(v *Value) (possible, known bool) {
	switch iterations(v) {
	case dynamic, empty:
		return true, true
	case once, multiple:
		return false, true
	}
	return false, false
}

func (f *frame) shadowedQuantifier(name string) bool {
	switch f.u.lang {
	case "py":
		_, defined := f.p.defs[f.u.scope+"\x00"+name]
		_, imported := f.p.files[f.u.Path].imports[name]
		return defined || imported || f.vars[name] != nil
	case "go":
		return f.vars["slices"] != nil
	}
	return false
}
