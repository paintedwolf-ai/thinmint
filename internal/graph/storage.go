package graph

import "errors"

// FileLimit bounds live graph and reporting storage for one file read.
const FileLimit = 128 << 20

var ErrFileLimit = errors.New("file allowance exceeded")
