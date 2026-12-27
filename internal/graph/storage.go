package graph

import "errors"

// FileLimit bounds the logical size of accumulated test graphs per file.
const FileLimit = 128 << 20

var ErrFileLimit = errors.New("file graph storage limit exceeded")
