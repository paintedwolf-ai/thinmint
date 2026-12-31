package core

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// T410 (Check only runs on error) finds checks that run only inside an error
// handler (`except`, `catch`, `if err != nil`, `Err(...)`), so the test checks
// nothing when no error occurs:
//
//	try:
//	    load("missing")
//	except FileNotFoundError as exc:
//	    assert "missing" in str(exc)
//
// Quiet if another check runs outside the handler, the handler unconditionally
// fails, a call/raise/throw runs after the statement or in `finally`, the `try`
// raises/throws, Go does not prove the value is an error, or JS calls the test callback.
var ruleT410 = coreRule{
	id:     "T410",
	title:  "Check only runs on error",
	risk:   "The check runs only inside an error handler; if no error occurs, this test checks nothing.",
	advice: "Require the error (for example with pytest.raises or toThrow). If no error is fine too, check the result instead.",
	match: func(c *Check) (bool, string) {
		if !c.ErrorHandlerOnly {
			return false, ""
		}
		return true, c.ErrorHandlerReason
	},
}

type errorHandler struct {
	testID      int
	testRoot    syntax.Node
	stmt        syntax.Node
	handler     syntax.Node
	body        syntax.Node
	tryBody     syntax.Node
	errName     string
	lang        string
	fnName      string
	hasElse     bool
	inNestedFn  bool
	hasPosCheck bool
	goErrProven bool
	failSpans   []syntax.Span
}

type testScope struct {
	testID       int
	testRoot     syntax.Node
	inNested     bool
	active       *errorHandler
	innerErrIf   bool
	checkDrop    bool // true inside Go test functions where discarded results are flagged
	panicScope   bool // true inside expect(...), #[should_panic], or #[bench] where discards are expected
	inTest       bool // Python: inside a test_* function
	inSuppressed bool // Python: inside a with/try block
	inPropTest   bool // Rust: inside proptest! macro or #[quickcheck]
}

type handlerTracker struct {
	nextTestID int
	handlers   []*errorHandler
	checks     []checkRef
}

type checkRef struct {
	testID int
	span   syntax.Span
}

func newHandlerTracker() *handlerTracker {
	return &handlerTracker{nextTestID: 1}
}

func (s *handlerTracker) newTestID() int {
	id := s.nextTestID
	s.nextTestID++
	return id
}

func (s *handlerTracker) addHandler(h *errorHandler) *errorHandler {
	s.handlers = append(s.handlers, h)
	return h
}

func (s *handlerTracker) recordCheck(testID int, span syntax.Span, active *errorHandler, posErrCheck bool) {
	if testID == 0 {
		return
	}
	s.checks = append(s.checks, checkRef{testID: testID, span: span})
	if active != nil && posErrCheck {
		active.hasPosCheck = true
	}
}

func (s *handlerTracker) recordFailCall(active *errorHandler, span syntax.Span) {
	if active != nil {
		active.failSpans = append(active.failSpans, span)
	}
}

// evaluate runs the single language-agnostic decision across all error handlers
// recorded during the adapter walk. Called BEFORE suppressLossInChecks so Unread
// suppresses findings alongside every other rule.
func (s *handlerTracker) evaluate(tree *syntax.Tree) []Check {
	if len(s.handlers) == 0 {
		return nil
	}
	spansByTest := map[int][]syntax.Span{}
	for _, h := range s.handlers {
		spansByTest[h.testID] = append(spansByTest[h.testID], h.handler.Span())
	}
	localFns := collectLocalFns(tree.Root())
	var out []Check
	for _, h := range s.handlers {
		if h.inNestedFn || h.hasElse || h.errName == "" || !h.hasPosCheck {
			continue
		}
		if insideUnconditionalLoop(h.stmt, h.testRoot) {
			continue
		}
		if isWebLang(h.lang) && handlerCallsTestParam(h.testRoot, h.body) {
			continue
		}
		if h.lang == "go" && !h.goErrProven {
			continue
		}
		if hasCheckOutside(s.checks, h.testID, spansByTest[h.testID]) {
			continue
		}
		if nodeHasOpaqueOrLoss(h.testRoot) {
			continue
		}
		if handlerUnconditionallyFails(h.body, h.failSpans) {
			continue
		}
		if hasLocalCall(h.testRoot, spansByTest[h.testID], localFns) {
			continue
		}
		if h.tryBody.Valid() && tryBodyHasRaiseOrThrow(h.tryBody) {
			continue
		}
		if hasCallOrExitAfterStmt(h.stmt, h.testRoot, spansByTest[h.testID]) {
			continue
		}
		out = append(out, Check{
			Path:               tree.Path(),
			Function:           h.fnName,
			Span:               h.handler.Span(),
			Text:               tree.Source(h.handler.Span()),
			Library:            h.lang,
			Language:           h.lang,
			ErrorHandlerOnly:   true,
			ErrorHandlerReason: "if no error comes, this test checks nothing",
		})
	}
	return out
}

