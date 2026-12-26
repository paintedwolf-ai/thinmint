package lifecycle

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
)

func TestFileConventions(t *testing.T) {
	const source = `def test_outer():
    assert True

class TestGroup:
    def test_inner(self):
        assert True
`
	const ini = "[pytest]\npython_files = "
	const list = "[tool.pytest.ini_options]\npython_files = [\n 'test_*.py',\n '*_case.py',\n]\n"
	for _, tc := range []struct {
		name, file string
		config     map[string]string
		want       answer
	}{
		{"suffix", "pkg/spec/clients/net.py", map[string]string{"pytest.ini": ini + "\n    spec/*.py\n    cases/*.py\n"}, yes},
		{"other directory", "pkg/misc/net.py", map[string]string{"pytest.ini": ini + "spec/*.py cases/*.py"}, no},
		{"basename", "pkg/misc/db_case.py", map[string]string{"pyproject.toml": list}, yes},
		{"takes precedence", "test_lib.py", map[string]string{"pytest.ini": ini + "spec/*.py", "pyproject.toml": list}, no},
		{"empty", "test_lib.py", map[string]string{"pytest.ini": ini}, no},
		{"default", "test_lib.py", map[string]string{"pyproject.toml": "[unrelated]\npython_files = []\n"}, yes},
		{"shell quoting", "lib.py", map[string]string{"pytest.ini": ini + "'test_*.py'"}, unsettled},
		{"known alternative", "check_io.py", map[string]string{"pytest.ini": ini + "check_*.py [ab].py"}, yes},
		{"unsupported alternative", "check_io.py", map[string]string{"pytest.ini": ini + "test_*.py [ab].py"}, unsettled},
		{"word boundary", "check_io.py", map[string]string{"pytest.ini": ini + "check_*.py 'unfinished"}, unsettled},
		{"broken list", "lib.py", map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\npython_files=['test*', 1]"}, unsettled},
		{"competing", "pkg/check_lib.py", map[string]string{"pytest.ini": ini + "check_*.py", "pkg/pytest.ini": "[pytest]"}, unsettled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.config[tc.file] = source
			scan, trees := scanOf(t, frameworks.Builtin(), tc.config)
			tests, open, err := scan.Discover(trees[0])
			if err != nil || (tc.want == yes && len(tests) != 2) || (tc.want != yes && len(tests) != 0) || (tc.want == unsettled && (len(open) != 2 || open[0].Settled() || open[1].Settled())) || (tc.want != unsettled && len(open) > 0) {
				t.Fatalf("tests %v, open %v, error %v", tests, open, err)
			}
			if is, known := scan.TestCode(trees[0].Root()); known != (tc.want != unsettled) || is != (tc.want == yes) {
				t.Fatalf("test code %v, known %v", is, known)
			}
		})
	}
}

func TestConfiguredFileHelpers(t *testing.T) {
	const settings = "[pytest]\npython_files = check_*.py"
	for _, name := range []string{"check_io.py", "test_io.py"} {
		scan, trees := scanOf(t, frameworks.Builtin(), map[string]string{"pytest.ini": settings, name: "def produce():\n    return 3\n"})
		if is, known := scan.TestCode(trees[0].Root()); !known || is != (name == "check_io.py") {
			t.Errorf("helper in %s: test code %v, known %v", name, is, known)
		}
	}
	tests := read(t, map[string]string{"pytest.ini": settings, "test_math.py": "import unittest\nclass Calc(unittest.TestCase):\n    def test_sum(self):\n        pass\n"})
	if len(tests) != 1 || tests[0].Name != "test_sum" || tests[0].Framework != "unittest" {
		t.Fatalf("independent registrations: %+v", tests)
	}
	for _, cfg := range []string{"[pytest]\npython_files = check*.py [ab].py", "[pytest]\ninvalid", "[pytest]\n# python_files = check*.py\ninvalid"} {
		tests := read(t, map[string]string{"pytest.ini": cfg, "test_math.py": "def test_sum():\n    pass\n"})
		if len(tests) != 1 || tests[0].Runs.Runs || tests[0].Runs.Never || len(tests[0].Gaps) == 0 {
			t.Fatalf("expected unresolved default candidate: %+v", tests)
		}
	}
}

func TestConfiguredFileFixtures(t *testing.T) {
	const marked = "import pytest\n@pytest.mark.slow\ndef test_math():\n    pass\n"
	for _, tc := range []struct{ name, want string }{{"check_io.py", "test_math unknown"}, {"test_io.py", "test_math runs"}} {
		for _, reader := range []string{"def test_read(request):\n    return request.node.keywords\n", "class TestGroup:\n    def test_read(self,request):\n        return request.node.keywords\n"} {
			tests, _, err := discoverIn(t, frameworks.Builtin(), "check_math.py", map[string]string{"pytest.ini": "[pytest]\npython_files = check_*.py", "check_math.py": marked, tc.name: reader})
			if err != nil || under(tests) != tc.want {
				t.Errorf("fixture in %s: got %q, %v", tc.name, under(tests), err)
			}
		}
	}
}

func TestRunnerSettingsBesideQuotedKeys(t *testing.T) {
	const marked = `import pytest

@pytest.mark.slow
def test_schedule():
    pass
`
	for _, key := range []string{`"os == 'abc'"`, `'path = "abc"'`, `"value \"x\" == name"`, `'os.name'.sub."nested = token"`} {
		config := "[tool.report]\n" + key + " = [\n 'opt=quiet',\n]\n[tool.pytest.ini_options]\nmarkers = ['slow: cost=high']\n"
		for _, tc := range []struct{ file, option string }{{"test_flow.py", ""}, {"manual.py", "python_files = ['manual.py']\n"}} {
			scan, trees := scanOf(t, frameworks.Builtin(), map[string]string{"pyproject.toml": config + tc.option, tc.file: marked})
			tests, open, err := scan.Discover(trees[0])
			if err != nil || len(open) != 0 || len(tests) != 1 || !tests[0].Runs.Runs || len(tests[0].Gaps) != 0 || len(tests[0].Assumed) != 0 {
				t.Fatalf("%s beside %s: tests %+v open %v error %v", tc.file, key, tests, open, err)
			}
		}
	}
}

func TestFileUncertaintyRespectsClassExclusions(t *testing.T) {
	for _, method := range []string{"__init__", "initialize"} {
		source := "class TestData:\n    def " + method + "(self, n): self.n = n\n    def test_value(self): assert self.n\n"
		scan, trees := scanOf(t, frameworks.Builtin(), map[string]string{"pytest.ini": "[pytest]\npython_files = [ab].py\n", "data.py": source})
		tests, open, err := scan.Discover(trees[0])
		if err != nil || len(tests) != 0 || (len(open) > 0) != (method == "initialize") {
			t.Errorf("%s: tests %v, open %v, error %v", method, tests, open, err)
		}
	}
}
