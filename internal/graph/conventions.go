package graph

import (
	"slices"
	"strconv"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func bindChainSubject(b *builder, actual *node, add func(event)) term {
	b.count++
	tmp := "__tm_chain_" + strconv.Itoa(b.count)
	at := b.span(actual)
	add(event{op: "bind", declare: true, at: at, names: []string{tmp}, args: []term{b.term(actual, 0)}})
	return term{kind: "id", raw: tmp, at: at}
}

// extractInterpolations returns parsed AST expressions embedded inside an
// interpolated string/template literal. Plain string literals and escaped
// interpolation sequences contain no interpolation AST nodes and return nil.
func extractInterpolations(n *node) []*node {
	if n == nil || n.NamedChildCount() == 0 {
		return nil
	}
	var out []*node
	var walk func(cur *node, inEncapsed bool)
	walk = func(cur *node, inEncapsed bool) {
		for _, c := range children(cur) {
			k := kind(c)
			switch k {
			case "template_substitution", "interpolation", "interpolated_expression":
				if expr := field(c, "expression"); expr != nil {
					out = append(out, expr)
				} else if c.NamedChildCount() > 0 {
					out = append(out, children(c)...)
				} else {
					out = append(out, c)
				}
			case "interpolated_identifier":
				out = append(out, c)
			case "string", "string_literal", "concatenated_string", "encapsed_string", "heredoc", "heredoc_body", "template_string", "line_string_literal", "multi_line_string_literal", "interpolated_string_expression":
				walk(c, inEncapsed || k == "encapsed_string" || k == "heredoc" || k == "heredoc_body")
			case "string_content", "string_start", "string_end", "string_fragment", "string_text", "escape_sequence", "line_str_text", "multi_line_str_text", "heredoc_start", "heredoc_end", "interpolated_string_text", "interpolation_start", "interpolation_end":
			default:
				if inEncapsed {
					out = append(out, c)
				}
			}
		}
	}
	k := kind(n)
	walk(n, k == "encapsed_string" || k == "heredoc")
	return out
}

// apply lowers a bound check over call arguments. Operands are ordered
// actual, then expected, whatever positions the framework uses.
func (s source) apply(e fw.Entry, args []*node) (out event) {
	return applyWithActual(s, e, nil, args)
}

func applyWithActual(s source, e fw.Entry, actualTerm *term, args []*node) (out event) {
	defer func() {
		if out.op == "check" && e.FailureMode == fw.FailureThrow {
			out.throws = true
		}
	}()
	termOf := func(n *node) term {
		if actualTerm != nil && len(args) > 0 && n == args[0] {
			return *actualTerm
		}
		return s.term(n, 0)
	}
	termsOf := func(ns []*node) []term {
		out := make([]term, 0, len(ns))
		for _, n := range ns {
			out = append(out, termOf(n))
		}
		return out
	}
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
	// Preserve variadic extra operands rather than truncating to the first expected argument.
	if !e.Rest && e.Literal == "" && len(e.Roles) > 0 && len(args) > len(e.Roles) {
		switch e.Kind {
		case "equal", "not_equal", "identity", "nonidentity", "contains", "excludes":
			x.name = "condition"
			x.fatal = e.Fatal
			x.args = termsOf(args)
			return x
		}
	}
	x.name = e.Kind
	x.fatal = e.Fatal
	switch {
	case e.Rest:
		x.args = termsOf(args)
	case actual != nil:
		x.args = []term{termOf(actual)}
		if expected != nil {
			want := termOf(expected)
			if e.Literal == "unknown" && (len(args) != need || !isLiteralTerm(want)) {
				want = term{at: s.span(actual)}
			}
			x.args = append(x.args, want)
			if tolerance != nil && (e.Kind == "allclose" || e.Kind == "equal") {
				x.name = "allclose"
				x.args = append(x.args, termOf(tolerance))
			}
		} else if e.Literal != "" {
			switch e.Literal {
			case "unknown":
				x.args = append(x.args, term{at: s.span(actual)})
			case "true", "false":
				x.args = append(x.args, term{kind: "bool", raw: e.Literal, at: s.span(actual)})
			default:
				null := term{kind: "null", at: s.span(actual)}
				if e.Literal == "undefined" {
					null.raw = "undefined"
				}
				x.args = append(x.args, null)
			}
		}
	}
	if e.Kind == "type" {
		if len(x.args) == 1 && e.Variant != "" {
			c := typeCheck(x.args[0], term{kind: "type", raw: e.Variant, at: s.span(actual)}, e.Negate)
			c.fatal = e.Fatal
			return c
		}
		if len(x.args) < 2 {
			return event{op: "check", name: "condition"}
		}
		c := typeCheck(x.args[0], x.args[1], e.Negate)
		c.fatal = e.Fatal
		if e.Variant != "" {
			c.variant = e.Variant
		}
		return c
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
			if info := pythonEnclosingClassInfo(b, u.Start, u.End); info != nil {
				if info.methods[method] || !pythonClassMayInheritTestCase(b, info) {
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
