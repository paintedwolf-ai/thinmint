package graph

import (
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

type swiftImportIndex struct {
	modules    map[string]bool
	symbols    map[string]string // simple symbol -> module
	localTypes map[string]bool
	localFuncs map[string]bool
}

func (s source) buildSwiftImports(root *node) *swiftImportIndex {
	idx := &swiftImportIndex{
		modules:    map[string]bool{},
		symbols:    map[string]string{},
		localTypes: map[string]bool{},
		localFuncs: map[string]bool{},
	}
	for _, stmt := range children(root) {
		switch kind(stmt) {
		case "import_declaration":
			var idNode *node
			for _, c := range children(stmt) {
				if kind(c) == "identifier" {
					idNode = c
					break
				}
			}
			if idNode == nil {
				continue
			}
			var parts []string
			for _, p := range children(idNode) {
				if kind(p) == "simple_identifier" {
					parts = append(parts, s.text(p))
				}
			}
			if len(parts) == 1 {
				idx.modules[parts[0]] = true
			} else if len(parts) >= 2 {
				sym := parts[len(parts)-1]
				mod := strings.Join(parts[:len(parts)-1], ".")
				if prev, exists := idx.symbols[sym]; exists && prev != mod {
					idx.symbols[sym] = ""
				} else {
					idx.symbols[sym] = mod
				}
			}
		case "function_declaration":
			if name := s.text(field(stmt, "name")); name != "" {
				idx.localFuncs[name] = true
			}
		case "typealias_declaration":
			if name := s.text(field(stmt, "name")); name != "" {
				idx.localTypes[name] = true
			}
		}
	}

	traverse(root, func(n *node) bool {
		switch kind(n) {
		case "class_declaration":
			if swiftDeclKind(s, n) != "extension" {
				if name := s.text(field(n, "name")); name != "" {
					idx.localTypes[name] = true
				}
			}
		case "protocol_declaration", "typealias_declaration":
			if name := s.text(field(n, "name")); name != "" {
				idx.localTypes[name] = true
			}
		}
		return true
	})

	return idx
}

func (idx *swiftImportIndex) hasModule(mod string) bool {
	if idx == nil {
		return false
	}
	return idx.modules[mod]
}

// resolveAttribute resolves a Swift attribute (such as @Test or @Testing.Test)
// against bound framework tables.
func (idx *swiftImportIndex) resolveAttribute(s source, attr *node) (*fw.Table, fw.Entry, bool) {
	if idx == nil || attr == nil {
		return nil, fw.Entry{}, false
	}
	var typeNode *node
	for _, c := range children(attr) {
		if kind(c) == "user_type" {
			typeNode = c
			break
		}
	}
	if typeNode == nil {
		return nil, fw.Entry{}, false
	}
	raw := s.text(typeNode)
	if raw == "" {
		return nil, fw.Entry{}, false
	}
	if dot := strings.LastIndex(raw, "."); dot > 0 {
		mod, name := raw[:dot], raw[dot+1:]
		if !idx.modules[mod] && idx.symbols[name] != mod {
			return nil, fw.Entry{}, false
		}
		t, _, bound := s.fw.Bound(s.lang, fw.Import, mod)
		if !bound {
			return nil, fw.Entry{}, false
		}
		e, listed := t.Names[name]
		if !listed {
			return nil, fw.Entry{}, false
		}
		return t, e, true
	}
	if idx.localTypes[raw] {
		return nil, fw.Entry{}, false
	}
	if mod, ok := idx.symbols[raw]; ok {
		if mod == "" {
			return nil, fw.Entry{}, false
		}
		t, _, bound := s.fw.Bound(s.lang, fw.Import, mod)
		if !bound {
			return nil, fw.Entry{}, false
		}
		e, listed := t.Names[raw]
		if !listed {
			return nil, fw.Entry{}, false
		}
		return t, e, true
	}
	var (
		foundT *fw.Table
		foundE fw.Entry
		hits   int
	)
	for mod := range idx.modules {
		t, _, bound := s.fw.Bound(s.lang, fw.Import, mod)
		if !bound {
			continue
		}
		if e, listed := t.Names[raw]; listed {
			foundT, foundE = t, e
			hits++
		}
	}
	if hits == 1 {
		return foundT, foundE, true
	}
	return nil, fw.Entry{}, false
}

// resolveCall resolves a Swift call or macro name against bound framework tables.
func (idx *swiftImportIndex) resolveCall(s source, obj, name string) (*fw.Table, fw.Binding, fw.Entry, bool) {
	if idx == nil || name == "" {
		return nil, fw.Binding{}, fw.Entry{}, false
	}
	lookup := func(mod, member string) (*fw.Table, fw.Binding, fw.Entry, bool) {
		t, bind, bound := s.fw.Bound(s.lang, fw.Import, mod)
		if !bound {
			return nil, fw.Binding{}, fw.Entry{}, false
		}
		e, listed := t.Names[member]
		if !listed {
			return nil, fw.Binding{}, fw.Entry{}, false
		}
		return t, bind, e, true
	}

	if obj != "" {
		// Explicit module qualification: XCTest.XCTAssertEqual(...)
		if idx.modules[obj] {
			return lookup(obj, name)
		}
		// Issue.record(...) from Testing
		if obj == "Issue" && idx.modules["Testing"] && !idx.localTypes["Issue"] {
			return lookup("Testing", name)
		}
		if obj == "Testing.Issue" && idx.modules["Testing"] {
			return lookup("Testing", name)
		}
		return nil, fw.Binding{}, fw.Entry{}, false
	}

	if mod, ok := idx.symbols[name]; ok {
		if mod == "" {
			return nil, fw.Binding{}, fw.Entry{}, false
		}
		return lookup(mod, name)
	}

	var (
		foundT    *fw.Table
		foundBind fw.Binding
		foundE    fw.Entry
		hits      int
	)
	for mod := range idx.modules {
		t, bind, e, ok := lookup(mod, name)
		if !ok {
			continue
		}
		foundT, foundBind, foundE = t, bind, e
		hits++
	}
	if hits == 1 {
		return foundT, foundBind, foundE, true
	}
	return nil, fw.Binding{}, fw.Entry{}, false
}

func swiftFrameworkLabels(s source, root *node, add func(string)) {
	idx := s.buildSwiftImports(root)
	for mod := range idx.modules {
		if lbl := s.fw.Label(s.lang, mod); lbl != "" {
			add(lbl)
		}
	}
	for _, mod := range idx.symbols {
		if mod != "" {
			if lbl := s.fw.Label(s.lang, mod); lbl != "" {
				add(lbl)
			}
		}
	}
}
