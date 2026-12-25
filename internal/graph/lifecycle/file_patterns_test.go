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
		{"shell quoting", "test_lib.py", map[string]string{"pytest.ini": ini + "'test_*.py'"}, unsettled},
		{"broken list", "test_lib.py", map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\npython_files=['test*', 1]"}, unsettled},
		{"competing", "pkg/test_lib.py", map[string]string{"pytest.ini": ini + "check_*.py", "pkg/pytest.ini": "[pytest]"}, unsettled},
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
