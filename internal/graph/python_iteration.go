package graph

import (
	"slices"
	"strings"
)

// Module collections are mutable outside the local graph. Their initial
// size cannot prove either successor of a loop inside a function.
func (s source) pythonCollections(root *node) []string {
	var names []string
	for _, stmt := range children(root) {
		if kind(stmt) != "expression_statement" || stmt.NamedChildCount() != 1 {
			continue
		}
		assign := stmt.NamedChild(0)
		if kind(assign) != "assignment" || kind(field(assign, "left")) != "identifier" {
			continue
		}
		switch kind(field(assign, "right")) {
		case "list", "dictionary", "tuple", "set":
			names = append(names, s.path+"\x00"+s.text(field(assign, "left")))
		}
	}
	return names
}

// pythonClassifyIteratorCall emits typed iterator semantics directly from the
// parsed Python call AST and local shadow state.
func pythonClassifyIteratorCall(s source, n *node, name string, t *term) {
	switch name {
	case "zip":
		if s.pyShadow["zip"] {
			t.iterKind = IteratorUnknown
			return
		}
		args := children(field(n, "arguments"))
		if len(args) == 0 {
			t.iterKind = IteratorUnknown
			return
		}
		strictMode := "false"
		var pos []int
		for i, arg := range args {
			switch kind(arg) {
			case "list_splat", "dictionary_splat":
				t.iterKind = IteratorUnknown
				return
			case "keyword_argument":
				if s.text(field(arg, "name")) != "strict" {
					t.iterKind = IteratorUnknown
					return
				}
				switch kind(field(arg, "value")) {
				case "true":
					strictMode = "true"
				case "false":
					strictMode = "false"
				default:
					strictMode = "unknown"
				}
			default:
				pos = append(pos, i)
			}
		}
		if len(pos) == 0 {
			t.iterKind = IteratorUnknown
			return
		}
		t.iterArgIndices = pos
		switch strictMode {
		case "true":
			t.iterKind = IteratorStrictZip
		case "false":
			t.iterKind = IteratorShortest
		default:
			t.iterKind = IteratorUnknown
		}
	case "enumerate", "reversed", "iter":
		if s.pyShadow[name] {
			t.iterKind = IteratorUnknown
			return
		}
		args := children(field(n, "arguments"))
		if len(args) == 0 || !positional(args) {
			t.iterKind = IteratorUnknown
			return
		}
		if (name == "reversed" || name == "iter") && len(args) != 1 {
			t.iterKind = IteratorUnknown
			return
		}
		if name == "enumerate" && len(args) > 2 {
			t.iterKind = IteratorUnknown
			return
		}
		t.iterKind = IteratorPreserving
		t.iterArgIndices = []int{0}
	}
}

func (f *frame) pythonIteration(v *Value, x term) {
	if v.Origin.Target != "" {
		if x.iterKind != IteratorNone {
			v.IterKind = IteratorUnknown
		}
		return
	}
	if x.iterKind != IteratorNone {
		if slices.Contains(f.u.params, v.Name) || f.vars[v.Name] != nil || f.p.files[f.u.Path].imports[v.Name] != "" {
			v.IterKind = IteratorUnknown
		} else {
			v.IterKind = x.iterKind
			for _, idx := range x.iterArgIndices {
				if idx >= 0 && idx < len(v.Args) {
					v.IterSources = append(v.IterSources, v.Args[idx])
				}
			}
		}
	}
	if x.receiver != "" && len(v.Args) == 0 {
		switch strings.TrimPrefix(v.Name, x.receiver) {
		case ".items", ".keys", ".values":
			if input := f.vars[x.receiver]; input != nil && input.Kind == "collection" {
				v.iterationBound = iterations(input)
			} else if f.p.globals[f.u.scope+"\x00"+x.receiver] {
				v.iterationBound = opaque
			}
		}
	}
	switch v.Name {
	case ".items", ".keys", ".values":
		if len(v.Args) == 1 {
			input := v.Args[0]
			if input.Kind == "collection" {
				v.iterationBound = iterations(input)
			} else if input.Name == "captured" {
				v.iterationBound = opaque
			}
		}
	case ".split":
		if len(v.Args) == 1 {
			if literal, ok := v.Args[0].StringValue(); ok {
				// Avoid equating Python and Go whitespace for non-ASCII input.
				if strings.IndexFunc(literal, func(r rune) bool { return r > 126 || r < 32 }) < 0 {
					v.iterationBound = sizeClass(int64(len(strings.Fields(literal))))
				}
			}
		}
	case "zip", "enumerate":
		if slices.Contains(f.u.params, v.Name) || f.vars[v.Name] != nil || f.p.files[f.u.Path].imports[v.Name] != "" || len(v.Args) == 0 {
			v.iterationBound = opaque
			return
		}
		if v.Name == "enumerate" {
			if len(v.Args) == 1 {
				v.iterationBound = iterations(v.Args[0])
			}
			return
		}
		// Under ordinary zip semantics the shortest input controls termination.
		// A keyword option (including strict) or unpacking changes the contract.
		for _, arg := range v.Args {
			if arg.Unknown {
				v.iterationBound = opaque
				return
			}
		}
		bound := multiple
		for _, arg := range v.Args {
			switch iterations(arg) {
			case opaque:
				if bound != dynamic {
					bound = opaque
				}
			case dynamic:
				bound = dynamic
			case empty:
				v.iterationBound = empty
				return
			case once:
				if bound == multiple {
					bound = once
				}
			}
		}
		v.iterationBound = bound
	}
}

func pythonRepeatCardinality(a, b *Value) (cardinality, bool) {
	if a == nil || b == nil {
		return 0, false
	}
	var seq *Value
	var mult int64
	if a.Kind == "collection" {
		if n, ok := integer(b); ok {
			seq, mult = a, n
		}
	} else if b.Kind == "collection" {
		if n, ok := integer(a); ok {
			seq, mult = b, n
		}
	}
	if seq == nil {
		return 0, false
	}
	if mult <= 0 {
		return empty, true
	}
	switch iterations(seq) {
	case empty:
		return empty, true
	case once:
		return sizeClass(mult), true
	case multiple:
		return multiple, true
	default:
		return opaque, true
	}
}

func valueHasCallDep(v *Value, depth int) bool {
	if v == nil || depth > 8 {
		return false
	}
	if v.Kind == "call" || v.Origin != nil {
		return true
	}
	for _, a := range v.Args {
		if valueHasCallDep(a, depth+1) {
			return true
		}
	}
	for _, d := range v.Deps {
		if valueHasCallDep(d, depth+1) {
			return true
		}
	}
	return false
}
