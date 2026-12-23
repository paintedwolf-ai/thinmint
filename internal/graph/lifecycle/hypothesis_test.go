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
	for name, c := range map[string]struct{ source, want, inputs, gap string }{
		"one value":                  {"@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a runs", "x", ""},
		"every value":                {"@given(st.integers(), st.text())\ndef test_a(x, y):\n    pass\n", "test_a runs", "x y", ""},
		"by name":                    {"@given(y=st.integers(), x=st.text())\ndef test_a(x, y):\n    pass\n", "test_a runs", "y x", ""},
		"a fixture by name":          {"@given(x=st.integers())\ndef test_a(tmp_path, x):\n    pass\n", "test_a runs", "x tmp_path=pathlib.Path", ""},
		"nothing supplies":           {"@given(x=st.integers())\ndef test_a(other, x):\n    pass\n", "test_a runs", "x other", unsupplied},
		"from the right":             {"@given(st.integers())\ndef test_a(tmp_path, x):\n    pass\n", "test_a runs", "", open},
		"mixed positional and named": {"@given(st.integers(), y=st.text())\ndef test_a(x, y):\n    pass\n", "test_a runs", "", open},
		"another parameter":          {"@given(z=st.integers())\ndef test_a(x):\n    pass\n", "test_a runs", "", open},
		"a default":                  {"@given(st.integers())\ndef test_a(x=1):\n    pass\n", "test_a runs", "", open},
		"any number":                 {"@given(st.integers())\ndef test_a(*x):\n    pass\n", "test_a runs", "", open},
		"variadic by name":           {"@given(x=st.integers())\ndef test_a(**x):\n    pass\n", "test_a runs", "", open},
		"strategies in a map":        {"@given(**{'x': st.integers()})\ndef test_a(x):\n    pass\n", "test_a runs", "", open},
		"no strategies":              {"@given()\ndef test_a(x):\n    pass\n", "test_a runs", "", open},
		"a method":                   {"class TestA:\n    @given(st.integers())\n    def test_a(self, x):\n        pass\n", "TestA/test_a runs", "x", ""},
		"a method of unittest":       {"class A(unittest.TestCase):\n    @given(st.integers())\n    def test_a(self, x):\n        pass\n", "A/test_a runs", "x", ""},
		"a class":                    {"@given(st.integers())\nclass TestA:\n    def test_a(self, x):\n        pass\n", "TestA/test_a runs", "", open},
		"beside rows":                {"@pytest.mark.parametrize('y', [1])\n@given(x=st.integers())\ndef test_a(x, y):\n    pass\n", "test_a runs", "x", ""},
		"an example":                 {"@example(3)\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a runs", "x", ""},
		"an example to fail":         {"@example(3).xfail()\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a unknown", "x", "what an annotation does to the test is not known"},
		"settings":                   {"@settings(max_examples=5)\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a runs", "x", ""},
		"settings by a name":         {"@QUICK\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a runs", "x", ""},
		"phases":                     {"@settings(phases=[Phase.explicit])\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a unknown", "x", unsure},
		"phases by a name":           {"@EXPLICIT\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a unknown", "x", unsure},
		"from other settings":        {"@settings(EXPLICIT, max_examples=5)\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a unknown", "x", unsure},
		"a stored failure":           {"@reproduce_failure('6', b'')\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a unknown", "x", "what an annotation does to the test is not known"},
	} {
		tests := read(t, map[string]string{"test_a.py": head + c.source})
		if got := summary(tests); got != c.want {
			t.Errorf("%s: got %q", name, got)
			continue
		}
		var inputs []string
		for _, in := range tests[0].Inputs {
			if in.Provided != "" {
				in.Name += "=" + in.Provided
			}
			inputs = append(inputs, in.Name)
		}
		got := gaps(tests[0])
		if strings.Join(inputs, " ") != c.inputs && c.gap != open || !strings.HasPrefix(got, c.gap) || c.gap == "" && got != "" {
			t.Errorf("%s: inputs %q, gaps %q", name, inputs, got)
		}
	}
}
