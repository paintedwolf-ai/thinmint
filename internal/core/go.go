package core

import (
	"maps"
	"path"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

type goBindingKind uint8

const (
	goBindNone goBindingKind = iota
	goBindPackage
	goBindObject // assert.New(t) / require.New(t) — condition starts at arg 0 (584.1)
	goBindShadow
)

type goBinding struct {
	kind goBindingKind
	lib  string // "assert" or "require"
}

// extractGoChecks walks one Go test file.
// Per 581 & 584:
//   - Go guards (`if cond { t.Fatal/Error/Fail... }`) only count as recognized checks
//     so the file is marked read; T405 does NOT judge their condition.
//   - testify `assert` / `require` (with local import aliases) are recognized and
//     evaluated for T405 on True / Equal / NotEqual.
//   - `assert := assert.New(t)` / `require.New(t)` is handled as object form
//     (arguments start at index 0), and any other shadowing keeps that name quiet.
func extractGoChecks(tree *syntax.Tree) []Check {
	root := tree.Root()
	pkgBindings := collectGoTestifyAliases(root)
	var out []Check
	w := &goWalker{
		tree: tree,
		out:  &out,
	}
	w.walkNode(root, "", "", pkgBindings)
	return out
}

type goWalker struct {
	tree *syntax.Tree
	out  *[]Check
}

func collectGoTestifyAliases(root syntax.Node) map[string]goBinding {
	aliases := map[string]goBinding{}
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
				aliases[local] = goBinding{kind: goBindPackage, lib: lib}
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

func (w *goWalker) walkNode(n syntax.Node, fnName, tParam string, bindings map[string]goBinding) {
	if !n.Valid() {
		return
	}
	switch n.Kind() {
	case syntax.Function, syntax.Lambda:
		name := n.Name()
		tp := goTestingParamName(n)
		fnBindings := maps.Clone(bindings)
		// Shadow package bindings if a parameter has the same name (584.2).
		for _, p := range n.All(syntax.PartParameters) {
			if p.Kind() != syntax.Parameter {
				continue
			}
			if target := p.One(syntax.PartTarget); target.Valid() && target.Kind() == syntax.Name {
				if _, exists := fnBindings[target.Name()]; exists {
					fnBindings[target.Name()] = goBinding{kind: goBindShadow}
				}
			}
		}
		// Detect local `x := assert.New(t)` / `x := require.New(t)` or shadowing inside the function (584.1, 584.2).
		if body := n.One(syntax.PartBody); body.Valid() {
			collectGoLocalBindings(body, fnBindings)
			w.walkNode(body, name, tp, fnBindings)
		}
		return
	case syntax.Branch:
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
		if b, method, ok := matchTestifyCall(n, bindings); ok {
			constTrue := false
			args := n.All(syntax.PartArguments)
			argOffset := 1
			if b.kind == goBindObject {
				argOffset = 0
			}
			switch method {
			case "True":
				if len(args) > argOffset {
					expr := argValue(args[argOffset])
					hasNonLitFurther := hasNonLiteralArg(args[argOffset+1:])
					constTrue = isConstantTrue("go", expr, hasNonLitFurther)
				}
			case "Equal", "EqualValues", "Exactly":
				if len(args) > argOffset+1 {
					constTrue = literalEqual("go", argValue(args[argOffset]), argValue(args[argOffset+1]))
				}
			case "NotEqual", "NotEqualValues":
				if len(args) > argOffset+1 {
					constTrue = literalNotEqual("go", argValue(args[argOffset]), argValue(args[argOffset+1]))
				}
			}
			*w.out = append(*w.out, Check{
				Path:         w.tree.Path(),
				Function:     fnName,
				Span:         n.Span(),
				Text:         w.tree.Source(n.Span()),
				Library:      "testify/" + b.lib,
				Language:     "go",
				ConstantTrue: constTrue,
			})
			return
		}
	}
	for _, ch := range n.Children() {
		w.walkNode(ch, fnName, tParam, bindings)
	}
}

// collectGoLocalBindings records `x := assert.New(t)` / `require.New(t)` bindings
// and marks any other local rebinding of a package name as shadowed (584.1, 584.2).
func collectGoLocalBindings(n syntax.Node, bindings map[string]goBinding) {
	if !n.Valid() || n.Kind() == syntax.Function {
		return
	}
	if n.Kind() == syntax.Binding {
		targets := n.All(syntax.PartTargets)
		values := n.All(syntax.PartValues)
		if len(targets) == 1 && len(values) == 1 && targets[0].Kind() == syntax.Name {
			tName := targets[0].Name()
			if lib := goTestifyNewCall(values[0], bindings); lib != "" {
				bindings[tName] = goBinding{kind: goBindObject, lib: lib}
				return
			}
			if _, exists := bindings[tName]; exists {
				bindings[tName] = goBinding{kind: goBindShadow}
				return
			}
		} else {
			for _, t := range targets {
				if t.Kind() == syntax.Name {
					if _, exists := bindings[t.Name()]; exists {
						bindings[t.Name()] = goBinding{kind: goBindShadow}
					}
				}
			}
		}
	}
	for _, ch := range n.Children() {
		collectGoLocalBindings(ch, bindings)
	}
}

func goTestifyNewCall(n syntax.Node, bindings map[string]goBinding) string {
	if !n.Valid() || n.Kind() != syntax.Call {
		return ""
	}
	callee := n.One(syntax.PartCallee)
	if !callee.Valid() || callee.Kind() != syntax.Member {
		return ""
	}
	obj := callee.One(syntax.PartObject)
	name := callee.One(syntax.PartName)
	if !obj.Valid() || obj.Kind() != syntax.Name || !name.Valid() || name.Name() != "New" {
		return ""
	}
	if b, ok := bindings[obj.Name()]; ok && b.kind == goBindPackage {
		return b.lib
	}
	return ""
}

func matchTestifyCall(call syntax.Node, bindings map[string]goBinding) (goBinding, string, bool) {
	if len(bindings) == 0 {
		return goBinding{}, "", false
	}
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() || callee.Kind() != syntax.Member {
		return goBinding{}, "", false
	}
	obj := callee.One(syntax.PartObject)
	name := callee.One(syntax.PartName)
	if !obj.Valid() || obj.Kind() != syntax.Name || !name.Valid() {
		return goBinding{}, "", false
	}
	b, found := bindings[obj.Name()]
	if !found || (b.kind != goBindPackage && b.kind != goBindObject) {
		return goBinding{}, "", false
	}
	return b, name.Name(), true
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
