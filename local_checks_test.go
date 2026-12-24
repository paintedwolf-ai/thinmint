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
		// An opaque call may mutate module state read by a later call.
		{"capture", "prepare()\nvalue=render('red', config)\nCHECK", false},
		{"exact", "prepare()\nvalue=render('red')\nCHECK\nassert value=='red!'", false},
		{"guard", "prepare()\nvalue=render('red')\nif ready():\n    CHECK", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.ReplaceAll(tc.body, "CHECK", "assert 'red' in value")
			files := map[string]string{
				"shop.py":        "def render(text, suffix='!'):\n    return text + suffix\n",
				"test_output.py": "from shop import render\nfrom external import config, prepare, ready, update\n\ndef test_output():\n    " + strings.ReplaceAll(body, "\n", "\n    ") + "\n",
			}
			r := lossScan(t, nil, files)
			d := requireSingleTest(t, tc.name, r, true)
			if !d.Unresolved || hasRule(r, "T307") != tc.hit {
				t.Fatalf("%+v %v", d, r.Groups)
			}
			for _, g := range r.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == "T307" && (f.Witness == nil || len(g.Reasons) == 0) {
						t.Fatal("missing candidate or opaque context")
					}
				}
			}
		})
	}
}
