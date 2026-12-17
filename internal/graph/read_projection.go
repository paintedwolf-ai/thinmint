package graph

import (
	"slices"
	"strings"
)

// A text projection answers a smaller question than a transfer summary.
// Every explicit value return must trace to the same text input. This
// never grants purity, totality or a claim about the contents of a slice.
type readProjection struct {
	locals  map[string]term
	returns []term
}

func (s source) projectText(body *node, params []string) *readProjection {
	if kind(body) != "statement_block" || body.EndByte()-body.StartByte() > 8192 || body.HasError() {
		return nil
	}
	names := map[string]*node{}
	for _, name := range params {
		names[name] = nil
	}
	locals := map[string]*node{}
	var returns []*node
	invalid := map[string]bool{}
	traverse(body, func(n *node) bool {
		switch kind(n) {
		case "arrow_function", "function_declaration", "function_expression", "method_definition":
			// A nested function may write a captured binding, but its returns
			// are not returns from this function.
			traverse(n, func(x *node) bool {
				switch kind(x) {
				case "assignment_expression", "augmented_assignment_expression", "update_expression":
					invalid[s.text(x.NamedChild(0))] = true
				}
				return true
			})
			return false
		case "variable_declarator":
			id := field(n, "name")
			if kind(id) != "identifier" {
				return true
			}
			name := s.text(id)
			if _, exists := names[name]; exists {
				invalid[name] = true
			}
			names[name] = id
			if n.Parent().Parent().Id() == body.Id() {
				locals[name] = field(n, "value")
			}
		case "assignment_expression", "augmented_assignment_expression", "update_expression":
			name := s.text(n.NamedChild(0))
			// A splice loop can introduce other data. Retain only the origin
			// of the surviving slices, never provenance for an arbitrary write.
			if kind(n) != "assignment_expression" || !s.splice(field(n, "right"), name) {
				invalid[name] = true
			}
		case "return_statement":
			returns = append(returns, n.NamedChild(0))
			return false
		}
		return true
	})
	if len(returns) == 0 || len(returns) > 16 {
		return nil
	}
	for _, name := range params {
		if invalid[name] {
			return nil
		}
	}
	r := &readProjection{locals: map[string]term{}}
	// Keep only local bindings reached from returns.
	var index func(term)
	index = func(t term) {
		if t.kind == "id" {
			if decl := locals[t.raw]; decl != nil && !invalid[t.raw] && decl.EndByte() <= uint(t.at.Start) {
				delete(locals, t.raw)
				v := s.term(decl, 0)
				r.locals[t.raw] = v
				index(v)
			}
		}
		for _, arg := range t.args {
			index(arg)
		}
	}
	for _, n := range returns {
		t := s.term(n, 0)
		if t.kind != "call" && t.kind != "id" && t.kind != "expression" {
			return nil
		}
		index(t)
		r.returns = append(r.returns, t)
	}
	return r
}

func (s source) splice(n *node, name string) bool {
	if kind(n) != "binary_expression" || s.text(field(n, "operator")) != "+" {
		return false
	}
	l := field(n, "left")
	if kind(l) != "binary_expression" || s.text(field(l, "operator")) != "+" {
		return false
	}
	for i, part := range []*node{field(l, "left"), field(n, "right")} {
		fn := field(part, "function")
		if kind(fn) != "member_expression" || s.text(field(fn, "object")) != name || s.text(field(fn, "property")) != "slice" {
			return false
		}
		a := children(field(part, "arguments"))
		if i == 0 && (len(a) != 2 || s.text(a[0]) != "0") || i == 1 && len(a) != 1 {
			return false
		}
	}
	return true
}

