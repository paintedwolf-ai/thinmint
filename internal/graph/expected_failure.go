package graph

import (
	"slices"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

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

// ValueDependsOn reports whether v transitively depends on target via Deps or Args.
func ValueDependsOn(v, target *Value) bool {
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
		if s.op == "check" && s.check != nil && s.check.Kind != "inert" {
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

// IsBroadFailure derives whether c is a root expected-failure check whose
// caught failure value is not inspected by any other reachable non-inert check.
func (t *Test) IsBroadFailure(c *Check) bool {
	if t == nil || c == nil || c.Kind != "throws" || (c.Variant != "root_failure" && c.Variant != "any") {
		return false
	}
	if c.Caught == nil {
		return true
	}
	for _, other := range t.Checks {
		if other == c || t.IsIdle(other) || other.Kind == "inert" {
			continue
		}
		for _, op := range other.Operands {
			if ValueDependsOn(op, c.Caught) {
				return false
			}
		}
	}
	return true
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

func findCompetingInOperation(op *Operation) (Span, string, bool) {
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
	if len(op.FailureExits) >= 2 {
		return op.FailureExits[1], op.Name + " second failure exit", true
	}
	return Span{}, "", false
}

// CompetingFailure derives a second failure site inside c's expected-failure
// scope from typed expected_failure Regions, Operations, Operands, and
// resolved callee FailureExits without storing detector conclusions on Check.
func (t *Test) CompetingFailure(c *Check) (*Span, string) {
	if t == nil || c == nil || c.Kind != "throws" {
		return nil, ""
	}
	// 1. Check operations inside any expected_failure region owning c.
	for _, r := range t.Regions {
		if r.Kind != "expected_failure" || !slices.Contains(r.Checks, c) {
			continue
		}
		var mayFail []*Operation
		for _, op := range r.Operations {
			if !op.Total && !op.Pure && !op.MockSetup {
				mayFail = append(mayFail, op)
			}
		}
		if len(mayFail) >= 2 {
			sp := mayFail[1].Span
			return &sp, mayFail[1].Name
		}
		if len(mayFail) == 1 {
			if sp, lbl, ok := findCompetingInOperation(mayFail[0]); ok {
				return &sp, lbl
			}
		}
	}
	// 2. Attribute-level expected panic covers the test body's operations.
	if c.Expr == "should_panic" {
		var mayFail []*Operation
		for _, op := range t.Operations {
			if !op.Total && !op.Pure && !op.MockSetup {
				mayFail = append(mayFail, op)
			}
		}
		if len(mayFail) >= 2 {
			sp := mayFail[1].Span
			return &sp, mayFail[1].Name
		}
		if len(mayFail) == 1 {
			if sp, lbl, ok := findCompetingInOperation(mayFail[0]); ok {
				return &sp, lbl
			}
		}
		return nil, ""
	}
	// 3. Direct operand call with nested fallible argument or multi-exit callee.
	for _, operand := range c.Operands {
		if operand == nil {
			continue
		}
		if operand.Kind == "exception" && len(operand.Args) == 1 && operand.Args[0] != nil {
			operand = operand.Args[0]
		}
		if operand.Origin != nil {
			if sp, lbl, ok := findCompetingInOperation(operand.Origin); ok {
				return &sp, lbl
			}
		}
		if sp, lbl, ok := findCompetingInValue(operand, operand.Origin); ok {
			return &sp, lbl
		}
	}
	return nil, ""
}
