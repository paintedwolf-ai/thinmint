package syntax

import (
	"errors"
	"math"
)

// ErrArrayLimit leaves the file unanalyzed when its syntax arrays exceed the per-file limit.
var ErrArrayLimit = errors.New("per-file syntax array limit exceeded")

const ArrayLimit = 128 << 20

// All attempts at reading one file share a budget. Escapes can discard a
// failed interpretation, but cannot discard a refusal or refund a copy.
type parseBudget struct {
	storage *Storage
	work    int
	bytes   uintptr
	stopped error
}

func (b *parseBudget) reserve(count uint, width uintptr) bool {
	if b.stopped != nil {
		return false
	}
	if count > math.MaxInt32 || uintptr(count) > b.bytes/width {
		b.stopped = ErrArrayLimit
		return false
	}
	b.bytes -= uintptr(count) * width
	return true
}