// A lexical fixture is available to a nested callback only when the
// nearest enclosing declaration is an earlier const initialization.
func (s source) captures(n *node, params []string) map[string]term {
	var out map[string]term
	seen := map[string]bool{}
	for _, p := range params {
		seen[p] = true
	}
	budget := 512
	for a := n.Parent(); a != nil; a = a.Parent() {
		budget--
		if budget < 0 {
			return out
		}
		if kind(a) == "arrow_function" || kind(a) == "function_expression" {
			for _, name := range s.params(a) {
				seen[name] = true
			}
			seen[s.text(field(a, "parameter"))] = true
		}
		if kind(a) != "statement_block" && kind(a) != "program" {
			continue
		}
		budget -= int(a.NamedChildCount())
		if budget < 0 {
			return out
		}
		for _, stmt := range children(a) {
			if kind(stmt) != "lexical_declaration" {
				continue
			}
			budget -= int(stmt.NamedChildCount())
			if budget < 0 {
				return out
			}
			for _, decl := range children(stmt) {
				name := s.text(field(decl, "name"))
				if seen[name] {
					continue
				}
				seen[name] = true
				init := field(decl, "value")
				if kind(init) != "call_expression" || s.text(stmt.Child(0)) != "const" || decl.EndByte() > n.StartByte() {
					continue
				}
				if out == nil {
					out = map[string]term{}
				}
				if s.bindings.captured == nil {
					s.bindings.captured = map[uint]term{}
				}
				key := init.StartByte()
				value, ok := s.bindings.captured[key]
				if !ok {
					value = s.term(init, 0)
					s.bindings.captured[key] = value
				}
				out[name] = value
				if len(out) >= 64 {
					return out
				}
			}
		}
	}
	return out
}

type readFrame struct {
	*frame
	locals    map[string]term
	remaining *int
	depth     int
}

func (f *frame) project(target *unit, v *Value) {
	if target.loss != nil || target.projection == nil || len(v.Args) != len(target.params) || len(v.Args) > 64 {
		return
	}
	budget := 256
	r := readFrame{frame: f, remaining: &budget}
	v.Reads = r.invoke(target, v.Args)
}

func (r readFrame) invoke(u *unit, args []*Value) []Read {
	if u.loss != nil || r.depth >= 8 || u.projection == nil || len(args) != len(u.params) {
		return nil
	}
	sub := readFrame{frame: &frame{analysis: r.analysis, u: u, vars: map[string]*Value{}}, locals: u.projection.locals, remaining: r.remaining, depth: r.depth + 1}
	for i, p := range u.params {
		sub.vars[p] = args[i]
	}
	var reads []Read
	for i, out := range u.projection.returns {
		x := sub.value(out)
		if len(x.Reads) == 0 || i > 0 && !slices.Equal(x.Reads, reads) {
			return nil
		}
		reads = x.Reads
	}
	if !slices.Contains(r.test.Dependencies, u.Path) {
		r.test.Dependencies = append(r.test.Dependencies, u.Path)
	}
	return reads
}

func (r readFrame) value(t term) *Value {
	*r.remaining--
	if *r.remaining < 0 {
		return &Value{Unknown: true}
	}
	if t.kind == "id" {
		if x := r.vars[t.raw]; x != nil {
			return x
		}
		if local, ok := r.locals[t.raw]; ok {
			r.vars[t.raw] = &Value{Unknown: true}
			r.vars[t.raw] = r.value(local)
			return r.vars[t.raw]
		}
	}
	v := &Value{Span: t.at, Kind: t.kind, Name: t.name, Raw: t.raw, Unknown: t.kind == ""}
	for _, arg := range t.args {
		if *r.remaining <= 0 {
			return &Value{Unknown: true}
		}
		v.Args = append(v.Args, r.value(arg))
	}
	if v.Kind == "call" {
		if target := r.callTarget(v); target != nil {
			v.Reads = r.invoke(target, v.Args)
		} else if src, site := r.directRead(v); src != "" {
			v.Reads = []Read{{site, src}}
		}
	}
	propagateReads(v)
	return v
}

func (f *frame) rememberReads(v *Value) {
	for _, read := range v.Reads {
		if !slices.Contains(f.test.Dependencies, read.Source) {
			f.test.Dependencies = append(f.test.Dependencies, read.Source)
		}
	}
}

func (f *frame) capturedReads(v *Value) {
	if x, ok := f.u.captured[v.Raw]; ok {
		budget := 256
		r := readFrame{frame: &frame{analysis: f.analysis, u: f.u, vars: map[string]*Value{}}, remaining: &budget}
		v.Reads = r.value(x).Reads
		f.rememberReads(v)
	}
}

func (f *frame) directRead(v *Value) (string, Span) {
	if v.Origin != nil && v.Origin.Target != "" {
		return "", Span{}
	}
	alias, _, _ := strings.Cut(v.Name, ".")
	if alias != "" && (f.vars[alias] != nil || slices.Contains(f.u.params, alias)) {
		return "", Span{}
	}
	return trackedRead(v, f.p.tracked)
}
