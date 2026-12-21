package graph

import (
	"strconv"
	"strings"
)

// Syntax is immutable after parsing. A statement owns its branches, so lexical
// scope, handler boundaries and success transfers survive parser disposal.
type event struct {
	at                                                                            Span
	op, name, expr, variant                                                       string
	args                                                                          []term
	names                                                                         []string
	body, other, cleanup                                                          []event
	bare, declare, fatal, hasMsg, idle, broadFailure, ambiguousFailure, unsettled bool
	msg                                                                           term
	competingFailure                                                              Span
	competingFailureLabel                                                         string
}
type term struct {
	iterSource                               string
	iterBound                                cardinality
	iterKind                                 IteratorKind
	iterArgIndices                           []int
	shape                                    ShapeKind
	approxKind                               ApproxKind
	stdKind                                  StdKind
	lookupKind                               LookupKind
	memberCall, awaited                      bool
	at                                       Span
	kind, raw, name, receiver, typ, ctorType string
	args                                     []term
}
type unit struct {
	fingerprint       [32]byte
	trailingMessages  bool
	rebound           bool
	goResults         []string
	captured          map[string]term
	projection        *readProjection
	probe             *probe
	testingParam      string
	testingParamIndex int
	variadic          bool
	receiver          string
	transfer          func() *transfer
	helper            bool
	testOnly          bool
	returnsArray      bool
	body              packed
	Span
	name, lang, scope, owner                                string
	params                                                  []string
	events                                                  []event
	test, skipped, unknown, async, lenientMark, hasSubtests bool
	// loss locates parse loss that this declaration contains or reads.
	loss *Span
	// head starts the declaration with its decorators or attributes.
	head         int
	reads        []string
	rows         [][]term
	failureExits []Span
	paramUses    []paramUse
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
