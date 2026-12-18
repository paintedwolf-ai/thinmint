package graph

import (
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

type phpImportIndex struct {
	ns         string
	types      map[string]string
	funcs      map[string]string
	localTypes map[string]bool
	localFuncs map[string]bool
	hasPest    bool
	hasPHPUnit bool
}

func phpLastSegment(fqn string) string {
	fqn = strings.TrimPrefix(fqn, `\`)
	if idx := strings.LastIndex(fqn, `\`); idx >= 0 {
		return fqn[idx+1:]
	}
	return fqn
}

func phpNamespaceOf(fqn string) (string, string) {
	fqn = strings.TrimPrefix(fqn, `\`)
	if idx := strings.LastIndex(fqn, `\`); idx > 0 {
		return fqn[:idx], fqn[idx+1:]
	}
	return "", fqn
}

func (s source) buildPHPImports(root *node) *phpImportIndex {
	idx := &phpImportIndex{
		types:      map[string]string{},
		funcs:      map[string]string{},
		localTypes: map[string]bool{},
		localFuncs: map[string]bool{},
	}
	bind := func(m map[string]string, simple, fqn string) {
		if simple == "" || fqn == "" {
			return
		}
		if prev, exists := m[simple]; exists && prev != fqn {
			m[simple] = ""
			return
		}
		m[simple] = fqn
	}

	traverse(root, func(n *node) bool {
		switch kind(n) {
		case "namespace_definition":
			if idx.ns == "" {
				if name := field(n, "name"); name != nil {
					idx.ns = strings.TrimPrefix(s.text(name), `\`)
				}
			}
		case "namespace_use_declaration":
			useKind := "class"
			for i := uint(0); i < n.ChildCount(); i++ {
				c := n.Child(i)
				if !c.IsNamed() {
					switch strings.ToLower(s.text(c)) {
					case "function":
						useKind = "function"
					case "const":
						useKind = "const"
					}
				}
			}
			if useKind == "const" {
				return false
			}
			targetMap := idx.types
			if useKind == "function" {
				targetMap = idx.funcs
			}
			var groupPrefix string
			for _, c := range children(n) {
				if kind(c) == "namespace_name" {
					groupPrefix = strings.TrimPrefix(s.text(c), `\`)
				}
			}
			processClause := func(clause *node, prefix string) {
				var target, alias string
				aliasNode := field(clause, "alias")
				if aliasNode != nil {
					alias = s.text(aliasNode)
				}
				for _, c := range children(clause) {
					if aliasNode != nil && c.Id() == aliasNode.Id() {
						continue
					}
					switch kind(c) {
					case "qualified_name", "name", "namespace_name":
						target = strings.TrimPrefix(s.text(c), `\`)
					}
				}
				if target == "" {
					return
				}
				fqn := target
				if prefix != "" {
					fqn = prefix + `\` + target
				}
				simple := alias
				if simple == "" {
					simple = phpLastSegment(fqn)
				}
				bind(targetMap, simple, fqn)
				if strings.HasPrefix(fqn, `PHPUnit\`) {
					idx.hasPHPUnit = true
				}
			}
			for _, c := range children(n) {
				switch kind(c) {
				case "namespace_use_clause":
					processClause(c, "")
				case "namespace_use_group":
					for _, gc := range children(c) {
						if kind(gc) == "namespace_use_clause" {
							processClause(gc, groupPrefix)
						}
					}
				}
			}
			return false
		case "class_declaration", "interface_declaration", "trait_declaration", "enum_declaration":
			if name := s.text(field(n, "name")); name != "" {
				idx.localTypes[name] = true
			}
		case "function_definition":
			if name := s.text(field(n, "name")); name != "" {
				idx.localFuncs[name] = true
			}
		case "function_call_expression":
			fn := s.text(field(n, "function"))
			if fn == "test" || fn == "it" || fn == "expect" || fn == "beforeEach" || fn == "afterEach" || fn == "pest" || fn == "uses" {
				idx.hasPest = true
			}
		}
		return true
	})

	return idx
}

// resolveType resolves a PHP class/attribute name to its fully qualified name
// (without a leading backslash). Locally declared types shadow imports.
func (idx *phpImportIndex) resolveType(name string) (string, bool) {
	if idx == nil || name == "" {
		return "", false
	}
	if strings.HasPrefix(name, `\`) {
		return strings.TrimPrefix(name, `\`), true
	}
	head, tail, hasSlash := strings.Cut(name, `\`)
	if !hasSlash {
		if idx.localTypes[head] {
			return "", false
		}
		if fqn, ok := idx.types[head]; ok {
			if fqn == "" {
				return "", false
			}
			return fqn, true
		}
		if idx.ns != "" {
			return idx.ns + `\` + head, true
		}
		return head, true
	}
	if fqn, ok := idx.types[head]; ok && fqn != "" {
		return fqn + `\` + tail, true
	}
	if idx.ns != "" {
		return idx.ns + `\` + name, true
	}
	return name, true
}

// resolveAttribute resolves a PHP attribute node against bound framework tables.
func (idx *phpImportIndex) resolveAttribute(s source, attr *node) (*fw.Table, fw.Entry, bool) {
	if idx == nil || attr == nil || attr.NamedChildCount() == 0 {
		return nil, fw.Entry{}, false
	}
	rawName := s.text(attr.NamedChild(0))
	fqn, ok := idx.resolveType(rawName)
	if !ok {
		return nil, fw.Entry{}, false
	}
	ns, simple := phpNamespaceOf(fqn)
	if ns == "" {
		return nil, fw.Entry{}, false
	}
	t, _, bound := s.fw.Bound(s.lang, fw.Import, ns)
	if !bound {
		return nil, fw.Entry{}, false
	}
	e, listed := t.Names[simple]
	if !listed {
		return nil, fw.Entry{}, false
	}
	return t, e, true
}

// resolveStaticCall resolves a class-qualified static call (e.g. Assert::assertSame)
// against bound framework tables.
func (idx *phpImportIndex) resolveStaticCall(s source, scopeName, method string) (*fw.Table, fw.Binding, fw.Entry, bool) {
	if idx == nil || scopeName == "" || method == "" {
		return nil, fw.Binding{}, fw.Entry{}, false
	}
	fqn, ok := idx.resolveType(scopeName)
	if !ok {
		return nil, fw.Binding{}, fw.Entry{}, false
	}
	t, bind, bound := s.fw.Bound(s.lang, fw.Import, fqn)
	if !bound {
		return nil, fw.Binding{}, fw.Entry{}, false
	}
	e, listed := t.Names[method]
	if !listed {
		return nil, fw.Binding{}, fw.Entry{}, false
	}
	return t, bind, e, true
}

func phpFrameworkLabels(s source, root *node, add func(string)) {
	idx := s.buildPHPImports(root)
	check := func(fqn string) {
		if fqn == "" {
			return
		}
		if lbl := s.fw.Label(s.lang, fqn); lbl != "" {
			add(lbl)
			return
		}
		if ns, _ := phpNamespaceOf(fqn); ns != "" {
			if lbl := s.fw.Label(s.lang, ns); lbl != "" {
				add(lbl)
			}
		}
	}
	for _, fqn := range idx.types {
		check(fqn)
	}
	if idx.hasPest && !idx.hasPHPUnit {
		if _, bind, ok := s.fw.Role(s.lang, "pest-test"); ok && bind.Label != "" {
			add(bind.Label)
		}
	}
}
