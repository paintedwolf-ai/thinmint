package graph

import (
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

type javaStaticImport struct {
	owner  string
	member string
}

type javaImportIndex struct {
	pkg             string
	types           map[string]string
	typeWildcards   []string
	statics         map[string]javaStaticImport
	staticWildcards []string
	localTypes      map[string]bool
	localMethods    map[string]bool
}

func (s source) buildJavaImports(root *node) *javaImportIndex {
	idx := &javaImportIndex{
		types:        map[string]string{},
		statics:      map[string]javaStaticImport{},
		localTypes:   map[string]bool{},
		localMethods: map[string]bool{},
	}
	bindType := func(simple, fqn string) {
		if simple == "" {
			return
		}
		if prev, exists := idx.types[simple]; exists && prev != fqn {
			idx.types[simple] = ""
			return
		}
		idx.types[simple] = fqn
	}
	bindStatic := func(simple, owner, member string) {
		if simple == "" {
			return
		}
		if prev, exists := idx.statics[simple]; exists && (prev.owner != owner || prev.member != member) {
			idx.statics[simple] = javaStaticImport{}
			return
		}
		idx.statics[simple] = javaStaticImport{owner: owner, member: member}
	}

	for _, stmt := range children(root) {
		switch kind(stmt) {
		case "package_declaration":
			for _, c := range children(stmt) {
				if kind(c) == "scoped_identifier" || kind(c) == "identifier" {
					idx.pkg = s.text(c)
					break
				}
			}
		case "import_declaration":
			raw := strings.TrimSpace(s.text(stmt))
			isStatic := strings.HasPrefix(raw, "import static ") || strings.HasPrefix(raw, "import\tstatic ")
			if !isStatic {
				for i := uint(0); i < stmt.ChildCount(); i++ {
					c := stmt.Child(i)
					if !c.IsNamed() && s.text(c) == "static" {
						isStatic = true
						break
					}
				}
			}
			var target string
			isWildcard := false
			for _, c := range children(stmt) {
				switch kind(c) {
				case "scoped_identifier", "identifier":
					target = s.text(c)
				case "asterisk":
					isWildcard = true
				}
			}
			if target == "" {
				continue
			}
			if isStatic {
				if isWildcard {
					idx.staticWildcards = append(idx.staticWildcards, target)
				} else if dot := strings.LastIndex(target, "."); dot > 0 {
					owner, member := target[:dot], target[dot+1:]
					bindStatic(member, owner, member)
				}
			} else {
				if isWildcard {
					idx.typeWildcards = append(idx.typeWildcards, target)
				} else if dot := strings.LastIndex(target, "."); dot > 0 {
					bindType(target[dot+1:], target)
				}
			}
		}
	}

	collectJavaLocals(s, root, idx)
	return idx
}

func collectJavaLocals(s source, root *node, idx *javaImportIndex) {
	traverse(root, func(n *node) bool {
		switch kind(n) {
		case "class_declaration", "interface_declaration", "enum_declaration", "record_declaration", "annotation_type_declaration":
			if name := s.text(field(n, "name")); name != "" {
				idx.localTypes[name] = true
			}
		case "method_declaration":
			if name := s.text(field(n, "name")); name != "" {
				idx.localMethods[name] = true
			}
		}
		return true
	})
}

// resolveType resolves a simple or qualified Java type name to its (owner/package, simpleName).
// A locally declared class shadows imports.
func (idx *javaImportIndex) resolveType(s source, name string) (string, string, bool) {
	if idx == nil || name == "" {
		return "", "", false
	}
	if dot := strings.LastIndex(name, "."); dot > 0 {
		return name[:dot], name[dot+1:], true
	}
	if idx.localTypes[name] {
		return "", "", false
	}
	if fqn, ok := idx.types[name]; ok {
		if fqn == "" {
			return "", "", false
		}
		if dot := strings.LastIndex(fqn, "."); dot > 0 {
			return fqn[:dot], fqn[dot+1:], true
		}
		return "", "", false
	}
	var matchPkg string
	matches := 0
	for _, pkg := range idx.typeWildcards {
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

// resolveAnnotation resolves a Java annotation node against the bound framework tables.
func (idx *javaImportIndex) resolveAnnotation(s source, ann *node) (*fw.Table, fw.Entry, bool) {
	if idx == nil || ann == nil {
		return nil, fw.Entry{}, false
	}
	name := s.text(field(ann, "name"))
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

// resolveCall resolves a static or class-qualified call against bound framework tables.
func (idx *javaImportIndex) resolveCall(s source, obj, method string) (*fw.Table, fw.Binding, fw.Entry, string, bool) {
	if idx == nil || method == "" {
		return nil, fw.Binding{}, fw.Entry{}, "", false
	}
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
		if idx.localMethods[method] {
			return nil, fw.Binding{}, fw.Entry{}, "", false
		}
		if st, ok := idx.statics[method]; ok {
			if st.owner == "" {
				return nil, fw.Binding{}, fw.Entry{}, "", false
			}
			return lookup(st.owner, st.member)
		}
		var (
			foundT    *fw.Table
			foundBind fw.Binding
			foundE    fw.Entry
			foundRole string
			matches   int
		)
		for _, owner := range idx.staticWildcards {
			t, bind, e, role, ok := lookup(owner, method)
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
	if fqn, ok := idx.types[obj]; ok {
		if fqn == "" {
			return nil, fw.Binding{}, fw.Entry{}, "", false
		}
		return lookup(fqn, method)
	}
	var (
		foundT    *fw.Table
		foundBind fw.Binding
		foundE    fw.Entry
		foundRole string
		matches   int
	)
	for _, pkg := range idx.typeWildcards {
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

// hasUnboundStaticWildcard reports whether any static wildcard import names a
// type outside the bound framework tables, which could ambiguously provide a
// statically imported method.
func (idx *javaImportIndex) hasUnboundStaticWildcard(s source) bool {
	if idx == nil {
		return false
	}
	for _, owner := range idx.staticWildcards {
		if _, _, bound := s.fw.Bound(s.lang, fw.Import, owner); !bound {
			return true
		}
	}
	return false
}

// hasUnboundTypeWildcard reports whether any type wildcard import besides the
// matched framework package could shadow obj with an unknown local/user type.
func (idx *javaImportIndex) hasUnboundTypeWildcard(s source, obj string) bool {
	if idx == nil {
		return false
	}
	for _, pkg := range idx.typeWildcards {
		if _, _, bound := s.fw.Bound(s.lang, fw.Import, pkg+"."+obj); bound {
			continue
		}
		if _, _, bound := s.fw.Bound(s.lang, fw.Import, pkg); !bound {
			return true
		}
	}
	return false
}

func javaFrameworkLabels(s source, root *node, add func(string)) {
	idx := s.buildJavaImports(root)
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
	for _, fqn := range idx.types {
		if fqn != "" {
			check(fqn)
		}
	}
	for _, pkg := range idx.typeWildcards {
		check(pkg)
	}
	for _, st := range idx.statics {
		if st.owner != "" {
			check(st.owner)
		}
	}
	for _, owner := range idx.staticWildcards {
		check(owner)
	}
}
