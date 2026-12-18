package graph

import (
	"path/filepath"
	"slices"
	"sort"
)

// Parse loss stays with the declaration that has it. Error recovery is never
// read as valid syntax: a declaration that contains, overlaps or encloses an
// error or missing node is not lowered. A lossy statement outside every
// declaration is opaque setup. It costs only the declarations in its block
// that read a name it may bind, and for Go the declarations of its package.

// lossSetup is a statement outside every declaration that contains loss.
type lossSetup struct {
	site Span
	// Declarations within [start, end) of this file are in scope. A Go
	// package-level statement also reaches the package's other files.
	start, end int
	pkg        string
	names      []string
}

func isLoss(n *node) bool { return n.IsError() || n.IsMissing() }

// lossNodes returns the outermost error and missing nodes under n,
// excluding any benign grammar artifacts exempted by the surface adapter.
func (s source) lossNodes(n *node) []*node {
	ignore := func(*node) bool { return false }
	if s.adapter != nil && s.adapter.ignoreLoss != nil {
		ignore = s.adapter.ignoreLoss
	}
	var out []*node
	var walk func(*node)
	walk = func(n *node) {
		if isLoss(n) {
			if !ignore(n) {
				out = append(out, n)
			}
			return
		}
		if !n.HasError() {
			return
		}
		for i := uint(0); i < n.ChildCount(); i++ {
			walk(n.Child(i))
		}
	}
	walk(n)
	return out
}

// lossSite locates the first loss under a declaration node, or nil.
func (s source) lossSite(n *node) *Span {
	if n == nil || !n.HasError() {
		return nil
	}
	if found := s.lossNodes(n); len(found) > 0 {
		site := s.span(found[0])
		return &site
	}
	return nil
}

func identifierLike(n *node) bool {
	switch kind(n) {
	case "identifier", "simple_identifier", "type_identifier", "shorthand_property_identifier", "shorthand_property_identifier_pattern", "this", "this_expression", "self", "self_expression", "constant", "instance_variable":
		return true
	}
	return false
}

// Fields of a statement that bind names. An empty list binds every
// identifier in the statement.
var bindingFields = map[string][]string{
	"short_var_declaration": {"left"}, "assignment_statement": {"left"}, "var_spec": {"name"}, "const_spec": {"name"},
	"function_declaration": {"name"}, "type_spec": {"name"}, "range_clause": {"left"}, "inc_statement": nil, "dec_statement": nil,
	"variable_declarator": {"name"}, "assignment_expression": {"left"}, "augmented_assignment_expression": {"left"},
	"update_expression": {"argument"}, "generator_function_declaration": {"name"}, "class_declaration": {"name"},
	"abstract_class_declaration": {"name"}, "enum_declaration": {"name"}, "for_in_statement": {"left"},
	"import_statement": nil, "import_alias": nil,
	"assignment": {"left", "target"}, "augmented_assignment": {"left"}, "function_definition": {"name"}, "class_definition": {"name"},
	"for_statement": {"left", "item"}, "as_pattern": {"alias"}, "named_expression": {"name"}, "import_from_statement": nil,
	"global_statement": nil, "nonlocal_statement": nil,
	"let_declaration": {"pattern"}, "const_item": {"name"}, "static_item": {"name"}, "function_item": {"name"},
	"macro_definition": {"name"}, "struct_item": {"name"}, "enum_item": {"name"}, "use_declaration": nil,
	"compound_assignment_expr":   {"left"},
	"local_variable_declaration": {"declarator"}, "enhanced_for_statement": {"name"},
	"import_declaration": nil, "method_declaration": {"name"}, "field_declaration": {"declarator"},
	"property_declaration": {"name"}, "typealias_declaration": {"name"}, "import": nil, "object_declaration": {"name"},
	"using_directive": nil, "foreach_statement": {"left"}, "local_declaration_statement": nil,
	"constructor_declaration": {"name"},
	"method":                  {"name"}, "singleton_method": {"name"}, "class": {"name"}, "module": {"name"}, "operator_assignment": {"left"}, "for": {"pattern"},
	"namespace_use_declaration": nil, "trait_declaration": {"name"},
	"init_declarator": {"declarator"}, "declaration": {"declarator"}, "for_range_loop": {"declarator"},
	"class_specifier": {"name"}, "struct_specifier": {"name"},
	"preproc_include": nil, "preproc_def": {"name"}, "preproc_function_def": {"name"},
}

