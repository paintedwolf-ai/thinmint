package graph

import (
	"fmt"
	"maps"
	"slices"
)

func hasAnyCheckEvent(events []event) bool {
	for _, e := range events {
		if e.op == "check" || hasAnyCheckEvent(e.body) || hasAnyCheckEvent(e.other) || hasAnyCheckEvent(e.cleanup) {
			return true
		}
	}
	return false
}

func (t *goSyncTracker) waitSettleKeys(n *node) []string {
	fn := field(n, "function")
	if kind(fn) != "selector_expression" {
		return nil
	}
	op := field(fn, "operand")
	if kind(op) != "identifier" || t.src.text(field(fn, "field")) != "Wait" {
		return nil
	}
	if len(children(field(n, "arguments"))) != 0 {
		return nil
	}
	if bind, ok := t.scope[t.src.text(op)]; ok && bind.kind == "waitgroup" {
		info := t.info[bind.declID]
		if info == nil || info.unknown {
			return nil
		}
		return []string{fmt.Sprintf("waitgroup:%d", bind.id)}
	}
	return nil
}

func (t *goSyncTracker) receiveSettleKeys(n *node) []string {
	if !goIsReceiveExpr(t.src, n) || t.scope == nil {
		return nil
	}
	operand := field(n, "operand")
	if operand == nil && n.NamedChildCount() == 1 {
		operand = n.NamedChild(0)
	}
	if kind(operand) != "identifier" {
		return nil
	}
	if bind, ok := t.scope[t.src.text(operand)]; ok && bind.kind == "chan" {
		info := t.info[bind.declID]
		if info == nil || info.unknown || info.signals != 1 {
			return nil
		}
		return []string{fmt.Sprintf("chan:%d", bind.id)}
	}
	return nil
}

func (t *goSyncTracker) settleKeysFromDecl(n *node) []string {
	var rhs []*node
	switch kind(n) {
	case "short_var_declaration", "assignment_statement":
		rhs = children(field(n, "right"))
	case "var_spec":
		if valList := field(n, "value"); valList != nil {
			rhs = children(valList)
		}
	default:
		return nil
	}
	var keys []string
	for _, expr := range rhs {
		for _, k := range t.receiveSettleKeys(expr) {
			if !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}
	return keys
}

// statementSignal returns the proven completion signal key (if any) and
// whether the signal references an uncertain/aliased binding.
func (t *goSyncTracker) statementSignal(stmt *node, shadowed map[string]bool) (string, bool) {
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
			return checkChan(t.src.text(ch))
		}
	case "call_expression":
		fn := field(stmt, "function")
		args := children(field(stmt, "arguments"))
		switch kind(fn) {
		case "selector_expression":
			op := field(fn, "operand")
			if kind(op) == "identifier" && t.src.text(field(fn, "field")) == "Done" && len(args) == 0 {
				name := t.src.text(op)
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
			if t.src.text(fn) == "close" && !shadowed["close"] && len(args) == 1 && kind(args[0]) == "identifier" {
				return checkChan(t.src.text(args[0]))
			}
		}
	}
	return "", false
}

func (t *goSyncTracker) unsettledGo(n *node, sub func(*node) []event) ([]event, bool) {
	if t.src.lang != "go" || n.NamedChildCount() != 1 {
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
	stmts := children(body)
	if len(stmts) == 1 && kind(stmts[0]) == "statement_list" {
		stmts = children(stmts[0])
	}

	shadowed := map[string]bool{}
	for _, p := range t.src.params(fn) {
		shadowed[p] = true
	}

	var deferKeys []string
	deferUnknown := t.auditExceeded
	directSignal := make([]string, len(stmts))
	directUnknown := make([]bool, len(stmts))
	for i, stmt := range stmts {
		switch kind(stmt) {
		case "short_var_declaration":
			for _, l := range children(field(stmt, "left")) {
				if kind(l) == "identifier" {
					shadowed[t.src.text(l)] = true
				}
			}
		case "var_declaration":
			for _, spec := range children(stmt) {
				if kind(spec) == "var_spec" {
					for _, c := range children(spec) {
						if kind(c) == "identifier" {
							shadowed[t.src.text(c)] = true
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
		events  []event
		keys    []string
		unknown bool
	}
	var segments []segment
	var cur []event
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
		ev := sub(stmt)
		if hasAnyCheckEvent(ev) {
			hasAnyChecks = true
		}
		cur = append(cur, ev...)
		if (directSignal[i] != "" || directUnknown[i]) && hasAnyCheckEvent(cur) {
			keys, unk := keysAfter(i - 1)
			segments = append(segments, segment{events: cur, keys: keys, unknown: unk})
			cur = nil
		}
	}
	if len(cur) > 0 && hasAnyCheckEvent(cur) {
		segments = append(segments, segment{events: cur, keys: slices.Clone(deferKeys), unknown: deferUnknown})
	}
	if !hasAnyChecks || len(segments) == 0 {
		return nil, false
	}
	out := make([]event, 0, len(segments))
	for _, seg := range segments {
		out = append(out, event{
			op:             "region",
			expr:           "detached",
			variant:        "goroutine",
			at:             t.src.span(n),
			body:           seg.events,
			settleKeys:     seg.keys,
			settledUnknown: seg.unknown,
		})
	}
	return out, true
}
