package core

import (
	"path"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// extractGoChecks walks one Go test file.
// Per 581:
//   - Go guards (`if cond { t.Fatal/Error/Fail... }`) only count as recognized checks
//     so the file is marked read; T405 does NOT judge their condition.
//   - testify `assert` / `require` (with local import aliases) are recognized and
//     evaluated for T405 on True / Equal / NotEqual.
func extractGoChecks(tree *syntax.Tree) []Check {
	root := tree.Root()
	testifyAliases := collectGoTestifyAliases(root)
	var out []Check
	w := &goWalker{
		tree:           tree,
		testifyAliases: testifyAliases,
		out:            &out,
	}
	w.walkNode(root, "", "")
	return out
}

type goWalker struct {
	tree           *syntax.Tree
	testifyAliases map[string]string // local name -> "assert" or "require"
	out            *[]Check
}

func collectGoTestifyAliases(root syntax.Node) map[string]string {
	aliases := map[string]string{}
	var visit func(syntax.Node)
	visit = func(n syntax.Node) {
		if !n.Valid() {
			return
		}
		if n.Kind() == syntax.Import {
			impPath := ""
			if p := n.One(syntax.PartPath); p.Valid() && p.Kind() == syntax.Literal {
				impPath = p.Literal().Value
			}
			var lib string
			switch impPath {
			case "github.com/stretchr/testify/assert":
				lib = "assert"
			case "github.com/stretchr/testify/require":
				lib = "require"
			}
			if lib != "" {
				local := path.Base(impPath)
				if names := n.All(syntax.PartNames); len(names) > 0 {
					if v := names[0].One(syntax.PartValue); v.Valid() && v.Kind() == syntax.Name {
						local = v.Name()
					}
				}
				aliases[local] = lib
			}
			return
		}
		if n.Kind() == syntax.Function {
			return
		}
		for _, ch := range n.Children() {
			visit(ch)
		}
	}
	visit(root)
	return aliases
}

func (w *goWalker) walkNode(n syntax.Node, fnName, tParam string) {
	if !n.Valid() {
		return
	}
	switch n.Kind() {
	case syntax.Function:
		name := n.Name()
		tp := goTestingParamName(n)
		if body := n.One(syntax.PartBody); body.Valid() {
			w.walkNode(body, name, tp)
		}
		return
	case syntax.Branch:
		// Recognize `if cond { t.Fatal(...) }` guards as checks that make the file count
		// as read, WITHOUT judging their condition for T405 (581).
		if tParam != "" && goBranchHasTFail(n, tParam) {
			*w.out = append(*w.out, Check{
				Path:         w.tree.Path(),
				Function:     fnName,
				Span:         n.Span(),
				Text:         w.tree.Source(n.Span()),
				Library:      "testing",
				Language:     "go",
				ConstantTrue: false,
			})
		}
	case syntax.Call:
		if lib, method, ok := w.matchTestifyCall(n); ok {
			constTrue := false
			args := n.All(syntax.PartArguments)
			// testify signature: assert.True(t, cond, ...), assert.Equal(t, expected, actual, ...)
			switch method {
			case "True":
				if len(args) >= 2 {
					expr := argValue(args[1])
					hasNonLitFurther := hasNonLiteralArg(args[2:])
					constTrue = isConstantTrue("go", expr, hasNonLitFurther)
				}
			case "Equal", "EqualValues", "Exactly":
				if len(args) >= 3 {
					constTrue = literalEqual("go", argValue(args[1]), argValue(args[2]))
				}
			case "NotEqual", "NotEqualValues":
				if len(args) >= 3 {
					constTrue = literalNotEqual("go", argValue(args[1]), argValue(args[2]))
				}
			}
			*w.out = append(*w.out, Check{
				Path:         w.tree.Path(),
				Function:     fnName,
				Span:         n.Span(),
				Text:         w.tree.Source(n.Span()),
				Library:      "testify/" + lib,
				Language:     "go",
				ConstantTrue: constTrue,
			})
			return
		}
	}
	for _, ch := range n.Children() {
		w.walkNode(ch, fnName, tParam)
	}
}

func (w *goWalker) matchTestifyCall(call syntax.Node) (lib, method string, ok bool) {
	if len(w.testifyAliases) == 0 {
		return "", "", false
	}
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() || callee.Kind() != syntax.Member {
		return "", "", false
	}
	obj := callee.One(syntax.PartObject)
	name := callee.One(syntax.PartName)
	if !obj.Valid() || obj.Kind() != syntax.Name || !name.Valid() {
		return "", "", false
	}
	lib, found := w.testifyAliases[obj.Name()]
	if !found {
		return "", "", false
	}
	return lib, name.Name(), true
}

func goTestingParamName(fn syntax.Node) string {
	for _, p := range fn.All(syntax.PartParameters) {
		if p.Kind() != syntax.Parameter {
			continue
		}
		typ := p.One(syntax.PartType)
		if !typ.Valid() {
			continue
		}
		src := fn.Tree().Source(typ.Span())
		if strings.Contains(src, "testing.T") || strings.Contains(src, "testing.TB") || strings.Contains(src, "testing.B") || strings.Contains(src, "testing.F") {
			target := p.One(syntax.PartTarget)
			if target.Valid() && target.Kind() == syntax.Name {
				return target.Name()
			}
		}
	}
	return ""
}

func goBranchHasTFail(branch syntax.Node, tParam string) bool {
	arms := branch.All(syntax.PartArms)
	if len(arms) == 0 {
		return false
	}
	body := arms[0].One(syntax.PartBody)
	if !body.Valid() {
		return false
	}
	found := false
	var scan func(syntax.Node)
	scan = func(n syntax.Node) {
		if found || !n.Valid() {
			return
		}
		if n.Kind() == syntax.Call {
			callee := n.One(syntax.PartCallee)
			if callee.Valid() && callee.Kind() == syntax.Member {
				obj := callee.One(syntax.PartObject)
				name := callee.One(syntax.PartName)
				if obj.Valid() && obj.Kind() == syntax.Name && obj.Name() == tParam && name.Valid() {
					switch name.Name() {
					case "Fatal", "Fatalf", "Error", "Errorf", "Fail", "FailNow":
						found = true
						return
					}
				}
			}
		}
		for _, ch := range n.Children() {
			scan(ch)
		}
	}
	scan(body)
	return found
}

func argValue(arg syntax.Node) syntax.Node {
	if !arg.Valid() {
		return syntax.Node{}
	}
	if v := arg.One(syntax.PartValue); v.Valid() {
		return v
	}
	return firstChild(arg)
}

func hasNonLiteralArg(args []syntax.Node) bool {
	for _, extra := range args {
		ev := argValue(extra)
		if ev.Valid() && ev.Kind() != syntax.Literal {
			return true
		}
	}
	return false
}
