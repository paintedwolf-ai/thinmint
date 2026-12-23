package main

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// A patch that ends after its test also acts on tests that never ask for it.
// Then no finding about that language can fail the gate, and each one names the
// place. A coroutine is always true, unless something replaced the function.
func TestPatchesThatOutliveATestKeepFindingsOutOfTheGate(t *testing.T) {
	endIfWaiting(t, map[string]string{"test_fetch.py": ""})
	bin := buildThinmintBinary(t)
	const check = "import shop\n\n\ndef test_fetch():\n    assert shop.fetch(1)\n"
	const mark = "import pytest\n\n\n@pytest.fixture(scope=\"session\")\n"
	for name, c := range map[string]struct {
		files map[string]string
		path  string // where the assumption points, empty for none
	}{
		"a mocker of the session": {map[string]string{
			"test_fetch.py": check + "\n\ndef test_fake(session_mocker):\n    session_mocker.patch(\"shop.fetch\", new=lambda x: 0)\n    shop.fetch(1)\n"}, "test_fetch.py"},
		"a mocker of the test": {map[string]string{
			"test_fetch.py": check + "\n\ndef test_fake(mocker):\n    mocker.patch(\"shop.fetch\", new=lambda x: 0)\n    shop.fetch(1)\n"}, ""},
		"in a file that is not scanned": {map[string]string{
			"test_fetch.py": check, "test_other.py": "import shop\n\n\ndef test_fake(session_mocker):\n    session_mocker.patch(\"shop.fetch\", new=lambda x: 0)\n    shop.fetch(1)\n"}, "test_other.py"},
		"a fixture that takes one": {map[string]string{
			"test_fetch.py": check, "conftest.py": mark + "def fake(session_mocker):\n    session_mocker.patch(\"shop.fetch\", new=lambda x: 0)\n"}, "conftest.py"},
		"a shared fixture of the project": {map[string]string{
			"test_fetch.py": check, "conftest.py": mark + "def patches():\n    made = pytest.MonkeyPatch()\n    yield made\n    made.undo()\n"}, "conftest.py"},
		"the same fixture for each test": {map[string]string{
			"test_fetch.py": check, "conftest.py": strings.Replace(mark, "(scope=\"session\")", "", 1) + "def patches():\n    made = pytest.MonkeyPatch()\n    yield made\n    made.undo()\n"}, ""},
		"a shared fixture without a patch": {map[string]string{
			"test_fetch.py": check, "conftest.py": mark + "def rows():\n    made = [1]\n    yield made\n    made.clear()\n"}, ""},
		"a shared fixture around a patch": {map[string]string{
			"test_fetch.py": check, "conftest.py": "from unittest import mock\n" + mark + "def fake():\n    with mock.patch(\"shop.fetch\", new=lambda x: 0):\n        yield\n"}, "conftest.py"},
		"a patch that ends before the tests": {map[string]string{
			"test_fetch.py": check, "conftest.py": "from unittest import mock\n" + mark + "def fake():\n    with mock.patch(\"shop.fetch\", new=lambda x: 0):\n        made = 1\n    yield made\n"}, ""},
		"a fixture of the project with the same name": {map[string]string{
			"test_fetch.py": check + "\n\ndef test_fake(session_mocker):\n    assert session_mocker == 1\n", "conftest.py": mark + "def session_mocker():\n    return 1\n"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			c.files["shop.py"] = "async def fetch(x):\n    return x\n"
			repo, _ := gateRepository(t, c.files)
			code, out, stderr := runBinary(t, bin, repo, "scan", "--gate", "--format", "json", "test_fetch.py")
			if want := map[bool]int{true: 1, false: 0}[c.path == ""]; code != want {
				t.Errorf("exit %d, want %d\n%s", code, want, stderr)
			}
			found := false
			for _, g := range decodeGateReport(t, out).Groups {
				for _, f := range g.Findings {
					if f.Rule.ID != "T405" {
						continue
					}
					found = true
					if at := assumedAt(f, "no patch outlives the test that made it"); at != c.path {
						t.Errorf("the assumption points to %q, want %q: %+v", at, c.path, f.Assumed)
					}
				}
			}
			if !found {
				t.Error("the check of a coroutine is not reported")
			}
		})
	}
	t.Run("another language", func(t *testing.T) {
		endIfWaiting(t, map[string]string{"shop_test.go": ""})
		repo, rules := gateRepository(t, map[string]string{"shop_test.go": "package shop\n\nimport \"testing\"\n\nfunc TestTotal(t *testing.T) {\n\tif 1 != 1 {\n\t\tt.Fatal()\n\t}\n}\n",
			"test_a.py": "def test_a(session_mocker):\n    assert session_mocker\n"})
		_, out, _ := runBinary(t, bin, repo, "scan", "--gate", "--rules-file", rules, "--format", "json", "shop_test.go")
		groups := decodeGateReport(t, out).Groups
		if len(groups) == 0 {
			t.Fatal("the constant check in Go is not reported")
		}
		for _, f := range groups[0].Findings {
			if at := assumedAt(f, "no patch outlives the test that made it"); at != "" {
				t.Errorf("a fixture in Python reaches a finding in Go: %+v", f.Assumed)
			}
		}
	})
}

func assumedAt(f engine.Finding, reason string) string {
	for _, a := range f.Assumed {
		if a.Reason == reason {
			return a.Span.Path
		}
	}
	return ""
}
