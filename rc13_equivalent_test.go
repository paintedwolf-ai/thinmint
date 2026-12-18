package main

import "testing"

func TestRC13EquivalentCallComparison(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{
			name: "two equivalent production calls report T601",
			files: map[string]string{
				"pricing.py":      "def price(amount, rate):\n    return amount * (1 + rate)\n",
				"test_pricing.py": "from pricing import price\n\ndef test_same():\n    assert price(100, 0.2) == price(100, 0.2)\n",
			},
			want: true,
		},
		{
			name: "different target reference implementation clears T601",
			files: map[string]string{
				"pricing.py":      "def price(amount, rate):\n    return amount * (1 + rate)\ndef ref_price(amount, rate):\n    return amount + amount * rate\n",
				"test_pricing.py": "from pricing import price, ref_price\n\ndef test_ref():\n    assert price(100, 0.2) == ref_price(100, 0.2)\n",
			},
			want: false,
		},
		{
			name: "idempotence f(f(x)) == f(x) clears T601",
			files: map[string]string{
				"norm.py":      "def norm(x):\n    return x.strip()\n",
				"test_norm.py": "from norm import norm\n\ndef test_idem():\n    assert norm(norm(' hi ')) == norm(' hi ')\n",
			},
			want: false,
		},
		{
			name: "intervening write between calls clears T601",
			files: map[string]string{
				"norm.py":      "def count(xs):\n    return len(xs)\n",
				"test_norm.py": "from norm import count\n\ndef test_write():\n    xs = [1]\n    a = count(xs)\n    xs.append(2)\n    b = count(xs)\n    assert a == b\n",
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := lossScan(t, nil, tc.files)
			if got := hasRule(r, "T601"); got != tc.want {
				t.Fatalf("hasRule(T601) = %v, want %v (groups=%d, warnings=%v)", got, tc.want, len(r.Groups), r.Run.Warnings)
			}
		})
	}
}
