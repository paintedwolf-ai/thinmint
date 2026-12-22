package checks

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
)

const pythonImports = `import unittest.mock
from unittest import mock
from unittest.mock import ANY, MagicMock, Mock
import numpy as np
from numpy import testing
from numpy.testing import assert_allclose
import pytest

def test_it(x, y, f, m):
`

const (
	pythonCall  = pythonImports + "    HERE\n"
	pythonBlock = pythonImports + "    with HERE:\n        f()\n"
)

func TestPytestRows(t *testing.T) {
	t.Parallel()
	readsSource(t, "py", pythonCall, nil, nil, map[string]reading{
		"callable": {`pytest.raises(ValueError, f, 1)`, "must_fail(f applied:1 failure:ValueError)"},
	})
	readsSource(t, "py", pythonBlock, nil, nil, map[string]reading{
		"raises":           {`pytest.raises(ValueError)`, "must_fail(block failure:ValueError)"},
		"raises a message": {`pytest.raises(ValueError, match="a+")`, "pattern must_fail(block failure:ValueError expected:a+)"},
		"raises anything":  {`pytest.raises(match="a+")`, "pattern must_fail(block failure:builtins.BaseException expected:a+)"},
		"raises checked":   {`pytest.raises(ValueError, check=f)`, "must_fail(block failure:ValueError)?"},
		"warns":            {`pytest.warns(UserWarning)`, "must_have(block expected:UserWarning)"},
		"numpy warns":      {`testing.assert_warns(UserWarning)`, "must_have(block expected:UserWarning)"},
	})
}

func TestNumpyRows(t *testing.T) {
	t.Parallel()
	readsSource(t, "py", pythonCall, nil, nil, map[string]reading{
		"equal":              {`np.testing.assert_equal(x, 3)`, "equal loose(x expected:3)"},
		"by name":            {`np.testing.assert_equal(desired=3, actual=x)`, "equal loose(x expected:3)"},
		"strict":             {`np.testing.assert_array_equal(x, y, strict=True)`, "equal loose(x expected:y)?"},
		"two tolerances":     {`assert_allclose(x, 3, atol=1)`, "equal close(x expected:3 tolerance:0.0000001 tolerance:1)"},
		"no size of its own": {`testing.assert_almost_equal(x, 3)`, "equal close(x expected:3 tolerance:7)"},
		"less":               {`testing.assert_array_less(x, 3)`, "lt(x bound:3)"},
		"last places":        {`testing.assert_array_max_ulp(x, y, 2)`, "equal close(x expected:y tolerance:2)"},
		"truth":              {`testing.assert_(x, "why")`, "truthy(x message:why)"},
	})
}

func TestMockRows(t *testing.T) {
	t.Parallel()
	readsSource(t, "py", pythonCall, nil, nil, map[string]reading{
		"called":           {`Mock().assert_called()`, "interaction(-)"},
		"not called":       {`MagicMock().assert_not_called()`, "not interaction(-)"},
		"of a member":      {`mock.Mock().save.assert_called_once()`, "interaction(member count:1)"},
		"last call":        {`Mock().assert_called_with(1, key=x)`, "interaction(- position:last item:1 item:x)"},
		"any argument":     {`Mock().assert_called_with(ANY, key=ANY)`, "interaction(- position:last item:{} item:{})"},
		"any inside":       {`Mock().assert_called_with([ANY])`, "interaction(- position:last item:collection)?"},
		"only call":        {`Mock().assert_called_once_with(1)`, "interaction(- count:1 item:1)"},
		"awaited":          {`Mock().assert_awaited()`, "(-)?"},
		"several calls":    {`Mock().assert_has_calls([x])`, "(- expected:collection)?"},
		"another member":   {`Mock().anything()`, ""},
		"member of a spec": {`Mock(spec=x).save.assert_called()`, "?"},
		"not known a mock": {`m.assert_called()`, "nothing"},
	})
}

// TestEveryCheckOfAMockHasARow lists the assert methods of CPython 3.15's
// unittest/mock.py. One without a row would be read as a mock of its own.
func TestEveryCheckOfAMockHasARow(t *testing.T) {
	t.Parallel()
	set := frameworks.Builtin()
	for _, name := range []string{
		"assert_any_await", "assert_any_call", "assert_awaited", "assert_awaited_once", "assert_awaited_once_with",
		"assert_awaited_with", "assert_called", "assert_called_once", "assert_called_once_with", "assert_called_with",
		"assert_has_awaits", "assert_has_calls", "assert_not_awaited", "assert_not_called",
	} {
		m, _ := set.Link("py", "unittest-mock", name)
		if row, _ := m.Check(frameworks.Call{}); row == nil || row.Effect != "check" {
			t.Errorf("%s has no row that is a check", name)
		}
	}
}

// TestPythonEqualityRows reads values that decide themselves what they equal.
func TestPythonEqualityRows(t *testing.T) {
	t.Parallel()
	file := "import unittest\n" + pythonImports[:strings.Index(pythonImports, "def ")] + "class T(unittest.TestCase):\n    def test_it(self, x):\n        HERE\n"
	readsSource(t, "py", file, nil, nil, map[string]reading{
		"approx":           {`self.assertEqual(x, pytest.approx(3))`, "equal close(x expected:3 tolerance:0.000001 tolerance:0.000000000001)"},
		"approx with abs":  {`self.assertEqual(x, pytest.approx(3, abs=1))`, "equal close(x expected:3 tolerance:0 tolerance:1)"},
		"approx with both": {`self.assertEqual(x, pytest.approx(3, abs=1, rel=2))`, "equal close(x expected:3 tolerance:0 tolerance:1)?"},
		"approx and NaN":   {`self.assertEqual(x, pytest.approx(3, nan_ok=True))`, "equal close(x expected:3 tolerance:0.000001 tolerance:0.000000000001)?"},
		"anything":         {`self.assertEqual(x, ANY)`, "(x expected:{})"},
	})
}
