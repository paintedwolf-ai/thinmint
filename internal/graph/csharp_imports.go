package graph

import (
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

var csharpAmbientTestNamespaces = []string{
	"Xunit",
	"NUnit.Framework",
	"Microsoft.VisualStudio.TestTools.UnitTesting",
}

type csharpImportIndex struct {
	namespace         string
	namespaces        []string
	namespaceSet      map[string]bool
	aliases           map[string]string
	statics           []string
	localTypes        map[string]bool
	localMethods      map[string]bool
	inferredFramework string
}

func (s source) buildCSharpImports(root *node) *csharpImportIndex {
	idx := &csharpImportIndex{
		namespaceSet: map[string]bool{},
		aliases:      map[string]string{},
		localTypes:   map[string]bool{},
		localMethods: map[string]bool{},
	}
	bindAlias := func(alias, target string) {
		if alias == "" {
			return
		}
		if prev, exists := idx.aliases[alias]; exists && prev != target {
			idx.aliases[alias] = ""
			return
		}
		idx.aliases[alias] = target
	}

	traverse(root, func(n *node) bool {
		switch kind(n) {
		case "namespace_declaration", "file_scoped_namespace_declaration":
			if idx.namespace == "" {
				idx.namespace = s.text(field(n, "name"))
			}
		case "using_directive":
			isStatic := false
			for i := uint(0); i < n.ChildCount(); i++ {
				c := n.Child(i)
				if !c.IsNamed() && s.text(c) == "static" {
					isStatic = true
					break
				}
			}
			aliasNode := field(n, "name")
			alias := s.text(aliasNode)
			var target string
			for _, c := range children(n) {
				if aliasNode != nil && c.Id() == aliasNode.Id() {
					continue
				}
				switch kind(c) {
				case "qualified_name", "identifier", "generic_name", "alias_qualified_name":
					target = s.text(c)
				}
			}
			if target == "" {
				return false
			}
			if alias != "" {
				bindAlias(alias, target)
			} else if isStatic {
				idx.statics = append(idx.statics, target)
			} else if !idx.namespaceSet[target] {
				idx.namespaceSet[target] = true
				idx.namespaces = append(idx.namespaces, target)
			}
			return false
		case "class_declaration", "struct_declaration", "record_declaration", "interface_declaration", "enum_declaration":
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

	// Infer active test framework from unambiguous attributes in the file
	// when C# 10+ global usings / SDK <Using> omit explicit using directives.
	inferred := map[string]bool{}
	traverse(root, func(n *node) bool {
		if kind(n) != "attribute" {
			return true
		}
		rawName := csharpAttrBaseName(s, n)
		if rawName == "" || strings.Contains(rawName, ".") {
			return false
		}
		if idx.localTypes[rawName] || idx.localTypes[rawName+"Attribute"] {
			return false
		}
		if _, aliased := idx.aliases[rawName]; aliased {
			return false
		}
		if _, aliased := idx.aliases[rawName+"Attribute"]; aliased {
			return false
		}
		var matchNS string
		matches := 0
		for _, ns := range csharpAmbientTestNamespaces {
			if t, _, ok := s.fw.Bound(s.lang, fw.Import, ns); ok {
				if e, listed := t.Names[rawName]; listed && (e.Registration == "test" || e.Registration == "rows" || e.Effect == fw.Setup || e.Effect == fw.Teardown) {
					matchNS = ns
					matches++
				}
			}
		}
		if matches == 1 {
			inferred[matchNS] = true
		}
		return false
	})
	if len(inferred) == 1 {
		for ns := range inferred {
			idx.inferredFramework = ns
		}
	}

	return idx
}

func csharpStripAttributeSuffix(name string) string {
	if len(name) > len("Attribute") && strings.HasSuffix(name, "Attribute") {
		return strings.TrimSuffix(name, "Attribute")
	}
	return name
}

func csharpAttrBaseName(s source, attr *node) string {
	nameNode := field(attr, "name")
	if nameNode == nil {
		return ""
	}
	raw := s.text(nameNode)
	if idx := strings.Index(raw, "<"); idx >= 0 {
		raw = raw[:idx]
	}
	if dot := strings.LastIndex(raw, "."); dot > 0 {
		return raw[:dot+1] + csharpStripAttributeSuffix(raw[dot+1:])
	}
	return csharpStripAttributeSuffix(raw)
}

// resolveAttribute resolves a C# attribute node against bound framework tables.
func (idx *csharpImportIndex) resolveAttribute(s source, attr *node) (*fw.Table, fw.Entry, bool) {
	if idx == nil || attr == nil {
		return nil, fw.Entry{}, false
	}
	name := csharpAttrBaseName(s, attr)
	if name == "" {
		return nil, fw.Entry{}, false
	}
	if dot := strings.LastIndex(name, "."); dot > 0 {
		pkg, simple := name[:dot], name[dot+1:]
		if t, _, ok := s.fw.Bound(s.lang, fw.Import, pkg); ok {
			if e, listed := t.Names[simple]; listed {
				return t, e, true
			}
		}
		return nil, fw.Entry{}, false
	}
	if idx.localTypes[name] || idx.localTypes[name+"Attribute"] {
		return nil, fw.Entry{}, false
	}
	if fqn, ok := idx.aliases[name]; ok {
		return resolveCSharpAliasAttr(s, fqn)
	}
	if fqn, ok := idx.aliases[name+"Attribute"]; ok {
		return resolveCSharpAliasAttr(s, fqn)
	}

	var (
		foundT  *fw.Table
		foundE  fw.Entry
		matches int
	)
	for _, ns := range idx.namespaces {
		if t, _, ok := s.fw.Bound(s.lang, fw.Import, ns); ok {
			if e, listed := t.Names[name]; listed {
				foundT, foundE = t, e
				matches++
			}
		}
	}
	if matches == 1 {
		return foundT, foundE, true
	}
	if matches > 1 {
		return nil, fw.Entry{}, false
	}

	// Ambient fallback for C# 10+ global usings / SDK <Using>.
	if idx.inferredFramework != "" {
		if t, _, ok := s.fw.Bound(s.lang, fw.Import, idx.inferredFramework); ok {
			if e, listed := t.Names[name]; listed {
				return t, e, true
			}
		}
	}
	for _, ns := range csharpAmbientTestNamespaces {
		if t, _, ok := s.fw.Bound(s.lang, fw.Import, ns); ok {
			if e, listed := t.Names[name]; listed {
				foundT, foundE = t, e
				matches++
			}
		}
	}
	if matches == 1 {
		return foundT, foundE, true
	}
	return nil, fw.Entry{}, false
}

func resolveCSharpAliasAttr(s source, fqn string) (*fw.Table, fw.Entry, bool) {
	if fqn == "" {
		return nil, fw.Entry{}, false
	}
	dot := strings.LastIndex(fqn, ".")
	if dot <= 0 {
		return nil, fw.Entry{}, false
	}
	pkg := fqn[:dot]
	simple := csharpStripAttributeSuffix(fqn[dot+1:])
	if t, _, ok := s.fw.Bound(s.lang, fw.Import, pkg); ok {
		if e, listed := t.Names[simple]; listed {
			return t, e, true
		}
	}
	return nil, fw.Entry{}, false
}

// resolveCall resolves a static or type-qualified C# call against bound framework tables.
func (idx *csharpImportIndex) resolveCall(s source, obj, method string) (*fw.Table, fw.Binding, fw.Entry, string, bool) {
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
		var (
			foundT    *fw.Table
			foundBind fw.Binding
			foundE    fw.Entry
			foundRole string
			matches   int
		)
		for _, owner := range idx.statics {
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
	if fqn, ok := idx.aliases[obj]; ok {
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
	for _, ns := range idx.namespaces {
		t, bind, e, role, ok := lookup(ns+"."+obj, method)
		if !ok {
			continue
		}
		foundT, foundBind, foundE, foundRole = t, bind, e, role
		matches++
	}
	if matches == 1 {
		return foundT, foundBind, foundE, foundRole, true
	}
	if matches > 1 {
		return nil, fw.Binding{}, fw.Entry{}, "", false
	}

	// Ambient fallback for C# 10+ global usings / SDK <Using>.
	if obj == "Should" {
		return lookup("Shouldly.Should", method)
	}
	if idx.inferredFramework != "" {
		if t, bind, e, role, ok := lookup(idx.inferredFramework+"."+obj, method); ok {
			return t, bind, e, role, true
		}
	}
	return nil, fw.Binding{}, fw.Entry{}, "", false
}

func (idx *csharpImportIndex) hasNamespace(ns string) bool {
	return idx != nil && idx.namespaceSet[ns]
}

func csharpFrameworkLabels(s source, root *node, add func(string)) {
	idx := s.buildCSharpImports(root)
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
	for _, ns := range idx.namespaces {
		check(ns)
	}
	for _, fqn := range idx.aliases {
		if fqn != "" {
			check(fqn)
		}
	}
	for _, st := range idx.statics {
		check(st)
	}
	if idx.inferredFramework != "" {
		check(idx.inferredFramework)
	}
}
