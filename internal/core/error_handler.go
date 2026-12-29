package core

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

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
	sameFileFns map[string]bool
	hasPosCheck bool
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
	lenShadowed  bool // Python: builtin len is shadowed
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
	var out []Check
	for _, h := range s.handlers {
		if h.inNestedFn || h.hasElse || h.errName == "" || !h.hasPosCheck {
			continue
		}
		if hasCheckOutside(s.checks, h.testID, spansByTest[h.testID]) {
			continue
		}
		if nodeHasOpaqueOrLoss(h.testRoot) {
			continue
		}
		if handlerUnconditionallyFails(h.body) {
			continue
		}
		if hasLocalCallOutsideHandlers(h.testRoot, h.sameFileFns, spansByTest[h.testID]) {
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

// Only raise/throw unconditionally fail a handler; `return` is NOT a failure.
func handlerUnconditionallyFails(body syntax.Node) bool {
	if !body.Valid() {
		return false
	}
	for _, item := range body.All(syntax.PartItems) {
		if item.Kind() == syntax.Exit {
			form := item.Attr(syntax.AttrForm)
			if form == "raise" || form == "throw" {
				return true
			}
		}
	}
	return false
}

// Quiet if any call outside handlers calls a same-file function or a self/this/cls method,
// because that helper may contain a check of its own.
func hasLocalCallOutsideHandlers(testRoot syntax.Node, sameFileFns map[string]bool, handlerSpans []syntax.Span) bool {
	found := false
	var visit func(syntax.Node)
	visit = func(n syntax.Node) {
		if !n.Valid() || found || spanInsideAny(n.Span(), handlerSpans) {
			return
		}
		if n != testRoot && (n.Kind() == syntax.Function || n.Kind() == syntax.Lambda) {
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
	visit(testRoot)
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

// AST-only positive error-read predicates for each language:

func pyCheckReadsErrInCondition(call syntax.Node, assertName, errName string) bool {
	args := call.All(syntax.PartArguments)
	if assertName == "assert" {
		if len(args) == 0 {
			return false
		}
		expr := argValue(args[0])
		if expr.Kind() == syntax.OperatorNode && slices.Contains(expr.Ops(), syntax.OpNotIn) {
			return false
		}
		return astReadsName(expr, errName)
	}
	if assertName == "assertNotIn" || assertName == "assertNotRegex" {
		return false
	}
	limit := min(len(args), 2)
	for _, a := range args[:limit] {
		if astReadsName(argValue(a), errName) {
			return true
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
	// Saying e is undefined/null/falsy asserts no error happened.
	switch matcherNode.Name() {
	case "toBeUndefined", "toBeNull", "toBeFalsy":
		return false
	}
	negated := false
	cur := callee.One(syntax.PartObject)
	for cur.Valid() && cur.Kind() == syntax.Member {
		mod := cur.One(syntax.PartName)
		if mod.Valid() && mod.Name() == "not" {
			negated = true
		}
		cur = cur.One(syntax.PartObject)
	}
	if negated && (matcherNode.Name() == "toContain" || matcherNode.Name() == "toMatch") {
		return false
	}
	if !cur.Valid() || cur.Kind() != syntax.Call {
		return false
	}
	args := cur.All(syntax.PartArguments)
	return len(args) >= 1 && astReadsName(argValue(args[0]), errName)
}

func goTestifyReadsErrContent(method string, args []syntax.Node, argOffset int, errName string) bool {
	switch method {
	case "NoError", "Nil", "Empty", "Zero", "False", "NotError":
		return false
	}
	for i := argOffset; i < len(args); i++ {
		if astReadsName(argValue(args[i]), errName) {
			return true
		}
	}
	return false
}

func rustAssertReadsErrInCondition(macroName string, args []syntax.Node, errName string) bool {
	if macroName == "panic" || macroName == "unreachable" {
		return false
	}
	limit := 1
	if macroName == "assert_eq" || macroName == "assert_ne" || macroName == "debug_assert_eq" || macroName == "debug_assert_ne" {
		limit = 2
	}
	if len(args) < limit {
		limit = len(args)
	}
	for _, a := range args[:limit] {
		if astReadsName(argValue(a), errName) {
			return true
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
