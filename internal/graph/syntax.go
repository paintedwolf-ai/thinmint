package graph

import (
	"strconv"
	"strings"
)

// Syntax is immutable after parsing. A statement owns its branches, so lexical
// scope, handler boundaries and success transfers survive parser disposal.
type event struct {
	at                                             Span
	op, name, expr, variant                        string
	args                                           []term
	names                                          []string
	expectedFailures                               []string
	settleKeys                                     []string
	body, other, cleanup                           []event
	declare, fatal, hasMsg, throws, settledUnknown bool
	msg                                            term
}
type term struct {
	iterSource                               string
	iterBound                                cardinality
	iterKind                                 IteratorKind
	iterArgIndices                           []int
	shape                                    ShapeKind
	stdKind                                  StdKind
	lookupKind                               LookupKind
	approxKind                               ApproxKind
	memberCall, awaited                      bool
	at                                       Span
	kind, raw, name, receiver, typ, ctorType string
	args                                     []term
}
type unitTestingHandle struct {
	testingParam      string
	testingParamIndex int
	variadic          bool
}

type unitFailureInfo struct {
	failureExits []Span
	failureTypes []string
	alwaysThrows bool
	cannotThrow  bool
	// generator marks a body that no plain call runs.
	generator bool
}

// enclosure tells same-named tests in one file apart.
type enclosure struct {
	container []string
	syntax    string // digest, set only when the container is shared too
}

type unit struct {
	fingerprint      [32]byte
	trailingMessages bool
	rebound          bool
	goResults        []string
	captured         map[string]term
	projection       *readProjection
	probe            *probe
	unitTestingHandle
	receiver     string
	transfer     func() *transfer
	helper       bool
	testOnly     bool
	returnsArray bool
	body         packed
	Span
	name, lang, scope, owner string
	enclosure
	params                                                               []string
	events                                                               []event
	test, skipped, unknown, dynamicRows, async, lenientMark, hasSubtests bool
	// loss locates parse loss that this declaration contains or reads.
	loss *Span
	// head starts the declaration with its decorators or attributes.
	head  int
	reads []string
	rows  [][]term
	unitFailureInfo
	paramUses []paramUse
}

func firstNode(nodes ...*node) *node {
	for _, n := range nodes {
		if n != nil {
			return n
		}
	}
	return nil
}

func isNonZeroNumber(raw string) bool {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "_", "")
	if s == "" {
		return false
	}
	f, err := strconv.ParseFloat(s, 64)
	return err == nil && f != 0
}

func exprOperatorText(s source, n *node) string {
	for _, key := range []string{"operator", "op", "operation"} {
		if text := s.text(field(n, key)); text != "" {
			return text
		}
	}
	return ""
}

// extractInterpolations returns parsed AST expressions embedded inside an
// interpolated string/template literal. Plain literals and escaped markers
// have no interpolation AST nodes and return nil.
func extractInterpolations(n *node) []*node {
	if n == nil || n.NamedChildCount() == 0 {
		return nil
	}
	var out []*node
	var walk func(cur *node, encapsed bool)
	walk = func(cur *node, encapsed bool) {
		for _, c := range children(cur) {
			switch k := kind(c); k {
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
				walk(c, encapsed || k == "encapsed_string" || k == "heredoc" || k == "heredoc_body")
			case "string_content", "string_start", "string_end", "string_fragment", "string_text", "escape_sequence", "line_str_text", "multi_line_str_text", "heredoc_start", "heredoc_end", "interpolated_string_text", "interpolation_start", "interpolation_end":
			default:
				if encapsed {
					out = append(out, c)
				}
			}
		}
	}
	walk(n, kind(n) == "encapsed_string" || kind(n) == "heredoc")
	return out
}
