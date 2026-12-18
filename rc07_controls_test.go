package main

import "testing"

func TestRC07ClearedControls(t *testing.T) {
	cases := []struct {
		name  string
		rule  string
		files map[string]string
		want  bool
	}{
		{
			name: "python short-circuit pytest.fail clears T702",
			rule: "T702",
			files: map[string]string{
				"calc.py":      "def total(x):\n    return x * 2\n",
				"test_calc.py": "import pytest\nfrom calc import total\n\ndef test_short():\n    total(60) == 120 or pytest.fail('wrong')\n",
			},
			want: false,
		},
		{
			name: "python short-circuit non-failure log reports T408",
			rule: "T408",
			files: map[string]string{
				"calc.py":      "def total(x):\n    return x * 2\n",
				"test_calc.py": "from calc import total\n\ndef test_inert():\n    total(60) == 120 or log('wrong')\n",
			},
			want: true,
		},
		{
			name: "rust expect and unwrap_or_else panic clear T702",
			rule: "T702",
			files: map[string]string{
				"lib.rs": "fn parse(x: i32) -> Option<i32> { Some(x) }\n#[test]\nfn with_expect() { parse(1).expect(\"ok\"); }\n#[test]\nfn with_panic() { parse(1).unwrap_or_else(|| panic!(\"bad\")); }\n",
			},
			want: false,
		},
		{
			name: "T682 set comparison followed by exact check on equivalent call clears",
			rule: "T682",
			files: map[string]string{
				"norm.py":      "def normalize(xs):\n    return list(xs)\n",
				"test_norm.py": "from norm import normalize\n\ndef test_both():\n    assert set(normalize(['a', 'b'])) == {'a', 'b'}\n    assert normalize(['a', 'b']) == ['a', 'b']\n",
			},
			want: false,
		},
		{
			name: "T682 set comparison alone still reports",
			rule: "T682",
			files: map[string]string{
				"norm.py":      "def normalize(xs):\n    return list(xs)\n",
				"test_norm.py": "from norm import normalize\n\ndef test_only_set():\n    assert set(normalize(['a', 'b'])) == {'a', 'b'}\n",
			},
			want: true,
		},
		{
			name: "T682 intervening write breaks equivalence so T682 still reports",
			rule: "T682",
			files: map[string]string{
				"norm.py":      "def normalize(xs):\n    return list(xs)\n",
				"test_norm.py": "from norm import normalize\n\ndef test_mutated():\n    xs = ['a', 'b']\n    assert set(normalize(xs)) == {'a', 'b'}\n    xs.append('c')\n    assert normalize(xs) == ['a', 'b', 'c']\n",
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
