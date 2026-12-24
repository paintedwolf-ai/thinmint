package main

import (
	"path"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestTF10ExpectedFailure(t *testing.T) {
	cases := []struct {
		name  string
		rule  string
		files map[string]string
		want  bool
	}{
		{
			name: "T626 pytest.raises(Exception) with competing argument call reports",
			rule: "T626",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_broad():\n    with pytest.raises(Exception):\n        work(make_item())\n",
			},
			want: true,
		},
		{
			name: "T626 pytest.raises(Exception) with resolved callee having two failure exits reports",
			rule: "T626",
			files: map[string]string{
				"app.py":     "def work(x):\n    if x < 0:\n        raise ValueError('neg')\n    if x == 0:\n        raise KeyError('zero')\n    return x\n",
				"test_ef.py": "import pytest\nfrom app import work\n\ndef test_broad():\n    with pytest.raises(Exception):\n        work(-1)\n",
			},
			want: true,
		},
		{
			name: "T626 pytest.raises(Exception) single call clears",
			rule: "T626",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_single_opaque():\n    with pytest.raises(Exception):\n        work(-1)\n",
			},
			want: false,
		},
		{
			name: "T626 pytest.raises(ValueError) clears",
			rule: "T626",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_narrow():\n    with pytest.raises(ValueError):\n        work(-1)\n",
			},
			want: false,
		},
		{
			name: "T626 pytest.raises(Exception, match=...) clears",
			rule: "T626",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_match():\n    with pytest.raises(Exception, match='bad'):\n        work(-1)\n",
			},
			want: false,
		},
		{
			name: "T626 pytest.raises(Exception) as exc with later check clears",
			rule: "T626",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_checked_exc():\n    with pytest.raises(Exception) as exc:\n        work(-1)\n    assert 'bad' in str(exc.value)\n",
			},
			want: false,
		},
		{
			name: "T627 raises block with two unconditional branch calls reports",
			rule: "T627",
			files: map[string]string{
				"helpers.py": "def fail_a():\n    raise ValueError('a')\ndef fail_b():\n    raise ValueError('b')\n",
				"test_ef.py": "import os\nimport pytest\nfrom helpers import fail_a, fail_b\n\ndef test_multi():\n    with pytest.raises(ValueError):\n        if os.environ.get('MODE'):\n            fail_a()\n        else:\n            fail_b()\n",
			},
			want: true,
		},
		{
			name: "T627 raises block with conditional calls withholds",
			rule: "T627",
			files: map[string]string{
				"helpers.py": "def parse_cfg(x):\n    if not x:\n        raise ValueError('bad')\n    return x\ndef work(cfg):\n    if cfg == 'x':\n        raise ValueError('bad')\n",
				"test_ef.py": "import pytest\nfrom helpers import parse_cfg, work\n\ndef test_cond():\n    with pytest.raises(ValueError):\n        cfg = parse_cfg('x')\n        work(cfg)\n",
			},
			want: false,
		},
		{
			name: "T627 raises block with single call clears",
			rule: "T627",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_single():\n    cfg = parse_cfg('x')\n    with pytest.raises(ValueError):\n        work(cfg)\n",
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for name, body := range tc.files {
				if tc.rule != "T628" && len(tc.files) == 1 {
					tc.files[name] = body + map[string]string{".py": failingPy}[path.Ext(name)]
				}
			}
			r := lossScan(t, nil, tc.files)
			if got := hasRule(r, tc.rule); got != tc.want {
				t.Fatalf("hasRule(%s) = %v, want %v (groups=%d, warnings=%v)", tc.rule, got, tc.want, len(r.Groups), r.Run.Warnings)
			}
		})
	}
}

// A broad expectation proves nothing about a call thinmint cannot follow, so
// the answer is unknown and is counted. It is clear only when the competing
// call cannot fail.
func TestCompetingFailureNeedsAKnownFailure(t *testing.T) {
	only := *bundledPlanForTests(t)
	only.Rules = slices.DeleteFunc(slices.Clone(only.Rules), func(r query.Rule) bool { return r.ID != "T626" })
	f := struct{ test, failing, total string }{
		test:    "import pytest\n\ndef test_broad():\n    with pytest.raises(Exception):\n        work(prep())\n",
		failing: failingPy,
		total:   "\ndef prep():\n    return 1\n\ndef work(x):\n    if x < 0:\n        raise ValueError('work')\n    return x\n",
	}
	for _, tc := range []struct {
		name, definitions string
		findings          int
		unknown           bool
	}{
		{"known failure", f.failing, 1, false},
		{"cannot fail", f.total, 0, false},
		{"unresolved", "", 0, true},
	} {
		t.Run("py "+tc.name, func(t *testing.T) {
			initFactTestRepo(t, map[string]string{"test_ef.py": f.test + tc.definitions})
			r, err := engine.Scan(&only, engine.Options{Severity: "low"})
			if err != nil {
				t.Fatal(err)
			}
			found := 0
			for _, g := range r.Groups {
				found += len(g.Findings)
			}
			if found != tc.findings || (r.Run.Unknown > 0) != tc.unknown {
				t.Errorf("%d findings and %d unknown, want %d and unknown %t", found, r.Run.Unknown, tc.findings, tc.unknown)
			}
		})
	}
}