// boundNames over-approximates the names a statement may bind. Every
// identifier inside an error node counts, since its role is unknown.
func (s source) boundNames(stmt *node) []string {
	seen := map[string]bool{}
	all := func(n *node) {
		traverse(n, func(c *node) bool {
			if identifierLike(c) {
				seen[s.text(c)] = true
			}
			return true
		})
	}
	var walk func(*node)
	walk = func(n *node) {
		if isLoss(n) {
			all(n)
			return
		}
		if fields, ok := bindingFields[kind(n)]; ok {
			if fields == nil {
				all(n)
			}
			for i := uint(0); i < n.ChildCount(); i++ {
				if slices.Contains(fields, n.FieldNameForChild(uint32(i))) {
					all(n.Child(i))
				}
			}
		}
		for i := uint(0); i < n.ChildCount(); i++ {
			walk(n.Child(i))
		}
	}
	walk(stmt)
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// confineLoss assigns each loss in a file to the declarations it can affect
// and records lossy setup. Go declarations keep their reads for package-wide
// setup in other files.
func (s source) confineLoss(root *node, m *module) {
	var losses []*node
	if root.HasError() {
		losses = s.lossNodes(root)
	}
	lossy := len(losses) > 0
	if lossy || s.adapter.packageScoped {
		s.recordReads(root, m.defs)
	}
	if !lossy {
		return
	}
	m.lossy = true
	units := m.defs
	within := func(u *unit, start, end int) bool { return start <= u.head && u.End <= end }
	mark := func(u *unit, site Span) {
		if u.loss == nil {
			u.loss = &site
		}
	}
	encloses := func(n *node) bool {
		for i := range units {
			if within(&units[i], int(n.StartByte()), int(n.EndByte())) {
				return true
			}
		}
		return false
	}
	for _, l := range losses {
		ls, le := int(l.StartByte()), int(l.EndByte())
		site := s.span(l)
		var owner *unit
		for i := range units {
			u := &units[i]
			touches := ls < u.End && u.head < le
			if ls == le {
				touches = u.head < ls && ls <= u.End
			}
			if !touches {
				continue
			}
			mark(u, site)
			if u.head <= ls && le <= u.End && (owner == nil || u.End-u.head < owner.End-owner.head) {
				owner = u
			}
		}
		if owner != nil {
			// A nested declaration shares the lossy scope of its parent.
			for i := range units {
				if within(&units[i], owner.head, owner.End) {
					mark(&units[i], site)
				}
			}
			continue
		}
		stmt := l
		for stmt.Parent() != nil && stmt.Parent().Id() != root.Id() && !encloses(stmt.Parent()) {
			stmt = stmt.Parent()
		}
		parent := stmt.Parent()
		if parent == nil {
			parent = root
		}
		names := s.boundNames(stmt)
		if stmt.Id() == l.Id() {
			markWithin := func(n *node) {
				for i := range units {
					if within(&units[i], int(n.StartByte()), int(n.EndByte())) {
						mark(&units[i], site)
					}
				}
			}
			if l.IsMissing() {
				// A missing delimiter moves the end of the block that
				// holds declarations, so any of them may be misplaced.
				markWithin(parent)
			} else {
				// A stray error ends the statement before it early, and
				// that statement's bindings are as uncertain as its own.
				if near := l.PrevNamedSibling(); near != nil {
					markWithin(near)
					names = append(names, s.boundNames(near)...)
					slices.Sort(names)
					names = slices.Compact(names)
				}
			}
		}
		setup := lossSetup{site: site, start: int(parent.StartByte()), end: int(parent.EndByte()), names: names}
		if s.adapter.packageScoped && parent.Id() == root.Id() {
			setup.pkg = m.pkg
		}
		m.losses = append(m.losses, setup)
	}
}

// goPackage matches the scope discover gives Go declarations.
func (s source) goPackage(root *node) string {
	for _, c := range children(root) {
		if kind(c) == "package_clause" {
			return filepath.Dir(s.path) + ":" + s.text(c)
		}
	}
	return ""
}

// recordReads stores the identifiers each declaration mentions, including
// those of its decorators or attributes.
func (s source) recordReads(root *node, units []unit) {
	type read struct {
		at   int
		name string
	}
	var reads []read
	traverse(root, func(n *node) bool {
		if identifierLike(n) {
			reads = append(reads, read{int(n.StartByte()), s.text(n)})
		}
		return true
	})
	for i := range units {
		u := &units[i]
		first := sort.Search(len(reads), func(k int) bool { return reads[k].at >= u.head })
		seen := map[string]bool{}
		for _, r := range reads[first:] {
			if r.at >= u.End {
				break
			}
			if !seen[r.name] {
				seen[r.name] = true
				u.reads = append(u.reads, r.name)
			}
		}
		sort.Strings(u.reads)
	}
}

func readsAny(reads, names []string) bool {
	for _, name := range names {
		if _, ok := slices.BinarySearch(reads, name); ok {
			return true
		}
	}
	return false
}

// settleLoss applies lossy setup to the declarations that read its names.
// It runs once, after every file is added and before any lowering.
func (idx *Index) settleLoss() {
	idx.settle.Do(func() {
		paths := make([]string, 0, len(idx.files))
		for path := range idx.files {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		packages := map[string][]string{}
		for _, path := range paths {
			if pkg := idx.files[path].pkg; pkg != "" {
				packages[pkg] = append(packages[pkg], path)
			}
		}
		for _, path := range paths {
			for _, setup := range idx.files[path].losses {
				targets := []string{path}
				if setup.pkg != "" {
					targets = packages[setup.pkg]
				}
				for _, target := range targets {
					defs := idx.files[target].defs
					for i := range defs {
						u := &defs[i]
						if u.loss != nil || !readsAny(u.reads, setup.names) {
							continue
						}
						if target == path && (u.head < setup.start || u.End > setup.end) {
							continue
						}
						site := setup.site
						u.loss = &site
					}
				}
			}
		}
	})
}

// ParseLoss counts, for each file with parse loss, the test declarations
// that contain it or read a binding from a lossy statement in that file.
func (idx *Index) ParseLoss() map[string]int {
	idx.settleLoss()
	out := map[string]int{}
	for path, m := range idx.files {
		if m.lossy {
			out[path] += 0
		}
		for i := range m.defs {
			if u := &m.defs[i]; u.test && u.loss != nil {
				out[u.loss.Path]++
			}
		}
	}
	return out
}
