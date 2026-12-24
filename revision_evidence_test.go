package main

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func TestRevisionProofSelection(t *testing.T) {
	files := func(checks ...string) map[string]string {
		goBody := "package p\nimport \"testing\"\nfunc TestAmount(t *testing.T){\nx := amount(3)\n"
		py := "from lib import amount\ndef test_amount():\n    x = amount(3)\n"
		for _, check := range checks {
			goBody += "if !(" + check + ") { t.Fatal() }\n"
			py += "    assert " + check + "\n"
		}
		return map[string]string{
			"lib.go":      "package p\nfunc amount(k int) int { return k+2 }\n",
			"lib_test.go": goBody + "}\n",
			"lib.py":      "def amount(k):\n    return k+2\n",
			"test_lib.py": py,
		}
	}
	for _, tc := range []struct {
		rule, other string
		now         []string
	}{
		{"T501", "x != 7", []string{"x > 0"}},
		{"T651", "x > 0", []string{"x >= 1", "x == x"}},
	} {
		ids := map[string]string{}
		for i, old := range [][]string{{tc.other, "x == 5"}, {"x == 5", tc.other}} {
			t.Run(fmt.Sprintf("%s/%d", tc.rule, i), func(t *testing.T) {
				r := scanRevisions(t, files(old...), files(tc.now...), tc.rule)
				want := map[string]bool{"TestAmount": true, "test_amount": true}
				for _, g := range r.Groups {
					for _, f := range g.Findings {
						if !want[g.Test] || f.Rule.ID != tc.rule || f.ID == "" || f.Witness == nil {
							t.Fatalf("%s unexpected finding %+v", g.Test, f)
						}
						delete(want, g.Test)
						if i > 0 && f.ID != ids[g.Test] {
							t.Errorf("%s changed ID after reorder: %s vs %s", g.Test, f.ID, ids[g.Test])
						}
						ids[g.Test] = f.ID
						if !strings.Contains(f.Evidence, "x == 5") || strings.Contains(f.Evidence, tc.other) {
							t.Errorf("%s wrong prior check in %q", g.Test, f.Evidence)
						}
						if tc.rule == "T651" {
							if !strings.Contains(f.Evidence, "x == x") || strings.Contains(f.Evidence, "x >= 1") {
								t.Errorf("wrong replacement in %q", f.Evidence)
							}
						} else if n, err := strconv.Atoi(f.Witness.Value); !f.Witness.Validated || err != nil || n <= 0 || n == 5 || n == 7 {
							t.Errorf("expected a result rejected only by equality, got %+v", f.Witness)
						}
					}
				}
				if len(want) > 0 {
					t.Errorf("missing %v", want)
				}
			})
		}
	}
}
