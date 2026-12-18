package main

import (
	"testing"
)

func TestTF14GuardsMarksTruncation(t *testing.T) {
	cases := []struct {
		name  string
		rule  string
		files map[string]string
		want  bool
	}{
		{
			name: "T636 ambient os.environ early return reports",
			rule: "T636",
			files: map[string]string{
				"test_g.py": "import os\n\ndef test_slow():\n    if not os.environ.get('RUN_SLOW'):\n        return\n    assert work(1) == 2\n",
			},
			want: true,
		},
		{
			name: "T636 ambient guard calling pytest.skip clears",
			rule: "T636",
			files: map[string]string{
				"test_g.py": "import os, pytest\n\ndef test_slow():\n    if not os.environ.get('RUN_SLOW'):\n        pytest.skip('slow')\n    assert work(1) == 2\n",
			},
			want: false,
		},
		{
			name: "T636 production guard is not ambient",
			rule: "T636",
			files: map[string]string{
				"app.py":    "def ready():\n    return True\n",
				"test_g.py": "from app import ready\n\ndef test_prod_guard():\n    if not ready():\n        return\n    assert work(1) == 2\n",
			},
			want: false,
		},
		{
			name: "T637 pytest.mark.xfail without strict reports",
			rule: "T637",
			files: map[string]string{
				"test_x.py": "import pytest\n\n@pytest.mark.xfail\ndef test_lenient():\n    assert work(1) == 2\n",
			},
			want: true,
		},
		{
			name: "T637 pytest.mark.xfail(strict=True) clears",
			rule: "T637",
			files: map[string]string{
				"test_x.py": "import pytest\n\n@pytest.mark.xfail(strict=True)\ndef test_strict():\n    assert work(1) == 2\n",
			},
			want: false,
		},
		{
			name: "T638 truncating zip without strict reports",
			rule: "T638",
			files: map[string]string{
				"test_z.py": "def test_zip():\n    for got, want in zip(normalize(['A']), ['a', 'b', 'c']):\n        assert got == want\n",
			},
			want: true,
		},
		{
			name: "T638 zip with strict=True clears",
			rule: "T638",
			files: map[string]string{
				"test_z.py": "def test_zip_strict():\n    for got, want in zip(normalize(['A']), ['a', 'b', 'c'], strict=True):\n        assert got == want\n",
			},
			want: false,
		},
		{
			name: "T638 zip with length check on dynamic side clears",
			rule: "T638",
			files: map[string]string{
				"test_z.py": "def test_zip_len():\n    got_list = normalize(['A'])\n    assert len(got_list) == 3\n    for got, want in zip(got_list, ['a', 'b', 'c']):\n        assert got == want\n",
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
