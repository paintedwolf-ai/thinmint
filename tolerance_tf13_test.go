package main

import (
	"testing"
)

func TestTF13Tolerances(t *testing.T) {
	cases := []struct {
		name  string
		rule  string
		files map[string]string
		want  bool
	}{
		{
			name: "T635 pytest.approx admitting argument and zero reports",
			rule: "T635",
			files: map[string]string{
				"calc.py":      "def price(amount, rate):\n    return amount * (1.0 + rate)\n",
				"test_calc.py": "import pytest\nfrom calc import price\n\ndef test_wide():\n    assert price(100, 0.2) == pytest.approx(100, abs=1000)\n",
			},
			want: true,
		},
		{
			name: "T635 pytest.approx excluding every candidate clears",
			rule: "T635",
			files: map[string]string{
				"calc.py":      "def price(amount, rate):\n    return amount * (1.0 + rate)\n",
				"test_calc.py": "import pytest\nfrom calc import price\n\ndef test_tight():\n    assert price(100, 0.2) == pytest.approx(120, abs=5)\n",
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := lossScan(t, nil, tc.files)
			if got := hasRule(r, tc.rule); got != tc.want {
				t.Fatalf("hasRule(%s) = %v, want %v (groups=%d, warnings=%v)", tc.rule, got, tc.want, len(r.Groups), r.Run.Warnings)
			}
		})
	}
}
