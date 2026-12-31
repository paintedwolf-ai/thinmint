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
	goBindObject // assert.New(t) / require.New(t) — condition starts at arg 0
	goBindReflect
	goBindCmp
	goBindErrors
	goBindShadow
)

type goBinding struct {
	kind goBindingKind
	lib  string // "assert" or "require"
}

// extractGoChecks walks one Go test file.
//   - Go guards (`if cond { t.Fatal/Error/Fail... }`) only count as recognized checks
//     so the file is marked read; T405 does NOT judge their condition.
//   - testify `assert` / `require` (with local import aliases) are recognized and
//     evaluated for T405 on True / Equal / NotEqual.
//   - `assert := assert.New(t)` / `require.New(t)` is handled as object form
//     (arguments start at index 0), and any other shadowing keeps that name quiet.
func extractGoChecks(tree *syntax.Tree) []Check {
	root := tree.Root()
	pkgBindings, testingAliases := collectGoImports(root)
	for _, ch := range root.Children() {
		if ch.Kind() == syntax.Function {
			shadowGoName(ch.Name(), pkgBindings)
		} else if ch.Kind() == syntax.Binding {
			empty := ""
			for _, t := range ch.All(syntax.PartTargets) {
				shadowGoTarget(t, &empty, pkgBindings)
			}
		}
	}
	var out []Check
	tracker := newHandlerTracker()
	w := &goWalker{
		tree:           tree,
		testingAliases: testingAliases,
		tracker:        tracker,
		sameFileFns:    collectSameFileFnNames(root),
		out:            &out,
	}
	w.walkNode(root, "", "", pkgBindings, testScope{})
	out = append(out, tracker.evaluate(tree)...)
	return out
}

type goWalker struct {
	tree           *syntax.Tree
	testingAliases map[string]bool
	tracker        *handlerTracker
	sameFileFns    map[string]bool
	out            *[]Check
}

