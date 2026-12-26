package main

import "testing"

func TestChainedComparisonOperands(t *testing.T) {
	for _, tc := range []struct {
		condition           string
		reflexive, constant bool
	}{
		{"a == b == 'ok'", false, false},
		{"a == a == 'ok'", true, false},
		{"'ok' == a == b", false, false},
		{"'ok' == a == a", true, false},
		{"a == read() == b", false, false},
		// A constant comparison alongside a meaningful one can mark reach.
		{"'ok' == 'ok' == a", false, false},
		{"a == 'ok' == 'ok'", false, false},
		{"'ok' == 'ok' == 'ok'", false, true},
	} {
		t.Run(tc.condition, func(t *testing.T) {
			r := lossScan(t, nil, map[string]string{
				"result.py":      "def read():\n    return 'ok'\n",
				"test_result.py": "from result import read\n\ndef test_result():\n    a = read()\n    b = a\n    assert " + tc.condition + "\n",
			})
			if got := hasRule(r, "T404"); got != tc.reflexive {
				t.Errorf("reflexive = %v, want %v", got, tc.reflexive)
			}
			if got := hasRule(r, "T405"); got != tc.constant {
				t.Errorf("constant = %v, want %v", got, tc.constant)
			}
		})
	}
}
