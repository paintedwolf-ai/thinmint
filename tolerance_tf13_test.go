package main

import (
	"testing"
)

func TestTF13TolerancesAndNormalizations(t *testing.T) {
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
		{
			name: "T682 set(normalize(xs)) reports",
			rule: "T682",
			files: map[string]string{
				"norm.py":      "def normalize(xs):\n    return [x.lower() for x in xs]\n",
				"test_norm.py": "from norm import normalize\n\ndef test_set():\n    assert set(normalize(['A', 'B'])) == {'a', 'b'}\n",
			},
			want: true,
		},
		{
			name: "T682 set(normalize(xs)) with length check clears",
			rule: "T682",
			files: map[string]string{
				"norm.py":      "def normalize(xs):\n    return [x.lower() for x in xs]\n",
				"test_norm.py": "from norm import normalize\n\ndef test_set_len():\n    got = normalize(['A', 'B'])\n    assert len(got) == 2\n    assert set(got) == {'a', 'b'}\n",
			},
			want: false,
		},
		{
			name: "T682 production function returning set clears",
			rule: "T682",
			files: map[string]string{
				"norm.py":      "def unique(xs):\n    return {x.lower() for x in xs}\n",
				"test_norm.py": "from norm import unique\n\ndef test_unique():\n    assert set(unique(['A', 'B'])) == {'a', 'b'}\n",
			},
			want: false,
		},
		{
			name: "T682 sorted(normalize(xs)) reports",
			rule: "T682",
			files: map[string]string{
				"norm.py":      "def normalize(xs):\n    return [x.lower() for x in xs]\n",
				"test_norm.py": "from norm import normalize\n\ndef test_sorted():\n    assert sorted(normalize(['B', 'A'])) == ['a', 'b']\n",
			},
			want: true,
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
