package graph

import (
	"path/filepath"
	"slices"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

type cppImportIndex struct {
	includes    []string
	tables      []*fw.Table
	localMacros map[string]bool
	localFuncs  map[string]bool
}

func cppNormalizeInclude(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 {
		if (s[0] == '<' && s[len(s)-1] == '>') || (s[0] == '"' && s[len(s)-1] == '"') {
			s = s[1 : len(s)-1]
		}
	}
	return strings.ReplaceAll(strings.TrimSpace(s), "\\", "/")
}

func (s source) cppBindInclude(inc string) (*fw.Table, fw.Binding, bool) {
	if s.fw == nil || inc == "" {
		return nil, fw.Binding{}, false
	}
	if t, b, ok := s.fw.Bound(s.lang, fw.Import, inc); ok {
		return t, b, true
	}
	// Match vendored prefixes such as third_party/googletest/gtest/gtest.h
	// on a path segment boundary, without matching unrelated filenames.
	for _, t := range s.fw.Tables {
		if !slices.Contains(t.Surfaces, s.lang) {
			continue
		}
		for _, b := range t.Bindings {
			if b.Kind == fw.Import && b.Value != "" && strings.HasSuffix(inc, "/"+b.Value) {
				return t, b, true
			}
		}
	}
	return nil, fw.Binding{}, false
}

func (s source) buildCppImports(root *node) *cppImportIndex {
	idx := &cppImportIndex{
		localMacros: map[string]bool{},
		localFuncs:  map[string]bool{},
	}
	seenTable := map[string]bool{}
	addTable := func(t *fw.Table) {
		if t == nil || seenTable[t.Framework] {
			return
		}
		seenTable[t.Framework] = true
		idx.tables = append(idx.tables, t)
	}

	traverse(root, func(n *node) bool {
		switch kind(n) {
		case "preproc_include":
			if p := field(n, "path"); p != nil {
				if inc := cppNormalizeInclude(s.text(p)); inc != "" {
					idx.includes = append(idx.includes, inc)
					if t, _, ok := s.cppBindInclude(inc); ok {
						addTable(t)
						// GoogleMock's header includes GoogleTest.
						if t.Framework == "gmock" {
							if gt, _, ok := s.fw.Bound(s.lang, fw.Import, "gtest/gtest.h"); ok {
								addTable(gt)
							}
						}
					}
				}
			}
			return false
		case "preproc_def", "preproc_function_def":
			if name := s.text(field(n, "name")); name != "" {
				idx.localMacros[name] = true
			}
			return false
		}
		return true
	})

	// Record local function definitions whose name is not a bound test registration.
	traverse(root, func(n *node) bool {
		if kind(n) != "function_definition" {
			return true
		}
		if name := cppFunctionDeclName(s, n); name != "" {
			if _, e, ok := idx.resolveRaw(name); !ok || e.Registration != "test" {
				idx.localFuncs[name] = true
			}
		}
		return false
	})

	return idx
}

func (idx *cppImportIndex) resolveRaw(name string) (*fw.Table, fw.Entry, bool) {
	if idx == nil || name == "" {
		return nil, fw.Entry{}, false
	}
	var (
		foundT *fw.Table
		foundE fw.Entry
		hits   int
	)
	for _, t := range idx.tables {
		if e, ok := t.Names[name]; ok {
			foundT = t
			foundE = e
			hits++
		}
	}
	if hits == 1 {
		return foundT, foundE, true
	}
	return nil, fw.Entry{}, false
}

func (idx *cppImportIndex) resolveName(name string) (*fw.Table, fw.Entry, bool) {
	if idx == nil || name == "" || idx.localMacros[name] || idx.localFuncs[name] {
		return nil, fw.Entry{}, false
	}
	return idx.resolveRaw(name)
}

func (idx *cppImportIndex) resolveMatcher(name string) (*fw.Table, fw.Entry, bool) {
	if idx == nil || name == "" {
		return nil, fw.Entry{}, false
	}
	// Strip optional ::testing:: or testing:: namespace qualifier.
	clean := strings.TrimPrefix(name, "::")
	clean = strings.TrimPrefix(clean, "testing::")
	if idx.localMacros[clean] || idx.localFuncs[clean] {
		return nil, fw.Entry{}, false
	}
	for _, t := range idx.tables {
		if t.Framework != "gmock" {
			continue
		}
		if e, ok := t.Names[clean]; ok && e.Effect == fw.Check && e.Variant != "matcher" {
			return t, e, true
		}
	}
	return nil, fw.Entry{}, false
}

// approximate reports whether a call builds or refines a comparison target
// that accepts a range of values, such as Approx(x).margin(m).
func (idx *cppImportIndex) approximate(s source, fn *node) bool {
	for kind(fn) == "field_expression" && kind(field(fn, "argument")) == "call_expression" {
		fn = field(field(fn, "argument"), "function")
	}
	_, e, ok := idx.resolveName(strings.TrimPrefix(s.text(fn), "::"))
	return ok && e.Variant == "approximate"
}

func cppFrameworkLabels(s source, root *node, add func(string)) {
	idx := s.buildCppImports(root)
	for _, inc := range idx.includes {
		if _, b, ok := s.cppBindInclude(inc); ok && b.Label != "" {
			add(b.Label)
		}
	}
}

func cppImports(s source, root *node) map[string]string {
	out := map[string]string{}
	dir := filepath.Dir(s.path)
	traverse(root, func(n *node) bool {
		if kind(n) != "preproc_include" {
			return true
		}
		p := field(n, "path")
		if p == nil || kind(p) != "string_literal" {
			return false
		}
		inc := cppNormalizeInclude(s.text(p))
		if inc == "" {
			return false
		}
		joined := filepath.ToSlash(filepath.Clean(filepath.Join(dir, inc)))
		out[inc] = joined + "\x00*"
		return false
	})
	return out
}
