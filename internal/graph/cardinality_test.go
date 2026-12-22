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
				if len(r.Paths) != 1 || len(r.Paths[0].Visits) != 1 || r.Paths[0].Visits[0].Iterations != i || len(r.Paths[0].Checks) != i || i == 0 && !r.IsPathSuccessful(r.Paths[0]) {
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
		if p.IsSuccessful() && len(p.Checks) == 0 {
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
			if p.IsSuccessful() && len(p.Checks) == 0 {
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
			if p.IsSuccessful() {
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
			if p.IsSuccessful() && len(p.Checks) == 0 {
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

func TestNonemptyIterationAcrossAdapters(t *testing.T) {
	hasEmptyBypass := func(u *Test) bool {
		for _, p := range u.Paths {
			if p.IsSuccessful() && len(p.Checks) == 0 {
				return true
			}
		}
		return false
	}
	for _, tc := range []struct {
		name, path, src string
		emptyBypass     bool
	}{
		// JS/TS/TSX Object.entries/keys/values
		{"ts Object.entries literal", "a.test.ts", `test("a", () => { const m = { x: 1, y: 2 }; for (const [k, v] of Object.entries(m)) { expect(v).toBe(1); } });`, false},
		{"ts Object.keys empty", "a.test.ts", `test("a", () => { const m = {}; for (const k of Object.keys(m)) { expect(k).toBe("x"); } });`, true},
		{"ts Object.values spread-only", "a.test.ts", `test("a", () => { const m = { ...other }; for (const v of Object.values(m)) { expect(v).toBe(1); } });`, false},
		{"ts Object.entries dynamic", "a.test.ts", `test("a", () => { for (const [k, v] of Object.entries(fetch())) { expect(v).toBe(1); } });`, true},
		// JS/TS/TSX .map chains
		{"ts local array map", "a.test.ts", `test("a", () => { const xs = [1, 2]; const ys = xs.map(x => x + 1); for (const y of ys) { expect(y).toBeGreaterThan(0); } });`, false},
		{"ts empty array map", "a.test.ts", `test("a", () => { const ys = [].map(x => x + 1); for (const y of ys) { expect(y).toBeGreaterThan(0); } });`, true},
		{"ts captured const map", "a.test.ts", `describe("g", () => { const TARGETS = ["a", "b"] as const; test("a", () => { const ys = TARGETS.map(x => f(x)); for (const y of ys) { expect(y).toBeTruthy(); } }); });`, false},
		{"js dynamic map", "a.test.js", `test("a", () => { const ys = fetch().map(x => x + 1); for (const y of ys) { expect(y).toBeTruthy(); } });`, true},
		{"tsx literal map", "a.test.tsx", `test("a", () => { for (const y of [1, 2].map(x => x)) { expect(y).toBeTruthy(); } });`, false},
		// Rust impl inside mod tests, binary/hex ranges and .map
		{"rs impl range map", "a.rs", `#[cfg(test)] mod tests { impl Set { fn iter_all() -> impl Iterator<Item = Self> { (0b0000_0000..0b1000_0000).map(Self) } } #[test] fn probe() { for s in Set::iter_all() { assert!(ok(s)); } } }`, false},
		{"rs impl empty range map", "a.rs", `#[cfg(test)] mod tests { impl Set { fn iter_all() -> impl Iterator<Item = Self> { (0b1000_0000..0b1000_0000).map(Self) } } #[test] fn probe() { for s in Set::iter_all() { assert!(ok(s)); } } }`, true},
		{"rs array into_iter map", "a.rs", `#[test] fn probe() { for x in [1, 2].into_iter().map(f) { assert!(ok(x)); } }`, false},
		{"rs dynamic map", "a.rs", `#[test] fn probe() { for x in fetch().map(f) { assert!(ok(x)); } }`, true},
		// Python decorated class method and unconditional vs conditional generator
		{"py decorated class generator", "test_a.py", "@pytest.mark.slow\nclass TestA:\n    def _rows(self):\n        yield 1\n        yield 2\n    def test_one(self):\n        for x in self._rows():\n            assert x > 0\n", false},
		{"py conditional generator opaque", "test_a.py", "def rows():\n    if flag:\n        yield 1\ndef test_one():\n    for x in rows():\n        assert x > 0\n", false},
		{"py dynamic call", "test_a.py", "def test_one():\n    for x in fetch():\n        assert x > 0\n", true},
		{"py spread-only list opaque", "test_a.py", "def test_one():\n    for x in [*other]:\n        assert x > 0\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := one(t, tc.path, tc.src)
			if len(u.Loops) != 1 {
				t.Fatalf("expected 1 loop, got %d (reasons: %v)", len(u.Loops), u.Reasons)
			}
			if got := hasEmptyBypass(u); got != tc.emptyBypass {
				t.Errorf("emptyBypass=%t, want %t (paths: %+v, reasons: %v)", got, tc.emptyBypass, u.Paths, u.Reasons)
			}
		})
	}
}

func TestParseIntLiterals(t *testing.T) {
	for raw, want := range map[string]int64{
		"0":           0,
		"08":          8,
		"1_000":       1000,
		"0b1000_0000": 128,
		"0x1_f":       31,
		"0o77":        63,
	} {
		if got, ok := ParseInt(raw); !ok || got != want {
			t.Errorf("ParseInt(%q) = %d, %t; want %d, true", raw, got, ok, want)
		}
	}
	for _, bad := range []string{"", "0b2", "0xzz", "12.3"} {
		if _, ok := ParseInt(bad); ok {
			t.Errorf("ParseInt(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestRepeatedLoopVisits(t *testing.T) {
	hasOrderedVisits := func(u *Test, firstIter, secondIter int, requireKnown bool) bool {
		if len(u.Loops) < 2 {
			return false
		}
		outer, inner := u.Loops[0], u.Loops[1]
		for _, p := range u.Paths {
			if requireKnown && p.Unknown {
				continue
			}
			if len(p.Visits) == 2 &&
				p.Visits[0].Loop == outer && p.Visits[0].Iterations == firstIter &&
				p.Visits[1].Loop == inner && p.Visits[1].Iterations == secondIter {
				return true
			}
		}
		return false
	}

	t.Run("single_pass_iterator_allows_inner_exhaustion_and_blocks_reverse", func(t *testing.T) {
		u := one(t, "test_rep.py", "def test_iter():\n    items = iter(fetch())\n    for i in items:\n        for j in items:\n            assert i + j >= 0\n")
		if !hasOrderedVisits(u, 1, 0, true) {
			t.Fatalf("expected known (1,0) exhaustion path for iter(fetch()), paths=%+v", u.Paths)
		}
		seq := one(t, "test_rep.py", "def test_seq():\n    items = iter(fetch())\n    for i in items:\n        assert i >= 0\n    for j in items:\n        assert j >= 0\n")
		if hasOrderedVisits(seq, 0, 1, false) {
			t.Fatalf("single-pass iterator must not allow (0,1) reverse transition, paths=%+v", seq.Paths)
		}
	})

	t.Run("shadowed_iter_withholds_inner_exhaustion", func(t *testing.T) {
		u := one(t, "test_rep.py", "def test_shadow():\n    def iter(x):\n        return x\n    items = iter(fetch())\n    for i in items:\n        for j in items:\n            assert i + j >= 0\n")
		if hasOrderedVisits(u, 1, 0, true) {
			t.Fatalf("shadowed iter (IteratorUnknown) must mark (1,0) path Unknown, paths=%+v", u.Paths)
		}
	})

	t.Run("uncertain_dynamic_withholds_contradiction_and_reverse", func(t *testing.T) {
		u := one(t, "test_rep.py", "def test_dyn():\n    items = fetch()\n    for i in items:\n        for j in items:\n            assert i + j >= 0\n")
		if hasOrderedVisits(u, 1, 0, true) {
			t.Fatalf("uncertain dynamic binding must mark (1,0) path Unknown, paths=%+v", u.Paths)
		}
		if !hasOrderedVisits(u, 1, 0, false) {
			t.Fatalf("uncertain dynamic binding must retain Unknown (1,0) path rather than proving impossibility, paths=%+v", u.Paths)
		}
		outerEmptyKnown := false
		for _, p := range u.Paths {
			if !p.Unknown && len(p.Visits) == 1 && p.Visits[0].Loop == u.Loops[0] && p.Visits[0].Iterations == 0 {
				outerEmptyKnown = true
			}
		}
		if !outerEmptyKnown {
			t.Fatalf("uncertain dynamic binding must keep known outer 0-iteration path, paths=%+v", u.Paths)
		}
		seq := one(t, "test_rep.py", "def test_seq_dyn():\n    items = fetch()\n    for i in items:\n        assert i >= 0\n    for j in items:\n        assert j >= 0\n")
		if hasOrderedVisits(seq, 0, 1, true) {
			t.Fatalf("uncertain dynamic binding must mark (0,1) reverse path Unknown, paths=%+v", seq.Paths)
		}
		if !hasOrderedVisits(seq, 0, 1, false) {
			t.Fatalf("uncertain dynamic binding must retain Unknown (0,1) path rather than proving impossibility, paths=%+v", seq.Paths)
		}
	})

	t.Run("repeatable_sequence_has_no_empty_path", func(t *testing.T) {
		u := one(t, "test_rep.py", "def test_lit():\n    items = [1, 2]\n    for i in items:\n        for j in items:\n            assert i + j >= 0\n")
		if hasOrderedVisits(u, 1, 0, false) {
			t.Fatalf("repeatable sequence literal must not fork (1,0) path, paths=%+v", u.Paths)
		}
	})
}
