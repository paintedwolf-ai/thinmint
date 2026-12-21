package graph

// Syntax is immutable after parsing. A statement owns its branches, so lexical
// scope, handler boundaries and success transfers survive parser disposal.
type event struct {
	at                                             Span
	op, name, expr, variant                        string
	args                                           []term
	names                                          []string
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
	name, lang, scope, owner                                             string
	params                                                               []string
	events                                                               []event
	test, skipped, unknown, dynamicRows, async, lenientMark, hasSubtests bool
	// loss locates parse loss that this declaration contains or reads.
	loss *Span
	// head starts the declaration with its decorators or attributes.
	head         int
	reads        []string
	rows         [][]term
	failureExits []Span
	paramUses    []paramUse
}
