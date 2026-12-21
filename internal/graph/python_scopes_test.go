package graph

import (
	"slices"
	"testing"
)

func hasConstructUnknown(t *Test) bool {
	return slices.ContainsFunc(t.Unknowns, func(u *Unknown) bool { return u.Extent == ConstructExtent })
}

func TestPythonScopedStateManagers(t *testing.T) {
	positives := []struct {
		name, src string
		asTarget  string
	}{
		{
			"np.errstate",
			"import numpy as np\ndef test_err():\n    with np.errstate(all='ignore'):\n        assert compute(1) == 2\n",
			"",
		},
		{
			"np.printoptions",
			"import numpy as np\ndef test_opt():\n    with np.printoptions(precision=3):\n        assert compute(1) == 2\n",
			"",
		},
		{
			"numpy.testing.suppress_warnings",
			"from numpy.testing import suppress_warnings\ndef test_warn():\n    with suppress_warnings() as sup:\n        assert compute(1) == 2\n",
			"sup",
		},
		{
			"builtin open",
			"def test_open():\n    with open('data.txt') as fh:\n        assert fh.read() == 'ok'\n",
			"fh",
		},
		{
			"tempfile.TemporaryDirectory",
			"import tempfile\ndef test_tmp():\n    with tempfile.TemporaryDirectory() as d:\n        assert compute(d) == 1\n",
			"d",
		},
		{
			"tempfile.NamedTemporaryFile",
			"from tempfile import NamedTemporaryFile\ndef test_tmp():\n    with NamedTemporaryFile() as f:\n        assert compute(f) == 1\n",
			"f",
		},
		{
			"tempfile.TemporaryFile",
			"from tempfile import TemporaryFile\ndef test_tmp():\n    with TemporaryFile() as f:\n        assert compute(f) == 1\n",
			"f",
		},
		{
			"tempfile.SpooledTemporaryFile",
			"from tempfile import SpooledTemporaryFile\ndef test_tmp():\n    with SpooledTemporaryFile() as f:\n        assert compute(f) == 1\n",
			"f",
		},
		{
			"warnings.catch_warnings",
			"import warnings\ndef test_warn():\n    with warnings.catch_warnings(record=True) as w:\n        assert compute(1) == 2\n",
			"w",
		},
		{
			"unittest.mock.patch",
			"import unittest\nimport unittest.mock\ndef test_patch():\n    with unittest.mock.patch('mod.fn') as m:\n        assert compute(1) == 2\n",
			"m",
		},
		{
			"patch.object",
			"from unittest.mock import patch\ndef test_patch():\n    with patch.object(obj, 'fn'):\n        assert compute(1) == 2\n",
			"",
		},
		{
			"patch.dict",
			"from unittest.mock import patch\ndef test_patch():\n    with patch.dict(cfg, {'k': 1}):\n        assert compute(1) == 2\n",
			"",
		},
		{
			"patch.multiple",
			"from unittest.mock import patch\ndef test_patch():\n    with patch.multiple(obj, a=1):\n        assert compute(1) == 2\n",
			"",
		},
		{
			"monkeypatch.context fixture",
			"def test_mp(monkeypatch):\n    with monkeypatch.context() as m:\n        assert compute(1) == 2\n",
			"m",
		},
	}
	for _, c := range positives {
		x := one(t, "test_scopes.py", c.src)
		if hasConstructUnknown(x) {
			t.Errorf("%s: unexpected construct unknown: %v", c.name, x.Reasons)
		}
		if len(x.Paths) == 0 || !slices.ContainsFunc(x.Paths, func(p *Path) bool { return x.IsPathSuccessful(p) && !p.Construct }) {
			t.Errorf("%s: expected construct-free successful path, got %+v", c.name, x.Paths)
		}
		if len(x.Checks) != 1 {
			t.Errorf("%s: expected 1 check, got %+v", c.name, x.Checks)
		}
		if c.asTarget == "fh" {
			if len(x.Checks[0].Operands) < 1 || len(x.Checks[0].Operands[0].Deps) == 0 {
				t.Errorf("%s: expected as-target binding to flow into check operand, got %+v", c.name, x.Checks[0].Operands)
			}
		}
	}

	countercases := []struct {
		name, src string
	}{
		{
			"contextlib.suppress",
			"import contextlib\ndef test_sup():\n    with contextlib.suppress(AssertionError):\n        assert compute(1) == 2\n",
		},
		{
			"from contextlib import suppress",
			"from contextlib import suppress\ndef test_sup():\n    with suppress(AssertionError):\n        assert compute(1) == 2\n",
		},
		{
			"untracked module errstate",
			"import custom as np\ndef test_err():\n    with np.errstate(all='ignore'):\n        assert compute(1) == 2\n",
		},
		{
			"shadowed open via param",
			"def test_open(open):\n    with open('data.txt') as fh:\n        assert fh.read() == 'ok'\n",
		},
		{
			"shadowed open via import",
			"from custom import open\ndef test_open():\n    with open('data.txt') as fh:\n        assert fh.read() == 'ok'\n",
		},
		{
			"shadowed open via local assignment",
			"def test_open():\n    open = custom_open\n    with open('data.txt') as fh:\n        assert fh.read() == 'ok'\n",
		},
		{
			"monkeypatch without fixture param",
			"def test_mp():\n    with monkeypatch.context():\n        assert compute(1) == 2\n",
		},
		{
			"monkeypatch reassigned before use",
			"def test_mp(monkeypatch):\n    monkeypatch = other()\n    with monkeypatch.context():\n        assert compute(1) == 2\n",
		},
		{
			"manager variable instead of call",
			"import numpy as np\ndef test_err():\n    mgr = np.errstate(all='ignore')\n    with mgr:\n        assert compute(1) == 2\n",
		},
		{
			"mixed known and unknown managers",
			"import numpy as np\nimport contextlib\ndef test_mix():\n    with np.errstate(all='ignore'), contextlib.suppress(AssertionError):\n        assert compute(1) == 2\n",
		},
	}
	for _, c := range countercases {
		x := one(t, "test_scopes.py", c.src)
		if !hasConstructUnknown(x) {
			t.Errorf("%s: expected construct unknown, got unknowns=%v reasons=%v", c.name, extents(x), x.Reasons)
		}
		if slices.ContainsFunc(x.Paths, func(p *Path) bool { return !p.Construct }) {
			t.Errorf("%s: path escaped construct unknown: %+v", c.name, x.Paths)
		}
	}
}

