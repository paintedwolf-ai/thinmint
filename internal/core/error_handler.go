package core

import (
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

type errorHandlerCandidate struct {
	testID       int
	testRoot     syntax.Node
	stmt         syntax.Node
	handler      syntax.Node
	body         syntax.Node
	errName      string
	lang         string
	fnName       string
	tParam       string
	valExprText  string
	inNestedFn   bool
	sameFileFns  map[string]bool
	tryBody      syntax.Node
	hasElse      bool
	checksInBody []Check
}

func spanContains(outer, inner syntax.Span) bool {
	return inner.Start >= outer.Start && inner.End <= outer.End
}

func nodeHasOpaqueOrLoss(n syntax.Node) bool {
	if !n.Valid() {
		return false
	}
	if n.Kind() == syntax.Opaque || n.Kind() == syntax.Loss {
		return true
	}
	for _, ch := range n.Children() {
		if nodeHasOpaqueOrLoss(ch) {
			return true
		}
	}
	return false
}

// evaluateErrorHandlerCandidates is the single shared owner for T410 across
// Python, JS/TS, Go, and Rust. It returns one finding-eligible Check per
// qualifying handler.
func evaluateErrorHandlerCandidates(tree *syntax.Tree, cands []errorHandlerCandidate, testChecks map[int][]Check) []Check {
	if len(cands) == 0 {
		return nil
	}
	// Group handler spans per testID so multiple handlers in the same test
	// do not suppress one another (612.1).
	handlerSpans := map[int][]syntax.Span{}
	for _, c := range cands {
		handlerSpans[c.testID] = append(handlerSpans[c.testID], c.handler.Span())
	}
	var out []Check
	for _, cand := range cands {
		if cand.inNestedFn || cand.hasElse || cand.errName == "" {
			continue
		}
		if len(cand.checksInBody) == 0 {
			continue
		}
		if nodeHasOpaqueOrLoss(cand.testRoot) {
			continue
		}
		// Must have NO check outside handlers in this test unit.
		if hasCheckOutsideHandlers(testChecks[cand.testID], handlerSpans[cand.testID]) {
			continue
		}
		// Handler must contain at least one check that reads errName, and
		// must not be exclusively negative message assertions.
		if !handlerReadsErrorWithPositiveCheck(tree, cand) {
			continue
		}
		// Quiet if handler unconditionally raises/throws/fails.
		if handlerUnconditionallyFails(cand) {
			continue
		}
		// Quiet if try body calls a same-file function or self/this/cls method (612.3).
		if cand.tryBody.Valid() && tryBodyHasRiskyCall(cand.tryBody, cand.sameFileFns) {
			continue
		}
		// Quiet if anything after stmt up to testRoot (including enclosing blocks/finally)
		// contains a call, raise, throw, or fail (612.2).
		if hasCallOrExitAfterStmt(cand.stmt, cand.testRoot, handlerSpans[cand.testID]) {
			continue
		}
		// Go: quiet if any call outside handlers passes tParam (also before the if).
		if cand.lang == "go" && cand.tParam != "" && goTestCallsWithTOutsideHandlers(cand.testRoot, cand.tParam, handlerSpans[cand.testID]) {
			continue
		}
		// Rust: quiet if assert*/panic!/unreachable! or ?/.unwrap()/.expect() on the same value
		// appears outside the if let Err(e) block.
		if cand.lang == "rs" && rustGuardsOutsideHandlers(cand.testRoot, cand.valExprText, handlerSpans[cand.testID]) {
			continue
		}
		out = append(out, Check{
			Path:               tree.Path(),
			Function:           cand.fnName,
			Span:               cand.handler.Span(),
			Text:               tree.Source(cand.handler.Span()),
			Library:            cand.lang,
			Language:           cand.lang,
			ErrorHandlerOnly:   true,
			ErrorHandlerReason: "if no error comes, this test checks nothing",
		})
	}
	return out
}

func hasCheckOutsideHandlers(checks []Check, spans []syntax.Span) bool {
	for _, c := range checks {
		if c.DiscardedCheck {
			continue
		}
		inAny := false
		for _, sp := range spans {
			if spanContains(sp, c.Span) {
				inAny = true
				break
			}
		}
		if !inAny {
			return true
		}
	}
	return false
}

func handlerReadsErrorWithPositiveCheck(tree *syntax.Tree, cand errorHandlerCandidate) bool {
	readsErr := false
	hasNonNegative := false
	for _, c := range cand.checksInBody {
		if c.DiscardedCheck {
			continue
		}
		if !textMentionsWord(c.Text, cand.errName) {
			continue
		}
		readsErr = true
		if !isNegativeMessageCheckText(c.Text) {
			hasNonNegative = true
		}
	}
	return readsErr && hasNonNegative
}

func isNegativeMessageCheckText(text string) bool {
	// Python: `assert "foo" not in str(e)` / JS: `expect(e.message).not.toContain(...)` / `not.toMatch(...)`.
	if strings.Contains(text, " not in ") || strings.Contains(text, ".not.toContain") || strings.Contains(text, ".not.toMatch") {
		return true
	}
	if strings.Contains(text, "assertNotIn(") || strings.Contains(text, "assertNotRegex(") {
		return true
	}
	return false
}

func textMentionsWord(text, word string) bool {
	if word == "" {
		return false
	}
	for i := 0; i < len(text); {
		idx := strings.Index(text[i:], word)
		if idx < 0 {
			return false
		}
		start := i + idx
		end := start + len(word)
		leftOK := start == 0 || !isIdentChar(text[start-1])
		rightOK := end == len(text) || !isIdentChar(text[end])
		if leftOK && rightOK {
			return true
		}
		i = start + 1
	}
	return false
}

func isIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func handlerUnconditionallyFails(cand errorHandlerCandidate) bool {
	if !cand.body.Valid() {
		return false
	}
	for _, item := range cand.body.All(syntax.PartItems) {
		if item.Kind() == syntax.Exit {
			form := item.Attr(syntax.AttrForm)
			if form == "raise" || form == "throw" || form == "return" {
				return true
			}
		}
	}
	return false
}

func tryBodyHasRiskyCall(tryBody syntax.Node, sameFileFns map[string]bool) bool {
	found := false
	var visit func(syntax.Node)
	visit = func(n syntax.Node) {
		if !n.Valid() || found {
			return
		}
		if n.Kind() == syntax.Function || n.Kind() == syntax.Lambda {
			return
		}
		if n.Kind() == syntax.Call {
			callee := n.One(syntax.PartCallee)
			if callee.Valid() {
				if callee.Kind() == syntax.Name && sameFileFns[callee.Name()] {
					found = true
					return
				}
				if callee.Kind() == syntax.Member {
					obj := callee.One(syntax.PartObject)
					if obj.Valid() && obj.Kind() == syntax.Name && (obj.Name() == "self" || obj.Name() == "this" || obj.Name() == "cls") {
						found = true
						return
					}
				}
			}
		}
		for _, ch := range n.Children() {
			visit(ch)
		}
	}
	visit(tryBody)
	return found
}

// hasCallOrExitAfterStmt walks from stmt up to testRoot. At every enclosing block
// (or try finally), it checks all nodes after stmt for any Call or Exit (raise/throw).
func hasCallOrExitAfterStmt(stmt, testRoot syntax.Node, handlerSpans []syntax.Span) bool {
	cur := stmt
	for cur.Valid() && cur != testRoot {
		parent := cur.Parent()
		if !parent.Valid() {
			break
		}
		if parent.Kind() == syntax.Block {
			seen := false
			for _, ch := range parent.All(syntax.PartItems) {
				if ch == cur {
					seen = true
					continue
				}
				if seen && !spanOverlapsAny(ch.Span(), handlerSpans) && nodeHasCallOrRaiseThrow(ch) {
					return true
				}
			}
		} else if parent.Kind() == syntax.Try {
			if fin := parent.One(syntax.PartFinally); fin.Valid() && nodeHasCallOrRaiseThrow(fin) {
				return true
			}
		}
		cur = parent
	}
	return false
}

func spanOverlapsAny(sp syntax.Span, spans []syntax.Span) bool {
	for _, o := range spans {
		if sp.Start >= o.Start && sp.End <= o.End {
			return true
		}
	}
	return false
}

func nodeHasCallOrRaiseThrow(n syntax.Node) bool {
	if !n.Valid() {
		return false
	}
	if n.Kind() == syntax.Call {
		return true
	}
	if n.Kind() == syntax.Exit {
		form := n.Attr(syntax.AttrForm)
		if form == "raise" || form == "throw" {
			return true
		}
	}
	for _, ch := range n.Children() {
		if nodeHasCallOrRaiseThrow(ch) {
			return true
		}
	}
	return false
}

func goTestCallsWithTOutsideHandlers(testRoot syntax.Node, tParam string, handlerSpans []syntax.Span) bool {
	found := false
	var visit func(syntax.Node)
	visit = func(n syntax.Node) {
		if !n.Valid() || found {
			return
		}
		if n.Kind() == syntax.Call && !spanOverlapsAny(n.Span(), handlerSpans) {
			for _, arg := range n.All(syntax.PartArguments) {
				v := argValue(arg)
				if v.Valid() && v.Kind() == syntax.Name && v.Name() == tParam {
					found = true
					return
				}
			}
			callee := n.One(syntax.PartCallee)
			if callee.Valid() && callee.Kind() == syntax.Member {
				obj := callee.One(syntax.PartObject)
				if obj.Valid() && obj.Kind() == syntax.Name && obj.Name() == tParam {
					found = true
					return
				}
			}
		}
		for _, ch := range n.Children() {
			visit(ch)
		}
	}
	visit(testRoot)
	return found
}

func rustGuardsOutsideHandlers(testRoot syntax.Node, valExprText string, handlerSpans []syntax.Span) bool {
	found := false
	var visit func(syntax.Node)
	visit = func(n syntax.Node) {
		if !n.Valid() || found {
			return
		}
		if spanOverlapsAny(n.Span(), handlerSpans) {
			return
		}
		if n.Kind() == syntax.Call {
			if n.Attr(syntax.AttrForm) == "macro" {
				callee := n.One(syntax.PartCallee)
				if callee.Valid() {
					name := callee.Name()
					if callee.Kind() == syntax.Member {
						if nm := callee.One(syntax.PartName); nm.Valid() {
							name = nm.Name()
						}
					}
					switch name {
					case "assert", "assert_eq", "assert_ne", "debug_assert", "debug_assert_eq", "debug_assert_ne", "panic", "unreachable":
						found = true
						return
					}
				}
			}
			if valExprText != "" {
				callee := n.One(syntax.PartCallee)
				if callee.Valid() && callee.Kind() == syntax.Member {
					obj := callee.One(syntax.PartObject)
					name := callee.One(syntax.PartName)
					if obj.Valid() && name.Valid() && (name.Name() == "unwrap" || name.Name() == "expect") {
						if strings.TrimSpace(n.Tree().Source(obj.Span())) == valExprText {
							found = true
							return
						}
					}
				}
			}
		}
		if valExprText != "" && n.Kind() == syntax.Try {
			if src := strings.TrimSpace(n.Tree().Source(n.Span())); strings.HasPrefix(src, valExprText+"?") {
				found = true
				return
			}
		}
		for _, ch := range n.Children() {
			visit(ch)
		}
	}
	visit(testRoot)
	return found
}
