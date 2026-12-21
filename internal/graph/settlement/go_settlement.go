package settlement

import (
	"fmt"
	"maps"
	"slices"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

func (t *GoSyncTracker) WaitSettleKeys(n *sitter.Node) []string {
	fn := field(n, "function")
	if kind(fn) != "selector_expression" {
		return nil
	}
	op := field(fn, "operand")
	if kind(op) != "identifier" || nodeText(t.data, field(fn, "field")) != "Wait" {
		return nil
	}
	if len(NamedChildren(field(n, "arguments"))) != 0 {
		return nil
	}
	if bind, ok := t.scope[nodeText(t.data, op)]; ok && bind.kind == "waitgroup" {
		info := t.info[bind.declID]
		if info == nil || info.unknown {
			return nil
		}
		return []string{fmt.Sprintf("waitgroup:%d", bind.id)}
	}
	return nil
}

func (t *GoSyncTracker) ReceiveSettleKeys(n *sitter.Node) []string {
	if !IsGoReceiveExpr(t.data, n) || t.scope == nil {
		return nil
	}
	operand := field(n, "operand")
	if operand == nil && n.NamedChildCount() == 1 {
		operand = n.NamedChild(0)
	}
	if kind(operand) != "identifier" {
		return nil
	}
	if bind, ok := t.scope[nodeText(t.data, operand)]; ok && bind.kind == "chan" {
		info := t.info[bind.declID]
		if info == nil || info.unknown || info.signals != 1 {
			return nil
		}
		return []string{fmt.Sprintf("chan:%d", bind.id)}
	}
	return nil
}

func (t *GoSyncTracker) SettleKeysFromDecl(n *sitter.Node) []string {
	var rhs []*sitter.Node
	switch kind(n) {
	case "short_var_declaration", "assignment_statement":
		rhs = NamedChildren(field(n, "right"))
	case "var_spec":
		if valList := field(n, "value"); valList != nil {
			rhs = NamedChildren(valList)
		}
	default:
		return nil
	}
	var keys []string
	for _, expr := range rhs {
		for _, k := range t.ReceiveSettleKeys(expr) {
			if !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}
	return keys
}

// statementSignal returns the proven completion signal key (if any) and
// whether the signal references an uncertain/aliased binding.
func (t *GoSyncTracker) statementSignal(stmt *sitter.Node, shadowed map[string]bool) (string, bool) {
	if stmt == nil {
		return "", false
	}
	if kind(stmt) == "expression_statement" && stmt.NamedChildCount() == 1 {
		stmt = stmt.NamedChild(0)
	}
	checkChan := func(name string) (string, bool) {
		if shadowed[name] {
			return "", false
		}
		bind, ok := t.scope[name]
		if !ok || bind.kind != "chan" {
			return "", false
		}
		info := t.info[bind.declID]
		if info == nil || info.unknown {
			return "", true
		}
		return fmt.Sprintf("chan:%d", bind.id), false
	}
	switch kind(stmt) {
	case "send_statement":
		ch := field(stmt, "channel")
		if kind(ch) == "identifier" {
			return checkChan(nodeText(t.data, ch))
		}
	case "call_expression":
		fn := field(stmt, "function")
		args := NamedChildren(field(stmt, "arguments"))
		switch kind(fn) {
		case "selector_expression":
			op := field(fn, "operand")
			if kind(op) == "identifier" && nodeText(t.data, field(fn, "field")) == "Done" && len(args) == 0 {
				name := nodeText(t.data, op)
				if !shadowed[name] {
					if bind, ok := t.scope[name]; ok && bind.kind == "waitgroup" {
						info := t.info[bind.declID]
						if info == nil || info.unknown || bind.addUnknown {
							return "", true
						}
						if bind.added {
							return fmt.Sprintf("waitgroup:%d", bind.id), false
						}
					}
				}
			}
		case "identifier":
			if nodeText(t.data, fn) == "close" && !shadowed["close"] && len(args) == 1 && kind(args[0]) == "identifier" {
				return checkChan(nodeText(t.data, args[0]))
			}
		}
	}
	return "", false
}

// LowerGoStatement splits a goroutine body into ordered segments bounded by
// direct completion signals (send, close, Done) and emits one detached region
// per check-bearing segment with its applicable settle keys and unknown state.
func LowerGoStatement[E any](
	t *GoSyncTracker,
	n *sitter.Node,
	lowerStmt func(*sitter.Node) ([]E, bool),
	buildRegion func(body []E, keys []string, unknown bool) E,
) ([]E, bool) {
	if t == nil || n.NamedChildCount() != 1 {
		return nil, false
	}
	call := n.NamedChild(0)
	if kind(call) != "call_expression" {
		return nil, false
	}
	fn := field(call, "function")
	if kind(fn) != "func_literal" {
		return nil, false
	}
	body := field(fn, "body")
	if body == nil {
		return nil, false
	}
	stmts := NamedChildren(body)
	if len(stmts) == 1 && kind(stmts[0]) == "statement_list" {
		stmts = NamedChildren(stmts[0])
	}

	shadowed := map[string]bool{}
	for _, p := range t.params(fn) {
		shadowed[p] = true
	}

	var deferKeys []string
	deferUnknown := t.auditExceeded
	directSignal := make([]string, len(stmts))
	directUnknown := make([]bool, len(stmts))
	for i, stmt := range stmts {
		switch kind(stmt) {
		case "short_var_declaration":
			for _, l := range NamedChildren(field(stmt, "left")) {
				if kind(l) == "identifier" {
					shadowed[nodeText(t.data, l)] = true
				}
			}
		case "var_declaration":
			for _, spec := range NamedChildren(stmt) {
				if kind(spec) == "var_spec" {
					for _, c := range NamedChildren(spec) {
						if kind(c) == "identifier" {
							shadowed[nodeText(t.data, c)] = true
						}
					}
				}
			}
		case "defer_statement":
			if stmt.NamedChildCount() == 1 {
				k, unk := t.statementSignal(stmt.NamedChild(0), shadowed)
				if unk {
					deferUnknown = true
				}
				if k != "" && !slices.Contains(deferKeys, k) {
					deferKeys = append(deferKeys, k)
				}
			}
		default:
			directSignal[i], directUnknown[i] = t.statementSignal(stmt, shadowed)
		}
	}

	// Lower top-level statements in an isolated Go sync scope so goroutine-local
	// declarations cannot overwrite outer bindings.
	if t.scope != nil {
		savedScope := maps.Clone(t.scope)
		defer func() {
			t.scope = savedScope
		}()
	}
	type segment struct {
		events  []E
		keys    []string
		unknown bool
	}
	var segments []segment
	var cur []E
	curHasCheck := false
	keysAfter := func(idx int) ([]string, bool) {
		keys := slices.Clone(deferKeys)
		unk := deferUnknown
		for j := idx + 1; j < len(directSignal); j++ {
			if directUnknown[j] {
				unk = true
			}
			if directSignal[j] != "" && !slices.Contains(keys, directSignal[j]) {
				keys = append(keys, directSignal[j])
			}
		}
		return keys, unk
	}
	hasAnyChecks := false
	for i, stmt := range stmts {
		ev, stmtHasCheck := lowerStmt(stmt)
		if stmtHasCheck {
			hasAnyChecks = true
			curHasCheck = true
		}
		cur = append(cur, ev...)
		if (directSignal[i] != "" || directUnknown[i]) && curHasCheck {
			keys, unk := keysAfter(i - 1)
			segments = append(segments, segment{events: cur, keys: keys, unknown: unk})
			cur = nil
			curHasCheck = false
		}
	}
	if len(cur) > 0 && curHasCheck {
		segments = append(segments, segment{events: cur, keys: slices.Clone(deferKeys), unknown: deferUnknown})
	}
	if !hasAnyChecks || len(segments) == 0 {
		return nil, false
	}
	out := make([]E, 0, len(segments))
	for _, seg := range segments {
		out = append(out, buildRegion(seg.events, seg.keys, seg.unknown))
	}
	return out, true
}
