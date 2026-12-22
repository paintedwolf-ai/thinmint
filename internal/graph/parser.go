package graph

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	ts "github.com/tree-sitter/go-tree-sitter"
)

type node = ts.Node
type source struct {
	path, lang               string
	adapter                  *adapter
	data                     []byte
	bindings                 *jsBindings
	pyImports                map[string]string
	pyClasses                *pyClassIndex
	pyShadow                 map[string]bool
	localShadow              map[string]bool
	classFields              map[string]bool
	javaImports              *javaImportIndex
	kotlinImports            *kotlinImportIndex
	kotlinSpecs              *kotlinSpecIndex
	csharpImports            *csharpImportIndex
	rubyImports              *rubyImportIndex
	phpImports               *phpImportIndex
	phpClasses               *phpClassIndex
	swiftImports             *swiftImportIndex
	swiftTypes               *swiftTypeIndex
	cppImports               *cppImportIndex
	fw                       *frameworks.Set
	receiver, targetReceiver string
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
	a := adapterForPath(path)
	if a == nil {
		return ""
	}
	base := filepath.Base(path)
	ext := strings.TrimPrefix(filepath.Ext(base), ".")
	stem := strings.TrimSuffix(base, "."+ext)
	if a.testFile(path, stem) {
		return a.name
	}
	return ""
}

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
		a := s.adapter
		if a == nil {
			a = adapterFor(s.lang)
		}
		if err := v.SetLanguage(ts.NewLanguage(a.grammar())); err != nil {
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
	if a := adapterForPath(path); a != nil {
		return a.name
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
