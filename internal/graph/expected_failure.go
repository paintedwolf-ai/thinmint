package graph

import (
	"slices"
	"strconv"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func rustShouldPanicAttr(s source, n *node) (hasShouldPanic, hasExpected bool) {
	for p := n.PrevNamedSibling(); p != nil && p.EndPosition().Row+1 >= n.StartPosition().Row; p = p.PrevNamedSibling() {
		if kind(p) != "attribute_item" {
			break
		}
		attr := field(p, "attribute")
		if attr == nil && p.NamedChildCount() > 0 {
			attr = p.NamedChild(0)
		}
		if attr == nil {
			continue
		}
		name := ""
		if id := attr.NamedChild(0); id != nil {
			name = s.text(id)
		}
		if name == "should_panic" || strings.HasSuffix(name, "::should_panic") {
			hasShouldPanic = true
			if args := field(attr, "arguments"); args != nil {
				if strings.Contains(s.text(args), "expected") {
					hasExpected = true
				}
			}
			return hasShouldPanic, hasExpected
		}
	}
	return false, false
}

func isRootFailureType(entry fw.Entry, raw string) bool {
	if len(entry.RootTypes) == 0 {
		return false
	}
	base := catchBaseName(strings.TrimSuffix(strings.TrimSpace(raw), ".class"))
	return slices.Contains(entry.RootTypes, base)
}

func (b *builder) pythonExpectedFailureEntry(mgr *node) (fw.Entry, bool) {
	if kind(mgr) != "call" {
		return fw.Entry{}, false
	}
	fn := b.text(field(mgr, "function"))
	if fn == "" {
		return fw.Entry{}, false
	}
	if e, ok := b.pythonImportEntry(fn); ok {
		return e, true
	}
	if base, method, ok := strings.Cut(fn, "."); ok && base == "self" && !b.pyAssigned["self"] {
		if t, _, bound := b.fw.Bound("py", fw.Receiver, "self"); bound {
			if e, listed := t.Names[method]; listed {
				return e, true
			}
		}
	}
	return fw.Entry{}, false
}

func (b *builder) pythonBroadExpectedFailure(mgr *node) bool {
	entry, ok := b.pythonExpectedFailureEntry(mgr)
	if !ok || len(entry.RootTypes) == 0 {
		return false
	}
	args := children(field(mgr, "arguments"))
	if len(args) == 0 {
		return true
	}
	var firstPos *node
	for _, arg := range args {
		if kind(arg) == "keyword_argument" {
			k := b.text(field(arg, "name"))
			if k == "match" || k == "expected_regex" {
				return false
			}
			continue
		}
		if firstPos == nil {
			firstPos = arg
		}
	}
	if firstPos == nil {
		return true
	}
	if kind(firstPos) == "tuple" {
		for _, item := range children(firstPos) {
			if isRootFailureType(entry, b.text(item)) {
				return true
			}
		}
		return false
	}
	return isRootFailureType(entry, b.text(firstPos))
}

func valueDependsOn(v, target *Value) bool {
	if v == nil || target == nil {
		return false
	}
	seen := map[*Value]bool{v: true}
	queue := []*Value{v}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == target {
			return true
		}
		for _, next := range cur.Deps {
			if next != nil && !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
		for _, next := range cur.Args {
			if next != nil && !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	return false
}

func hasCheckStep(steps []instruction) bool {
	for _, s := range steps {
		if s.op == "check" && s.check != nil && !s.check.Idle && !s.check.Inert {
			return true
		}
		if hasCheckStep(s.body) || hasCheckStep(s.other) || hasCheckStep(s.cleanup) {
			return true
		}
	}
	return false
}

func hasCallStep(steps []instruction) bool {
	for _, s := range steps {
		if s.operation != nil && !s.operation.Total {
			return true
		}
		if hasCallStep(s.body) || hasCallStep(s.other) {
			return true
		}
	}
	return false
}

func (t *Test) clearCheckedCaughtFailures() {
	for _, c := range t.Checks {
		if !c.BroadFailure || c.Caught == nil {
			continue
		}
		for _, other := range t.Checks {
			if other == c || other.Idle || other.Inert {
				continue
			}
			for _, op := range other.Operands {
				if valueDependsOn(op, c.Caught) {
					c.BroadFailure = false
					break
				}
			}
			if !c.BroadFailure {
				break
			}
		}
	}
}

func collectFailureExits(s source, body *node) []Span {
	if body == nil {
		return nil
	}
	var exits []Span
	traverse(body, func(n *node) bool {
		if n != body {
			switch kind(n) {
			case "function_definition", "function_declaration", "method_declaration", "method_definition",
				"function_item", "arrow_function", "function_expression", "lambda", "closure_expression",
				"func_literal", "anonymous_function", "lambda_expression", "lambda_literal":
				return false
			}
		}
		switch kind(n) {
		case "raise_statement", "throw_statement", "throw_expression":
			exits = append(exits, s.span(n))
		case "control_transfer_statement":
			if n.ChildCount() > 0 && s.text(n.Child(0)) == "throw" {
				exits = append(exits, s.span(n))
			}
		case "macro_invocation":
			if s.text(field(n, "macro")) == "panic" {
				exits = append(exits, s.span(n))
			}
		case "call_expression":
			if s.text(field(n, "function")) == "panic" {
				exits = append(exits, s.span(n))
			}
		}
		return true
	})
	return exits
}

func countThrows(events []event, out *[]Span) {
	for _, e := range events {
		if e.op == "throw" {
			*out = append(*out, e.at)
		}
		if len(e.body) > 0 {
			countThrows(e.body, out)
		}
		if len(e.other) > 0 {
			countThrows(e.other, out)
		}
		if len(e.cleanup) > 0 {
			countThrows(e.cleanup, out)
		}
	}
}

func findCompetingInValue(v *Value, root *Operation) (Span, string, bool) {
	if v == nil {
		return Span{}, "", false
	}
	seen := map[*Value]bool{}
	var walk func(*Value) (Span, string, bool)
	walk = func(cur *Value) (Span, string, bool) {
		if cur == nil || seen[cur] {
			return Span{}, "", false
		}
		seen[cur] = true
		if cur.Origin != nil && cur.Origin != root && !cur.Origin.Total && !cur.Origin.Pure && !cur.Origin.MockSetup {
			return cur.Origin.Span, cur.Origin.Name, true
		}
		for _, arg := range cur.Args {
			if sp, lbl, ok := walk(arg); ok {
				return sp, lbl, true
			}
		}
		return Span{}, "", false
	}
	for _, arg := range v.Args {
		if sp, lbl, ok := walk(arg); ok {
			return sp, lbl, true
		}
	}
	return Span{}, "", false
}

func findCompetingInOperation(p *program, caller *unit, op *Operation) (Span, string, bool) {
	if op == nil {
		return Span{}, "", false
	}
	for _, arg := range op.Arguments {
		if arg == nil {
			continue
		}
		if arg.Origin != nil && arg.Origin != op && !arg.Origin.Total && !arg.Origin.Pure && !arg.Origin.MockSetup {
			return arg.Origin.Span, arg.Origin.Name, true
		}
		if sp, lbl, ok := findCompetingInValue(arg, op); ok {
			return sp, lbl, true
		}
	}
	if op.Target != "" && p != nil {
		if target := p.unitByTarget(op.Target); target != nil {
			if len(target.failureExits) >= 2 {
				return target.failureExits[1], target.name + " second failure exit", true
			}
		}
	}
	return Span{}, "", false
}

func (p *program) unitByTarget(target string) *unit {
	i := strings.LastIndexByte(target, ':')
	if i <= 0 {
		return nil
	}
	path := target[:i]
	m, ok := p.files[path]
	if !ok {
		return nil
	}
	want := target[i+1:]
	for j := range m.defs {
		u := &m.defs[j]
		if strconv.Itoa(u.Start) == want {
			return u
		}
	}
	return nil
}

func (t *Test) resolveCompetingFailures(p *program, u *unit) {
	// Detect generic root-type expected failures (e.g. assertFailsWith<Exception>,
	// Assert.ThrowsAny<Exception>) and error-slot broad checks (Go/Rust/Swift).
	for _, c := range t.Checks {
		if c.Idle || c.Inert {
			continue
		}
		if c.Kind == "throws" && !c.BroadFailure {
			if hasGenericRootType(c.Expr) {
				c.BroadFailure = true
			}
		}
		if !c.BroadFailure && isBroadErrorSlotCheck(t, c) {
			c.BroadFailure = true
		}
	}
	for _, c := range t.Checks {
		if !c.BroadFailure || c.CompetingFailure != nil {
			continue
		}
		if c.Expr == "should_panic" {
			var mayFail []*Operation
			for _, op := range t.Operations {
				if !op.Total && !op.Pure && !op.MockSetup {
					mayFail = append(mayFail, op)
				}
			}
			if len(mayFail) >= 2 {
				sp := mayFail[1].Span
				c.CompetingFailure = &sp
				c.CompetingFailureLabel = mayFail[1].Name
				continue
			}
			if len(mayFail) == 1 {
				if sp, lbl, ok := findCompetingInOperation(p, u, mayFail[0]); ok {
					c.CompetingFailure = &sp
					c.CompetingFailureLabel = lbl
				}
			}
			continue
		}
		for _, operand := range c.Operands {
			if operand == nil {
				continue
			}
			if operand.Kind == "exception" && len(operand.Args) == 1 && operand.Args[0] != nil {
				operand = operand.Args[0]
			}
			if operand.Origin != nil {
				if sp, lbl, ok := findCompetingInOperation(p, u, operand.Origin); ok {
					c.CompetingFailure = &sp
					c.CompetingFailureLabel = lbl
					break
				}
			}
			if sp, lbl, ok := findCompetingInValue(operand, operand.Origin); ok {
				c.CompetingFailure = &sp
				c.CompetingFailureLabel = lbl
				break
			}
		}
	}
}

func hasGenericRootType(expr string) bool {
	i := strings.IndexByte(expr, '<')
	j := strings.IndexByte(expr, '>')
	if i < 0 || j <= i {
		return false
	}
	inner := catchBaseName(strings.TrimSpace(expr[i+1 : j]))
	return inner == "Exception" || inner == "Throwable" || inner == "Error"
}

func isBroadErrorSlotCheck(t *Test, c *Check) bool {
	if c == nil || c.Idle || c.Inert {
		return false
	}
	var errVal *Value
	switch t.Lang {
	case "go":
		if c.Kind == "present" && len(c.Operands) >= 1 && isErrorSlotValue(c.Operands[0]) {
			errVal = c.Operands[0]
		} else if c.Kind == "not_equal" && len(c.Operands) == 2 {
			if c.Operands[1] != nil && c.Operands[1].Kind == "null" && isErrorSlotValue(c.Operands[0]) {
				errVal = c.Operands[0]
			} else if c.Operands[0] != nil && c.Operands[0].Kind == "null" && isErrorSlotValue(c.Operands[1]) {
				errVal = c.Operands[1]
			}
		}
	case "rs":
		if c.Kind == "variant" && c.Variant == "Err" && len(c.Operands) >= 1 && c.Operands[0] != nil {
			errVal = c.Operands[0]
		}
	case "swift":
		if c.Kind == "equal" && len(c.Operands) == 2 && c.Operands[1] != nil && c.Operands[1].Kind == "null" && strings.Contains(c.Expr, "try?") {
			errVal = c.Operands[0]
		}
	}
	if errVal == nil {
		return false
	}
	// Clear if any sibling check constrains the error's identity, type, or message.
	for _, other := range t.Checks {
		if other == c || other.Idle || other.Inert {
			continue
		}
		if other.Kind == "equal" || other.Kind == "contains" || other.Kind == "pattern" || other.Kind == "type" || other.Kind == "prefix" || other.Kind == "suffix" {
			for _, op := range other.Operands {
				if valueDependsOn(op, errVal) {
					return false
				}
			}
		}
	}
	return true
}

func isErrorSlotValue(v *Value) bool {
	if v == nil {
		return false
	}
	if v.Kind == "slot" && v.Origin != nil && len(v.Origin.goResults) > 0 {
		if idx := slices.Index(v.Origin.Results, v); idx >= 0 && idx < len(v.Origin.goResults) {
			return v.Origin.goResults[idx] == "error"
		}
	}
	return false
}
