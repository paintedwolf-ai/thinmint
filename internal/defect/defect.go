// Package defect describes a panic of thinmint to the one who recovers from it.
package defect

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

// Describe says what a panic gave and at which line. Only a deferred call that
// recovers may ask, since the line is gone after it.
func Describe(given any) string {
	at := make([]uintptr, 32)
	frames := runtime.CallersFrames(at[:runtime.Callers(2, at)])
	for failed := false; ; {
		f, more := frames.Next()
		inside := strings.HasPrefix(f.Function, "runtime.")
		if failed && !inside {
			return fmt.Sprintf("%v (%s:%d)", given, filepath.Base(f.File), f.Line)
		}
		if failed = failed || f.Function == "runtime.gopanic"; !more {
			return fmt.Sprint(given)
		}
	}
}
