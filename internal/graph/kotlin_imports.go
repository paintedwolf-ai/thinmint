package graph

import (
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

type kotlinImport struct {
	owner  string
	member string
}

type kotlinImportIndex struct {
	pkg          string
	imports      map[string]kotlinImport
	wildcards    []string
	localTypes   map[string]bool
	localFuncs   map[string]bool
	localMethods map[string]bool
}

func kotlinUnwrapName(raw string) string {
	return strings.Trim(raw, "`")
}

func (s source) buildKotlinImports(root *node) *kotlinImportIndex {
	idx := &kotlinImportIndex{
		imports:      map[string]kotlinImport{},
		localTypes:   map[string]bool{},
		localFuncs:   map[string]bool{},
		localMethods: map[string]bool{},
	}
	bindImport := func(localName, owner, member string) {
		if localName == "" {
			return
		}
		if prev, exists := idx.imports[localName]; exists && (prev.owner != owner || prev.member != member) {
			idx.imports[localName] = kotlinImport{}
			return
		}
		idx.imports[localName] = kotlinImport{owner: owner, member: member}
	}

	for _, stmt := range children(root) {
		switch kind(stmt) {
		case "package_header":
			for _, c := range children(stmt) {
				if kind(c) == "qualified_identifier" || kind(c) == "identifier" {
					idx.pkg = s.text(c)
					break
				}
			}
		case "import":
			var target, alias string
			for _, c := range children(stmt) {
				switch kind(c) {
				case "qualified_identifier":
					if target == "" {
						target = s.text(c)
					}
				case "identifier":
					if target == "" {
						target = s.text(c)
					} else {
						alias = kotlinUnwrapName(s.text(c))
					}
				}
			}
			if target == "" {
				continue
			}
			isWildcard := false
			for i := uint(0); i < stmt.ChildCount(); i++ {
				c := stmt.Child(i)
				if !c.IsNamed() && s.text(c) == "*" {
					isWildcard = true
					break
				}
			}
			if isWildcard {
				idx.wildcards = append(idx.wildcards, target)
				continue
			}
			if dot := strings.LastIndex(target, "."); dot > 0 {
				owner, member := target[:dot], kotlinUnwrapName(target[dot+1:])
				localName := member
				if alias != "" {
					localName = alias
				}
				bindImport(localName, owner, member)
			}
		}
	}

	collectKotlinLocals(s, root, idx)
	return idx
}

func collectKotlinLocals(s source, root *node, idx *kotlinImportIndex) {
	traverse(root, func(n *node) bool {
		switch kind(n) {
		case "class_declaration", "object_declaration":
			if name := kotlinUnwrapName(s.text(field(n, "name"))); name != "" {
				idx.localTypes[name] = true
			}
		case "function_declaration":
			// Top-level functions and class/object methods shadow imports.
			if name := kotlinUnwrapName(s.text(field(n, "name"))); name != "" {
				if kind(n.Parent()) == "source_file" {
					idx.localFuncs[name] = true
				} else {
					idx.localMethods[name] = true
				}
			}
		}
		return true
	})
}

// resolveType resolves a simple or qualified Kotlin type name to (owner, simpleName).
// A locally declared class or object shadows imports.
func (idx *kotlinImportIndex) resolveType(s source, name string) (string, string, bool) {
	if idx == nil || name == "" {
		return "", "", false
	}
	if dot := strings.LastIndex(name, "."); dot > 0 {
		return name[:dot], kotlinUnwrapName(name[dot+1:]), true
	}
	name = kotlinUnwrapName(name)
	if idx.localTypes[name] {
		return "", "", false
	}
	if imp, ok := idx.imports[name]; ok {
		if imp.owner == "" {
			return "", "", false
		}
		return imp.owner, imp.member, true
	}
	var matchPkg string
	matches := 0
	for _, pkg := range idx.wildcards {
		if t, _, ok := s.fw.Bound(s.lang, fw.Import, pkg); ok {
			if _, listed := t.Names[name]; listed {
				matchPkg = pkg
				matches++
				continue
			}
		}
		if _, _, ok := s.fw.Bound(s.lang, fw.Import, pkg+"."+name); ok {
			matchPkg = pkg
			matches++
		}
	}
	if matches == 1 {
		return matchPkg, name, true
	}
	return "", "", false
}

// resolveAnnotation resolves a Kotlin annotation node against bound framework tables.
func (idx *kotlinImportIndex) resolveAnnotation(s source, ann *node) (*fw.Table, fw.Entry, bool) {
	if idx == nil || ann == nil {
		return nil, fw.Entry{}, false
	}
	name := kotlinAnnotationTypeName(s, ann)
	if name == "" {
		return nil, fw.Entry{}, false
	}
	pkg, simple, ok := idx.resolveType(s, name)
	if !ok {
		return nil, fw.Entry{}, false
	}
	t, _, bound := s.fw.Bound(s.lang, fw.Import, pkg)
	if !bound {
		return nil, fw.Entry{}, false
	}
	e, listed := t.Names[simple]
	if !listed {
		return nil, fw.Entry{}, false
	}
	return t, e, true
}

// resolveCall resolves a top-level, infix, or class-qualified call against bound framework tables.
func (idx *kotlinImportIndex) resolveCall(s source, obj, method string) (*fw.Table, fw.Binding, fw.Entry, string, bool) {
	if idx == nil || method == "" {
		return nil, fw.Binding{}, fw.Entry{}, "", false
	}
	method = kotlinUnwrapName(method)
	lookup := func(owner, member string) (*fw.Table, fw.Binding, fw.Entry, string, bool) {
		role := s.fw.Export(s.lang, fw.Import, owner, member)
		t, bind, bound := s.fw.Bound(s.lang, fw.Import, owner)
		if !bound {
			return nil, fw.Binding{}, fw.Entry{}, "", false
		}
		if role != "" {
			e, _ := t.Names[member]
			return t, bind, e, role, true
		}
		e, listed := t.Names[member]
		if !listed {
			return nil, fw.Binding{}, fw.Entry{}, "", false
		}
		return t, bind, e, "", true
	}

	if obj == "" {
		if idx.localFuncs[method] || idx.localMethods[method] {
			return nil, fw.Binding{}, fw.Entry{}, "", false
		}
		if imp, ok := idx.imports[method]; ok {
			if imp.owner == "" {
				return nil, fw.Binding{}, fw.Entry{}, "", false
			}
			return lookup(imp.owner, imp.member)
		}
		var (
			foundT    *fw.Table
			foundBind fw.Binding
			foundE    fw.Entry
			foundRole string
			matches   int
		)
		for _, pkg := range idx.wildcards {
			t, bind, e, role, ok := lookup(pkg, method)
			if !ok {
				continue
			}
			foundT, foundBind, foundE, foundRole = t, bind, e, role
			matches++
		}
		if matches == 1 {
			return foundT, foundBind, foundE, foundRole, true
		}
		return nil, fw.Binding{}, fw.Entry{}, "", false
	}

	if strings.Contains(obj, ".") {
		return lookup(obj, method)
	}
	if idx.localTypes[obj] {
		return nil, fw.Binding{}, fw.Entry{}, "", false
	}
	if imp, ok := idx.imports[obj]; ok {
		if imp.owner == "" {
			return nil, fw.Binding{}, fw.Entry{}, "", false
		}
		return lookup(imp.owner+"."+imp.member, method)
	}
	var (
		foundT    *fw.Table
		foundBind fw.Binding
		foundE    fw.Entry
		foundRole string
		matches   int
	)
	for _, pkg := range idx.wildcards {
		t, bind, e, role, ok := lookup(pkg+"."+obj, method)
		if !ok {
			continue
		}
		foundT, foundBind, foundE, foundRole = t, bind, e, role
		matches++
	}
	if matches == 1 {
		return foundT, foundBind, foundE, foundRole, true
	}
	return nil, fw.Binding{}, fw.Entry{}, "", false
}

// hasUnboundWildcard reports whether any wildcard import names a package or
// type outside the bound framework tables, which could ambiguously provide an
// imported symbol.
func (idx *kotlinImportIndex) hasUnboundWildcard(s source, obj string) bool {
	if idx == nil {
		return false
	}
	for _, pkg := range idx.wildcards {
		if obj != "" {
			if _, _, bound := s.fw.Bound(s.lang, fw.Import, pkg+"."+obj); bound {
				continue
			}
		}
		if _, _, bound := s.fw.Bound(s.lang, fw.Import, pkg); !bound {
			return true
		}
	}
	return false
}

func kotlinFrameworkLabels(s source, root *node, add func(string)) {
	idx := s.buildKotlinImports(root)
	check := func(path string) {
		if lbl := s.fw.Label(s.lang, path); lbl != "" {
			add(lbl)
			return
		}
		if dot := strings.LastIndex(path, "."); dot > 0 {
			if lbl := s.fw.Label(s.lang, path[:dot]); lbl != "" {
				add(lbl)
			}
		}
	}
	for _, imp := range idx.imports {
		if imp.owner != "" {
			check(imp.owner + "." + imp.member)
			check(imp.owner)
		}
	}
	for _, pkg := range idx.wildcards {
		check(pkg)
	}
}
