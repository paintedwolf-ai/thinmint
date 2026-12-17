package graph

import (
	"path/filepath"
	"slices"
	"strings"
)

// Membership connects a lookup in a callee to a declared collection.
// The lookup can be one branch of a larger, otherwise opaque predicate.
type Membership struct {
	Collection, Lookup Span
}

type probe struct {
	name string
	site Span
}

// Index declarations separately from functions so a similarly named local,
// import or ambiguous declaration cannot supply an identity.
func (s source) collections(root *node) map[string]Span {
	out := map[string]Span{}
	scope := s.path
	add := func(id, value *node, ok bool) {
		if kind(id) != "identifier" {
			return
		}
		key := scope + "\x00" + s.text(id)
		if _, dup := out[key]; dup || !ok || value == nil {
			out[key] = Span{}
			return
		}
		out[key] = s.span(id)
	}
	for _, stmt := range children(root) {
		// A lossy statement may bind any name it mentions.
		if stmt.HasError() {
			if kind(stmt) == "package_clause" {
				return nil
			}
			for _, name := range s.boundNames(stmt) {
				out[scope+"\x00"+name] = Span{}
			}
			continue
		}
		if kind(stmt) == "export_statement" {
			stmt = field(stmt, "declaration")
		}
		switch kind(stmt) {
		case "package_clause":
			scope = filepath.Dir(s.path) + ":" + s.text(stmt)
		case "var_declaration":
			traverse(stmt, func(n *node) bool {
				if kind(n) != "var_spec" {
					return true
				}
				values := unpack(field(n, "value"))
				if len(values) == 1 {
					add(field(n, "name"), values[0], kind(field(values[0], "type")) == "map_type")
				}
				return false
			})
		case "expression_statement":
			if s.lang != "py" || stmt.NamedChildCount() != 1 {
				continue
			}
			assignment := stmt.NamedChild(0)
			if kind(assignment) == "assignment" {
				v := field(assignment, "right")
				add(field(assignment, "left"), v, slices.Contains([]string{"set", "list", "dictionary", "tuple"}, kind(v)))
			}
		case "lexical_declaration":
			for _, decl := range children(stmt) {
				v := field(decl, "value")
				for kind(v) == "as_expression" && v.NamedChildCount() > 0 {
					v = v.NamedChild(0)
				}
				add(field(decl, "name"), v, kind(v) == "array")
			}
		case "const_item", "static_item":
			v := field(stmt, "value")
			add(field(stmt, "name"), v, kind(v) == "array_expression")
		}
	}
	return out
}

func (p *program) collection(u *unit, name string) Span {
	m := p.files[u.Path]
	path, symbol := u.scope, name
	if binding, ok := m.imports[name]; ok {
		if u.lang == "go" {
			return Span{}
		}
		base, sym, ok := strings.Cut(binding, "\x00")
		if !ok || sym == "*" {
			return Span{}
		}
		path = ""
		for _, ext := range []string{"", ".js", ".ts", ".tsx", ".jsx", "/index.js", "/index.ts"} {
			candidate := base + ext
			dep, exists := p.files[candidate]
			if !exists {
				continue
			}
			if path != "" {
				return Span{}
			}
			path, symbol = candidate, sym
			if dep.exports != nil {
				symbol = dep.exports[sym]
			}
		}
	}
	return p.collections[path+"\x00"+symbol]
}

func (f *frame) iteration(e event, input *Value) *Span {
	if e.expr != "items" || input.Unknown || input.Kind != "id" || input.Span != e.args[0].at || slices.Contains(f.u.params, input.Raw) {
		return nil
	}
	decl := f.p.collection(f.u, input.Raw)
	if decl.Path == "" {
		return nil
	}
	f.dependOn(decl.Path)
	return &decl
}

func (f *frame) dependOn(path string) {
	if !slices.Contains(f.test.Dependencies, path) {
		f.test.Dependencies = append(f.test.Dependencies, path)
	}
}

func (f *frame) lookup(target *unit, o *Operation) *Membership {
	if target.probe == nil || len(o.Arguments) != 1 || !o.Production {
		return nil
	}
	decl := f.p.collection(target, target.probe.name)
	if decl.Path == "" {
		return nil
	}
	f.dependOn(decl.Path)
	return &Membership{Collection: decl, Lookup: target.probe.site}
}
