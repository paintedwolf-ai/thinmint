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
	Path, Resource string
	Limit          uint64
}

func (r *FileRefusal) Error() string {
	return fmt.Sprintf("%s: file %s limit exceeded (limit %d)", display.Path(r.Path), r.Resource, r.Limit)
}

func (r *FileRefusal) Unwrap() error { return ErrFileLimit }
