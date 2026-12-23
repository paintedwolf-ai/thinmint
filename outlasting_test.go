package main

import (
	"strings"
	"testing"
)

// A patch that ends after its test also acts on tests that never ask for it.
// Whether it is in place is not known there, so what it replaces has no known
// answer. A coroutine is always true, unless something replaced the function.
func TestPatchesThatOutliveATest(t *testing.T) {
	endIfWaiting(t, map[string]string{"test_fetch.py": ""})
	bin := buildThinmintBinary(t)
	const check = "import shop\n\n\ndef test_fetch():\n    assert shop.fetch(1)\n"
	const mark = "import pytest\n\n\n@pytest.fixture(scope=\"session\")\n"
	for name, c := range map[string]struct {
		files map[string]string
		path  string // where the patch is made that may still be there, empty for none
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
			"test_fetch.py": check, "conftest.py": mark + "def patches():\n    made = pytest.MonkeyPatch()\n    made.setattr(\"shop.fetch\", lambda x: 0)\n    yield made\n    made.undo()\n"}, "conftest.py"},
		"a shared fixture that patches nothing itself": {map[string]string{
			"test_fetch.py": check, "conftest.py": mark + "def patches():\n    made = pytest.MonkeyPatch()\n    yield made\n    made.undo()\n"}, ""},
		"what a shared fixture gives": {map[string]string{
			"test_fetch.py": check + "\n\ndef test_fake(patches):\n    patches.setattr(\"shop.fetch\", lambda x: 0)\n    shop.fetch(1)\n", "conftest.py": mark + "def patches():\n    made = pytest.MonkeyPatch()\n    yield made\n    made.undo()\n"}, "test_fetch.py"},
		"a shared fixture that changes the environment": {map[string]string{
			"test_fetch.py": check, "conftest.py": mark + "def patches():\n    made = pytest.MonkeyPatch()\n    made.setenv(\"SHOP\", \"1\")\n    yield\n    made.undo()\n"}, ""},
		"another function": {map[string]string{
			"test_fetch.py": check, "conftest.py": mark + "def fake(session_mocker):\n    session_mocker.patch(\"shop.price\", return_value=0)\n"}, ""},
		"a member of the module": {map[string]string{
			"test_fetch.py": check + "\n\ndef test_fake(session_mocker):\n    session_mocker.patch.object(shop, \"fetch\", new=lambda x: 0)\n    shop.fetch(1)\n"}, "test_fetch.py"},
		"a target that is made at run time": {map[string]string{
			"test_fetch.py": check + "\n\ndef test_fake(session_mocker):\n    session_mocker.patch(\"shop.\" + shop.name(), new=lambda x: 0)\n    shop.fetch(1)\n"}, "test_fetch.py"},
		"a helper that gets the mocker": {map[string]string{
			"test_fetch.py": check + "\n\ndef replace(mocker):\n    mocker.patch(\"shop.fetch\", new=lambda x: 0)\n\n\ndef test_fake(session_mocker):\n    replace(session_mocker)\n    shop.fetch(1)\n"}, "test_fetch.py"},
		"the same fixture for each test": {map[string]string{
			"test_fetch.py": check, "conftest.py": strings.Replace(mark, "(scope=\"session\")", "", 1) + "def patches():\n    made = pytest.MonkeyPatch()\n    yield made\n    made.undo()\n"}, ""},
		"a shared fixture without a patch": {map[string]string{
			"test_fetch.py": check, "conftest.py": mark + "def rows():\n    made = [1]\n    yield made\n    made.clear()\n"}, ""},
		"a shared fixture around a patch": {map[string]string{
			"test_fetch.py": check, "conftest.py": "from unittest import mock\n" + mark + "def fake():\n    with mock.patch(\"shop.fetch\", new=lambda x: 0):\n        yield\n"}, "conftest.py"},
		"a patch that ends with a return": {map[string]string{
			"test_fetch.py": check, "conftest.py": "from unittest import mock\n" + mark + "def fake():\n    with mock.patch(\"shop.fetch\", new=lambda x: 0):\n        return 1\n"}, ""},
		"a patch that ends before the tests": {map[string]string{
			"test_fetch.py": check, "conftest.py": "from unittest import mock\n" + mark + "def fake():\n    with mock.patch(\"shop.fetch\", new=lambda x: 0):\n        made = 1\n    yield made\n"}, ""},
		"a fixture of the project with the same name": {map[string]string{
			"test_fetch.py": check + "\n\ndef test_fake(session_mocker):\n    assert session_mocker == 1\n", "conftest.py": mark + "def session_mocker():\n    return 1\n"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			c.files["shop.py"] = "async def fetch(x):\n    return x\n\n\ndef price(x):\n    return x\n\n\ndef name():\n    return open(\"name\").read()\n"
			repo, _ := gateRepository(t, c.files)
			_, out, stderr := runBinary(t, bin, repo, "scan", "--format", "json", "test_fetch.py")
			reported := false
			for _, g := range decodeGateReport(t, out).Groups {
				for _, f := range g.Findings {
					reported = reported || g.Test == "test_fetch" && f.Rule.ID == "T405"
				}
			}
			if want := c.path == ""; reported != want {
				t.Errorf("T405 reported: %v\n%s", reported, stderr)
			}
			const reason = "a patch made through a shared fixture may still be in place, from "
			if got := strings.Contains(out, reason); got != (c.path != "") || got && !strings.Contains(out, reason+c.path+":") {
				t.Errorf("the reason is given: %v, want one that names %q", got, c.path)
			}
		})
	}
	t.Run("the test has its own double", func(t *testing.T) {
		repo, _ := gateRepository(t, map[string]string{"shop.py": "async def fetch(x):\n    return x\n",
			"conftest.py":   mark + "def fake(session_mocker):\n    session_mocker.patch(\"shop.fetch\", new=lambda x: 0)\n",
			"test_fetch.py": strings.Replace(check, "test_fetch():\n", "test_fetch(mocker):\n    mocker.patch(\"shop.fetch\", return_value=1)\n", 1)})
		_, out, _ := runBinary(t, bin, repo, "scan", "--format", "json", "test_fetch.py")
		if strings.Contains(out, "a patch made through a shared fixture") {
			t.Error("a call that the double of the test answers is open")
		}
	})
	t.Run("another language", func(t *testing.T) {
		endIfWaiting(t, map[string]string{"shop_test.go": ""})
		repo, _ := gateRepository(t, map[string]string{"shop_test.go": "package shop\n\nimport \"testing\"\n\nfunc TestTotal(t *testing.T) {\n\tif 1 != 1 {\n\t\tt.Fatal()\n\t}\n}\n",
			"test_a.py": "def test_a(session_mocker):\n    assert session_mocker\n"})
		_, out, _ := runBinary(t, bin, repo, "scan", "--format", "json", "shop_test.go")
		groups := decodeGateReport(t, out).Groups
		if len(groups) == 0 {
			t.Fatal("the constant check in Go is not reported")
		}
	})
}
