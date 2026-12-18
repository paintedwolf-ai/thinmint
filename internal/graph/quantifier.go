package graph

// Quantifiers retain the collection and an opaque predicate. Captures and
// effects inside the predicate are not executed or assumed to be pure.
func (s source) quantifier(n, fn *node, depth int) (term, bool) {
	if s.adapter.quantifier == nil {
		return term{}, false
	}
	mode, input, predicate := s.adapter.quantifier(s, n, fn)
	if input == nil || predicate == nil {
		return term{}, false
	}
	collection := s.term(input, depth+1)
	if s.adapter.enrichQuantifierCollection != nil {
		s.adapter.enrichQuantifierCollection(s, n, &collection)
	}
	return term{at: s.span(n), kind: "quantifier", typ: "bool", name: mode, raw: s.text(n),
		args: []term{collection, {at: s.span(predicate), raw: s.text(predicate)}}}, true
}

// EmptyIteration exposes the same cardinality abstraction as loop paths.
// A symbolic input admits the empty case conditionally.
func EmptyIteration(v *Value) (possible, known bool) {
	switch iterations(v) {
	case dynamic, empty:
		return true, true
	case once, multiple:
		return false, true
	}
	return false, false
}

func (f *frame) shadowedQuantifier(name string) bool {
	if ad := adapterFor(f.u.lang); ad.shadowedQuantifier != nil {
		return ad.shadowedQuantifier(f, name)
	}
	return false
}