func hasCheckOutside(refs []checkRef, testID int, handlerSpans []syntax.Span) bool {
	for _, r := range refs {
		if r.testID != testID {
			continue
		}
		if !spanInsideAny(r.span, handlerSpans) {
			return true
		}
	}
	return false
}

func spanInsideAny(sp syntax.Span, spans []syntax.Span) bool {
	for _, o := range spans {
		if sp.Start >= o.Start && sp.End <= o.End {
			return true
		}
	}
	return false
}

func nodeHasOpaqueOrLoss(n syntax.Node) bool {
	if !n.Valid() {
		return false
	}
	if n.Kind() == syntax.Opaque || n.Kind() == syntax.Loss {
		return true
	}
	return slices.ContainsFunc(n.Children(), nodeHasOpaqueOrLoss)
}

// astReadsName reports whether n reads identifier name anywhere inside it,
// ignoring keyword names and attribute names in `obj.name`.
func astReadsName(n syntax.Node, name string) bool {
	if !n.Valid() || name == "" {
		return false
	}
	if n.Kind() == syntax.Name && n.Attr(syntax.AttrSpace) != "keyword" && n.Name() == name {
		p := n.Parent()
		if p.Valid() && p.Kind() == syntax.Member && p.One(syntax.PartName) == n {
			return false
		}
		return true
	}
	for _, ch := range n.Children() {
		if astReadsName(ch, name) {
			return true
		}
	}
	return false
}

// handlerUnconditionallyFails reports whether a direct statement of body either
// raises/throws or is a recognized test-failing call with no prior statement
// capable of leaving the handler (`return`, `goto`, break outside an inner
// loop/switch/select/match, or continue outside an inner loop).
// Calls inside nested branches or nested functions do not count.
func handlerUnconditionallyFails(body syntax.Node, failSpans []syntax.Span) bool {
	if !body.Valid() {
		return false
	}
	sawEarlyExit := false
	for _, item := range body.All(syntax.PartItems) {
		if !sawEarlyExit && item.Kind() == syntax.Exit {
			form := item.Attr(syntax.AttrForm)
			if form == "raise" || form == "throw" {
				return true
			}
		}
		if !sawEarlyExit && spanMatchesAny(item.Span(), failSpans) {
			return true
		}
		if nodeHasEarlyExit(item, false, false) {
			sawEarlyExit = true
		}
	}
	return false
}

func spanMatchesAny(sp syntax.Span, spans []syntax.Span) bool {
	for _, o := range spans {
		if sp.Start == o.Start && sp.End == o.End {
			return true
		}
	}
	return false
}

func branchHasPatternArm(b syntax.Node) bool {
	for _, arm := range b.All(syntax.PartArms) {
		if len(arm.All(syntax.PartPatterns)) > 0 {
			return true
		}
	}
	return false
}

func nodeHasEarlyExit(n syntax.Node, inLoop, inSwitch bool) bool {
	if !n.Valid() {
		return false
	}
	if n.Kind() == syntax.Function || n.Kind() == syntax.Lambda {
		return false
	}
	if n.Kind() == syntax.Exit {
		switch n.Attr(syntax.AttrForm) {
		case "return", "goto":
			return true
		case "break":
			return !inLoop && !inSwitch
		case "continue":
			return !inLoop
		}
	}
	nextLoop := inLoop || n.Kind() == syntax.Loop
	nextSwitch := inSwitch || (n.Kind() == syntax.Branch &&
		(n.Attr(syntax.AttrForm) == "select" || n.One(syntax.PartSubject).Valid() || branchHasPatternArm(n)))
	for _, ch := range n.Children() {
		if nodeHasEarlyExit(ch, nextLoop, nextSwitch) {
			return true
		}
	}
	return false
}

