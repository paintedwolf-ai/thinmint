package frameworks

import (
	"strings"
	"testing"
)

// TestResultType reads the type that a call gives. A table has to describe it.
func TestResultType(t *testing.T) {
	t.Parallel()
	const (
		suite  = "framework: suite\nsurfaces: [go]\nbind: [{import: m}]\nnames:\n"
		handle = "framework: handle\nsurfaces: [go]\nbind: [{provided: testing.T}]\nnames:\n  Fatal: {effect: failure, failure: end_test}\n"
	)
	for name, c := range map[string]struct{ rows, handle, want, err string }{
		"type":                     {"  T: {effect: none, result_type: testing.T}\n", handle, "testing.T", ""},
		"no type":                  {"  T: {effect: none}\n", handle, "", ""},
		"alternatives that differ": {"  T: [{effect: none, takes: {count: [0]}, result_type: testing.T}, {effect: none, takes: {count: [1]}}]\n", handle, "", ""},
		"type of no table":         {"  T: {effect: none, result_type: testing.B}\n", handle, "", "is about a provided testing.B"},
		"table of another surface": {"  T: {effect: none, result_type: testing.T}\n", strings.Replace(handle, "[go]", "[py]", 1), "", "no table on go is about a provided testing.T"},
		"type by an option":        {"  T: {effect: none, options: [{at: {argument: 0}, is: [1], then: {result_type: testing.T}}]}\n", handle, "", "an option cannot change result_type"},
	} {
		s, err := load(tables(map[string]string{"checks/a.yaml": suite + c.rows, "checks/b.yaml": c.handle}), ".")
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: got %v, want %q", name, err, c.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got, ok := s.Result("go", external("m", "T")); got != c.want || ok != (c.want != "") {
			t.Errorf("%s: got %q, %v", name, got, ok)
		}
	}
}
