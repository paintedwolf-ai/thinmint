package core

import (
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// extractRustChecks walks one Rust file and recognizes built-in assert macros
// (`assert!`, `assert_eq!`, `assert_ne!`, and `debug_assert*` variants).
// Only checks inside a test function (`#[test]`, `#[tokio::test]`, etc.)
// or inside a `#[cfg(test)]` module (or under `tests/`) are judged. Assertions in
// production code are never judged.
func extractRustChecks(tree *syntax.Tree) []Check {
	root := tree.Root()
	inTestsDir := strings.HasPrefix(tree.Path(), "tests/") || strings.Contains(tree.Path(), "/tests/")
	var out []Check
	hasCustom := rustHasCustomMatches(root)
	tracker := newHandlerTracker()
	w := &rustWalker{
		tree:             tree,
		hasCustomMatches: hasCustom,
		tracker:          tracker,
		sameFileFns:      collectSameFileFnNames(root),
		out:              &out,
	}
	w.walkNode(root, "", inTestsDir, testScope{})
	out = append(out, tracker.evaluate(tree)...)
	return out
}

type rustWalker struct {
	tree             *syntax.Tree
	hasCustomMatches bool
	tracker          *handlerTracker
	sameFileFns      map[string]bool
	out              *[]Check
}

func (w *rustWalker) walkNode(n syntax.Node, fnName string, inTestScope bool, tc testScope) {
	if !n.Valid() {
		return
	}
	switch n.Kind() {
	case syntax.Branch:
		// `#[cfg(test)] mod tests { ... }` is lowered by rs.yaml as a Branch with
		// AttrDecided=="build" and an arm whose test is exactly `test`.
		if n.Attr(syntax.AttrDecided) == "build" && rustCfgIsExactTest(n) {
			for _, arm := range n.All(syntax.PartArms) {
				if body := arm.One(syntax.PartBody); body.Valid() {
					w.walkNode(body, fnName, true, tc)
				}
			}
			return
		}
		if tc.testID != 0 {
			arms := n.All(syntax.PartArms)
			if len(arms) > 0 {
				if errName := rustIfLetErrNode(arms[0].One(syntax.PartTest)); errName != "" {
					body := arms[0].One(syntax.PartBody)
					if body.Valid() {
						h := w.tracker.addHandler(&errorHandler{
							testID:      tc.testID,
							testRoot:    tc.testRoot,
							stmt:        n,
							handler:     body,
							body:        body,
							errName:     errName,
							lang:        "rs",
							fnName:      fnName,
							hasElse:     len(arms) > 1,
							inNestedFn:  tc.inNested || tc.active != nil,
							sameFileFns: w.sameFileFns,
						})
						w.walkNode(arms[0].One(syntax.PartTest), fnName, inTestScope, tc)
						sub := tc
						sub.active = h
						w.walkNode(body, fnName, inTestScope, sub)
						for _, arm := range arms[1:] {
							w.walkNode(arm.One(syntax.PartTest), fnName, inTestScope, tc)
							w.walkNode(arm.One(syntax.PartBody), fnName, inTestScope, tc)
						}
						return
					}
				}
			}
		}
	case syntax.Function:
		name := n.Name()
		isTestAttr := rustHasTestAttr(n)
		isProp := tc.inPropTest || rustHasAttr(n, "quickcheck")
		fnInTest := inTestScope || isTestAttr
		sub := tc
		if isTestAttr && !isProp {
			sub = testScope{testID: w.tracker.newTestID(), testRoot: n}
		} else if tc.testID != 0 {
			sub.inNested = true
		}
		sub.inPropTest = isProp
		sub.panicScope = tc.panicScope || rustHasAttr(n, "should_panic") || rustHasAttr(n, "bench")
		if body := n.One(syntax.PartBody); body.Valid() {
			w.walkNode(body, name, fnInTest, sub)
		}
		return
	case syntax.Lambda:
		sub := tc
		if tc.testID != 0 {
			sub.inNested = true
		}
		for _, ch := range n.Children() {
			w.walkNode(ch, fnName, inTestScope, sub)
		}
		return
	case syntax.Block:
		if inTestScope && !tc.panicScope && !w.hasCustomMatches {
			items := n.All(syntax.PartItems)
			discardsTail := n.Has(syntax.DiscardsTail)
			for i, item := range items {
				if (i < len(items)-1 || discardsTail) && rustIsMatchesMacroCall(item) {
					*w.out = append(*w.out, newDiscardedCheck(w.tree, fnName, item.Span(), "std", "rs",
						"matches!(...) statement discards its boolean result"))
					continue
				}
				w.walkNode(item, fnName, inTestScope, tc)
			}
			return
		}
	case syntax.Call:
		if n.Attr(syntax.AttrForm) == "macro" {
			if callee := n.One(syntax.PartCallee); callee.Valid() && callee.Name() == "proptest" {
				sub := tc
				sub.inPropTest = true
				for _, ch := range n.Children() {
					w.walkNode(ch, fnName, inTestScope, sub)
				}
				return
			}
		}
		if !inTestScope {
			return
		}
		if macroName := rustAssertMacroName(n); macroName != "" {
			args := n.All(syntax.PartArguments)
			constTrue := false
			constReason := ""
			if (macroName == "assert" || macroName == "debug_assert") && len(args) >= 1 {
				constTrue, constReason = constantTrueForm("rs", argValue(args[0]), hasNonLiteralArg(args[1:]))
			}
			*w.out = append(*w.out, Check{
				Path:           w.tree.Path(),
				Function:       fnName,
				Span:           n.Span(),
				Text:           w.tree.Source(n.Span()),
				Library:        "std",
				Language:       "rs",
				ConstantTrue:   constTrue,
				ConstantReason: constReason,
			})
			posErr := tc.active != nil && rustAssertReadsErrInCondition(macroName, args, tc.active.errName)
			w.tracker.recordCheck(tc.testID, n.Span(), tc.active, posErr)
			if (macroName == "assert" || macroName == "debug_assert") && len(args) >= 1 && isLitBool("rs", argValue(args[0]), false) {
				w.tracker.recordFailCall(tc.active, n.Span())
			}
			return
		}
		if tc.testID != 0 {
			if n.Attr(syntax.AttrForm) == "macro" {
				if callee := n.One(syntax.PartCallee); callee.Valid() {
					if nm := callee.Name(); nm == "panic" || nm == "unreachable" || nm == "todo" || nm == "unimplemented" {
						w.tracker.recordCheck(tc.testID, n.Span(), tc.active, false)
						w.tracker.recordFailCall(tc.active, n.Span())
					}
				}
			} else if callee := n.One(syntax.PartCallee); callee.Valid() && callee.Kind() == syntax.Member {
				if nm := callee.One(syntax.PartName); nm.Valid() && (nm.Name() == "unwrap" || nm.Name() == "expect") {
					w.tracker.recordCheck(tc.testID, n.Span(), tc.active, false)
				}
			}
		}
	}
	for _, ch := range n.Children() {
		w.walkNode(ch, fnName, inTestScope, tc)
	}
}

func rustCfgIsExactTest(branch syntax.Node) bool {
	for _, arm := range branch.All(syntax.PartArms) {
		testNode := arm.One(syntax.PartTest)
		if !testNode.Valid() {
			continue
		}
		if strings.TrimSpace(branch.Tree().Source(testNode.Span())) == "test" {
			return true
		}
	}
	return false
}

func rustHasTestAttr(fn syntax.Node) bool {
	return rustHasAttr(fn, "test") || rustHasAttr(fn, "rstest") || rustHasAttr(fn, "bench")
}

func rustHasAttr(fn syntax.Node, want string) bool {
	for _, ann := range fn.All(syntax.PartAnnotations) {
		val := ann.One(syntax.PartValue)
		if !val.Valid() {
			continue
		}
		target := val
		if val.Kind() == syntax.Call {
			target = val.One(syntax.PartCallee)
		}
		if !target.Valid() {
			continue
		}
		var name string
		if target.Kind() == syntax.Name {
			name = target.Name()
		} else if target.Kind() == syntax.Member {
			if n := target.One(syntax.PartName); n.Valid() {
				name = n.Name()
			}
		}
		if name == want {
			return true
		}
	}
	return false
}

func rustAssertMacroName(call syntax.Node) string {
	if call.Attr(syntax.AttrForm) != "macro" {
		return ""
	}
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() {
		return ""
	}
	var name string
	if callee.Kind() == syntax.Name {
		name = callee.Name()
	} else if callee.Kind() == syntax.Member {
		if n := callee.One(syntax.PartName); n.Valid() {
			name = n.Name()
		}
	}
	switch name {
	case "assert", "assert_eq", "assert_ne", "debug_assert", "debug_assert_eq", "debug_assert_ne":
		return name
	default:
		return ""
	}
}
