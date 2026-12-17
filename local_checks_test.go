package main

import (
	"strings"
	"testing"
)

func TestLocalObservationAfterSetup(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		hit        bool
	}{
		{"setup", "prepare()\nvalue=render(4)\nCHECK", true},
		{"after", "value=render(4)\nprepare(value)\nCHECK", false},
		{"alias", "value=render(4)\nother=value\nupdate(other)\nCHECK", false},
		// An opaque call cannot change a module value it was not given (D5).
		{"capture", "prepare()\nvalue=render(config)\nCHECK", true},
		{"exact", "prepare()\nvalue=render(4)\nCHECK\nassert value=='red blue'", false},
		{"guard", "prepare()\nvalue=render(4)\nif ready():\n    CHECK", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.ReplaceAll(tc.body, "CHECK", "assert 'red' in value and 'blue' in value")
			files := map[string]string{"test_output.py": "def test_output():\n    " + strings.ReplaceAll(body, "\n", "\n    ") + "\n"}
			r := scanRevisions(t, map[string]string{"test_output.py": "def test_output():\n    pass\n"}, files, "T690")
			if (len(r.Groups) > 0) != tc.hit || r.Run.Unresolved == 0 {
				t.Fatalf("%+v %v", r.Run, r.Groups)
			}
			if tc.hit && (r.Groups[0].Findings[0].Witness == nil || len(r.Groups[0].Reasons) == 0) {
				t.Fatal("missing candidate or opaque context")
			}
		})
	}
}
