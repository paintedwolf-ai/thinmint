package core

import (
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

func collectT410Checks(tree *syntax.Tree, lang string, checks []Check) []Check {
	root := tree.Root()
	if !root.Valid() {
		return nil
	}
	sameFileFns := collectSameFileFnNames(root)
	var goTestingAliases map[string]bool
	if lang == "go" {
		_, goTestingAliases = collectGoImports(root)
	}
	var cands []errorHandlerCandidate
	testChecks := map[int][]Check{}
	nextTestID := 1

	var walkTest func(n syntax.Node, testID int, testRoot syntax.Node, fnName, tParam string, inNestedFn bool)
	walkTest = func(n syntax.Node, testID int, testRoot syntax.Node, fnName, tParam string, inNestedFn bool) {
		if !n.Valid() {
			return
		}
		if (n.Kind() == syntax.Function || n.Kind() == syntax.Lambda) && n != testRoot {
			if lang == "go" {
				if subTP := goTestingParamName(n, goTestingAliases); subTP != "" {
					// Subtest (`t.Run("...", func(t *testing.T) { ... })`) is its own test unit.
					id := nextTestID
					nextTestID++
					subName := n.Name()
					if subName == "" {
						subName = fnName
					}
					testChecks[id] = checksInSpan(checks, n.Span())
					walkTest(n.One(syntax.PartBody), id, n, subName, subTP, false)
					return
				}
			}
			// Nested helper function / closure inside a test: keep T410 quiet inside it.
			walkTest(n.One(syntax.PartBody), testID, testRoot, fnName, tParam, true)
			return
		}
		switch lang {
		case "py", "js", "ts", "tsx":
			if n.Kind() == syntax.Try {
				hasElse := n.One(syntax.PartOtherwise).Valid()
				tryBody := n.One(syntax.PartBody)
				for _, h := range n.All(syntax.PartHandlers) {
					if h.Kind() != syntax.Handler {
						continue
					}
					errName := extractHandlerErrName(h)
					body := h.One(syntax.PartBody)
					if errName == "" || !body.Valid() {
						continue
					}
					cands = append(cands, errorHandlerCandidate{
						testID:       testID,
						testRoot:     testRoot,
						stmt:         n,
						handler:      h,
						body:         body,
						errName:      errName,
						lang:         lang,
						fnName:       fnName,
						inNestedFn:   inNestedFn,
						sameFileFns:  sameFileFns,
						tryBody:      tryBody,
						hasElse:      hasElse,
						checksInBody: checksInSpan(checks, h.Span()),
					})
				}
			}
		case "go":
			if n.Kind() == syntax.Branch {
				arms := n.All(syntax.PartArms)
				if len(arms) > 0 {
					if errName := goErrNotNilName(arms[0].One(syntax.PartTest)); errName != "" {
						body := arms[0].One(syntax.PartBody)
						if body.Valid() {
							inBody := checksInSpan(checks, body.Span())
							if goHandlerHasContentCheck(inBody, errName, tParam) {
								cands = append(cands, errorHandlerCandidate{
									testID:       testID,
									testRoot:     testRoot,
									stmt:         n,
									handler:      body,
									body:         body,
									errName:      errName,
									lang:         lang,
									fnName:       fnName,
									tParam:       tParam,
									inNestedFn:   inNestedFn,
									hasElse:      len(arms) > 1,
									checksInBody: inBody,
								})
							}
						}
					}
				}
			}
		case "rs":
			if n.Kind() == syntax.Branch {
				arms := n.All(syntax.PartArms)
				if len(arms) > 0 {
					if errName, valText := rustIfLetErr(arms[0].One(syntax.PartTest)); errName != "" {
						body := arms[0].One(syntax.PartBody)
						if body.Valid() {
							cands = append(cands, errorHandlerCandidate{
								testID:       testID,
								testRoot:     testRoot,
								stmt:         n,
								handler:      body,
								body:         body,
								errName:      errName,
								lang:         lang,
								fnName:       fnName,
								valExprText:  valText,
								inNestedFn:   inNestedFn,
								hasElse:      len(arms) > 1,
								checksInBody: checksInSpan(checks, body.Span()),
							})
						}
					}
				}
			}
		}
		for _, ch := range n.Children() {
			walkTest(ch, testID, testRoot, fnName, tParam, inNestedFn)
		}
	}

	var findTests func(syntax.Node)
	findTests = func(n syntax.Node) {
		if !n.Valid() {
			return
		}
		switch lang {
		case "py":
			if n.Kind() == syntax.Function && strings.HasPrefix(n.Name(), "test") {
				id := nextTestID
				nextTestID++
				testChecks[id] = checksInSpan(checks, n.Span())
				walkTest(n.One(syntax.PartBody), id, n, n.Name(), "", false)
				return
			}
		case "go":
			if n.Kind() == syntax.Function {
				if tp := goTestingParamName(n, goTestingAliases); tp != "" {
					id := nextTestID
					nextTestID++
					testChecks[id] = checksInSpan(checks, n.Span())
					walkTest(n.One(syntax.PartBody), id, n, n.Name(), tp, false)
					return
				}
			}
		case "rs":
			if n.Kind() == syntax.Function && rustHasTestAttr(n) {
				id := nextTestID
				nextTestID++
				testChecks[id] = checksInSpan(checks, n.Span())
				walkTest(n.One(syntax.PartBody), id, n, n.Name(), "", false)
				return
			}
		case "js", "ts", "tsx":
			if isWebTestCall(n) {
				for _, arg := range n.All(syntax.PartArguments) {
					v := argValue(arg)
					if v.Valid() && (v.Kind() == syntax.Function || v.Kind() == syntax.Lambda) {
						id := nextTestID
						nextTestID++
						testChecks[id] = checksInSpan(checks, v.Span())
						walkTest(v.One(syntax.PartBody), id, v, v.Name(), "", false)
						return
					}
				}
			}
		}
		for _, ch := range n.Children() {
			findTests(ch)
		}
	}
	findTests(root)
	return evaluateErrorHandlerCandidates(tree, cands, testChecks)
}

func collectSameFileFnNames(root syntax.Node) map[string]bool {
	fns := map[string]bool{}
	var visit func(syntax.Node)
	visit = func(n syntax.Node) {
		if !n.Valid() {
			return
		}
		if n.Kind() == syntax.Function && n.Name() != "" {
			fns[n.Name()] = true
		}
		for _, ch := range n.Children() {
			visit(ch)
		}
	}
	visit(root)
	return fns
}

func checksInSpan(checks []Check, sp syntax.Span) []Check {
	var out []Check
	for _, c := range checks {
		if spanContains(sp, c.Span) {
			out = append(out, c)
		}
	}
	return out
}

func extractHandlerErrName(h syntax.Node) string {
	t := h.One(syntax.PartTarget)
	if !t.Valid() {
		return ""
	}
	if t.Kind() == syntax.Name {
		return t.Name()
	}
	if t.Kind() == syntax.Pattern && t.Attr(syntax.AttrForm) == "bind" {
		return t.Name()
	}
	return ""
}

func isWebTestCall(n syntax.Node) bool {
	if !n.Valid() || n.Kind() != syntax.Call {
		return false
	}
	callee := n.One(syntax.PartCallee)
	if !callee.Valid() {
		return false
	}
	if callee.Kind() == syntax.Name {
		return callee.Name() == "test" || callee.Name() == "it"
	}
	if callee.Kind() == syntax.Member {
		obj := callee.One(syntax.PartObject)
		return obj.Valid() && obj.Kind() == syntax.Name && (obj.Name() == "test" || obj.Name() == "it")
	}
	return false
}

func goErrNotNilName(test syntax.Node) string {
	if !test.Valid() || test.Kind() != syntax.OperatorNode {
		return ""
	}
	if !strings.Contains(" "+test.Attr(syntax.AttrOps)+" ", " ne ") {
		return ""
	}
	ops := test.All(syntax.PartOperands)
	if len(ops) != 2 {
		return ""
	}
	if ops[0].Kind() == syntax.Name && ops[1].Kind() == syntax.Literal && ops[1].Literal().Form == "null" {
		return ops[0].Name()
	}
	if ops[1].Kind() == syntax.Name && ops[0].Kind() == syntax.Literal && ops[0].Literal().Form == "null" {
		return ops[1].Name()
	}
	return ""
}

// goHandlerHasContentCheck rejects plain `if err != nil { t.Fatal(err) }` which
// merely asserts that no error occurred.
func goHandlerHasContentCheck(inBody []Check, errName, tParam string) bool {
	for _, c := range inBody {
		if c.DiscardedCheck {
			continue
		}
		if !textMentionsWord(c.Text, errName) {
			continue
		}
		if c.Library == "testing" && tParam != "" {
			trimmed := strings.TrimSpace(c.Text)
			if trimmed == tParam+".Fatal("+errName+")" || trimmed == tParam+".Error("+errName+")" {
				continue
			}
		}
		return true
	}
	return false
}

func rustIfLetErr(test syntax.Node) (string, string) {
	if !test.Valid() || test.Kind() != syntax.Conversion || test.Attr(syntax.AttrForm) != "test" {
		return "", ""
	}
	pat := test.One(syntax.PartPattern)
	val := test.One(syntax.PartValue)
	if !pat.Valid() || !val.Valid() {
		return "", ""
	}
	src := strings.TrimSpace(pat.Tree().Source(pat.Span()))
	if !strings.HasPrefix(src, "Err(") || !strings.HasSuffix(src, ")") {
		return "", ""
	}
	inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(src, "Err("), ")"))
	if inner == "" || inner == "_" {
		return "", ""
	}
	for i := 0; i < len(inner); i++ {
		if !isIdentChar(inner[i]) {
			return "", ""
		}
	}
	return inner, strings.TrimSpace(val.Tree().Source(val.Span()))
}