func TestPythonExpectedFailureBlocks(t *testing.T) {
	singleCalls := []struct {
		name, src string
	}{
		{
			"pytest.raises",
			"import pytest\ndef test_err():\n    with pytest.raises(ValueError):\n        f(x)\n",
		},
		{
			"from pytest import raises",
			"from pytest import raises\ndef test_err():\n    with raises(ValueError):\n        f(x)\n",
		},
		{
			"pytest.warns",
			"import pytest\ndef test_warn():\n    with pytest.warns(UserWarning):\n        f(x)\n",
		},
		{
			"unittest self.assertRaises",
			"import unittest\nclass T(unittest.TestCase):\n    def test_err(self):\n        with self.assertRaises(ValueError):\n            f(x)\n",
		},
		{
			"unittest self.assertRaisesRegex",
			"import unittest\nclass T(unittest.TestCase):\n    def test_err(self):\n        with self.assertRaisesRegex(ValueError, 'bad'):\n            f(x)\n",
		},
		{
			"unittest self.assertWarns",
			"import unittest\nclass T(unittest.TestCase):\n    def test_warn(self):\n        with self.assertWarns(UserWarning):\n            f(x)\n",
		},
		{
			"unittest self.assertWarnsRegex",
			"import unittest\nclass T(unittest.TestCase):\n    def test_warn(self):\n        with self.assertWarnsRegex(UserWarning, 'bad'):\n            f(x)\n",
		},
		{
			"numpy.testing.assert_raises",
			"from numpy.testing import assert_raises\ndef test_err():\n    with assert_raises(ValueError):\n        f(x)\n",
		},
		{
			"numpy.testing.assert_raises_regex",
			"from numpy.testing import assert_raises_regex\ndef test_err():\n    with assert_raises_regex(ValueError, 'bad'):\n        f(x)\n",
		},
		{
			"numpy.testing.assert_warns",
			"from numpy.testing import assert_warns\ndef test_warn():\n    with assert_warns(UserWarning):\n        f(x)\n",
		},
		{
			"errstate plus pytest.raises",
			"import numpy as np\nimport pytest\ndef test_err():\n    with np.errstate(all='ignore'), pytest.raises(ValueError):\n        f(x)\n",
		},
	}
	for _, c := range singleCalls {
		x := one(t, "test_raises.py", c.src)
		if hasConstructUnknown(x) {
			t.Errorf("%s: unexpected construct unknown: %v", c.name, x.Reasons)
		}
		if len(x.Checks) != 1 || x.Checks[0].Kind != "throws" {
			t.Fatalf("%s: expected 1 throws check, got %+v", c.name, x.Checks)
		}
		if len(x.Checks[0].Operands) != 1 || x.Checks[0].Operands[0].Name != "f" {
			t.Errorf("%s: expected throws check on f(x), got operands %+v", c.name, x.Checks[0].Operands)
		}
	}

	// Two-call raises block must not guess which call must fail.
	twoCalls := one(t, "test_raises.py", "import pytest\ndef test_two():\n    with pytest.raises(ValueError):\n        f(x)\n        g(y)\n")
	if hasConstructUnknown(twoCalls) {
		t.Fatalf("two-call raises: unexpected construct unknown: %v", twoCalls.Reasons)
	}
	if len(twoCalls.Checks) != 1 || twoCalls.Checks[0].Kind != "throws" {
		t.Fatalf("two-call raises: expected 1 throws check, got %+v", twoCalls.Checks)
	}
	if len(twoCalls.Checks[0].Operands) != 0 {
		t.Fatalf("two-call raises: guessed failing call %+v", twoCalls.Checks[0].Operands)
	}

	// Countercases that must stay construct unknowns.
	unknownCases := []struct {
		name, src string
	}{
		{
			"unbound pytest.raises",
			"def test_err():\n    with pytest.raises(ValueError):\n        f(x)\n",
		},
		{
			"local def raises",
			"def raises(exc):\n    pass\ndef test_err():\n    with raises(ValueError):\n        f(x)\n",
		},
		{
			"reassigned raises at module level",
			"from pytest import raises\nraises = custom\ndef test_err():\n    with raises(ValueError):\n        f(x)\n",
		},
		{
			"reassigned raises in test body",
			"from pytest import raises\ndef test_err():\n    raises = custom\n    with raises(ValueError):\n        f(x)\n",
		},
		{
			"raises from untracked module",
			"from myhelpers import raises\ndef test_err():\n    with raises(ValueError):\n        f(x)\n",
		},
		{
			"shadowed self",
			"def test_err(self):\n    self = other()\n    with self.assertRaises(ValueError):\n        f(x)\n",
		},
	}
	for _, c := range unknownCases {
		x := one(t, "test_raises.py", c.src)
		if !hasConstructUnknown(x) {
			t.Errorf("%s: expected construct unknown, got unknowns=%v reasons=%v", c.name, extents(x), x.Reasons)
		}
		if len(x.Checks) != 0 {
			t.Errorf("%s: expected no checks, got %+v", c.name, x.Checks)
		}
	}
}

