package syntax

import (
	"embed"
	"fmt"
	"strings"
	"sync"

	ts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars/runtime"
)

//go:generate sh -c "cd grammars && sh generate.sh"

//go:embed grammars/*.bin
var tables embed.FS

//go:embed grammars/sources
var pins string

// GrammarSources lists the modules whose parser tables are embedded.
func GrammarSources() []string {
	var sources []string
	for line := range strings.Lines(pins) {
		source, _, _ := strings.Cut(line, " h1:")
		sources = append(sources, source)
	}
	return sources
}

func init() {
	grammarruntime.RegisterJavascriptSupport()
	grammarruntime.RegisterPythonSupport()
	grammarruntime.RegisterRustSupport()
	grammarruntime.RegisterTsxSupport()
	grammarruntime.RegisterTypescriptSupport()
}

// grammar is a compiled grammar with the names it can produce.
type grammar struct {
	name     string
	language *ts.Language
	kinds    map[string]bool // named nodes
	tokens   map[string]bool // unnamed nodes
	fields   map[string]bool

	root       string   // the kind that holds a whole file
	symbols    []symbol // by the parser's number, and the last is an error
	fieldNames []string // by the parser's number, and 0 is no field
}

// grammars lists the grammars that a mapping can name.
var grammars = map[string]func() (*grammar, error){
	"go":         grammarOf("go"),
	"javascript": grammarOf("javascript"),
	"python":     grammarOf("python"),
	"rust":       grammarOf("rust"),
	"tsx":        grammarOf("tsx"),
	"typescript": grammarOf("typescript"),
}

func grammarOf(name string) func() (*grammar, error) {
	return sync.OnceValues(func() (*grammar, error) {
		data, err := tables.ReadFile("grammars/" + name + ".bin")
		if err != nil {
			return nil, err
		}
		l, err := grammarruntime.DecodeAndCertifyLanguageBlob(name, data)
		if err != nil {
			return nil, err
		}
		if len(l.ExternalSymbols) != 0 && l.ExternalScanner == nil {
			return nil, fmt.Errorf("no external scanner for %s", name)
		}
		g := &grammar{name: name, language: l, kinds: map[string]bool{}, tokens: map[string]bool{}, fields: map[string]bool{}, symbols: []symbol{{}}, fieldNames: []string{""}}
		for id := 1; id < len(l.SymbolNames); id++ { // 0 ends the file
			meta := l.SymbolMetadata[id]
			// Match Node.Type: the table escapes each question mark,
			// including both in ?? and the first character of ?.
			name := strings.ReplaceAll(l.SymbolNames[id], `\?`, "?")
			g.symbols = append(g.symbols, newSymbol(name, meta.Named))
			switch {
			case !meta.Visible || meta.Supertype:
			case meta.Named:
				g.kinds[name] = true
			default:
				g.tokens[name] = true
			}
		}
		for id := 1; id < len(l.FieldNames); id++ {
			g.fields[l.FieldNames[id]] = true
			g.fieldNames = append(g.fieldNames, l.FieldNames[id])
		}
		g.symbols = append(g.symbols, newSymbol(errorKind, true))
		empty, err := ts.NewParser(l).Parse(nil)
		if empty != nil {
			defer empty.Release()
		}
		if err != nil {
			return nil, err
		}
		if empty == nil || empty.RootNode() == nil || empty.ParseStoppedEarly() {
			return nil, fmt.Errorf("missing root for %s", name)
		}
		g.root = empty.RootNode().Type(l)
		return g, nil
	})
}

func (g *grammar) has(name string) bool {
	if t, ok := tokenText(name); ok {
		return g.tokens[t]
	}
	return g.kinds[name]
}
