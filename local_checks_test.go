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
		{"setup", "prepare()\nvalue=render('red')\nCHECK", true},
		{"after", "value=render('red')\nprepare(value)\nCHECK", false},
		{"alias", "value=render('red')\nother=value\nupdate(other)\nCHECK", false},
		// An opaque call cannot change a module value it was not given (D5).
		{"capture", "prepare()\nvalue=render('red', config)\nCHECK", true},
		{"exact", "prepare()\nvalue=render('red')\nCHECK\nassert value=='red!'", false},
		{"guard", "prepare()\nvalue=render('red')\nif ready():\n    CHECK", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.ReplaceAll(tc.body, "CHECK", "assert 'red' in value")
			files := map[string]string{"test_output.py": "def test_output():\n    " + strings.ReplaceAll(body, "\n", "\n    ") + "\n"}
			if tc.name == "capture" {
				staysOpen(t, scanRevisions(t, map[string]string{"README": "x\n"}, files, "T307"), "T307")
				files["test_output.py"] = "from away import config\nfrom shop import render\n" + files["test_output.py"]
				files["shop.py"] = "def render(s, c):\n    return s + '!'\n"
			}
			r := scanRevisions(t, map[string]string{"test_output.py": "def test_output():\n    pass\n"}, files, "T307")
			if (len(r.Groups) > 0) != tc.hit || r.Run.Unresolved == 0 {
				t.Fatalf("%+v %v", r.Run, r.Groups)
			}
			if tc.hit && (r.Groups[0].Findings[0].Witness == nil || len(r.Groups[0].Reasons) == 0) {
				t.Fatal("missing candidate or opaque context")
			}
		})
	}
}
