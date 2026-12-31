package core

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

type allowDirective struct {
	line       int
	start      int
	standalone bool
	ruleIDs    []string
	used       map[string]bool
	target     *testRange // non-nil when attached to a test header/first line
}

type testRange struct {
	headerStart int   // earliest line including decorators/attributes
	annStarts   []int // start line of each decorator/attribute on the test
	startLine   int   // first line of the test function / call
	endLine     int   // last line of the test
	start       int   // byte offset start of the test function / call
	end         int   // byte offset end of the test function / call
}

// applyAllowComments parses real comment tokens from tree for `thinmint: allow`
// directives, marks covered findings as Status="allowed", and returns notices for
// malformed directives, unknown rule IDs, or directives that cover no finding.
func applyAllowComments(tree *syntax.Tree, src []byte, checks []Check, findings []Finding, path string, disabled map[string]bool, emitNotices bool) []Unread {
	comments := tree.Comments()
	if len(comments) == 0 {
		return nil
	}
	lang := tree.Surface().Name
	prefix := "//"
	if lang == "py" {
		prefix = "#"
	}
	var directives []*allowDirective
	var notices []Unread
	for _, sp := range comments {
		raw := tree.Source(sp)
		ids, state := parseAllowDirective(raw, prefix)
		switch state {
		case allowIgnore:
			continue
		case allowMalformed:
			if emitNotices {
				notices = append(notices, Unread{
					Path:   path,
					Reason: fmt.Sprintf("line %d: invalid thinmint: directive (expected %s thinmint: allow <ID[,ID...]> <reason>)", sp.Line, prefix),
				})
			}
			continue
		}
		var valid []string
		for _, id := range ids {
			if !IsKnownRuleID(id) {
				if emitNotices {
					notices = append(notices, Unread{
						Path:   path,
						Reason: fmt.Sprintf("line %d: unknown rule ID %s in thinmint: allow", sp.Line, id),
					})
				}
				continue
			}
			valid = append(valid, id)
		}
		if len(valid) == 0 {
			continue
		}
		directives = append(directives, &allowDirective{
			line:       sp.Line,
			start:      sp.Start,
			standalone: isStandaloneComment(src, sp.Start),
			ruleIDs:    valid,
			used:       map[string]bool{},
		})
	}
	if len(directives) == 0 {
		return notices
	}

	lineOf := makeLineOf(src)
	tests := collectTestRanges(tree, lineOf, lang)
	for _, d := range directives {
		for i := range tests {
			tr := &tests[i]
			if d.standalone && (d.line == tr.headerStart-1 || d.line == tr.startLine-1 || slices.Contains(tr.annStarts, d.line+1)) {
				// Above a line: attach to the first test starting on that line.
				if d.target == nil || tr.start < d.target.start {
					d.target = tr
				}
			}
			if !d.standalone && d.line == tr.startLine && tr.start < d.start {
				// End of a line: attach to the last test starting on that line before the comment.
				if d.target == nil || tr.start > d.target.start {
					d.target = tr
				}
			}
		}
	}

	// Build span lookup for checks so test-level directives match by byte position
	// and inline comments at the end of a multi-line check's first OR last line cover it.
	type posKey struct{ line, col int }
	checkSpan := make(map[posKey]syntax.Span, len(checks))
	for _, ch := range checks {
		checkSpan[posKey{ch.Span.Line, ch.Span.Column}] = ch.Span
	}

	// Match findings against directives (test-level first, then check-level).
	for i := range findings {
		f := &findings[i]
		sp, hasSpan := checkSpan[posKey{f.Line, f.Column}]
		endLine := f.Line
		if hasSpan {
			if el := lineOf(sp.End); el > endLine {
				endLine = el
			}
		}
		for _, d := range directives {
			if !containsRule(d.ruleIDs, f.RuleID) {
				continue
			}
			covered := false
			if d.target != nil {
				covered = hasSpan && sp.Start >= d.target.start && sp.End <= d.target.end
			}
			if !covered && (d.target == nil || !inOtherTestOnLine(sp, hasSpan, d.target, tests)) {
				if d.standalone {
					covered = d.line == f.Line-1
				} else {
					covered = d.line == f.Line || d.line == endLine
				}
			}
			if covered {
				f.Status = "allowed"
				d.used[f.RuleID] = true
			}
		}
	}

	if emitNotices {
		for _, d := range directives {
			for _, id := range d.ruleIDs {
				if disabled[id] {
					continue
				}
				if !d.used[id] {
					notices = append(notices, Unread{
						Path:   path,
						Reason: fmt.Sprintf("line %d: thinmint: allow %s covers no finding", d.line, id),
					})
				}
			}
		}
	}
	return notices
}

func isStandaloneComment(src []byte, start int) bool {
	if start < 0 {
		return true
	}
	if start > len(src) {
		start = len(src)
	}
	for i := start - 1; i >= 0; i-- {
		switch src[i] {
		case '\n', '\r':
			return true
		case ' ', '\t':
			continue
		default:
			return false
		}
	}
	return true
}

