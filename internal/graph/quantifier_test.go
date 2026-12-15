package graph

import (
	"fmt"
	"testing"
)

func TestQuantifierBounds(t *testing.T) {
	for _, fixture := range []struct{ path, code string }{
		{"test_all.py", "def test_all():\n    source=%s\n    assert all(x for x in source)"},
		{"all.test.ts", "test('all',()=>{const source=%s; expect(source.every(x=>x)).toBeTruthy()})"},
		{"all.rs", "#[test] fn all(){let source=%s; assert!(source.into_iter().all(|x| x>0));}"},
	} {
		for _, input := range []string{"[]", "[1]"} {
			test := one(t, fixture.path, fmt.Sprintf(fixture.code, input))
			if len(test.Checks) != 1 || len(test.Checks[0].Operands) == 0 {
				t.Fatal(fixture.path)
			}
			q := test.Checks[0].Operands[0]
			if q.Kind != "quantifier" || len(q.Args) != 2 || !q.Args[1].Unknown {
				t.Fatalf("%s: lost callback uncertainty: %+v", fixture.path, q)
			}
			if empty, known := EmptyIteration(q.Args[0]); !known || empty != (input == "[]") {
				t.Errorf("%s: %s has empty=%v known=%v", fixture.path, input, empty, known)
			}
		}
	}
}
func TestQuantifierBinding(t *testing.T) {
	for _, shadow := range []string{"def all(v):\n    return False\n", ""} {
		test := one(t, "test_all.py", shadow+"def test_all():\n    assert all(x for x in fetch())")
		if len(test.Checks) != 1 || test.Checks[0].Operands[0].Unknown != (shadow != "") {
			t.Fatalf("binding not preserved: %+v", test)
		}
	}
}
