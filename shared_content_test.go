package main

import (
	"fmt"
	"slices"
	"testing"
)

func TestSharedFixtureContents(t *testing.T) {
	for _, give := range []string{"return", "yield"} {
		for _, scope := range []string{"module", "function"} {
			t.Run(scope+"/"+give, func(t *testing.T) {
				checkSharedContents(t, fmt.Sprintf(`import pytest
from calc import double

@pytest.fixture(scope="%s")
def rows():
    %s [1]

def test_before(rows):
    rows.clear()
    assert double(1) == 2

def test_target(rows):
    for row in rows:
        return
    assert double(2) == 4
`, scope, give), scope == "function")
			})
		}
	}
}

func TestSharedHookContents(t *testing.T) {
	for _, tc := range []struct {
		name, setup, condition string
		idle                   bool
	}{
		{"shared", "pass", "for row in self.rows", false},
		{"nested", "pass", "for row in self.pair[0]", false},
		{"fresh", "self.rows = [3]", "for row in self.rows", true},
		{"scalar", "pass", "if self.count == 1", true},
		{"tuple", "pass", "for row in self.fixed", true},
		{"independent", "pass", "for row in [2]", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkSharedContents(t, fmt.Sprintf(`import unittest
from calc import double

class TestRows(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.rows = [1]
        cls.pair = ([2],)
        cls.count = 1
        cls.fixed = (4,)

    def setUp(self):
        %s

    def test_before(self):
        self.rows.clear()
        self.pair[0].clear()
        assert double(1) == 2

    def test_target(self):
        %s:
            return
        assert double(2) == 4
`, tc.setup, tc.condition), tc.idle)
		})
	}
}

func checkSharedContents(t *testing.T, src string, idle bool) {
	t.Helper()
	rep := scanAllRules(t, map[string]string{
		"calc.py":      "def double(x):\n    return x * 2\n",
		"test_calc.py": src,
	})
	if d := requireDiagnostic(t, rep, "test_target"); d.Checks != 1 || d.Skipped {
		t.Fatalf("target check was lost: %+v", d)
	}
	var ids []string
	for _, f := range findingsForTest(rep, "test_target") {
		ids = append(ids, f.Rule.ID)
	}
	for _, id := range []string{"T409", "T702"} {
		if slices.Contains(ids, id) != idle {
			t.Errorf("%s: want idle=%v, findings=%v", id, idle, ids)
		}
	}
}
