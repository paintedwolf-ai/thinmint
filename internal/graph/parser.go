package graph

import (
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	ts "github.com/tree-sitter/go-tree-sitter"
	golang "github.com/tree-sitter/tree-sitter-go/bindings/go"
	js "github.com/tree-sitter/tree-sitter-javascript/bindings/go"
	py "github.com/tree-sitter/tree-sitter-python/bindings/go"
	rs "github.com/tree-sitter/tree-sitter-rust/bindings/go"
	typescript "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

type node = ts.Node
type source struct {
	path, lang string
	data       []byte
	bindings   *jsBindings
	pyShadow   map[string]bool
	fw         *frameworks.Set
}

func (s source) text(n *node) string {
	if n == nil {
		return ""
	}
	return n.Utf8Text(s.data)
}
func field(n *node, k string) *node {
	if n == nil {
		return nil
	}
	return n.ChildByFieldName(k)
}
func kind(n *node) string {
	if n == nil {
		return ""
	}
	return n.Kind()
}
func line(n *node) int { return int(n.StartPosition().Row) + 1 }
func traverse(n *node, visit func(*node) bool) {
	if n == nil || !visit(n) {
		return
	}
	c := n.NamedChildCount()
	for i := uint(0); i < c; i++ {
		traverse(n.NamedChild(i), visit)
	}
}
func testLanguage(path string) string {
	base := filepath.Base(path)
	ext := strings.TrimPrefix(filepath.Ext(base), ".")
	stem := strings.TrimSuffix(base, "."+ext)
	switch ext {
	case "go":
		if strings.HasSuffix(stem, "_test") {
			return ext
		}
	case "py":
		if strings.HasPrefix(stem, "test_") || strings.HasSuffix(stem, "_test") || stem == "tests" || strings.Contains("/"+path, "/tests/") {
			return ext
		}
	case "rs":
		return ext
	case "ts", "tsx", "js", "jsx", "mjs", "cjs", "mts", "cts":
		if strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, ".spec") || strings.HasSuffix(stem, "_test") || strings.HasPrefix(stem, "test-") || stem == "test" || strings.Contains("/"+path, "/__tests__/") || strings.Contains("/"+path, "/test/") || strings.Contains("/"+path, "/tests/") {
			switch ext {
			case "tsx":
				return "tsx"
			case "ts", "mts", "cts":
				return "ts"
			default:
				return "js"
			}
		}
	}
	return ""
}

var grammars = map[string]func() unsafe.Pointer{"go": golang.Language, "py": py.Language, "rs": rs.Language, "js": js.Language, "ts": typescript.LanguageTypescript, "tsx": typescript.LanguageTSX}

type parsers map[string]*ts.Parser

func (p parsers) close() {
	for _, v := range p {
		v.Close()
	}
}
func (p parsers) parse(s source) (*ts.Tree, error) {
	v := p[s.lang]
	if v == nil {
		v = ts.NewParser()
		p[s.lang] = v
		if err := v.SetLanguage(ts.NewLanguage(grammars[s.lang]())); err != nil {
			return nil, err
		}
	}
	t := v.Parse(s.data, nil)
	if t == nil {
		return nil, fmt.Errorf("cannot parse %s", s.path)
	}
	return t, nil
}

func TestFile(path string) bool { return testLanguage(path) != "" }
func Language(path string) string {
	switch ext := strings.TrimPrefix(filepath.Ext(path), "."); ext {
	case "go", "py", "rs", "ts", "tsx", "js":
		return ext
	case "jsx", "mjs", "cjs":
		return "js"
	case "mts", "cts":
		return "ts"
	}
	return ""
}
func (s source) span(n *node) Span {
	if n == nil {
		return Span{}
	}
	p := n.StartPosition()
	return Span{Path: s.path, Line: int(p.Row) + 1, Column: int(p.Column) + 1, Start: int(n.StartByte()), End: int(n.EndByte())}
}
