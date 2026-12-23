package main

import (
	"os"
	"os/exec"
	"reflect"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestDeclarationChanges(t *testing.T) {
	const same = "def test_sibling():\n    assert True\n"
	const dep = "from lib import f\ndef test_consumer():\n    x=f(2)\n    assert True\n"
	const duplicate = "it('repeat',()=>{expect(true).toBeTruthy()});"
	before := map[string]string{"lib.py": "def f(x): return x", "test_dep.py": dep, "test_edit.py": "def test_local():\n    assert False\n" + same, "test_context.py": "flag = 1\ndef test_same_facts():\n    assert True\n", "test_origin.py": "def test_move():\n    assert True\n", "case.test.js": duplicate + duplicate}
	after := map[string]string{"lib.py": "def f(x): return x+1", "test_edit.py": "def test_local():\n    x = 1\n    assert True\n" + same + "def test_extra():\n    assert True\n", "test_context.py": "flag = 2\ndef test_same_facts():\n    assert True\n", "case.test.js": duplicate + "\n" + duplicate}
	scanRevisions(t, before, after)
	if err := os.Rename("test_origin.py", "test_destination.py"); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.Command("git", "-c", "core.hooksPath=/dev/null", "add", "-A").CombinedOutput(); err != nil {
		t.Fatal(err)
	}
	opts := engine.Options{Base: "HEAD", Diagnostics: true, Workers: 1}
	all := scanCurrent(t, opts)
	expected := map[string]string{"test_local": "modified", "test_extra": "added", "test_consumer": "dependency", "test_move": "moved", "test_sibling": "sibling", "repeat": "ambiguous", "repeat #2": "ambiguous"}
	got := map[string]string{}
	for _, u := range all.Diagnostics {
		got[u.Test] = u.Change
	}
	if !reflect.DeepEqual(got, expected) || len(all.Diagnostics) != len(expected) {
		t.Fatalf("attribution %+v", all.Diagnostics)
	}
	for _, g := range all.Groups {
		if g.Change != expected[g.Test] {
			t.Errorf("wrong group %+v", g)
		}
	}
	for _, g := range all.Groups {
		if g.Test == "test_sibling" {
			t.Errorf("a rule about one test reports a test that did not change: %+v", g.Findings)
		}
	}
	for _, f := range all.Resolved {
		if f.Test == "test_sibling" {
			t.Errorf("a finding that is still there is reported as resolved: %+v", f)
		}
	}
	opts.Direct = true
	opts.Workers = 5
	direct := scanCurrent(t, opts)
	if len(direct.Groups) != 2 || len(direct.Diagnostics) != 2 {
		t.Fatalf("unexpected direct set %+v", direct.Diagnostics)
	}
	for _, g := range direct.Groups {
		if g.Change != "modified" && g.Change != "added" {
			t.Error(g.Change)
		}
	}
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	opts.Base = ""
	opts.Severity = "low"
	if _, err := engine.Scan(p, opts); err == nil {
		t.Fatal("accepted a direct filter without a base")
	}
}
