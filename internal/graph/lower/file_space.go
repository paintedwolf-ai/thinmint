package lower

import (
	"unsafe"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// A file keeps earlier families while reading the next. Charge records
// before sharing, then the additional references and facts sharing creates.
// Except for iterator sources, this omits spare capacity, maps, string payloads and the active walk itself.
type fileSpace uint64

func (left *fileSpace) take(count int, size uintptr) bool {
	if uint64(count) > uint64(*left)/uint64(size) {
		return false
	}
	*left -= fileSpace(count) * fileSpace(size)
	return true
}

func (left *fileSpace) links(n int) bool {
	return left.take(n, unsafe.Sizeof((*graph.Value)(nil)))
}

func (left *fileSpace) newUnknown(reach int) bool {
	return left.take(1, unsafe.Sizeof(graph.Unknown{})+unsafe.Sizeof((*graph.Unknown)(nil))) && left.links(reach)
}

func chargeEntries[T any](left *fileSpace, list []*T) bool {
	var element T
	return left.take(len(list), unsafe.Sizeof(element)+unsafe.Sizeof(&element))
}

func (left *fileSpace) retain(t *graph.Test) bool {
	const ptr = unsafe.Sizeof(t)
	if !left.take(1, unsafe.Sizeof(*t)+ptr) || !chargeEntries(left, t.Values) ||
		!chargeEntries(left, t.Operations) || !chargeEntries(left, t.Checks) ||
		!chargeEntries(left, t.Paths) || !chargeEntries(left, t.Regions) || !chargeEntries(left, t.Unknowns) {
		return false
	}
	for _, v := range t.Values {
		if inputs := v.Cardinality; inputs != nil && (!left.take(1, unsafe.Sizeof(*inputs)) || !left.links(cap(inputs.Sources))) {
			return false
		}
		if !left.links(len(v.Args)) || !left.links(len(v.Deps)) {
			return false
		}
	}
	for _, p := range t.Paths {
		if !left.take(len(p.Steps), unsafe.Sizeof(graph.Span{})) ||
			!left.links(len(p.Assumptions)) || !left.links(len(p.Checks)) ||
			!left.links(len(p.Visits)) || !left.links(len(p.Operations)) ||
			!left.links(len(p.Regions)) || !left.links(len(p.Exits)) ||
			!left.links(len(p.Doubted)) {
			return false
		}
	}
	// Nested calls in one activation borrow the same invocation span.
	var last *graph.Span
	for _, u := range t.Unknowns {
		if u.Via != nil && u.Via != last {
			if !left.take(1, unsafe.Sizeof(*u.Via)) {
				return false
			}
			last = u.Via
		}
		if !left.links(len(u.Reach)) {
			return false
		}
	}
	return true
}