func isLitBool(lang string, n syntax.Node, want bool) bool {
	v := evalLiteral(lang, n)
	return v.ok && v.kind == "bool" && v.b == want
}

func isLitFalse(lang string, n syntax.Node) bool {
	v := evalLiteral(lang, n)
	if !v.ok {
		return false
	}
	return (v.kind == "bool" && !v.b) || (v.kind == "int" && v.i == 0)
}

// Quiet if any call outside excludeSpans calls a visible same-file function or a
// self/this/cls method, because that helper may contain a check of its own.
func hasLocalCall(root syntax.Node, excludeSpans []syntax.Span, localFns localFnIndex) bool {
	found := false
	var visit func(syntax.Node)
	visit = func(n syntax.Node) {
		if !n.Valid() || found || spanInsideAny(n.Span(), excludeSpans) {
			return
		}
		if n != root && (n.Kind() == syntax.Function || n.Kind() == syntax.Lambda) {
			return
		}
		if n.Kind() == syntax.Call {
			callee := n.One(syntax.PartCallee)
			if callee.Valid() {
				if callee.Kind() == syntax.Name && localFns.isVisible(n, callee.Name()) {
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
	visit(root)
	return found
}

// Quiet if try body directly raises or throws.
func tryBodyHasRaiseOrThrow(tryBody syntax.Node) bool {
	found := false
	var visit func(syntax.Node)
	visit = func(n syntax.Node) {
		if !n.Valid() || found {
			return
		}
		if n.Kind() == syntax.Function || n.Kind() == syntax.Lambda {
			return
		}
		if n.Kind() == syntax.Exit {
			if form := n.Attr(syntax.AttrForm); form == "raise" || form == "throw" {
				found = true
				return
			}
		}
		for _, ch := range n.Children() {
			visit(ch)
		}
	}
	visit(tryBody)
	return found
}

// Walks stmt's own finally and every enclosing block/try finally after stmt
// up to testRoot. Assignments in finally are fine; calls/raise/throw are not.
func hasCallOrExitAfterStmt(stmt, testRoot syntax.Node, handlerSpans []syntax.Span) bool {
	if stmt.Kind() == syntax.Try {
		if fin := stmt.One(syntax.PartFinally); fin.Valid() && nodeHasCallOrRaiseThrow(fin) {
			return true
		}
	}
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
				if seen && !spanInsideAny(ch.Span(), handlerSpans) && nodeHasCallOrRaiseThrow(ch) {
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
	return slices.ContainsFunc(n.Children(), nodeHasCallOrRaiseThrow)
}

// localFnIndex maps each local function/callable name in a file to the
// enclosing scope nodes (Function, Lambda, or ordinary Class) of its
// declarations. An invalid syntax.Node entry means the name is not restricted
// by any enclosing scope (module/namespace level or an undeclared assignment).
type localFnIndex map[string][]syntax.Node

func collectLocalFns(root syntax.Node) localFnIndex {
	idx := localFnIndex{}
	var visit func(n, scope syntax.Node)
	visit = func(n, scope syntax.Node) {
		if !n.Valid() {
			return
		}
		nextScope := scope
		switch n.Kind() {
		case syntax.Function:
			if name := n.Name(); name != "" {
				idx[name] = append(idx[name], scope)
			}
			nextScope = n
		case syntax.Lambda:
			nextScope = n
		case syntax.Class:
			if n.Attr(syntax.AttrForm) != "namespace" {
				nextScope = n
			}
		case syntax.Binding:
			declares := n.Has(syntax.IsDeclares)
			targets := n.All(syntax.PartTargets)
			values := n.All(syntax.PartValues)
			for i := 0; i < len(targets) && i < len(values); i++ {
				if v := values[i]; v.Kind() != syntax.Lambda && v.Kind() != syntax.Function {
					continue
				}
				t := targets[i]
				var name string
				if t.Kind() == syntax.Name {
					name = t.Name()
				} else if t.Kind() == syntax.Pattern && t.Attr(syntax.AttrForm) == "bind" {
					name = t.Name()
				}
				if name == "" {
					continue
				}
				if !declares {
					idx[name] = append(idx[name], syntax.Node{})
				} else {
					idx[name] = append(idx[name], scope)
				}
			}
		}
		for _, ch := range n.Children() {
			visit(ch, nextScope)
		}
	}
	visit(root, syntax.Node{})
	return idx
}

func (idx localFnIndex) isVisible(from syntax.Node, name string) bool {
	scopes, ok := idx[name]
	if !ok || !from.Valid() {
		return false
	}
	for _, sc := range scopes {
		if !sc.Valid() || isEnclosingNode(from, sc) {
			return true
		}
	}
	return false
}

func isEnclosingNode(from, ancestor syntax.Node) bool {
	for cur := from.Parent(); cur.Valid(); cur = cur.Parent() {
		if cur == ancestor {
			return true
		}
	}
	return false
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

func isWebLang(lang string) bool {
	return lang == "js" || lang == "ts" || lang == "tsx"
}

func handlerCallsTestParam(testRoot, body syntax.Node) bool {
	if !testRoot.Valid() || !body.Valid() {
		return false
	}
	params := map[string]bool{}
	for _, p := range testRoot.All(syntax.PartParameters) {
		if p.Kind() != syntax.Parameter {
			continue
		}
		target := p.One(syntax.PartTarget)
		if target.Valid() && target.Kind() == syntax.Name && target.Name() != "" {
			params[target.Name()] = true
		}
	}
	if len(params) == 0 {
		return false
	}
	found := false
	var visit func(syntax.Node)
	visit = func(n syntax.Node) {
		if !n.Valid() || found {
			return
		}
		if n.Kind() == syntax.Call {
			callee := n.One(syntax.PartCallee)
			if callee.Valid() && callee.Kind() == syntax.Name && params[callee.Name()] {
				found = true
				return
			}
			if callee.Valid() && callee.Kind() == syntax.Member {
				obj := callee.One(syntax.PartObject)
				if obj.Valid() && obj.Kind() == syntax.Name && params[obj.Name()] {
					found = true
					return
				}
			}
		}
		for _, ch := range n.Children() {
			visit(ch)
		}
	}
	visit(body)
	return found
}

func insideUnconditionalLoop(stmt, testRoot syntax.Node) bool {
	cur := stmt.Parent()
	for cur.Valid() && cur != testRoot {
		if cur.Kind() == syntax.Loop {
			switch cur.Attr(syntax.AttrForm) {
			case "forever":
				return true
			case "while":
				test := cur.One(syntax.PartTest)
				if !test.Valid() {
					return true
				}
				if test.Kind() == syntax.Literal && test.Literal().Form == "bool" && test.Literal().Value == "true" {
					return true
				}
			}
		}
		cur = cur.Parent()
	}
	return false
}

func isBareOrNegatedName(n syntax.Node, name string) bool {
	if !n.Valid() {
		return false
	}
	if n.Kind() == syntax.Name && n.Attr(syntax.AttrSpace) != "keyword" && n.Name() == name {
		return true
	}
	if n.Kind() == syntax.OperatorNode && slices.Contains(n.Ops(), syntax.OpNot) {
		ops := n.All(syntax.PartOperands)
		if len(ops) == 1 {
			return ops[0].Valid() && ops[0].Kind() == syntax.Name && ops[0].Name() == name
		}
	}
	return false
}

func isNullIdentityCheck(n syntax.Node, name string) bool {
	if !n.Valid() || n.Kind() != syntax.OperatorNode || !slices.Contains(n.Ops(), syntax.OpIdentity) {
		return false
	}
	ops := n.All(syntax.PartOperands)
	if len(ops) != 2 {
		return false
	}
	a, b := ops[0], ops[1]
	return (a.Kind() == syntax.Name && a.Name() == name && b.Kind() == syntax.Literal && b.Literal().Form == "null") ||
		(b.Kind() == syntax.Name && b.Name() == name && a.Kind() == syntax.Literal && a.Literal().Form == "null")
}

// Positive error-content allowlists per language and library.

func pyCheckReadsErrInCondition(call syntax.Node, assertName, errName string) bool {
	args := call.All(syntax.PartArguments)
	switch assertName {
	case "assert", "assertTrue":
		if len(args) == 0 {
			return false
		}
		expr := argValue(args[0])
		if isBareOrNegatedName(expr, errName) || isNullIdentityCheck(expr, errName) {
			return false
		}
		if expr.Kind() == syntax.OperatorNode && slices.Contains(expr.Ops(), syntax.OpNotIn) {
			return false
		}
		return astReadsName(expr, errName)
	case "assertEqual", "assertIn", "assertRegex", "assertIsInstance":
		for _, a := range args[:min(len(args), 2)] {
			if astReadsName(argValue(a), errName) {
				return true
			}
		}
	}
	return false
}

func webExpectReadsErrPositively(call syntax.Node, errName string) bool {
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() || callee.Kind() != syntax.Member {
		return false
	}
	matcherNode := callee.One(syntax.PartName)
	if !matcherNode.Valid() {
		return false
	}
	switch matcherNode.Name() {
	case "toBe", "toEqual", "toStrictEqual", "toMatch", "toContain",
		"toBeInstanceOf", "toMatchObject", "toHaveProperty":
	default:
		return false
	}
	cur := callee.One(syntax.PartObject)
	for cur.Valid() && cur.Kind() == syntax.Member {
		if mod := cur.One(syntax.PartName); mod.Valid() && mod.Name() == "not" {
			return false
		}
		cur = cur.One(syntax.PartObject)
	}
	if !cur.Valid() || cur.Kind() != syntax.Call {
		return false
	}
	args := cur.All(syntax.PartArguments)
	return len(args) >= 1 && astReadsName(argValue(args[0]), errName)
}

func webAssertReadsErrPositively(call syntax.Node, errName string) bool {
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() {
		return false
	}
	method := "ok"
	if callee.Kind() == syntax.Member {
		if m := callee.One(syntax.PartName); m.Valid() {
			method = m.Name()
		}
	}
	args := call.All(syntax.PartArguments)
	switch method {
	case "ok", "isTrue":
		if len(args) == 0 {
			return false
		}
		expr := argValue(args[0])
		if isBareOrNegatedName(expr, errName) {
			return false
		}
		return astReadsName(expr, errName)
	case "equal", "strictEqual", "deepEqual", "deepStrictEqual", "match", "include", "instanceOf":
		for _, a := range args[:min(len(args), 2)] {
			if astReadsName(argValue(a), errName) {
				return true
			}
		}
	}
	return false
}

func goTestifyReadsErrContent(method string, args []syntax.Node, argOffset int, errName string) bool {
	switch method {
	case "True":
		if len(args) <= argOffset {
			return false
		}
		expr := argValue(args[argOffset])
		if isBareOrNegatedName(expr, errName) {
			return false
		}
		return astReadsName(expr, errName)
	case "ErrorIs", "ErrorAs", "ErrorContains", "EqualError", "Equal", "Contains", "Regexp", "IsType":
		end := min(len(args), argOffset+2)
		for i := argOffset; i < end; i++ {
			if astReadsName(argValue(args[i]), errName) {
				return true
			}
		}
	}
	return false
}

func rustAssertReadsErrInCondition(macroName string, args []syntax.Node, errName string) bool {
	switch macroName {
	case "assert", "debug_assert":
		if len(args) == 0 {
			return false
		}
		expr := argValue(args[0])
		if isBareOrNegatedName(expr, errName) {
			return false
		}
		return astReadsName(expr, errName)
	case "assert_eq", "assert_ne", "debug_assert_eq", "debug_assert_ne":
		for _, a := range args[:min(len(args), 2)] {
			if astReadsName(argValue(a), errName) {
				return true
			}
		}
	}
	return false
}

func goErrNotNilName(test syntax.Node) string {
	if !test.Valid() || test.Kind() != syntax.OperatorNode || !slices.Contains(test.Ops(), syntax.OpNe) {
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

func rustIfLetErrNode(test syntax.Node) string {
	if !test.Valid() || test.Kind() != syntax.Conversion || test.Attr(syntax.AttrForm) != "test" {
		return ""
	}
	pat := test.One(syntax.PartPattern)
	if !pat.Valid() || pat.Kind() != syntax.Pattern || pat.Attr(syntax.AttrForm) != "type" {
		return ""
	}
	typ := pat.One(syntax.PartType)
	if !typ.Valid() {
		return ""
	}
	typeName := typ.One(syntax.PartName)
	if !typeName.Valid() || typeName.Kind() != syntax.Name || typeName.Name() != "Err" {
		return ""
	}
	parts := pat.All(syntax.PartParts)
	if len(parts) != 1 || parts[0].Kind() != syntax.Pattern || parts[0].Attr(syntax.AttrForm) != "bind" {
		return ""
	}
	return parts[0].Name()
}
