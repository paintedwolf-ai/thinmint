package main

import "testing"

func TestChainedComparisonAliases(t *testing.T) {
	for _, tc := range []struct {
		condition string
		alias     bool
	}{
		{"a == b == 'ok'", true},
		{"a == a == 'ok'", false},
		{"'ok' == a == b", true},
		{"'ok' == a == a", false},
		{"a == read() == b", false},
	} {
		t.Run(tc.condition, func(t *testing.T) {
			r := lossScan(t, nil, map[string]string{
				"result.py":      "def read():\n    return 'ok'\n",
				"test_result.py": "from result import read\n\ndef test_result():\n    a = read()\n    b = a\n    assert " + tc.condition + "\n",
			})
			if got := hasRule(r, "T406"); got != tc.alias {
				t.Fatalf("T406 = %v, want %v", got, tc.alias)
			}
		})
	}
}
