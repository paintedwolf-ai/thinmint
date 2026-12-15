package graph

// Syntax is immutable after parsing. A statement owns its branches, so lexical
// scope, handler boundaries and success transfers survive parser disposal.
type event struct {
	at                      Span
	op, name, expr, variant string
	args                    []term
	names                   []string
	body, other, cleanup    []event
	bare, declare           bool
}
type term struct {
	at                             Span
	kind, raw, name, receiver, typ string
	args                           []term
}
type unit struct {
	testingParam string
	transfer     func() *transfer
	helper       bool
	body         packed
	Span
	name, lang, scope              string
	params                         []string
	events                         []event
	test, skipped, broken, unknown bool
	rows                           [][]term
	paramUses                      []paramUse
}
