package main

import "testing"

func TestShortCircuitComparison(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, tail string
		match      bool
		unresolved int
	}{
		{"discarded", "", true, 0},
		{"controls failure", " or pytest.fail('wrong')", false, 0},
		{"controls logging", " or log('wrong')", false, 0},
		{"controls unresolved call", " or other('wrong')", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := lossScan(t, nil, map[string]string{
				"calc.py":      "def total(x):\n    return x * 2\n\ndef log(text):\n    print(text)\n",
				"test_calc.py": "import pytest\nfrom calc import log, total\n\ndef test_total():\n    total(60) == 120" + tc.tail + "\n",
			})
			if r.Run.Tests != 1 || r.Run.Unresolved != tc.unresolved || hasRule(r, "T408") != tc.match {
				t.Fatalf("tests=%d, unresolved=%d, T408=%v", r.Run.Tests, r.Run.Unresolved, hasRule(r, "T408"))
			}
		})
	}
}
