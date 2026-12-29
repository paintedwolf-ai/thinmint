package main

import (
	"strings"
	"testing"
)

func TestLocalObservationAfterSetup(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, body string
		hit        bool
	}{
		{"setup", "prepare()\nvalue=render('red')\nCHECK", true},
		{"after", "value=render('red')\nprepare(value)\nCHECK", false},
		{"alias", "value=render('red')\nother=value\nupdate(other)\nCHECK", false},
		// Only a shared input connects opaque setup to the later result.
		{"independent input", "prepare()\nvalue=render('red', config)\nCHECK", true},
		{"capture", "prepare(config)\nvalue=render('red', config)\nCHECK", false},
		{"exact", "prepare()\nvalue=render('red')\nCHECK\nassert value=='red!'", false},
		{"guard", "prepare()\nvalue=render('red')\nif ready():\n    CHECK", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			body := strings.ReplaceAll(tc.body, "CHECK", "assert 'red' in value")
			files := map[string]string{
				"shop.py":        "def render(text, suffix='!'):\n    return text + suffix\n",
				"test_output.py": "from shop import render\nfrom external import config, prepare, ready, update\n\ndef test_output():\n    " + strings.ReplaceAll(body, "\n", "\n    ") + "\n",
			}
			r := lossScan(t, map[string]string{
				"shop.py":        files["shop.py"],
				"test_output.py": "def test_output():\n    pass\n",
			}, files)
			d := requireSingleTest(t, tc.name, r, true)
			if r.Run.Base == "" || !d.Unresolved || hasRule(r, "T307") != tc.hit {
				t.Fatalf("%+v %v", d, r.Groups)
			}
			for _, g := range r.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == "T307" && (f.Witness == nil || f.Witness.Type != "text" || f.Witness.Value != "red" || len(g.Reasons) == 0) {
						t.Fatal("missing candidate or opaque context")
					}
				}
			}
		})
	}
}
