package main

import (
	"os"
	"os/exec"
	"reflect"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestDeclarationChanges(t *testing.T) {
	const same = "def test_sibling():\n    assert True\n"
	const dep = "from lib import f\ndef test_consumer():\n    x=f(2)\n    assert True\n"
	const duplicate = "it('repeat',()=>{expect(true).toBeTruthy()});"
	before := map[string]string{"lib.py": "def f(x): return x", "test_dep.py": dep, "test_edit.py": "def test_local():\n    assert False\n" + same, "test_context.py": "flag = 1\n" + same, "test_origin.py": "def test_move():\n    assert True\n", "case.test.js": duplicate + duplicate}
	after := map[string]string{"lib.py": "def f(x): return x+1", "test_edit.py": "def test_local():\n    x = 1\n    assert True\n" + same + "def test_extra():\n    assert True\n", "test_context.py": "flag = 2\n" + same, "case.test.js": duplicate + "\n" + duplicate}
	scanRevisions(t, before, after)
	if err := os.Rename("test_origin.py", "test_destination.py"); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.Command("git", "-c", "core.hooksPath=/dev/null", "add", "-A").CombinedOutput(); err != nil {
		t.Fatal(err)
	}
	opts := engine.Options{Base: "HEAD", Diagnostics: true, Workers: 1}
	all := scanCurrent(t, opts)
	expected := map[string]string{"test_local": "modified", "test_extra": "added", "test_consumer": "dependency", "test_move": "moved"}
	requireUnsupportedSurfaces(t, all.Run.Unsupported)
	js := map[string]graph.Span{}
	for i, label := range []string{"repeat", "repeat #2"} {
		start := i * (len(duplicate) + 1)
		js[label] = graph.Span{Path: "case.test.js", Line: i + 1, Column: 1, Start: start, End: start + len(duplicate) - 1}
		expected[label] = "ambiguous"
	}
	got := map[string]string{}
	for _, u := range all.Diagnostics {
		if span, ok := js[u.Test]; ok {
			if u.Language != "js" || u.Declaration != span {
				t.Errorf("wrong span for %s: %+v", u.Test, u.Declaration)
			}
		} else if u.Language != "py" {
			t.Errorf("unexpected attribution %+v", u)
		}
		got[u.Test] = u.Change
	}
	if !reflect.DeepEqual(got, expected) || len(all.Diagnostics) != len(expected) {
		t.Fatalf("attribution %+v", all.Diagnostics)
	}
	for _, g := range all.Groups {
		if g.Change != expected[g.Test] || g.AmbiguousBase != (g.Change == "ambiguous") {
			t.Errorf("wrong group %+v", g)
		}
	}
	opts.Direct = true
	opts.Workers = 5
	direct := scanCurrent(t, opts)
	if len(direct.Groups) != 2 || len(direct.Diagnostics) != 2 {
		t.Fatalf("unexpected direct set %+v", direct.Diagnostics)
	}
	for _, d := range direct.Diagnostics {
		if d.Language != "py" || d.Change != expected[d.Test] || d.Test != "test_local" && d.Test != "test_extra" {
			t.Errorf("unexpected direct declaration %+v", d)
		}
	}
	for _, g := range direct.Groups {
		if g.Change != "modified" && g.Change != "added" {
			t.Error(g.Change)
		}
	}
	p := bundledPlanForTests(t)
	opts.Base = ""
	opts.Severity = "low"
	if _, err := engine.Scan(p, opts); err == nil {
		t.Fatal("accepted a direct filter without a base")
	}
}
