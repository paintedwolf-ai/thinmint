package lower

import (
	"unsafe"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// A file keeps earlier families while reading the next. Charge logical entries
// after sharing, including repeated references, without following pointer cycles.
// This omits spare capacity, maps, string payloads and the active walk itself.
type fileSpace uint64

func (left *fileSpace) take(count int, size uintptr) bool {
	if uint64(count) > uint64(*left)/uint64(size) {
		return false
	}
	*left -= fileSpace(count) * fileSpace(size)
	return true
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
		if !left.take(len(v.Args), ptr) || !left.take(len(v.Deps), ptr) {
			return false
		}
	}
	for _, p := range t.Paths {
		if !left.take(len(p.Steps), unsafe.Sizeof(graph.Span{})) ||
			!left.take(len(p.Assumptions), ptr) || !left.take(len(p.Checks), ptr) ||
			!left.take(len(p.Visits), ptr) || !left.take(len(p.Operations), ptr) ||
			!left.take(len(p.Regions), ptr) || !left.take(len(p.Exits), ptr) ||
			!left.take(len(p.Doubted), ptr) {
			return false
		}
	}
	for _, u := range t.Unknowns {
		if !left.take(len(u.Reach), ptr) {
			return false
		}
	}
	return true
}