func collectGoImports(root syntax.Node) (map[string]goBinding, map[string]bool) {
	aliases := map[string]goBinding{}
	testingAliases := map[string]bool{}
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
			local := path.Base(impPath)
			if names := n.All(syntax.PartNames); len(names) > 0 {
				if v := names[0].One(syntax.PartValue); v.Valid() && v.Kind() == syntax.Name {
					local = v.Name()
				}
			}
			if local == "len" {
				shadowGoName(local, aliases)
			}
			switch impPath {
			case "testing":
				testingAliases[local] = true
			case "github.com/stretchr/testify/assert":
				aliases[local] = goBinding{kind: goBindPackage, lib: "assert"}
			case "github.com/stretchr/testify/require":
				aliases[local] = goBinding{kind: goBindPackage, lib: "require"}
			case "reflect":
				aliases[local] = goBinding{kind: goBindReflect, lib: "reflect"}
			case "github.com/google/go-cmp/cmp":
				aliases[local] = goBinding{kind: goBindCmp, lib: "cmp"}
			case "errors":
				aliases[local] = goBinding{kind: goBindErrors, lib: "errors"}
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
	return aliases, testingAliases
}

func (w *goWalker) walkNode(n syntax.Node, fnName, tParam string, bindings map[string]goBinding, tc testScope) {
	if !n.Valid() {
		return
	}
	switch n.Kind() {
	case syntax.Function, syntax.Lambda:
		name := n.Name()
		if name == "" {
			name = fnName
		}
		ownTP, tp := goTestingParamInScope(n, tParam, w.testingAliases)
		fnBindings := maps.Clone(bindings)
		// Shadow package/object bindings if rebound as a parameter.
		for _, p := range n.All(syntax.PartParameters) {
			if p.Kind() != syntax.Parameter {
				continue
			}
			if target := p.One(syntax.PartTarget); target.Valid() && target.Kind() == syntax.Name {
				shadowGoName(target.Name(), fnBindings)
			}
		}
		sub := tc
		if (n.Kind() == syntax.Function && strings.HasPrefix(n.Name(), "Test") && goTestingParamType(n, w.testingAliases) == "T") ||
			(n.Kind() == syntax.Lambda && ownTP != "" && isTRunCallArg(n, tParam)) {
			sub = testScope{testID: w.tracker.newTestID(), testRoot: n}
		} else if tc.testID != 0 {
			sub.inNested = true
		}
		// Discarded results only report inside functions with *testing.T, testing.TB, or *testing.F
		// (not *testing.B), never inside a lambda without its own testing param, and never with recover().
		sub.checkDrop = ownTP != "" && !goIsBenchmarkParam(n, w.testingAliases) && !goFnCallsRecover(n)
		if body := n.One(syntax.PartBody); body.Valid() {
			w.walkNode(body, name, tp, fnBindings, sub)
		}
		return
	case syntax.Block:
		// Clone bindings per block so bindings apply in order from their
		// declaration to the end of the block, and leaving the block restores outer state.
		blockBindings := maps.Clone(bindings)
		tp := tParam
		for _, ch := range n.Children() {
			if ch.Kind() == syntax.Binding {
				w.applyGoBinding(ch, fnName, &tp, blockBindings, tc)
				continue
			}
			if tc.checkDrop {
				if lib, reason, ok := goDiscardedCheckReason(ch, blockBindings); ok {
					*w.out = append(*w.out, newDiscardedCheck(w.tree, fnName, ch.Span(), lib, "go", reason))
					continue
				}
			}
			w.walkNode(ch, fnName, tp, blockBindings, tc)
		}
		return
	case syntax.Loop:
		// Clone bindings per loop so init/range bindings stay scoped to the loop.
		loopBindings := maps.Clone(bindings)
		tp := tParam
		if init := n.One(syntax.PartInit); init.Valid() {
			if init.Kind() == syntax.Binding {
				w.applyGoBinding(init, fnName, &tp, loopBindings, tc)
			} else {
				w.walkNode(init, fnName, tp, loopBindings, tc)
			}
		}
		if over := n.One(syntax.PartOver); over.Valid() {
			w.walkNode(over, fnName, tp, loopBindings, tc)
		}
		if target := n.One(syntax.PartTarget); target.Valid() {
			if target.Kind() == syntax.Binding {
				w.applyGoBinding(target, fnName, &tp, loopBindings, tc)
			} else {
				shadowGoTarget(target, &tp, loopBindings)
			}
		}
		for _, part := range []syntax.Part{syntax.PartTest, syntax.PartBody, syntax.PartStep} {
			if child := n.One(part); child.Valid() {
				w.walkNode(child, fnName, tp, loopBindings, tc)
			}
		}
		return
	case syntax.Branch:
		arms := n.All(syntax.PartArms)
		outerErrName := ""
		if tc.testID != 0 && tc.active == nil && len(arms) > 0 {
			outerErrName = goErrNotNilName(arms[0].One(syntax.PartTest))
		}
		if tParam != "" && goBranchHasTFail(n, tParam) {
			constTrue := false
			constReason := ""
			if arms := n.All(syntax.PartArms); len(arms) == 1 && !goNameShadowed(bindings, "len") {
				constTrue, constReason = isNegativeLenComparison("go", arms[0].One(syntax.PartTest))
			}
			*w.out = append(*w.out, Check{
				Path:           w.tree.Path(),
				Function:       fnName,
				Span:           n.Span(),
				Text:           w.tree.Source(n.Span()),
				Library:        "testing",
				Language:       "go",
				ConstantTrue:   constTrue,
				ConstantReason: constReason,
			})
			if outerErrName == "" {
				posErr := tc.innerErrIf || (tc.active != nil && astReadsName(arms[0].One(syntax.PartTest), tc.active.errName))
				w.tracker.recordCheck(tc.testID, n.Span(), tc.active, posErr)
			}
		}
		if tc.testID != 0 && len(arms) > 0 {
			if tc.active == nil {
				if outerErrName != "" {
					if body := arms[0].One(syntax.PartBody); body.Valid() {
						h := w.tracker.addHandler(&errorHandler{
							testID:      tc.testID,
							testRoot:    tc.testRoot,
							stmt:        n,
							handler:     body,
							body:        body,
							errName:     outerErrName,
							lang:        "go",
							fnName:      fnName,
							hasElse:     len(arms) > 1,
							inNestedFn:  tc.inNested,
							sameFileFns: w.sameFileFns,
						})
						w.walkNode(arms[0].One(syntax.PartTest), fnName, tParam, bindings, tc)
						sub := tc
						sub.active = h
						w.walkNode(body, fnName, tParam, bindings, sub)
						for _, arm := range arms[1:] {
							w.walkNode(arm.One(syntax.PartTest), fnName, tParam, bindings, tc)
							w.walkNode(arm.One(syntax.PartBody), fnName, tParam, bindings, tc)
						}
						return
					}
				}
			} else if astReadsName(arms[0].One(syntax.PartTest), tc.active.errName) {
				w.walkNode(arms[0].One(syntax.PartTest), fnName, tParam, bindings, tc)
				sub := tc
				sub.innerErrIf = true
				w.walkNode(arms[0].One(syntax.PartBody), fnName, tParam, bindings, sub)
				for _, arm := range arms[1:] {
					w.walkNode(arm.One(syntax.PartTest), fnName, tParam, bindings, tc)
					w.walkNode(arm.One(syntax.PartBody), fnName, tParam, bindings, tc)
				}
				return
			}
		}
	case syntax.Call:
		if b, method, ok := matchTestifyCall(n, bindings); ok {
			constTrue := false
			constReason := ""
			args := n.All(syntax.PartArguments)
			argOffset := 1
			if b.kind == goBindObject {
				argOffset = 0
			}
			if method == "True" && len(args) > argOffset {
				expr := argValue(args[argOffset])
				hasNonLitFurther := hasNonLiteralArg(args[argOffset+1:])
				constTrue, constReason = constantTrueForm("go", expr, hasNonLitFurther)
				if !constTrue && !goNameShadowed(bindings, "len") {
					constTrue, constReason = isNonNegativeLenComparison("go", expr)
				}
			} else if !goNameShadowed(bindings, "len") && len(args) > argOffset+1 {
				if method == "GreaterOrEqual" && isBuiltinLenCall(argValue(args[argOffset])) && isZeroLiteral(argValue(args[argOffset+1])) {
					constTrue, constReason = true, "len(...) is never negative, so GreaterOrEqual(len(...), 0) always passes"
				} else if method == "LessOrEqual" && isZeroLiteral(argValue(args[argOffset])) && isBuiltinLenCall(argValue(args[argOffset+1])) {
					constTrue, constReason = true, "len(...) is never negative, so LessOrEqual(0, len(...)) always passes"
				}
			}
			*w.out = append(*w.out, Check{
				Path:           w.tree.Path(),
				Function:       fnName,
				Span:           n.Span(),
				Text:           w.tree.Source(n.Span()),
				Library:        "testify/" + b.lib,
				Language:       "go",
				ConstantTrue:   constTrue,
				ConstantReason: constReason,
			})
			if tc.active != nil && !tc.active.goErrProven {
				switch method {
				case "Error", "ErrorIs", "ErrorAs", "ErrorContains", "EqualError":
					if len(args) > argOffset && isNamedVar(argValue(args[argOffset]), tc.active.errName) {
						tc.active.goErrProven = true
					}
				}
				if !tc.active.goErrProven {
					for _, a := range args {
						if goNodeProvesError(a, tc.active.errName, bindings) {
							tc.active.goErrProven = true
							break
						}
					}
				}
			}
			posErr := tc.active != nil && goTestifyReadsErrContent(method, args, argOffset, tc.active.errName)
			w.tracker.recordCheck(tc.testID, n.Span(), tc.active, posErr)
			switch method {
			case "Fail", "Failf", "FailNow", "FailNowf":
				w.tracker.recordFailCall(tc.active, n.Span())
			case "True":
				if len(args) > argOffset && isLitBool("go", argValue(args[argOffset]), false) {
					w.tracker.recordFailCall(tc.active, n.Span())
				}
			case "False":
				if len(args) > argOffset && isLitBool("go", argValue(args[argOffset]), true) {
					w.tracker.recordFailCall(tc.active, n.Span())
				}
			case "NoError", "Nil":
				if tc.active != nil && len(args) > argOffset {
					v := argValue(args[argOffset])
					if v.Valid() && v.Kind() == syntax.Name && v.Name() == tc.active.errName {
						w.tracker.recordFailCall(tc.active, n.Span())
					}
				}
			}
			return
		}
		if tc.active != nil && !tc.active.goErrProven && goCallProvesError(n, tc.active.errName, bindings) {
			tc.active.goErrProven = true
		}
		if tc.testID != 0 {
			if callee := n.One(syntax.PartCallee); callee.Valid() && callee.Kind() == syntax.Name && callee.Name() == "panic" && bindings["panic"].kind != goBindShadow {
				w.tracker.recordFailCall(tc.active, n.Span())
			}
		}
		if tc.testID != 0 && tParam != "" {
			if callee := n.One(syntax.PartCallee); callee.Valid() && callee.Kind() == syntax.Member {
				obj := callee.One(syntax.PartObject)
				name := callee.One(syntax.PartName)
				if obj.Valid() && obj.Kind() == syntax.Name && obj.Name() == tParam && name.Valid() {
					switch name.Name() {
					case "Fatal", "Fatalf", "Error", "Errorf", "Fail", "FailNow":
						w.tracker.recordCheck(tc.testID, n.Span(), tc.active, false)
						w.tracker.recordFailCall(tc.active, n.Span())
					}
				}
			}
			for _, arg := range n.All(syntax.PartArguments) {
				if v := argValue(arg); v.Valid() && v.Kind() == syntax.Name && v.Name() == tParam {
					w.tracker.recordCheck(tc.testID, n.Span(), tc.active, false)
					break
				}
			}
		}
	}
	for _, ch := range n.Children() {
		w.walkNode(ch, fnName, tParam, bindings, tc)
	}
}

func goCallProvesError(n syntax.Node, errName string, bindings map[string]goBinding) bool {
	if !n.Valid() || n.Kind() != syntax.Call {
		return false
	}
	callee := n.One(syntax.PartCallee)
	if !callee.Valid() || callee.Kind() != syntax.Member {
		return false
	}
	obj := callee.One(syntax.PartObject)
	name := callee.One(syntax.PartName)
	args := n.All(syntax.PartArguments)
	if obj.Valid() && obj.Kind() == syntax.Name && name.Valid() {
		if obj.Name() == errName && name.Name() == "Error" && len(args) == 0 {
			return true
		}
		if b, ok := bindings[obj.Name()]; ok && b.kind == goBindErrors && (name.Name() == "Is" || name.Name() == "As") {
			return len(args) > 0 && isErrOrUnwrapped(argValue(args[0]), errName, bindings)
		}
	}
	return false
}

func isErrOrUnwrapped(n syntax.Node, errName string, bindings map[string]goBinding) bool {
	for n.Valid() {
		if isNamedVar(n, errName) {
			return true
		}
		if n.Kind() != syntax.Call {
			return false
		}
		callee := n.One(syntax.PartCallee)
		if !callee.Valid() || callee.Kind() != syntax.Member {
			return false
		}
		obj := callee.One(syntax.PartObject)
		name := callee.One(syntax.PartName)
		args := n.All(syntax.PartArguments)
		if !obj.Valid() || obj.Kind() != syntax.Name || !name.Valid() || name.Name() != "Unwrap" || len(args) != 1 {
			return false
		}
		b, ok := bindings[obj.Name()]
		if !ok || b.kind != goBindErrors {
			return false
		}
		n = argValue(args[0])
	}
	return false
}

func isNamedVar(n syntax.Node, name string) bool {
	return n.Valid() && n.Kind() == syntax.Name && n.Attr(syntax.AttrSpace) != "keyword" && n.Name() == name
}

func goNodeProvesError(n syntax.Node, errName string, bindings map[string]goBinding) bool {
	if !n.Valid() {
		return false
	}
	if goCallProvesError(n, errName, bindings) {
		return true
	}
	for _, ch := range n.Children() {
		if goNodeProvesError(ch, errName, bindings) {
			return true
		}
	}
	return false
}

func (w *goWalker) applyGoBinding(b syntax.Node, fnName string, tp *string, bindings map[string]goBinding, tc testScope) {
	// Walk RHS before applying the new binding in this block.
	for _, v := range b.All(syntax.PartValues) {
		w.walkNode(v, fnName, *tp, bindings, tc)
	}
	targets := b.All(syntax.PartTargets)
	values := b.All(syntax.PartValues)
	if len(targets) == 1 && len(values) == 1 && targets[0].Kind() == syntax.Name {
		tName := targets[0].Name()
		if *tp != "" && tName == *tp {
			*tp = ""
		}
		if lib := goTestifyNewCall(values[0], bindings); lib != "" {
			bindings[tName] = goBinding{kind: goBindObject, lib: lib}
			return
		}
	}
	for _, t := range targets {
		shadowGoTarget(t, tp, bindings)
	}
}

func shadowGoName(name string, bindings map[string]goBinding) {
	if name == "" {
		return
	}
	if name == "len" {
		bindings["len"] = goBinding{kind: goBindShadow}
		return
	}
	if _, exists := bindings[name]; exists {
		bindings[name] = goBinding{kind: goBindShadow}
	}
}

func shadowGoTarget(t syntax.Node, tp *string, bindings map[string]goBinding) {
	if !t.Valid() {
		return
	}
	switch t.Kind() {
	case syntax.Name:
		if *tp != "" && t.Name() == *tp {
			*tp = ""
		}
		shadowGoName(t.Name(), bindings)
	case syntax.Entry:
		shadowGoTarget(t.One(syntax.PartKey), tp, bindings)
		shadowGoTarget(t.One(syntax.PartValue), tp, bindings)
	}
}

func goNameShadowed(bindings map[string]goBinding, name string) bool {
	b, ok := bindings[name]
	return ok && b.kind == goBindShadow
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
	if !obj.Valid() || !name.Valid() {
		return goBinding{}, "", false
	}
	// Chained `assert.New(t).True(...)` / `require.New(t).Equal(...)`.
	if obj.Kind() == syntax.Call {
		if lib := goTestifyNewCall(obj, bindings); lib != "" {
			return goBinding{kind: goBindObject, lib: lib}, name.Name(), true
		}
		return goBinding{}, "", false
	}
	if obj.Kind() != syntax.Name {
		return goBinding{}, "", false
	}
	b, found := bindings[obj.Name()]
	if !found || (b.kind != goBindPackage && b.kind != goBindObject) {
		return goBinding{}, "", false
	}
	// `assert.New(t)` / `require.New(t)` constructs an assertion helper; it is not itself a check.
	if b.kind == goBindPackage && name.Name() == "New" {
		return goBinding{}, "", false
	}
	return b, name.Name(), true
}

func goTestingParamType(fn syntax.Node, testingAliases map[string]bool) string {
	if len(testingAliases) == 0 {
		return ""
	}
	for _, p := range fn.All(syntax.PartParameters) {
		if p.Kind() != syntax.Parameter {
			continue
		}
		typ := p.One(syntax.PartType)
		if !typ.Valid() {
			continue
		}
		src := strings.TrimPrefix(strings.TrimSpace(fn.Tree().Source(typ.Span())), "*")
		pkg, typeName, ok := strings.Cut(src, ".")
		if !ok || !testingAliases[pkg] {
			continue
		}
		switch typeName {
		case "T", "TB", "B", "F":
			return typeName
		}
	}
	return ""
}

func isTRunCallArg(fn syntax.Node, outerTParam string) bool {
	if outerTParam == "" {
		return false
	}
	p := fn.Parent()
	if !p.Valid() || p.Kind() != syntax.Argument {
		return false
	}
	call := p.Parent()
	if !call.Valid() || call.Kind() != syntax.Call {
		return false
	}
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() || callee.Kind() != syntax.Member {
		return false
	}
	obj := callee.One(syntax.PartObject)
	name := callee.One(syntax.PartName)
	return obj.Valid() && obj.Kind() == syntax.Name && obj.Name() == outerTParam &&
		name.Valid() && name.Name() == "Run"
}

// goTestingParamInScope returns the testing parameter introduced directly on n
// (ownTP) and the testing parameter in scope inside n after considering lambda
// capture and parameter shadowing.
func goTestingParamInScope(n syntax.Node, outerTP string, testingAliases map[string]bool) (ownTP, tp string) {
	ownTP = goTestingParamName(n, testingAliases)
	tp = ownTP
	if tp == "" && n.Kind() == syntax.Lambda {
		tp = outerTP
	}
	if tp != "" && ownTP != tp {
		for _, p := range n.All(syntax.PartParameters) {
			if p.Kind() != syntax.Parameter {
				continue
			}
			if target := p.One(syntax.PartTarget); target.Valid() && target.Kind() == syntax.Name && target.Name() == tp {
				tp = ""
				break
			}
		}
	}
	return ownTP, tp
}

func goTestingParamName(fn syntax.Node, testingAliases map[string]bool) string {
	if len(testingAliases) == 0 {
		return ""
	}
	for _, p := range fn.All(syntax.PartParameters) {
		if p.Kind() != syntax.Parameter {
			continue
		}
		typ := p.One(syntax.PartType)
		if !typ.Valid() {
			continue
		}
		src := strings.TrimPrefix(strings.TrimSpace(fn.Tree().Source(typ.Span())), "*")
		pkg, typeName, ok := strings.Cut(src, ".")
		if !ok || !testingAliases[pkg] {
			continue
		}
		switch typeName {
		case "T", "TB", "B", "F":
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
	for _, arm := range arms {
		if body := arm.One(syntax.PartBody); body.Valid() {
			scan(body)
			if found {
				return true
			}
		}
	}
	return false
}

func argValue(arg syntax.Node) syntax.Node {
	if !arg.Valid() || arg.Kind() != syntax.Argument || arg.Attr(syntax.AttrSpread) != "" || arg.Attr(syntax.AttrLabel) != "" {
		return syntax.Node{}
	}
	return arg.One(syntax.PartValue)
}

func hasNonLiteralArg(args []syntax.Node) bool {
	for _, extra := range args {
		if !extra.Valid() || extra.Kind() != syntax.Argument || extra.Attr(syntax.AttrSpread) != "" {
			continue
		}
		ev := extra.One(syntax.PartValue)
		if ev.Valid() && ev.Kind() != syntax.Literal && ev.Kind() != syntax.Opaque && ev.Kind() != syntax.Loss {
			return true
		}
	}
	return false
}
