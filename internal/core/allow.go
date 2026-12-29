package core

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

type allowDirective struct {
	line    int
	ruleIDs []string
	reason  string
	used    map[string]bool
	target  *testRange // non-nil when attached to a test header/first line
}

type testRange struct {
	headerStart int // earliest line including decorators/attributes
	startLine   int // first line of the test function / call
	endLine     int // last line of the test
}

// applyAllowComments parses real comment tokens from tree for `thinmint: allow`
// directives, marks covered findings as Status="allowed", and returns notices for
// unknown rule IDs or directives that cover no finding.
func applyAllowComments(tree *syntax.Tree, src []byte, findings []Finding, path string, emitNotices bool) []Unread {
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
		ids, reason, ok := parseAllowDirective(raw, prefix)
		if !ok {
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
			line:    sp.Line,
			ruleIDs: valid,
			reason:  reason,
			used:    map[string]bool{},
		})
	}
	if len(directives) == 0 {
		return notices
	}

	// Collect test ranges once so comments directly above a test (or above its
	// decorators/attributes) or at the end of its first line cover that test.
	tests := collectTestRanges(tree, src, lang)
	srcLines := strings.Split(string(src), "\n")
	for _, d := range directives {
		for i := range tests {
			tr := &tests[i]
			if d.line == tr.startLine || isDirectlyAbove(d.line, tr.headerStart, srcLines, lang) {
				d.target = tr
				break
			}
		}
	}

	// Match findings against directives (test-level first, then check-level).
	for i := range findings {
		f := &findings[i]
		for _, d := range directives {
			if !containsRule(d.ruleIDs, f.RuleID) {
				continue
			}
			covered := false
			if d.target != nil {
				covered = f.Line >= d.target.startLine && f.Line <= d.target.endLine
			} else {
				covered = d.line == f.Line || d.line == f.Line-1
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

func containsRule(ids []string, id string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// parseAllowDirective parses `<prefix> thinmint: allow ID[,ID...] reason`.
// Returns ok=false for ordinary comments or malformed directives without IDs.
func parseAllowDirective(raw, prefix string) (ids []string, reason string, ok bool) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, prefix) {
		return nil, "", false
	}
	s = strings.TrimSpace(strings.TrimPrefix(s, prefix))
	if !strings.HasPrefix(s, "thinmint:") {
		return nil, "", false
	}
	s = strings.TrimSpace(strings.TrimPrefix(s, "thinmint:"))
	if !strings.HasPrefix(s, "allow") {
		return nil, "", false
	}
	rest := strings.TrimPrefix(s, "allow")
	if rest == "" || (rest[0] != ' ' && rest[0] != '\t') {
		return nil, "", false
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return nil, "", false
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
	if len(ids) == 0 {
		return nil, "", false
	}
	return ids, strings.Join(fields[idx:], " "), true
}

func isDirectlyAbove(commentLine, targetLine int, srcLines []string, lang string) bool {
	if commentLine == targetLine-1 {
		return true
	}
	if commentLine >= targetLine-1 || commentLine < 1 {
		return false
	}
	// Allow contiguous decorator/attribute lines between the comment and targetLine.
	for l := targetLine - 1; l > commentLine; l-- {
		if l-1 < 0 || l-1 >= len(srcLines) {
			return false
		}
		trimmed := strings.TrimSpace(srcLines[l-1])
		switch lang {
		case "py":
			if strings.HasPrefix(trimmed, "@") {
				continue
			}
		case "rs":
			if strings.HasPrefix(trimmed, "#[") {
				continue
			}
		}
		return false
	}
	return true
}

func collectTestRanges(tree *syntax.Tree, src []byte, lang string) []testRange {
	lineOf := func(offset int) int {
		if offset > len(src) {
			offset = len(src)
		}
		if offset < 0 {
			offset = 0
		}
		return 1 + bytes.Count(src[:offset], []byte{'\n'})
	}
	var out []testRange
	var visit func(syntax.Node)
	visit = func(n syntax.Node) {
		if !n.Valid() {
			return
		}
		if n.Kind() == syntax.Function {
			sp := n.Span()
			if sp.Line > 0 {
				out = append(out, testRange{
					headerStart: sp.Line,
					startLine:   sp.Line,
					endLine:     lineOf(sp.End),
				})
			}
		} else if isWebLang(lang) && n.Kind() == syntax.Call && isWebTestCall(n) {
			sp := n.Span()
			if sp.Line > 0 {
				out = append(out, testRange{
					headerStart: sp.Line,
					startLine:   sp.Line,
					endLine:     lineOf(sp.End),
				})
			}
		}
		for _, ch := range n.Children() {
			visit(ch)
		}
	}
	visit(tree.Root())
	return out
}

func isWebTestCall(n syntax.Node) bool {
	callee := n.One(syntax.PartCallee)
	if !callee.Valid() {
		return false
	}
	name := ""
	switch callee.Kind() {
	case syntax.Name:
		name = callee.Name()
	case syntax.Member:
		if obj := callee.One(syntax.PartObject); obj.Valid() && obj.Kind() == syntax.Name {
			name = obj.Name()
		}
	}
	return name == "test" || name == "it"
}