func TestNumpyTestingHelpersAndReexports(t *testing.T) {
	helpers := []struct {
		fn, call, kind string
		ops            int
	}{
		{"assert_", "assert_(got == want)", "equal", 2},
		{"assert_raises", "assert_raises(ValueError, f, x)", "throws", 3},
		{"assert_raises_regex", "assert_raises_regex(ValueError, 'bad', f, x)", "throws", 4},
		{"assert_warns", "assert_warns(UserWarning, f, x)", "throws", 3},
		{"assert_equal", "assert_equal(got, want)", "numpy_equal", 2},
		{"assert_almost_equal", "assert_almost_equal(got, want)", "allclose", 2},
		{"assert_approx_equal", "assert_approx_equal(got, want)", "allclose", 2},
		{"assert_array_equal", "assert_array_equal(got, want)", "array_equal", 2},
		{"assert_array_almost_equal", "assert_array_almost_equal(got, want)", "allclose", 2},
		{"assert_array_less", "assert_array_less(got, want)", "lt", 2},
		{"assert_allclose", "assert_allclose(got, want)", "allclose", 2},
		{"assert_array_almost_equal_nulp", "assert_array_almost_equal_nulp(got, want)", "allclose", 2},
		{"assert_array_max_ulp", "assert_array_max_ulp(got, want)", "allclose", 2},
		{"assert_string_equal", "assert_string_equal(got, want)", "equal", 2},
	}
	for _, h := range helpers {
		// Direct import by name
		src := "from numpy.testing import " + h.fn + "\ndef test_h():\n    " + h.call + "\n"
		x := one(t, "test_np.py", src)
		if len(x.Checks) != 1 || x.Checks[0].Kind != h.kind || len(x.Checks[0].Operands) != h.ops {
			t.Errorf("direct %s: got checks %+v", h.fn, x.Checks)
		}
		// Module alias
		aliasSrc := "import numpy.testing as npt\ndef test_h():\n    npt." + h.call + "\n"
		ax := one(t, "test_np.py", aliasSrc)
		if len(ax.Checks) != 1 || ax.Checks[0].Kind != h.kind || len(ax.Checks[0].Operands) != h.ops {
			t.Errorf("alias %s: got checks %+v", h.fn, ax.Checks)
		}
		// Tracked re-export through a relative helper module
		files := map[string]string{
			"pkg/helpers.py": "from numpy.testing import " + h.fn + "\n",
			"pkg/test_np.py": "from .helpers import " + h.fn + "\ndef test_h():\n    " + h.call + "\n",
		}
		rx := tests(t, files)
		if len(rx) != 1 || len(rx[0].Checks) != 1 || rx[0].Checks[0].Kind != h.kind || len(rx[0].Checks[0].Operands) != h.ops {
			t.Errorf("re-export %s: got checks %+v", h.fn, rx[0].Checks)
		}
	}

	// Re-export of module alias and context managers through tracked files.
	reexportTests := []struct {
		name  string
		files map[string]string
		kind  string
	}{
		{
			"from . import helpers; helpers.assert_equal",
			map[string]string{
				"pkg/helpers.py": "from numpy.testing import assert_equal\n",
				"pkg/test_a.py":  "from . import helpers\ndef test_a():\n    helpers.assert_equal(got, want)\n",
			},
			"numpy_equal",
		},
		{
			"re-exported module alias",
			map[string]string{
				"pkg/helpers.py": "import numpy.testing as npt\n",
				"pkg/test_a.py":  "from .helpers import npt\ndef test_a():\n    npt.assert_equal(got, want)\n",
			},
			"numpy_equal",
		},
		{
			"two-hop re-export via __init__.py",
			map[string]string{
				"pkg/core.py":     "from numpy.testing import assert_equal\n",
				"pkg/__init__.py": "from .core import assert_equal\n",
				"pkg/test_a.py":   "from . import assert_equal\ndef test_a():\n    assert_equal(got, want)\n",
			},
			"numpy_equal",
		},
		{
			"re-exported scoped_state errstate",
			map[string]string{
				"pkg/helpers.py": "from numpy import errstate\n",
				"pkg/test_a.py":  "from .helpers import errstate\ndef test_a():\n    with errstate(all='ignore'):\n        assert compute(1) == 2\n",
			},
			"equal",
		},
		{
			"re-exported expected_failure raises",
			map[string]string{
				"pkg/helpers.py": "from pytest import raises\n",
				"pkg/test_a.py":  "from .helpers import raises\ndef test_a():\n    with raises(ValueError):\n        f(x)\n",
			},
			"throws",
		},
	}
	for _, c := range reexportTests {
		ts := tests(t, c.files)
		if len(ts) != 1 {
			t.Fatalf("%s: expected 1 test, got %d", c.name, len(ts))
		}
		if hasConstructUnknown(ts[0]) {
			t.Errorf("%s: unexpected construct unknown: %v", c.name, ts[0].Reasons)
		}
		if len(ts[0].Checks) != 1 || ts[0].Checks[0].Kind != c.kind {
			t.Errorf("%s: expected check %q, got %+v", c.name, c.kind, ts[0].Checks)
		}
	}

	// Countercases: local definition in helpers.py (not a re-export), cycle, untracked module.
	localHelper := tests(t, map[string]string{
		"pkg/helpers.py": "def assert_equal(a, b):\n    pass\n",
		"pkg/test_a.py":  "from .helpers import assert_equal\ndef test_a():\n    assert_equal(got, want)\n",
	})
	if len(localHelper) != 1 || len(localHelper[0].Checks) != 0 {
		t.Errorf("local def in helpers.py became a check: %+v", localHelper[0].Checks)
	}

	cycle := tests(t, map[string]string{
		"pkg/a.py":      "from .b import assert_equal\n",
		"pkg/b.py":      "from .a import assert_equal\n",
		"pkg/test_a.py": "from .a import assert_equal\ndef test_a():\n    assert_equal(got, want)\n",
	})
	if len(cycle) != 1 || len(cycle[0].Checks) != 0 {
		t.Errorf("cyclic re-export became a check: %+v", cycle[0].Checks)
	}
}
