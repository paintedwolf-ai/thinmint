// Package display formats source locations for human-readable diagnostics.
package display

import "strconv"

// Path keeps ordinary paths readable. If Go must escape any byte, retain the
// quotes too, so a literal escape sequence cannot resemble a control.
func Path(path string) string {
	quoted := strconv.Quote(path)
	if quoted[1:len(quoted)-1] == path {
		return path
	}
	return quoted
}
