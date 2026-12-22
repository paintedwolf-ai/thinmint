package syntax

import (
	"sync"
	"unsafe"

	swift "github.com/alex-pinkus/tree-sitter-swift/bindings/go"
	kotlin "github.com/tree-sitter-grammars/tree-sitter-kotlin/bindings/go"
	ts "github.com/tree-sitter/go-tree-sitter"
	csharp "github.com/tree-sitter/tree-sitter-c-sharp/bindings/go"
	cpp "github.com/tree-sitter/tree-sitter-cpp/bindings/go"
	golang "github.com/tree-sitter/tree-sitter-go/bindings/go"
	java "github.com/tree-sitter/tree-sitter-java/bindings/go"
	javascript "github.com/tree-sitter/tree-sitter-javascript/bindings/go"
	php "github.com/tree-sitter/tree-sitter-php/bindings/go"
	python "github.com/tree-sitter/tree-sitter-python/bindings/go"
	ruby "github.com/tree-sitter/tree-sitter-ruby/bindings/go"
	rust "github.com/tree-sitter/tree-sitter-rust/bindings/go"
	typescript "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

// grammar is a compiled grammar with the names it can produce.
type grammar struct {
	language *ts.Language
	kinds    map[string]bool // named nodes
	tokens   map[string]bool // unnamed nodes
	fields   map[string]bool

	root       string   // the kind that holds a whole file
	symbols    []symbol // by the parser's number, and the last is an error
	fieldNames []string // by the parser's number, and 0 is no field
}

// grammars lists the grammars that a mapping can name.
var grammars = map[string]func() *grammar{
	"cpp":        grammarOf(cpp.Language),
	"csharp":     grammarOf(csharp.Language),
	"go":         grammarOf(golang.Language),
	"java":       grammarOf(java.Language),
	"javascript": grammarOf(javascript.Language),
	"kotlin":     grammarOf(kotlin.Language),
	"php":        grammarOf(php.LanguagePHP),
	"python":     grammarOf(python.Language),
	"ruby":       grammarOf(ruby.Language),
	"rust":       grammarOf(rust.Language),
	"swift":      grammarOf(swift.Language),
	"tsx":        grammarOf(typescript.LanguageTSX),
	"typescript": grammarOf(typescript.LanguageTypescript),
}

func grammarOf(open func() unsafe.Pointer) func() *grammar {
	return sync.OnceValue(func() *grammar {
		l := ts.NewLanguage(open())
		g := &grammar{language: l, kinds: map[string]bool{}, tokens: map[string]bool{}, fields: map[string]bool{}, symbols: []symbol{{}}, fieldNames: []string{""}}
		for id := uint16(1); uint32(id) < l.NodeKindCount(); id++ { // 0 ends the file
			name := l.NodeKindForId(id)
			g.symbols = append(g.symbols, newSymbol(name, l.NodeKindIsNamed(id)))
			switch {
			case !l.NodeKindIsVisible(id) || l.NodeKindIsSupertype(id):
			case l.NodeKindIsNamed(id):
				g.kinds[name] = true
			default:
				g.tokens[name] = true
			}
		}
		for id := uint16(1); uint32(id) <= l.FieldCount(); id++ {
			g.fields[l.FieldNameForId(id)] = true
			g.fieldNames = append(g.fieldNames, l.FieldNameForId(id))
		}
		g.symbols = append(g.symbols, newSymbol(errorKind, true))
		p := ts.NewParser()
		defer p.Close()
		if p.SetLanguage(l) == nil {
			empty := p.Parse(nil, nil)
			defer empty.Close()
			g.root = empty.RootNode().Kind()
		}
		return g
	})
}

func (g *grammar) has(name string) bool {
	if t, ok := tokenText(name); ok {
		return g.tokens[t]
	}
	return g.kinds[name]
}
