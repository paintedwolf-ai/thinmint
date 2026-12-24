package main

import (
	"testing"
)

func TestTF14GuardsAndTruncation(t *testing.T) {
	cases := []struct {
		name  string
		rule  string
		files map[string]string
		want  bool
	}{
		{
			name: "T622 unverified environment guard withholds",
			rule: "T622",
			files: map[string]string{
				"app.py":    "def work(n):\n    return n + 1\n",
				"test_g.py": "from app import work\nimport os\n\ndef test_slow():\n    if not os.environ.get('RUN_SLOW'):\n        return\n    assert work(1) == 2\n",
			},
			want: false,
		},
		{
			name: "T622 ambient guard calling pytest.skip clears",
			rule: "T622",
			files: map[string]string{
				"app.py":    "def work(n):\n    return n + 1\n",
				"test_g.py": "from app import work\nimport os, pytest\n\ndef test_slow():\n    if not os.environ.get('RUN_SLOW'):\n        pytest.skip('slow')\n    assert work(1) == 2\n",
			},
			want: false,
		},
		{
			name: "T622 early return on a result is left to T623",
			rule: "T622",
			files: map[string]string{
				"app.py":    "def ready():\n    return True\n\ndef work(n):\n    return n + 1\n",
				"test_g.py": "from app import ready, work\n\ndef test_prod_guard():\n    if not ready():\n        return\n    assert work(1) == 2\n",
			},
			want: false,
		},
		{
			name: "T638 truncating zip without strict reports",
			rule: "T638",
			files: map[string]string{
				"norm.py":   "def normalize(xs):\n    return [x for x in xs]\n",
				"test_z.py": "from norm import normalize\n\ndef test_zip():\n    for got, want in zip(normalize(['A']), ['a', 'b', 'c']):\n        assert got == want\n",
			},
			want: true,
		},
		{
			name: "T638 zip with strict=True clears",
			rule: "T638",
			files: map[string]string{
				"norm.py":   "def normalize(xs):\n    return [x for x in xs]\n",
				"test_z.py": "from norm import normalize\n\ndef test_zip_strict():\n    for got, want in zip(normalize(['A']), ['a', 'b', 'c'], strict=True):\n        assert got == want\n",
			},
			want: false,
		},
		{
			name: "T638 zip with length check on dynamic side clears",
			rule: "T638",
			files: map[string]string{
				"norm.py":   "def normalize(xs):\n    return [x for x in xs]\n",
				"test_z.py": "from norm import normalize\n\ndef test_zip_len():\n    got_list = normalize(['A'])\n    assert len(got_list) == 3\n    for got, want in zip(got_list, ['a', 'b', 'c']):\n        assert got == want\n",
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := lossScan(t, nil, tc.files)
			if len(r.Diagnostics) != 1 || r.Diagnostics[0].Skipped || r.Diagnostics[0].Checks == 0 {
				t.Fatalf("expected an active assertion in %s: %+v", tc.name, r.Diagnostics)
			}
			if got := hasRule(r, tc.rule); got != tc.want {
				t.Fatalf("hasRule(%s) = %v, want %v (groups=%d, warnings=%v)", tc.rule, got, tc.want, len(r.Groups), r.Run.Warnings)
			}
		})
	}
}
