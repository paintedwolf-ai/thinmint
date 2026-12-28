package graph

import "strings"

// SequenceType records the declared shape independently of the written items.
// A negative fixed length is unresolved. Element is empty without type identity.
type SequenceType struct {
	Element string
	Length  int
	Fixed   bool
}

// CardinalityInputs holds the inputs of a size projection, sequence or iterator.
// The record and its sources are immutable once attached to a value.
type CardinalityInputs struct {
	Size     *Value
	Sources  []*Value
	Sequence SequenceType
}

// SizeInput preserves the receiver even when resolution is incomplete.
func (v *Value) SizeInput() *Value {
	if v == nil || v.Cardinality == nil {
		return nil
	}
	return v.Cardinality.Size
}

// IterSources includes lazy inputs even without a known iterator kind.
func (v *Value) IterSources() []*Value {
	if v == nil || v.Cardinality == nil {
		return nil
	}
	return v.Cardinality.Sources
}

// Dynamic inputs have both symbolic successors. Opaque inputs have lost
// information during lowering, so neither successor proves a bypass.
type cardinality uint8

const (
	dynamic cardinality = iota
	opaque
	empty
	once
	multiple
	mayBeEmpty
)

// MayBeEmpty notes that the source shows a value can have zero or more elements.
func (v *Value) MayBeEmpty() { v.iterationBound = mayBeEmpty }

// Iterates states how many elements a value has. most is negative if there is no
// known limit.
func (v *Value) Iterates(least, most int) {
	switch {
	case most == 0:
		v.iterationBound = empty
	case most == 1 && least == 1:
		v.iterationBound = once
	case least > 0:
		v.iterationBound = multiple
	default:
		v.iterationBound = opaque
	}
}

func sizeClass(n int64) cardinality {
	if n <= 0 {
		return empty
	}
	if n == 1 {
		return once
	}
	return multiple
}

func iterations(v *Value) cardinality {
	if v != nil && v.iterationBound == mayBeEmpty {
		return dynamic
	}
	if v == nil || v.Unknown {
		return opaque
	}
	if v.iterationBound != dynamic {
		return v.iterationBound
	}
	if v.Kind == "collection" {
		var known int64
		spread := false
		for _, arg := range v.Args {
			if arg.Unknown && (strings.HasPrefix(arg.Raw, "...") || strings.HasPrefix(arg.Raw, "*")) {
				spread = true
			} else {
				known++
			}
		}
		if spread && known == 0 {
			return opaque
		}
		return sizeClass(known)
	}
	return dynamic
}

// ElementSource returns the single source of the loop element and whether
// it is not bounded to zero or one item. A condition need not bind an element.
func (l *Loop) ElementSource() (source *Value, mayRepeat bool) {
	if l.Element == nil || len(l.Element.Deps) != 1 || l.Element.Deps[0] == nil {
		return nil, false
	}
	source = l.Element.Deps[0]
	n := iterations(source)
	return source, n != once && n != empty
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
