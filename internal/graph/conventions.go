package graph

import (
	"slices"
	"strconv"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func bindChainSubject(count *int, at Span, val term, add func(event)) term {
	*count++
	tmp := "__tm_chain_" + strconv.Itoa(*count)
	add(event{op: "bind", declare: true, at: at, names: []string{tmp}, args: []term{val}})
	return term{kind: "id", raw: tmp, at: at}
}

func rebindCheckActual(c *event, actual term) {
	if c != nil && c.op == "check" && len(c.args) > 0 {
		c.args[0] = actual
	}
}

// apply lowers a bound check over call arguments. Operands are ordered
// actual, then expected, whatever positions the framework uses.
func (s source) apply(e fw.Entry, args []*node) (out event) {
	defer func() {
		if out.op == "check" && e.FailureMode == fw.FailureThrow {
			out.throws = true
		}
	}()
	x := event{op: "check", name: "condition"}
	if len(args) == 0 || e.Kind == "" || e.Kind == "condition" {
		return x
	}
	switch e.Kind {
	case "predicate":
		if !e.Negate && len(args) == 2 && s.patternLiteral(args[1]) {
			c := s.predicate(args[0], false)
			c.fatal = e.Fatal
			if c.name == "truthy" {
				c.variant = "pattern_message"
				c.expr = ""
			}
			return c
		}
		c := s.predicate(args[0], e.Negate)
		c.fatal = e.Fatal
		if c.name == "truthy" || c.name == "falsy" {
			for i, r := range e.Roles {
				if r == fw.Message && i < len(args) {
					c.hasMsg = true
					c.msg = s.term(args[i], 0)
					break
				}
			}
		}
		return c
	case "throws":
		if e.Callable && !e.Negate {
			if len(args) == 1 || (len(e.Roles) >= 2 && e.Roles[0] == fw.Actual && e.Roles[1] == fw.Message) {
				return s.failureExit(args[0])
			}
		}
	}
	actual, expected, tolerance, msg, need := selectApplyRoles(e, args)
	if msg != nil {
		x.hasMsg = true
		x.msg = s.term(msg, 0)
	}
	if len(args) < need {
		if e.Literal == "unknown" && actual != nil {
			expected = nil
		} else {
			if e.Short == "unknown" {
				return event{op: "unknown", name: "unmodeled assertion"}
			}
			return x
		}
	}
	if e.Positional && (!positional(args[:need]) || (tolerance != nil && !positional([]*node{tolerance}))) {
		return x
	}
	if e.Rest && e.Kind == "subset" && e.Variant == "property" && len(args) < 2 {
		return x
	}
	if isVariadicExtraOperands(e, len(args)) {
		x.name, x.fatal, x.args = "condition", e.Fatal, s.terms(args, 0)
		return x
	}
	x.name = e.Kind
	x.fatal = e.Fatal
	switch {
	case e.Rest:
		x.args = s.terms(args, 0)
	case actual != nil:
		x.args = []term{s.term(actual, 0)}
		if expected != nil {
			want := s.term(expected, 0)
			if e.Literal == "unknown" && (len(args) != need || !isLiteralTerm(want)) {
				want = term{at: s.span(actual)}
			}
			x.args = append(x.args, want)
			if tolerance != nil && (e.Kind == "allclose" || e.Kind == "equal") {
				x.name = "allclose"
				x.args = append(x.args, s.term(tolerance, 0))
			}
		} else if e.Literal != "" {
			x.args = append(x.args, entryLiteralTerm(e.Literal, s.span(actual)))
		}
	}
	if e.Kind == "type" {
		return applyTypeCheck(e, x.args, s.span(actual))
	}
	switch x.name {
	case "equal", "not_equal", "identity", "nonidentity":
		if len(args) >= 2 && s.adapter.projectedType != nil && len(x.args) == 2 && x.args[1].kind != "null" && x.args[1].kind != "" {
			if c, ok := s.projectedType(args[0], args[1], x.name == "not_equal" || x.name == "nonidentity"); ok {
				return c
			}
		}
	}
	x.variant = e.Variant
	if e.Negate && (x.name == "pattern" || x.name == "throws" || x.name == "subset") {
		x.variant = "negated"
	}
	if x.name == "not_equal" || x.name == "nonidentity" {
		x.nullExclusion()
	}
	return x
}

func isVariadicExtraOperands(e fw.Entry, argCount int) bool {
	if e.Rest || e.Literal != "" || len(e.Roles) == 0 || argCount <= len(e.Roles) {
		return false
	}
	switch e.Kind {
	case "equal", "not_equal", "identity", "nonidentity", "contains", "excludes", "present":
		return true
	}
	return false
}

// callArg is an argument with the name the call gives it, if any.
type callArg struct {
	label string
	value *node
}

func unlabeledArgs(nodes []*node) []callArg {
	out := make([]callArg, len(nodes))
	for i, n := range nodes {
		out[i].value = n
	}
	return out
}

// comparedArgs counts the leading arguments that hold compared values.
func comparedArgs(e fw.Entry) int {
	return max(slices.Index(e.Roles, fw.Actual), slices.Index(e.Roles, fw.Expected)) + 1
}

// boundCall is a call whose arguments sit at the positions its entry declares.
type boundCall struct {
	args      []*node
	tolerance *node
	meaning   string
	message   bool
}

func (c *boundCall) place(i int, n *node) bool {
	for len(c.args) <= i {
		c.args = append(c.args, nil)
	}
	if c.args[i] != nil {
		return false
	}
	c.args[i] = n
	return true
}

func (c *boundCall) extra(meaning string, n *node) bool {
	switch meaning {
	case fw.Message:
		dup := c.message
		c.message = true
		return !dup
	case fw.Absolute, fw.Percent, fw.DecimalPlaces:
		if c.tolerance != nil {
			return false
		}
		c.tolerance, c.meaning = n, meaning
		return true
	}
	return false
}

// bindCall resolves argument names and overloaded trailing arguments. It
// fails when an argument has no established meaning.
func bindCall(s source, e fw.Entry, args []callArg) (c boundCall, ok bool) {
	need, pos := comparedArgs(e), 0
	for _, a := range args {
		switch at := slices.Index(e.Roles, a.label); {
		case e.Labels[a.label] == fw.SourceLocation:
			ok = true
		case e.Rest || len(e.Roles) == 0:
			ok = c.place(len(c.args), a.value)
		case a.label == "" && (pos < need || e.Trailing == nil):
			ok = c.place(pos, a.value)
			pos++
		case a.label == "":
			ok = c.extra(e.Trailing[argumentType(s, a.value)], a.value)
		case at >= 0:
			ok = c.place(at, a.value)
		case e.Labels[a.label] == fw.Message && slices.Contains(e.Roles, fw.Message):
			ok = c.place(slices.Index(e.Roles, fw.Message), a.value)
		default:
			ok = c.extra(e.Labels[a.label], a.value)
		}
		if !ok {
			return c, false
		}
	}
	return c, !slices.Contains(c.args, nil)
}

// applyCall lowers a bound check whose arguments may be named or overloaded.
func applyCall(s source, e fw.Entry, args []callArg) event {
	c, ok := bindCall(s, e, args)
	if !ok {
		nodes := make([]*node, len(args))
		for i, a := range args {
			nodes[i] = a.value
		}
		return unmodeledCheck(s, e, nodes)
	}
	if c.tolerance != nil {
		return applyTolerance(s, e, c.args, c.tolerance, c.meaning)
	}
	return s.apply(e, c.args)
}

// applyTolerance lowers an equality whose overload accepts a range of values.
func applyTolerance(s source, e fw.Entry, compared []*node, tolerance *node, meaning string) event {
	need := comparedArgs(e)
	if len(compared) < need || (e.Kind != "equal" && e.Kind != "array_equal") {
		return unmodeledCheck(s, e, append(slices.Clone(compared), tolerance))
	}
	e.Kind, e.Variant = "allclose", meaning
	if meaning == fw.Absolute {
		e.Variant = ""
	}
	e.Roles = append(slices.Clone(e.Roles[:need]), fw.Tolerance)
	return s.apply(e, append(slices.Clone(compared[:need]), tolerance))
}

func unmodeledCheck(s source, e fw.Entry, args []*node) event {
	return event{op: "check", name: "condition", fatal: e.Fatal, throws: e.FailureMode == fw.FailureThrow, args: s.terms(args, 0)}
}

// applyMessageFirst lowers an assertion whose optional message leads. A call
// with one extra argument passes either that message or a trailing tolerance.
func applyMessageFirst(s source, e fw.Entry, args []*node) (x event, ambiguous bool) {
	need := comparedArgs(e)
	switch extra := len(args) - need; {
	case need == 1 && extra == 1:
		return s.apply(e, args[1:]), false
	case need == 2 && extra == 1:
		first, last := argumentType(s, args[0]), argumentType(s, args[2])
		if first == fw.Text {
			return s.apply(e, args[1:]), false
		}
		for _, t := range []string{first, last} {
			if t == fw.Integer || t == fw.Real {
				return applyTolerance(s, e, args[:2], args[2], fw.Absolute), false
			}
		}
		return unmodeledCheck(s, e, args), true
	case need == 2 && extra == 2:
		return applyTolerance(s, e, args[1:3], args[3], fw.Absolute), false
	}
	return s.apply(e, args), false
}

// applyBound lowers a call of a listed assertion under the binding that named it.
func applyBound(s source, bind fw.Binding, e fw.Entry, args []callArg, at Span, add func(event)) event {
	if !bind.MessageFirst {
		return applyCall(s, e, args)
	}
	nodes := make([]*node, len(args))
	for i, a := range args {
		nodes[i] = a.value
	}
	check, ambiguous := applyMessageFirst(s, e, nodes)
	if ambiguous {
		add(event{op: "unknown", at: at, name: "ambiguous overload"})
	}
	return check
}

// typeSyntax says how one language spells the argument types that select an
// overload. Declares returns the type text, or the initializer of an inferred
// declaration, when a syntax node declares name.
type typeSyntax struct {
	literals map[string]string
	types    map[string]string
	declares func(s source, n *node, name string) (typ string, value *node, ok bool)
	// call is the node kind of a call, and toText the suffix of one that every
	// value answers with text. formats lists the methods of text that return
	// text, qualified when they are static.
	call, toText string
	formats      map[string]bool
}

// argumentType returns the static type that syntax establishes for an
// argument, or nothing when a declaration outside the file decides it.
func argumentType(s source, n *node) string {
	if s.adapter.typeSyntax == nil {
		return ""
	}
	return s.adapter.typeSyntax.of(s, n, 0)
}

func (ts *typeSyntax) of(s source, n *node, d int) string {
	if n == nil || d > 8 {
		return ""
	}
	if t := ts.literals[kind(n)]; t != "" {
		return t
	}
	switch kind(n) {
	case "parenthesized_expression", "unary_expression", "prefix_unary_expression":
		if n.NamedChildCount() == 1 {
			return ts.of(s, n.NamedChild(0), d+1)
		}
	case "cast_expression":
		return ts.types[s.text(field(n, "type"))]
	case "binary_expression":
		left, right := ts.of(s, field(n, "left"), d+1), ts.of(s, field(n, "right"), d+1)
		switch op := s.text(field(n, "operator")); {
		case op == "+" && (left == fw.Text || right == fw.Text):
			return fw.Text
		case !strings.Contains("+-*/", op) || op == "":
			return ""
		case left == fw.Real && right == fw.Integer, left == fw.Integer && right == fw.Real:
			return fw.Real
		case left == right && (left == fw.Real || left == fw.Integer):
			return left
		}
	case "identifier":
		return ts.declared(s, n, d)
	case ts.call:
		receiver, name := field(n, "object"), s.text(field(n, "name"))
		if strings.HasSuffix(s.text(n), ts.toText) || ts.formats[s.text(receiver)+"."+name] ||
			ts.formats[name] && ts.of(s, receiver, d+1) == fw.Text {
			return fw.Text
		}
	}
	return ""
}

// declared resolves a name to its innermost visible declaration.
func (ts *typeSyntax) declared(s source, n *node, d int) string {
	name := s.text(n)
	for scope := n.Parent(); scope != nil; scope = scope.Parent() {
		for _, c := range append([]*node{scope}, children(scope)...) {
			if typ, value, ok := ts.declares(s, c, name); ok {
				if typ != "" {
					return ts.types[typ]
				}
				return ts.of(s, value, d+1)
			}
		}
	}
	return ""
}

func entryLiteralTerm(lit string, at Span) term {
	switch lit {
	case "unknown":
		return term{at: at}
	case "true", "false":
		return term{kind: "bool", raw: lit, at: at}
	default:
		null := term{kind: "null", at: at}
		if lit == "undefined" {
			null.raw = "undefined"
		}
		return null
	}
}

func applyTypeCheck(e fw.Entry, args []term, at Span) event {
	if len(args) == 1 && e.Variant != "" {
		c := typeCheck(args[0], term{kind: "type", raw: e.Variant, at: at}, e.Negate)
		c.fatal = e.Fatal
		return c
	}
	if len(args) < 2 {
		return event{op: "check", name: "condition"}
	}
	c := typeCheck(args[0], args[1], e.Negate)
	c.fatal = e.Fatal
	if e.Variant != "" {
		c.variant = e.Variant
	}
	return c
}

func isLiteralTerm(t term) bool {
	switch t.kind {
	case "number", "bool", "null":
		return true
	case "text":
		return !strings.Contains(t.raw, "${")
	}
	return false
}

// A regular-expression literal in the message position of a truth check is
// a pattern the message must match, not a second operand.
func (s source) patternLiteral(n *node) bool {
	return s.adapter.isPatternLiteral != nil && s.adapter.isPatternLiteral(n)
}

// named resolves a qualified name through the test handle, a receiver, a
// module qualifier or an ambient name. Only listed names qualify.
func (b *builder) named(u *unit, name string) (fw.Entry, bool) {
	if method, ok := strings.CutPrefix(u.testMethod(name), "t."); ok {
		if e, listed := b.handleMethod(method); listed {
			return e, true
		}
	}
	if b.lang == "py" && b.pyClasses != nil {
		if method, ok := strings.CutPrefix(u.testMethod(name), "self."); ok {
			if info := b.pyClasses.enclosing(u.Start); info != nil {
				if info.methods[method] || !info.mayInheritTestCase(b.text) {
					return fw.Entry{}, false
				}
			}
		}
	}
	if e, ok := b.qualified(u.testMethod(name)); ok {
		return e, true
	}
	if !strings.Contains(name, ".") && !b.shadow[name] {
		if t, bind, ok := b.fw.Bound(b.lang, fw.Global, name); ok && bind.Role == "" {
			if e, listed := t.Names[name]; listed && e.Effect == fw.Output {
				return e, true
			}
		}
	}
	return fw.Entry{}, false
}

// handleMethod returns the entry of a method on the test's handle parameter.
func (s source) handleMethod(method string) (fw.Entry, bool) {
	t, _, ok := s.fw.Bound(s.lang, fw.Handle, "testing")
	if !ok {
		return fw.Entry{}, false
	}
	e, listed := t.Names[method]
	return e, listed
}

func (s source) qualified(name string) (fw.Entry, bool) {
	recv, method, ok := strings.Cut(name, ".")
	if !ok {
		return fw.Entry{}, false
	}
	for _, k := range []string{fw.Receiver, fw.Qualifier, fw.Global} {
		if t, _, found := s.fw.Bound(s.lang, k, recv); found {
			if e, listed := t.Names[method]; listed {
				return e, true
			}
		}
	}
	return fw.Entry{}, false
}

// expectedFailure reports whether a call opens a block whose failure is
// the check, such as pytest.raises or self.assertRaises.
func (s source) expectedFailure(fn string) bool {
	e, ok := s.qualified(fn)
	return ok && (e.Effect == fw.ExpectedFailure || e.Context == fw.ExpectedFailure)
}

// macro returns the entry of an assertion macro.
func (s source) macro(name string) (fw.Entry, bool) {
	for _, t := range s.fw.Tables {
		for _, bind := range t.Bindings {
			if bind.Kind != fw.Macro {
				continue
			}
			if _, _, ok := s.fw.Bound(s.lang, fw.Macro, bind.Value); !ok {
				continue
			}
			if e, ok := t.Names[name]; ok {
				return e, true
			}
		}
	}
	return fw.Entry{}, false
}

// role returns the entry a method has on a value with a structural role,
// such as an expect chain or a tape handle.
func (s source) role(role, method string) (fw.Entry, bool) {
	t, _, ok := s.fw.Role(s.lang, role)
	if !ok {
		return fw.Entry{}, false
	}
	if e, listed := t.Names[method]; listed {
		return e, true
	}
	if t.Unlisted != nil {
		return *t.Unlisted, true
	}
	return fw.Entry{}, false
}

// registersTest reports whether a call on the test handle registers a subtest.
func (b *builder) registersTest(u *unit, name string) bool {
	e, ok := b.named(u, name)
	return ok && e.Registration == "test"
}

// Framework is a module-level grouping label. Multiple imported frameworks
// are retained together, never used to infer the behavior of a call.
func (s source) framework(root *node) string {
	var labels []string
	add := func(name string) {
		if name != "" && !slices.Contains(labels, name) {
			labels = append(labels, name)
		}
	}
	if s.adapter.frameworkLabels != nil {
		s.adapter.frameworkLabels(s, root, add)
	}
	if len(labels) > 0 {
		slices.Sort(labels)
		return strings.Join(labels, "+")
	}
	return s.adapter.defaultFramework
}

func selectApplyRoles(e fw.Entry, args []*node) (actual, expected, tolerance, msg *node, need int) {
	for i, r := range e.Roles {
		switch r {
		case fw.Actual:
			actual, need = args[min(i, len(args)-1)], i+1
		case fw.Expected:
			expected, need = args[min(i, len(args)-1)], i+1
		case fw.Tolerance:
			if i < len(args) {
				tolerance = args[i]
			}
		case fw.Message:
			if (e.Kind == "truthy" || e.Kind == "falsy") && i < len(args) {
				msg = args[i]
			}
		}
	}
	return actual, expected, tolerance, msg, need
}