func containsRule(ids []string, id string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

type allowParseState uint8

const (
	allowIgnore allowParseState = iota
	allowOK
	allowMalformed
)

// parseAllowDirective parses `<prefix> thinmint: allow ID[,ID...] reason`.
// Ordinary comments return allowIgnore; comments starting with `thinmint:`
// (including block comments) or missing rule IDs or a reason return allowMalformed.
func parseAllowDirective(raw, prefix string) (ids []string, state allowParseState) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, prefix) {
		// Detect block comments like /* thinmint: ... */.
		if prefix == "//" && strings.HasPrefix(s, "/*") {
			body := strings.TrimPrefix(s, "/*")
			body = strings.TrimLeft(body, " \t\r\n*")
			if strings.HasPrefix(body, "thinmint:") {
				return nil, allowMalformed
			}
		}
		return nil, allowIgnore
	}
	s = strings.TrimSpace(strings.TrimPrefix(s, prefix))
	if !strings.HasPrefix(s, "thinmint:") {
		return nil, allowIgnore
	}
	s = strings.TrimSpace(strings.TrimPrefix(s, "thinmint:"))
	if !strings.HasPrefix(s, "allow") {
		return nil, allowMalformed
	}
	rest := strings.TrimPrefix(s, "allow")
	if rest == "" || (rest[0] != ' ' && rest[0] != '\t') {
		return nil, allowMalformed
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return nil, allowMalformed
	}
	// Collect one or more comma-separated rule IDs (allowing optional space after comma).
	fields := strings.Fields(rest)
	idx := 0
	for idx < len(fields) {
		tok := fields[idx]
		parts := strings.Split(tok, ",")
		trailingComma := strings.HasSuffix(tok, ",")
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				ids = append(ids, p)
			}
		}
		idx++
		if !trailingComma {
			break
		}
	}
	if len(ids) == 0 || idx >= len(fields) {
		return nil, allowMalformed
	}
	return ids, allowOK
}

func makeLineOf(src []byte) func(int) int {
	return func(offset int) int {
		if offset > len(src) {
			offset = len(src)
		}
		if offset < 0 {
			offset = 0
		}
		return 1 + bytes.Count(src[:offset], []byte{'\n'})
	}
}

func inOtherTestOnLine(sp syntax.Span, hasSpan bool, target *testRange, tests []testRange) bool {
	if !hasSpan || target == nil {
		return false
	}
	for i := range tests {
		tr := &tests[i]
		if tr == target || tr.startLine != target.startLine {
			continue
		}
		if sp.Start >= tr.start && sp.End <= tr.end {
			return true
		}
	}
	return false
}

func collectTestRanges(tree *syntax.Tree, lineOf func(int) int, lang string) []testRange {
	var testingAliases map[string]bool
	if lang == "go" {
		_, testingAliases = collectGoImports(tree.Root())
	}
	var out []testRange
	var visit func(syntax.Node, string)
	visit = func(n syntax.Node, tParam string) {
		if !n.Valid() {
			return
		}
		nextTP := tParam
		switch n.Kind() {
		case syntax.Function, syntax.Lambda:
			if lang == "go" {
				_, nextTP = goTestingParamInScope(n, tParam, testingAliases)
			}
			if n.Kind() == syntax.Function {
				sp := n.Span()
				if sp.Line > 0 {
					headerStart := sp.Line
					var annStarts []int
					for _, ann := range n.All(syntax.PartAnnotations) {
						if asp := ann.Span(); asp.Line > 0 {
							annStarts = append(annStarts, asp.Line)
							if asp.Line < headerStart {
								headerStart = asp.Line
							}
						}
					}
					out = append(out, testRange{
						headerStart: headerStart,
						annStarts:   annStarts,
						startLine:   sp.Line,
						endLine:     lineOf(sp.End),
						start:       sp.Start,
						end:         sp.End,
					})
				}
			}
		case syntax.Call:
			if (isWebLang(lang) && isWebTestCall(n)) || (lang == "go" && isGoSubtestCall(n, tParam)) {
				sp := n.Span()
				if sp.Line > 0 {
					out = append(out, testRange{
						headerStart: sp.Line,
						startLine:   sp.Line,
						endLine:     lineOf(sp.End),
						start:       sp.Start,
						end:         sp.End,
					})
				}
			}
		}
		for _, ch := range n.Children() {
			visit(ch, nextTP)
		}
	}
	visit(tree.Root(), "")
	return out
}

func isGoSubtestCall(n syntax.Node, tParam string) bool {
	if tParam == "" {
		return false
	}
	args := n.All(syntax.PartArguments)
	if len(args) < 2 {
		return false
	}
	v := argValue(args[1])
	return v.Valid() && (v.Kind() == syntax.Lambda || v.Kind() == syntax.Function) && isTRunCallArg(v, tParam)
}

func isWebTestCall(n syntax.Node) bool {
	if !isWebTestCallee(n.One(syntax.PartCallee)) {
		return false
	}
	for _, a := range n.All(syntax.PartArguments) {
		v := argValue(a)
		if v.Valid() && (v.Kind() == syntax.Lambda || v.Kind() == syntax.Function) {
			return true
		}
	}
	return false
}

func isWebTestCallee(callee syntax.Node) bool {
	for callee.Valid() {
		switch callee.Kind() {
		case syntax.Name:
			name := callee.Name()
			return name == "test" || name == "it"
		case syntax.Member:
			callee = callee.One(syntax.PartObject)
		case syntax.Call:
			callee = callee.One(syntax.PartCallee)
		default:
			return false
		}
	}
	return false
}
