package graph

import (
	"fmt"
	"testing"
)

func TestLoopBoundsAcrossAdapters(t *testing.T) {
	for _, c := range []struct {
		path, code, empty, nonempty string
	}{
		{"rows_test.go", "package sample\nfunc TestRows(t *testing.T){ for n:=range %s { if n<0 { t.Fatal(n) } } }", "0", "150"},
		{"rows_test.go", "package sample\nfunc TestRows(t *testing.T){ for _,n:=range [%s]int{} { if n<0 { t.Fatal(n) } } }", "0", "3"},
		{"test_rows.py", "def test_rows():\n    for n in %s:\n        assert n >= 0", "range(8,8)", "range(8,9)"},
		{"lib.rs", "#[test] fn rows(){ for n in %s { assert!(n>=0); } }", "8..8", "8..=8"},
		{"cases.test.ts", "function cases(){ return %s; } test('rows',()=>{for(const row of cases()){ expect(row).toBeTruthy(); }});", "[]", "[1]"},
		{"cases.test.js", "const cases=()=>%s; test('rows',()=>{for(const row of cases()){expect(row).toBeTruthy();}});", "[]", "[1]"},
		{"cases.test.tsx", "test('rows',()=>{ const rows=%s; for(const row of rows){expect(row).toBeTruthy();} });", "[]", "[1]"},
		{"test_rows.py", "def cases():\n    return %s\ndef test_rows():\n    for item in cases():\n        assert item", "[]", "[1]"},
		{"rows_test.go", "package sample\nfunc cases() map[int]int { return map[int]int{%s} }\nfunc TestRows(t *testing.T){for _,n:=range cases(){if n<0 {t.Fatal(n)}}}", "", "1:1"},
	} {
		for i, expr := range []string{c.empty, c.nonempty} {
			t.Run(c.path+expr, func(t *testing.T) {
				r := one(t, c.path, fmt.Sprintf(c.code, expr))
				if len(r.Paths) != 1 || len(r.Paths[0].Visits) != 1 || r.Paths[0].Visits[0].Iterations != i || len(r.Paths[0].Checks) != i || i == 0 && !r.Paths[0].Successful {
					t.Errorf("expected %d visits to loop body, paths %d, reasons %v", i, len(r.Paths), r.Reasons)
					for _, p := range r.Paths {
						t.Logf("path: %+v", p)
					}
				}
			})
		}
	}
}

func TestOpaqueIterationIsNotEvidence(t *testing.T) {
	r := one(t, "test_rows.py", "def rows():\n    if flag:\n        return []\n    return [1]\ndef test_rows():\n    for item in rows():\n        assert item\n")
	if len(r.Loops) != 1 {
		t.Fatal("expected a modeled loop")
	}
	for _, p := range r.Paths {
		if p.Successful && len(p.Checks) == 0 {
			t.Fatal("unknown return flow was treated as proof of an unchecked path")
		}
	}
}

func TestIterationOverFixedPythonInputs(t *testing.T) {
	for _, s := range []string{"{'one': 1}.items()", "'red blue'.split()", "enumerate([1,2])", "zip([1,2], [3,4])", "zip(rows,[2])"} {
		u := one(t, "test_rows.py", "rows=[1,2]\ndef test_items():\n for item in "+s+":\n  assert item\n")
		if len(u.Loops) != 1 || len(u.Paths) == 0 {
			t.Fatal(s, u)
		}
		for _, p := range u.Paths {
			if p.Successful && len(p.Checks) == 0 {
				t.Fatal(s, "spurious bypass")
			}
		}
	}
	u := one(t, "test_rows.py", "def test_items():\n for item in zip(fetch(), [1,2]):\n  assert item\n")
	if len(u.Paths) != 2 {
		t.Fatal("dynamic input must retain empty alternative", u)
	}
}

func TestRustIterationSources(t *testing.T) {
	for _, tc := range []struct {
		setup, source  string
		empty, checked bool
	}{
		{"let data=[1,2];", "data.iter().copied()", false, false},
		{"let data=[1];", "data.iter()", false, true},
		{"let data=[];", "data.iter()", true, false},
		{"const MARKS:&str=\"a\";", "MARKS.chars()", false, true},
		{"", "SHARED", false, false},
		{"let SHARED=[];", "SHARED", true, false},
		{"let data=[1];", "data.iter().filter(keep)", true, true},
		{"", "fetch().iter()", true, true},
	} {
		r := one(t, "items.rs", fmt.Sprintf("static SHARED:[u8;2]=[1,2]; #[test] fn probe(){%s for x in %s {assert!(ok(x));}}", tc.setup, tc.source))
		empty, checked := false, false
		for _, p := range r.Paths {
			if p.Successful {
				if len(p.Checks) == 0 {
					empty = true
				} else {
					checked = true
				}
			}
		}
		if empty != tc.empty || checked != tc.checked {
			t.Errorf("%s %s empty=%t checked=%t %v", tc.setup, tc.source, empty, checked, r.Reasons)
		}
	}
}

func TestUnmodeledIteratorArgument(t *testing.T) {
	for _, src := range []string{
		"#[test] fn probe(){for v in collection().drain(..) {assert!(ok(v));}}",
		"#[test] fn probe(){for v in collection().drain(0..2) {assert!(ok(v));}}",
	} {
		g := one(t, "cases.rs", src)
		if len(g.Loops) != 1 || len(g.Paths) == 0 {
			t.Fatal(g.Reasons)
		}
		for _, p := range g.Paths {
			if p.Successful && len(p.Checks) == 0 {
				t.Errorf("unproven empty iteration %s", src)
			}
		}
	}
}

func TestRustModuleFixtures(t *testing.T) {
	g := one(t, "cases.rs", `static SOURCE:[i32;2]=[1,2]; mod checks {use super::*; #[test] fn probe(){for v in SOURCE {assert!(ok(v));}}}`)
	if len(g.Paths) == 0 || !g.Paths[0].Unknown {
		t.Fatal("module fixture treated as a dynamic source")
	}
}
