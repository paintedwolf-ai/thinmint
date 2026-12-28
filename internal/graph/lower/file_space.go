package lower

import (
	"fmt"
	"unsafe"

	"github.com/paintedwolf-ai/thinmint/internal/display"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// Charge the graphs held together by one file read. Count records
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
	for _, u := range t.Unknowns {
		if !left.links(len(u.Reach)) {
			return false
		}
	}
	return true
}

// Consumer borrows one block and charges the evidence it keeps to the file.
// A nil consumer keeps all graphs for comparison instead.
type Consumer func([]DeclarationRows, *Retention) error

// Retention lasts through final numbering, after the last block is released.
type Retention struct {
	Path  string
	Limit uint64
	used  uint64
}

func (r *Retention) Keep(n uint64) error {
	if n > r.Limit-r.used {
		return &FileRefusal{Path: r.Path, Resource: "graph and evidence storage", Unit: "bytes", Limit: r.Limit}
	}
	r.used += n
	return nil
}

// Full scans may turn over up to eight live allowances and spend eight
// declaration allowances. Neither is replenished when a block is released.
const (
	maxTurnover = 8 * graph.FileLimit
	maxFileWork = 8 * maxDeclWork
)

type effort struct {
	path      string
	remaining fileSpace
	work      int
}

func (e *effort) require(n int) error {
	if e == nil || e.work >= n {
		return nil
	}
	return &FileRefusal{Path: e.path, Resource: "lowering", Unit: "work units", Limit: maxFileWork, Reservation: uint64(n)}
}

// FileRefusal invalidates the entire scan, including previously read blocks.
type FileRefusal struct {
	Path, Resource, Unit string
	Limit                uint64
	Reservation          uint64 // nonzero if the next row could not start
}

func (r *FileRefusal) Error() string {
	reason := "limit exceeded"
	if r.Reservation > 0 {
		reason = fmt.Sprintf("cannot reserve %d %s for the next row", r.Reservation, r.Unit)
	}
	return fmt.Sprintf("%s: file %s %s (limit %d %s)", display.Path(r.Path), r.Resource, reason, r.Limit, r.Unit)
}

func (r *FileRefusal) Unwrap() error { return graph.ErrFileLimit }
