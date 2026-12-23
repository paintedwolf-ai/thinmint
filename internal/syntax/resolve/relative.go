package resolve

import "github.com/paintedwolf-ai/thinmint/internal/syntax"

// provides is what a file gives to those that import it by its path. Until the
// exports of such a file are read, that is every name at its top.
func (q *query) provides(f *file, name string, r role, at syntax.Node) Identity {
	return q.exported(f, name, r, at)
}
