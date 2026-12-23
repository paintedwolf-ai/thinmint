package lifecycle

import (
	"strings"
	"testing"
)

// Hypothesis runs a test with values that nobody knows. What it does not fill is
// supplied as before.
func TestATestUnderHypothesis(t *testing.T) {
	t.Parallel()
	const head = "import unittest\n\nimport pytest\nfrom hypothesis import Phase, example, given, reproduce_failure, settings, strategies as st\n\nQUICK = settings(max_examples=5)\nEXPLICIT = settings(phases=[Phase.explicit])\n\n"
	const open = "the rows of the test are not known"
	const unsure = "whether a mark keeps the test from running is not known"
	for name, c := range map[string]struct {
		source, want, inputs, gap string
		rows                      int
	}{
		"one value":                  {"@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a runs", "x", "", 0},
		"every value":                {"@given(st.integers(), st.text())\ndef test_a(x, y):\n    pass\n", "test_a runs", "x y", "", 0},
		"by name":                    {"@given(y=st.integers(), x=st.text())\ndef test_a(x, y):\n    pass\n", "test_a runs", "y x", "", 0},
		"named keyword-only":         {"@given(x=st.integers())\ndef test_a(*, x):\n    pass\n", "test_a runs", "x", "", 0},
		"positional keyword-only":    {"@given(st.integers())\ndef test_a(*, x):\n    pass\n", "test_a runs", "", open, 0},
		"positional positional-only": {"@given(st.integers())\ndef test_a(x, /):\n    pass\n", "test_a runs", "", open, 0},
		"named positional-only":      {"@given(x=st.integers())\ndef test_a(x, /):\n    pass\n", "test_a runs", "", open, 0},
		"a fixture by name":          {"@given(x=st.integers())\ndef test_a(tmp_path, x):\n    pass\n", "test_a runs", "x tmp_path=pathlib.Path", "", 0},
		"nothing supplies":           {"@given(x=st.integers())\ndef test_a(other, x):\n    pass\n", "test_a runs", "x other", unsupplied, 0},
		"from the right":             {"@given(st.integers())\ndef test_a(tmp_path, x):\n    pass\n", "test_a runs", "", open, 0},
		"mixed positional and named": {"@given(st.integers(), y=st.text())\ndef test_a(x, y):\n    pass\n", "test_a runs", "", open, 0},
		"another parameter":          {"@given(z=st.integers())\ndef test_a(x):\n    pass\n", "test_a runs", "", open, 0},
		"a default":                  {"@given(st.integers())\ndef test_a(x=1):\n    pass\n", "test_a runs", "", open, 0},
		"any number":                 {"@given(st.integers())\ndef test_a(*x):\n    pass\n", "test_a runs", "", open, 0},
		"variadic by name":           {"@given(x=st.integers())\ndef test_a(**x):\n    pass\n", "test_a runs", "", open, 0},
		"strategies in a map":        {"@given(**{'x': st.integers()})\ndef test_a(x):\n    pass\n", "test_a runs", "", open, 0},
		"no strategies":              {"@given()\ndef test_a(x):\n    pass\n", "test_a runs", "", open, 0},
		"two given same param":       {"@given(x=st.integers())\n@given(x=st.text())\ndef test_a(x):\n    pass\n", "test_a runs", "", open, 0},
		"two given distinct params":  {"@given(x=st.integers())\n@given(y=st.text())\ndef test_a(x, y):\n    pass\n", "test_a runs", "", open, 0},
		"overlap with parametrize":   {"@pytest.mark.parametrize('x', [1])\n@given(x=st.integers())\ndef test_a(x):\n    pass\n", "test_a runs", "", open, 0},
		"given with unread rows":     {"@pytest.mark.parametrize('y', UNKNOWN)\n@given(x=st.integers())\ndef test_a(x, y):\n    pass\n", "test_a runs", "", open, 0},
		"a method":                   {"class TestA:\n    @given(st.integers())\n    def test_a(self, x):\n        pass\n", "TestA/test_a runs", "x", "", 0},
		"a method of unittest":       {"class A(unittest.TestCase):\n    @given(st.integers())\n    def test_a(self, x):\n        pass\n", "A/test_a runs", "x", "", 0},
		"a class":                    {"@given(st.integers())\nclass TestA:\n    def test_a(self, x):\n        pass\n", "TestA/test_a runs", "", open, 0},
		"beside rows":                {"@pytest.mark.parametrize('y', [1])\n@given(x=st.integers())\ndef test_a(x, y):\n    pass\n", "test_a runs", "x", "", 1},
		"an example":                 {"@example(3)\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a runs", "x", "", 0},
		"an example to fail":         {"@example(3).xfail()\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a unknown", "x", "what an annotation does to the test is not known", 0},
		"settings":                   {"@settings(max_examples=5)\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a runs", "x", "", 0},
		"settings by a name":         {"@QUICK\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a runs", "x", "", 0},
		"phases":                     {"@settings(phases=[Phase.explicit])\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a unknown", "x", unsure, 0},
		"phases by a name":           {"@EXPLICIT\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a unknown", "x", unsure, 0},
		"from other settings":        {"@settings(EXPLICIT, max_examples=5)\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a unknown", "x", unsure, 0},
		"a stored failure":           {"@reproduce_failure('6', b'')\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a unknown", "x", "what an annotation does to the test is not known", 0},
	} {
		tests := read(t, map[string]string{"test_a.py": head + c.source})
		if got := summary(tests); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
			continue
		}
		var inputs []string
		for _, in := range tests[0].Inputs {
			if in.Provided != "" {
				in.Name += "=" + in.Provided
			}
			inputs = append(inputs, in.Name)
		}
		gotGaps := gaps(tests[0])
		if c.gap == open {
			if len(tests[0].Rows) != 0 {
				t.Errorf("%s: expected 0 rows when unread, got %d", name, len(tests[0].Rows))
			}
			if len(tests[0].Inputs) != 0 {
				t.Errorf("%s: expected 0 inputs when unread, got %+v", name, tests[0].Inputs)
			}
			if !strings.Contains(gotGaps, open) {
				t.Errorf("%s: expected gap %q, got %q", name, open, gotGaps)
			}
			continue
		}
		if len(tests[0].Rows) != c.rows {
			t.Errorf("%s: rows=%d, want %d", name, len(tests[0].Rows), c.rows)
		}
		if strings.Join(inputs, " ") != c.inputs || gotGaps != c.gap {
			t.Errorf("%s: inputs=%q (want %q), gaps=%q (want %q)", name, strings.Join(inputs, " "), c.inputs, gotGaps, c.gap)
		}
	}
}
