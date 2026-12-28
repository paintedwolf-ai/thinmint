package graph

import (
	"errors"
	"fmt"

	"github.com/paintedwolf-ai/thinmint/internal/display"
)

// FileLimit bounds live graph and reporting storage for one file read.
const FileLimit = 128 << 20

var ErrFileLimit = errors.New("file allowance exceeded")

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

func (r *FileRefusal) Unwrap() error { return ErrFileLimit }
