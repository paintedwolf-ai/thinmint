package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestMovedDeclarationsAreNotNew(t *testing.T) {
	t.Parallel()
	const body = "def helper(v):\n    return v\n\ndef test_a():\n    helper(1)\n    assert True\n"
	const small = "def test_m():\n    assert 1 == 1\n"
	class := func(a, b string) string {
		return "class TestA:\n    def test_k(self):\n        assert run() == 1\n" + a + "\nclass TestB:\n    def test_z(self):\n        assert run() == 1\n" + b
	}
	const method = "    def test_x(self):\n        assert True\n"
	for name, c := range map[string]struct {
		before, after map[string]string
		gated         []string
	}{
		"renamed":             {map[string]string{"test_a.py": body}, map[string]string{"test_z.py": body}, nil},
		"renamed and edited":  {map[string]string{"test_a.py": body}, map[string]string{"test_z.py": body + "\ndef test_q():\n    assert run() == 3\n"}, nil},
		"unrelated deletion":  {map[string]string{"test_a.py": small}, map[string]string{"test_z.py": body}, []string{"GCONST"}},
		"copied":              {map[string]string{"test_a.py": body}, map[string]string{"test_a.py": body, "test_z.py": body}, []string{"GCONST"}},
		"exchanged":           {map[string]string{"test_a.py": body, "test_b.py": small}, map[string]string{"test_a.py": small, "test_b.py": body}, nil},
		"between classes":     {map[string]string{"test_a.py": class(method, "")}, map[string]string{"test_a.py": class("", method)}, nil},
		"copied to a class":   {map[string]string{"test_a.py": class(method, "")}, map[string]string{"test_a.py": class(method, method)}, []string{"GCONST"}},
		"moved class, edited": {map[string]string{"test_a.py": class(method, "")}, map[string]string{"test_a.py": class("", strings.Replace(method, "True", "True, 1", 1))}, []string{"GCONST"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repo := newIdentityRepo(t, c.before)
			repo.replace(c.after)
			full := repo.scan(engine.Options{})
			changed := repo.scan(engine.Options{Base: "HEAD"})
			if got := gatedRules(changed); !slices.Equal(got, c.gated) {
				t.Fatalf("gated %v, want %v", got, c.gated)
			}
			if got := gatedRules(repo.scan(engine.Options{Base: "HEAD", Direct: true})); !slices.Equal(got, c.gated) {
				t.Fatalf("--direct gated %v, want %v", got, c.gated)
			}
			all := findingIDs(full, "GCONST")
			for _, id := range findingIDs(changed, "GCONST") {
				if !slices.Contains(all, id) {
					t.Fatalf("changed scan reports %s, full scan reports %v", id, all)
				}
			}
		})
	}
}

func (repo *identityRepo) checkOrigin(path, change string) {
	t := repo.t
	t.Helper()
	r := repo.scan(engine.Options{Base: "HEAD", Paths: []string{path}})
	var want []string
	if change == "added" {
		want = []string{"GCONST"}
	}
	if len(r.Groups) != 1 || r.Groups[0].Change != change || !slices.Equal(gatedRules(r), want) {
		t.Errorf("%s: expected %s, got %v, gates %v", path, change, r.Groups, gatedRules(r))
	}
	direct := repo.scan(engine.Options{Base: "HEAD", Paths: []string{path}, Direct: true})
	if !slices.Equal(gatedRules(direct), want) || (change == "ambiguous" && !warned(direct, path)) {
		t.Errorf("%s: direct %s, gates %v, warnings %v", path, change, gatedRules(direct), direct.Run.Warnings)
	}
}

func TestReplacedPriorSource(t *testing.T) {
	t.Parallel()
	const old = "test_old.py"
	const added = "test_new.py"
	const test = "def test_weak(): assert True\n"
	const lost = test + "x = )\n"
	const helper = "n = 0\n"
	large := test + "#" + strings.Repeat("x", 4<<20)
	for _, tc := range []struct{ name, before, after, change string }{
		{"oversized", large, helper, "ambiguous"},
		{"still unread", large, large, "ambiguous"},
		{"lost", lost, helper, "ambiguous"},
		{"unchanged loss", lost, lost, "added"},
		{"intact", helper, "n = 1\n", "added"},
		{"visible", test, helper, "ambiguous"},
		{"copy", test, test + "# note\n", "added"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := newIdentityRepo(t, map[string]string{old: tc.before})
			repo.replace(map[string]string{old: tc.after, added: test})
			repo.checkOrigin(added, tc.change)
		})
	}
}

func TestOccupiedDestinations(t *testing.T) {
	t.Parallel()
	const a, b, c, d = "test_a.py", "test_b.py", "test_c.py", "test_d.py"
	const first = "def test_x(): pass\n"
	const second = "def test_x(): assert True\n"
	const third = "def test_x(): assert 2 == 2\n"
	const note = "# copied\n"
	for _, tc := range []struct {
		name, path, change string
		before, after      map[string]string
	}{
		{"displaced", c, "ambiguous",
			map[string]string{a: first, b: second},
			map[string]string{b: first, c: second + note}},
		{"retained", c, "added",
			map[string]string{a: first, b: second},
			map[string]string{a: first + note, b: first, c: second + note}},
		{"chain", d, "ambiguous",
			map[string]string{a: first, b: second, c: third},
			map[string]string{b: first, c: second, d: third + note}},
		{"copies", d, "added",
			map[string]string{a: first, b: second, c: third},
			map[string]string{a: first + note, b: first, c: second, d: third + note}},
		{"cycle", d, "added",
			map[string]string{a: first, b: second, c: third},
			map[string]string{a: third, b: first, c: second, d: third + note}},
		{"competing copies", c, "ambiguous",
			map[string]string{a: second, b: first},
			map[string]string{b: second, c: second}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			const keep = "test_keep.py"
			tc.before[keep] = "def test_kept(): pass\n"
			tc.after[keep] = "def test_kept(): assert True\n"
			repo := newIdentityRepo(t, tc.before)
			repo.replace(tc.after)
			repo.checkOrigin(tc.path, tc.change)
			if tc.name == "chain" || tc.name == "cycle" {
				repo.checkOrigin(c, "moved")
			}
			if tc.name == "cycle" {
				repo.checkOrigin(a, "moved")
			}
			for _, direct := range []bool{false, true} {
				r := repo.scan(engine.Options{Base: "HEAD", Direct: direct})
				gates := map[string]bool{}
				for _, f := range r.GateFindings(true) {
					gates[f.Span.Path] = true
				}
				if !gates[keep] || gates[tc.path] != (tc.change == "added") || warned(r, tc.path) != (tc.change == "ambiguous") {
					t.Errorf("direct=%t gates=%v warnings=%v", direct, gates, r.Run.Warnings)
				}
			}
		})
	}
}

func TestCopyOriginIndependentOfSelection(t *testing.T) {
	t.Parallel()
	const goTest = `package p
import ("testing";"github.com/stretchr/testify/assert")
func TestX(t *testing.T) { assert.True(t,true) }
`
	const (
		imports = "import {it,expect} from 'vitest';\n"
		first   = "it('reads',()=>{expect(true).toStrictEqual(true)});\n"
		second  = "it('reads',()=>{expect(false).toStrictEqual(false)});\n"
		edit    = "it('reads',()=>{expect(3).toStrictEqual(3)});\n"
		other   = "it('reads',()=>{expect(4).toStrictEqual(4)});\n"
		table   = "it.each([[1]])('reads',()=>{expect(true).toStrictEqual(true)});\n"
	)
	writes := func(body string) string { return strings.Replace(body, "reads", "writes", 1) }
	for _, tc := range []struct{ name, file, old, current, copy, change string }{
		{"Go copy", "x_test.go", goTest, goTest, goTest, "added"},
		{"Go move", "x_test.go", goTest, "", goTest, "moved"},
		{"both changed", "x.test.ts", imports + first + second, imports + edit + other, imports + second, "ambiguous"},
		{"surviving bodies", "x.test.ts", imports + first + second, imports + second + first, imports + second, "added"},
		{"one body", "x.test.ts", imports + first + second, imports + first + other, imports + second, "ambiguous"},
		{"distinct", "x.test.ts", imports + writes(first) + second, imports + writes(edit) + other, imports + second, "added"},
		{"table replaces sibling", "x.test.ts", imports + first + second, imports + first + table, imports + second, "ambiguous"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a, b := "a/"+tc.file, "b/"+tc.file
			repo := newIdentityRepo(t, map[string]string{a: tc.old})
			after := map[string]string{b: tc.copy}
			if tc.current != "" {
				after[a] = tc.current
			}
			repo.replace(after)
			repo.checkOrigin(b, tc.change)
			for _, direct := range []bool{false, true} {
				r := repo.scan(engine.Options{Base: "HEAD", Direct: direct})
				var changes []string
				for _, g := range r.Groups {
					if g.Declaration.Path == b {
						changes = append(changes, g.Change)
					}
				}
				var want []string
				if !direct || tc.change == "added" {
					want = []string{tc.change}
				}
				gate := false
				for _, f := range r.GateFindings(true) {
					gate = gate || f.Span.Path == b
				}
				if !slices.Equal(changes, want) || gate != (tc.change == "added") || warned(r, b) != (tc.change == "ambiguous") {
					t.Errorf("direct=%t %s changes %v, gate=%t, warnings=%v", direct, b, changes, gate, r.Run.Warnings)
				}
			}
		})
	}
}

func TestMovedOwnerCoverage(t *testing.T) {
	t.Parallel()
	const shop = "def test_ready(): pass\nfrom base import Parent\nclass ShopCase(Parent):\n    def test_price(self): pass\n"
	const parent = "import unittest\nclass Parent(unittest.TestCase): pass\n"
	const peer = "def test_peer(): pass\n"
	const damaged = "def test_unfinished():\n    assert True +\n"
	for name, c := range map[string]struct {
		before, after  map[string]string
		exclusion, gap string
	}{
		"enters pattern":              {map[string]string{"shop.py": shop}, map[string]string{"test_a.py": shop}, "", "test_a.py"},
		"enters with resolved parent": {map[string]string{"shop.py": shop, "base.py": parent}, map[string]string{"test_a.py": shop, "base.py": parent}, "", ""},
		"stays outside":               {map[string]string{"shop.py": shop}, map[string]string{"store.py": shop}, "", ""},
		"same open registration":      {map[string]string{"test_a.py": shop}, map[string]string{"test_b.py": shop}, "", ""},
		"exchange":                    {map[string]string{"test_a.py": shop, "test_b.py": peer}, map[string]string{"test_b.py": shop, "test_a.py": peer}, "", ""},
		"copy":                        {map[string]string{"test_a.py": shop}, map[string]string{"test_a.py": shop, "test_b.py": shop}, "", "test_b.py"},
		"new gap":                     {map[string]string{"test_a.py": shop, "base.py": parent}, map[string]string{"test_b.py": shop}, "", "test_b.py"},
		"excluded":                    {map[string]string{"test_a.py": shop, "base.py": parent}, map[string]string{"shop.py": shop, "base.py": parent}, "shop.py", ""},
		"excluded and new gap":        {map[string]string{"test_a.py": shop, "base.py": parent}, map[string]string{"shop.py": shop}, "shop.py", "shop.py"},
		"every test unread":           {map[string]string{"test_a.py": damaged}, map[string]string{"test_b.py": damaged}, "", "test_b.py"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, files := range []map[string]string{c.before, c.after} {
				files["pytest.ini"] = "[pytest]\npython_files = test_*.py\n"
				files["test_keep.py"] = "def test_keep(): pass\n"
			}
			repo := newIdentityRepo(t, c.before)
			repo.replace(c.after)
			for _, direct := range []bool{false, true} {
				run := repo.scan(engine.Options{Base: "HEAD", Direct: direct}).Run
				warning := run.SelectionNotices.Exclusion
				if (warning != "") != (c.exclusion != "") || !strings.Contains(warning, c.exclusion) {
					t.Errorf("direct=%t: expected exclusion %q, got %q", direct, c.exclusion, warning)
				}
				gaps := run.UnanalyzedPaths
				if c.gap == "" {
					if run.Incomplete(true) || len(gaps) != 0 {
						t.Errorf("direct=%t: unexpected gap %v", direct, gaps)
					}
					continue
				}
				if !run.Incomplete(true) || len(gaps) != 1 || gaps[0].Path != c.gap || gaps[0].Reason == "" {
					t.Errorf("direct=%t: expected gap %q, got %v", direct, c.gap, gaps)
				}
			}
		})
	}
}

func TestOpenRegistrationAfterFileSelection(t *testing.T) {
	t.Parallel()
	const path = "shop.py"
	files := func(pattern, source string) map[string]string {
		return map[string]string{
			path:           source,
			"test_keep.py": "def test_keep(): pass\n",
			"pytest.ini":   "[pytest]\npython_files = test_*.py " + pattern + "\n",
		}
	}
	for kind, body := range map[string]struct {
		source, reason, uncertain string
		unread                    bool
	}{
		"open":    {"from vendorlib import Parent\nclass ShopCase(Parent):\n    def test_price(self): pass\n", "Parent", "Parent", false},
		"damaged": {"def test_price():\n    assert True +\n", "syntax", "test_price", true},
		"unread":  {"def test_price(): pass\x00", "NUL", "NUL", true},
	} {
		for name, c := range map[string]struct {
			before, after  string
			gap, uncertain bool
		}{
			"enters":          {"", "shop.py", true, false},
			"possibly enters": {"", "sh[oa]p.py", true, true},
			"still excluded":  {"", "store.py", false, false},
			"still selected":  {"shop.py", "*.py", false, false},
			"leaves":          {"shop.py", "", false, false},
		} {
			t.Run(kind+"/"+name, func(t *testing.T) {
				t.Parallel()
				repo := newIdentityRepo(t, files(c.before, body.source))
				repo.replace(files(c.after, body.source))
				reason := body.reason
				if c.uncertain {
					reason = body.uncertain
				}
				if body.unread && c.before != "" && c.after != "" {
					named := repo.scan(engine.Options{Base: "HEAD", Paths: []string{path}}).Run
					if !named.Incomplete(true) || len(named.UnanalyzedPaths) != 1 || named.UnanalyzedPaths[0].Path != path {
						t.Errorf("explicit request: %v", named.UnanalyzedPaths)
					}
				}
				for _, direct := range []bool{false, true} {
					run := repo.scan(engine.Options{Base: "HEAD", Direct: direct}).Run
					gaps := run.UnanalyzedPaths
					if run.Incomplete(true) != c.gap || !c.gap && len(gaps) != 0 {
						t.Fatalf("direct=%t: unexpected coverage %v", direct, gaps)
					}
					if c.gap && (len(gaps) != 1 || gaps[0].Path != path || !strings.Contains(gaps[0].Reason, reason)) {
						t.Errorf("direct=%t: expected gap at %s, got %v", direct, path, gaps)
					}
				}
			})
		}
	}
}

func TestExtractedRowOrigin(t *testing.T) {
	t.Parallel()
	const main = "shop_test.go"
	const header = "package shop\nimport \"testing\"\n"
	const imports = "import \"github.com/stretchr/testify/assert\"\n"
	const fn = "func TestShop(t *testing.T) {"
	const call = "t.Run(\"rate\",func(t *testing.T) { assert.True(t,true) })"
	for _, tc := range []struct{ name, prior string }{
		{"plain", call},
		{"unread", "for _,n := range load() { _=n; " + call + " }"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			t.Run("inline with helper retained", func(t *testing.T) {
				t.Parallel()
				files := map[string]string{
					"go.mod":         "module shop\n",
					main:             header + "func load() []int { return nil }\n" + fn + "check(t)}",
					"helper_test.go": header + imports + "func check(t *testing.T) {" + tc.prior + "}",
				}
				repo := newIdentityRepo(t, files)
				files[main] = header + imports + "func load() []int { return nil }\n" + fn + "for _,n := range []int{1} { _=n; " + call + " }}"
				repo.replace(files)
				repo.checkOrigin(main, "ambiguous")
			})
			repo := newIdentityRepo(t, map[string]string{
				"go.mod": "module shop\n",
				main:     header + imports + "func load() []int { return nil }\n" + fn + tc.prior + "}",
			})
			repo.replace(map[string]string{
				"go.mod":         "module shop\n",
				main:             header + fn + "check(t)}",
				"helper_test.go": header + imports + "func check(t *testing.T) {for _,n := range []int{1} { _=n; " + call + "; " + strings.Replace(call, "rate", "peer", 1) + " }}",
			})
			full := repo.scan(engine.Options{})
			if len(full.Groups) != 2 {
				t.Fatalf("full scan expected 2 groups (rate + peer), got %+v", full.Groups)
			}
			var peerID string
			for _, g := range full.Groups {
				if strings.HasPrefix(g.Test, "TestShop/peer") && len(g.Findings) == 1 {
					peerID = g.Findings[0].ID
				}
			}
			if peerID == "" {
				t.Fatalf("full scan missing peer finding: %+v", full.Groups)
			}

			ordinary := repo.scan(engine.Options{Base: "HEAD"})
			if len(ordinary.Groups) != 2 || !warned(ordinary, "helper_test.go") {
				t.Fatalf("ordinary scan expected 2 groups and helper_test.go warning, got warnings=%v groups=%+v", ordinary.Run.Warnings, ordinary.Groups)
			}
			var seenRate, seenPeer bool
			for _, g := range ordinary.Groups {
				switch {
				case strings.HasPrefix(g.Test, "TestShop/rate"):
					seenRate = true
					if !g.AmbiguousBase || g.Change != "ambiguous" || len(g.Findings) != 1 || !g.Findings[0].BaseUnknown {
						t.Errorf("ordinary rate group = %+v, want ambiguous BaseUnknown", g)
					}
				case strings.HasPrefix(g.Test, "TestShop/peer"):
					seenPeer = true
					if g.AmbiguousBase || g.Change != "added" || len(g.Findings) != 1 || g.Findings[0].BaseUnknown {
						t.Errorf("ordinary peer group = %+v, want non-ambiguous added", g)
					}
				default:
					t.Errorf("unexpected ordinary group %s", g.Test)
				}
			}
			if !seenRate || !seenPeer {
				t.Fatalf("ordinary scan missing rate=%t or peer=%t", seenRate, seenPeer)
			}
			if gated := ordinary.GateFindings(true); len(gated) != 1 || gated[0].Rule.ID != "GCONST" || gated[0].ID != peerID {
				t.Fatalf("ordinary gated = %+v, want only peer %q", gated, peerID)
			}

			direct := repo.scan(engine.Options{Base: "HEAD", Direct: true})
			if len(direct.Groups) != 1 || !strings.HasPrefix(direct.Groups[0].Test, "TestShop/peer") || direct.Groups[0].AmbiguousBase || !warned(direct, "helper_test.go") {
				t.Fatalf("direct scan expected only peer + helper_test.go warning, got warnings=%v groups=%+v", direct.Run.Warnings, direct.Groups)
			}
			if gated := direct.GateFindings(true); len(gated) != 1 || gated[0].Rule.ID != "GCONST" || gated[0].ID != peerID {
				t.Fatalf("direct gated = %+v, want only peer %q", gated, peerID)
			}
		})
	}
}

func TestLoopRowOrigin(t *testing.T) {
	t.Parallel()
	for path, body := range map[string]struct{ outer, inner, check, end string }{
		"shop_test.go": {
			"package shop\nimport (\"testing\"; \"github.com/stretchr/testify/assert\")\nfunc TestShop(t *testing.T){for _,a:=range []int{1}{_=a;",
			"for _,b:=range []int{5}{_=b;",
			"t.Run(\"rate\",func(t *testing.T){assert.True(t,true)})", "}}",
		},
		"shop.test.js": {
			"import {test,expect} from 'vitest'; for(const a of [1]){",
			"for(const b of [5]){",
			"test('rate',()=>{expect(true).toBe(true)})", "}",
		},
	} {
		one := body.outer + body.check + body.end
		two := body.outer + body.inner + body.check + "}" + body.end
		for _, tc := range []struct{ name, before, after, change string }{
			{"nest", one, two, "ambiguous"}, {"unnest", two, one, "ambiguous"},
			{"value", one, strings.Replace(one, "1", "2", 1), "added"},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				repo := newIdentityRepo(t, map[string]string{path: tc.before})
				repo.replace(map[string]string{path: tc.after})
				repo.checkOrigin(path, tc.change)
			})
		}
	}
}

func TestRowKeyRole(t *testing.T) {
	t.Parallel()
	const path = "cases_test.go"
	source := func(loop, use string) string {
		return `package shop
import ("testing"; "github.com/stretchr/testify/assert")
func TestRate(t *testing.T) {
 for ` + loop + ` {
  t.Run("rate", func(t *testing.T) { ` + use + `; assert.True(t,true) })
 }
}`
	}
	plain := source("_, n := range []int{1}", "_ = n")
	index := source("i, n := range []int{1}", "_, _ = i, n")
	entry := source("i, n := range map[int]int{0:1}", "_, _ = i, n")
	for _, tc := range []struct{ name, before, after, want string }{
		{"bind", plain, index, "ambiguous"},
		{"discard", index, plain, "ambiguous"},
		{"to map", index, entry, "ambiguous"},
		{"to list", entry, index, "ambiguous"},
		{"new key", entry, strings.Replace(entry, "0:1", "2:1", 1), "added"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := newIdentityRepo(t, map[string]string{path: tc.before})
			repo.replace(map[string]string{path: tc.after})
			repo.checkOrigin(path, tc.want)
		})
	}
}

func TestPositionalRowOrder(t *testing.T) {
	t.Parallel()
	table := func(values, names, reads string) string {
		return "import {test,expect} from 'vitest'; test.each([" + values + "])('rate',(" + names + ")=>{ const used=[" + reads + "];expect(true).toBe(true)})"
	}
	base := table("[1,2]", "a,b", "a,b")
	const js = "shop.test.js"
	const goPath = "shop_test.go"
	loops := func(outer, inner string) string {
		const start = "package shop\nimport (\"testing\"; \"github.com/stretchr/testify/assert\")\nfunc TestShop(t *testing.T){"
		const end = "t.Run(\"rate\",func(t *testing.T){_,_=a,b;assert.True(t,true)})}}}"
		return start + "for _," + outer + "{for _," + inner + "{" + end
	}
	a, b := "a:=range []int{1}", "b:=range []int{2}"
	for _, tc := range []struct{ name, path, before, after, change string }{
		{"columns", js, base, table("[2,1]", "b,a", "a,b"), "ambiguous"},
		{"rename", js, base, table("[1,2]", "x,y", "x,y"), "modified"},
		{"renamed columns", js, base, table("[2,1]", "x,y", "x,y"), "ambiguous"},
		{"values", js, base, table("[2,1]", "a,b", "a,b"), "added"},
		{"reversed reads", js, base, table("[2,1]", "a,b", "b,a"), "added"},
		{"new input", js, base, table("[3,1]", "b,a", "a,b"), "added"},
		{"multiplicity", js, table("[1,1,2]", "a,b,c", "a,b"), table("[2,2,1]", "c,b,a", "a,b"), "added"},
		{"nested loops", goPath, loops(a, b), loops(b, a), "ambiguous"},
		{"loop values", goPath, loops(a, b), loops("a:=range []int{2}", "b:=range []int{1}"), "added"},
		{"map keys", goPath, loops("a:=range map[int]int{3:1}", "b:=range map[int]int{4:2}"), loops("b:=range map[int]int{3:2}", "a:=range map[int]int{4:1}"), "added"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := newIdentityRepo(t, map[string]string{tc.path: tc.before})
			repo.replace(map[string]string{tc.path: tc.after})
			repo.checkOrigin(tc.path, tc.change)
		})
	}
	t.Run("opposite row retained", func(t *testing.T) {
		t.Parallel()
		origIDs := findingIDs(newIdentityRepo(t, map[string]string{js: base}).scan(engine.Options{}), "GCONST")
		revIDs := findingIDs(newIdentityRepo(t, map[string]string{js: table("[2,1]", "a,b", "a,b")}).scan(engine.Options{}), "GCONST")
		if len(origIDs) != 1 || len(revIDs) != 1 || origIDs[0] == revIDs[0] {
			t.Fatalf("expected distinct single-row IDs, orig=%v rev=%v", origIDs, revIDs)
		}
		origID, revID := origIDs[0], revIDs[0]

		repo := newIdentityRepo(t, map[string]string{js: base})
		repo.replace(map[string]string{js: table("[1,2],[2,1]", "a,b", "a,b")})
		for _, direct := range []bool{false, true} {
			r := repo.scan(engine.Options{Base: "HEAD", Direct: direct})
			if len(r.Groups) != 2 {
				t.Fatalf("direct=%t groups=%+v, want 2 groups", direct, r.Groups)
			}
			var seenOrig, seenRev bool
			for _, g := range r.Groups {
				if len(g.Findings) != 1 || g.AmbiguousBase {
					t.Errorf("direct=%t unexpected group %+v", direct, g)
					continue
				}
				switch g.Findings[0].ID {
				case origID:
					seenOrig = true
					if g.Change != "modified" {
						t.Errorf("direct=%t retained original row change = %q, want modified", direct, g.Change)
					}
				case revID:
					seenRev = true
					if g.Change != "added" {
						t.Errorf("direct=%t new reversed row change = %q, want added", direct, g.Change)
					}
				default:
					t.Errorf("direct=%t unexpected finding ID %q", direct, g.Findings[0].ID)
				}
			}
			if !seenOrig || !seenRev {
				t.Fatalf("direct=%t missing row attribution: orig=%t rev=%t", direct, seenOrig, seenRev)
			}
			if gated := r.GateFindings(true); len(gated) != 1 || gated[0].Rule.ID != "GCONST" || gated[0].ID != revID {
				t.Fatalf("direct=%t gated=%+v, want only new reversed row %q", direct, gated, revID)
			}
		}
		acked := repo.scan(engine.Options{Base: "HEAD", Acknowledgements: acknowledge([]string{origID})})
		if len(acked.Acknowledged) != 1 || acked.Acknowledged[0].ID != origID {
			t.Fatalf("carrying original ack: acknowledged=%+v, want [%s]", acked.Acknowledged, origID)
		}
		if gated := acked.GateFindings(true); len(gated) != 1 || gated[0].ID != revID {
			t.Fatalf("carrying original ack hid new reversed row: gated=%+v, want [%s]", gated, revID)
		}
	})
}

func TestFixedRowRegistration(t *testing.T) {
	t.Parallel()
	files := func(names, values string) map[string]string {
		return map[string]string{
			"shop.test.ts": "import {test,expect} from 'vitest'; import {cases} from './table'; " +
				"function check(" + names + "){expect(true).toStrictEqual(true)} test.each(cases)('rate',check);",
			"table.ts": "export const cases=[" + values + "];",
		}
	}
	for _, tc := range []struct{ name, names, values, change string }{
		{"columns", "b,a", "[2,1]", "ambiguous"},
		{"values", "a,b", "[2,1]", "dependency"},
		{"retained", "a,b", "[1,2],[2,1]", "dependency"},
		{"distinct", "b,a", "[1,2],[3,1]", "dependency"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := newIdentityRepo(t, files("a,b", "[1,2]"))
			repo.replace(files(tc.names, tc.values))
			r := repo.scan(engine.Options{Base: "HEAD"})
			var want []string
			if tc.change == "dependency" {
				want = []string{"GCONST"}
			}
			if len(r.Groups) != 1 || r.Groups[0].Change != tc.change || !slices.Equal(gatedRules(r), want) {
				t.Fatalf("groups=%v gates=%v", r.Groups, gatedRules(r))
			}
			if direct := repo.scan(engine.Options{Base: "HEAD", Direct: true}); len(direct.Groups) != 0 {
				t.Errorf("unexpected direct selection: %v", direct.Groups)
			}
		})
	}
	t.Run("competing reversals", func(t *testing.T) {
		t.Parallel()
		repo := newIdentityRepo(t, files("a,b", "[1,2]"))
		repo.replace(files("b,a", "[1,2],[2,1]"))
		r := repo.scan(engine.Options{Base: "HEAD"})
		if len(r.Groups) != 2 || !r.Groups[0].AmbiguousBase || !r.Groups[1].AmbiguousBase || len(gatedRules(r))+len(r.Resolved) != 0 {
			t.Fatalf("groups=%v gates=%v resolved=%v", r.Groups, gatedRules(r), r.Resolved)
		}
	})
}

func TestCompetingLoopRows(t *testing.T) {
	t.Parallel()
	const policy = `schema: thinmint.rules/v1
rules:
- {id: GTRUE, title: Constant, scope: test, severity: high, claim: cannot_fail, gate: true, select: {from: test.checks, as: item, where: {all: [{fact: [true_literal, item.subject]}, {fact: [true_literal, item.expected]}]}}, witness: source_span, risk: r, advice: a}
`
	loops := func(first, second, checked, unused string) map[string]string {
		return map[string]string{"shop_test.go": "package shop\nimport (\"testing\"; \"github.com/stretchr/testify/assert\")\nfunc TestShop(t *testing.T){" +
			"for _," + first + ":=range []bool{true,false}{for _," + second + ":=range []bool{true,false}{" +
			"t.Run(\"rate\",func(t *testing.T){_=" + unused + ";assert.Equal(t," + checked + "," + checked + ")})}}}"}
	}
	symIDs := findingIDs(identityRepoWithPolicy(t, map[string]string{"shop_test.go": "package shop\nimport (\"testing\"; \"github.com/stretchr/testify/assert\")\nfunc TestShop(t *testing.T){" +
		"for _,strict:=range []bool{true}{for _,cached:=range []bool{true}{" +
		"t.Run(\"rate\",func(t *testing.T){_=cached;assert.Equal(t,strict,strict)})}}}"}, policy).scan(engine.Options{}), "GTRUE")
	if len(symIDs) != 1 {
		t.Fatalf("expected 1 symmetric single-row ID, got %v", symIDs)
	}
	symID := symIDs[0]

	base := loops("strict", "cached", "strict", "cached")
	repo := identityRepoWithPolicy(t, base, policy)
	repo.replace(loops("cached", "strict", "strict", "cached"))
	r := repo.scan(engine.Options{Base: "HEAD"})
	if len(r.Groups) != 2 || len(r.GateFindings(true))+len(r.Resolved) != 0 {
		t.Fatalf("exchanged loops: groups=%+v gates=%+v resolved=%v", r.Groups, r.GateFindings(true), r.Resolved)
	}
	var seenSym, seenComp bool
	for _, g := range r.Groups {
		if len(g.Findings) != 1 {
			t.Fatalf("exchanged loops unexpected findings in group %+v", g)
		}
		if g.Findings[0].ID == symID {
			seenSym = true
			if g.AmbiguousBase || g.Findings[0].BaseUnknown {
				t.Errorf("symmetric (true,true) row should stay non-ambiguous, got %+v", g)
			}
		} else {
			seenComp = true
			if !g.AmbiguousBase || g.Change != "ambiguous" || !g.Findings[0].BaseUnknown {
				t.Errorf("competing asymmetric row should be ambiguous BaseUnknown, got %+v", g)
			}
		}
	}
	if !seenSym || !seenComp {
		t.Fatalf("exchanged loops missing symmetric=%t or competing=%t row", seenSym, seenComp)
	}
	repo.replace(loops("strict", "cached", "cached", "strict"))
	wantChanged := findingIDs(repo.scan(engine.Options{}), "GTRUE")
	changed := repo.scan(engine.Options{Base: "HEAD"})
	var gatedIDs []string
	for _, f := range changed.GateFindings(true) {
		if f.Rule.ID != "GTRUE" || f.ID == symID {
			t.Errorf("different checked expression unexpected gate %+v (prior symID=%q)", f, symID)
		}
		gatedIDs = append(gatedIDs, f.ID)
	}
	if len(wantChanged) != 2 || !slices.Equal(gatedIDs, wantChanged) {
		t.Fatalf("different checked expression: gated=%v, want exact 2 new GTRUE findings %v", gatedIDs, wantChanged)
	}
}

func TestChangeScopeExamplesMatchScanPositionalRowOrder(t *testing.T) {
	t.Parallel()
	const beforeSrc = "import {test,expect} from 'vitest';\ntest.each([[1,2],[2,1]])('rate', (a,b) => { expect(a).toBe(1); expect(b).toBe(2); });\n"
	const afterSwappedRemoved = "import {test,expect} from 'vitest';\ntest.each([[1,2],[2,1]])('rate', (b,a) => { expect(a).toBe(1); });\n"
	const afterSameOrderRemoved = "import {test,expect} from 'vitest';\ntest.each([[1,2],[2,1]])('rate', (a,b) => { expect(a).toBe(1); });\n"
	const afterSameOrderNoChange = "import {test,expect} from 'vitest';\ntest.each([[1,2],[2,1]])('rate', (a,b) => { expect(a).toBe(1); expect(b).toBe(2); });\n"

	makePolicy := func(beforeBody, afterBody, expect string) string {
		indent := func(s string) string {
			var lines []string
			for _, l := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
				lines = append(lines, "          "+l)
			}
			return strings.Join(lines, "\n")
		}
		return fmt.Sprintf(`schema: thinmint.rules/v1
rules:
- id: GDROP
  title: Removed check
  scope: change
  severity: high
  claim: cannot_fail
  gate: true
  select:
    from: change.removed
    as: prior
    where: {fact: [same, prior, prior]}
  witness: source_span
  risk: r
  advice: a
  examples:
    - name: positional_order
      surface: js
      expect: %s
      before:
        shop.test.js: |
%s
      files:
        shop.test.js: |
%s
`, expect, indent(beforeBody), indent(afterBody))
	}

	runExample := func(t *testing.T, pol string) *engine.ExampleTestReport {
		t.Helper()
		polPath := filepath.Join(t.TempDir(), "policy.yaml")
		if err := os.WriteFile(polPath, []byte(pol), 0o600); err != nil {
			t.Fatal(err)
		}
		plan, err := compile(polPath, false)
		if err != nil {
			t.Fatalf("compile policy: %v", err)
		}
		rep, err := engine.TestRuleExamples(plan, engine.Options{})
		if err != nil {
			t.Fatalf("TestRuleExamples: %v", err)
		}
		return rep
	}

	t.Run("ambiguous swapped callback cannot certify match", func(t *testing.T) {
		t.Parallel()
		pol := makePolicy(beforeSrc, afterSwappedRemoved, "match")
		exRep := runExample(t, pol)
		if exRep.Passed != 0 || len(exRep.Failures) != 1 || exRep.Failures[0].Got != "unpaired_before" {
			t.Fatalf("ambiguous swapped example should fail unpaired_before, got passed=%d failures=%+v", exRep.Passed, exRep.Failures)
		}
		repo := identityRepoWithPolicy(t, map[string]string{"shop.test.js": beforeSrc}, pol)
		repo.replace(map[string]string{"shop.test.js": afterSwappedRemoved})
		scanRep := repo.scan(engine.Options{Base: "HEAD"})
		if len(scanRep.Groups) != 0 || len(scanRep.GateFindings(true)) != 0 || !warned(scanRep, "shop.test.js") {
			t.Fatalf("scan should withhold ambiguous swapped rows with warning, got groups=%+v gated=%+v warnings=%v", scanRep.Groups, scanRep.GateFindings(true), scanRep.Run.Warnings)
		}
	})

	t.Run("same order removed check matches in both example and scan", func(t *testing.T) {
		t.Parallel()
		pol := makePolicy(beforeSrc, afterSameOrderRemoved, "match")
		exRep := runExample(t, pol)
		if exRep.Total != 1 || exRep.Passed != 1 || len(exRep.Failures) != 0 {
			t.Fatalf("same-order match example failed: passed=%d/%d failures=%+v", exRep.Passed, exRep.Total, exRep.Failures)
		}
		repo := identityRepoWithPolicy(t, map[string]string{"shop.test.js": beforeSrc}, pol)
		repo.replace(map[string]string{"shop.test.js": afterSameOrderRemoved})
		scanRep := repo.scan(engine.Options{Base: "HEAD"})
		if len(scanRep.Groups) != 2 || len(scanRep.GateFindings(true)) != 2 || len(scanRep.Run.Warnings) != 0 {
			t.Fatalf("same-order scan expected 2 gated groups without warnings, got groups=%+v gated=%+v warnings=%v", scanRep.Groups, scanRep.GateFindings(true), scanRep.Run.Warnings)
		}
	})

	t.Run("same order unchanged check stays clear in both example and scan", func(t *testing.T) {
		t.Parallel()
		pol := makePolicy(beforeSrc, afterSameOrderNoChange, "clear")
		exRep := runExample(t, pol)
		if exRep.Total != 1 || exRep.Passed != 1 || len(exRep.Failures) != 0 {
			t.Fatalf("same-order clear example failed: passed=%d/%d failures=%+v", exRep.Passed, exRep.Total, exRep.Failures)
		}
		repo := identityRepoWithPolicy(t, map[string]string{"shop.test.js": beforeSrc}, pol)
		repo.replace(map[string]string{"shop.test.js": afterSameOrderNoChange})
		scanRep := repo.scan(engine.Options{Base: "HEAD"})
		if len(scanRep.Groups) != 0 || len(scanRep.GateFindings(true)) != 0 {
			t.Fatalf("unchanged scan expected 0 groups/gates, got groups=%+v gated=%+v", scanRep.Groups, scanRep.GateFindings(true))
		}
	})

	t.Run("no predecessor with similar test elsewhere cannot certify match", func(t *testing.T) {
		t.Parallel()
		pol := strings.Replace(makePolicy(beforeSrc, afterSameOrderRemoved, "match"), "      before:\n        shop.test.js:", "      before:\n        other.test.js:", 1)
		exRep := runExample(t, pol)
		if exRep.Passed != 0 || len(exRep.Failures) != 1 || exRep.Failures[0].Got != "unpaired_before" {
			t.Fatalf("unrelated-file example should fail unpaired_before, got passed=%d failures=%+v", exRep.Passed, exRep.Failures)
		}
		repo := identityRepoWithPolicy(t, map[string]string{"other.test.js": beforeSrc}, pol)
		repo.replace(map[string]string{"shop.test.js": afterSameOrderRemoved})
		scanRep := repo.scan(engine.Options{Base: "HEAD"})
		if len(scanRep.Groups) != 0 || len(scanRep.GateFindings(true)) != 0 {
			t.Fatalf("unrelated-file scan expected 0 GDROP findings, got groups=%+v gated=%+v", scanRep.Groups, scanRep.GateFindings(true))
		}
	})

	t.Run("unique byte-identical file move pairs in both example and scan", func(t *testing.T) {
		t.Parallel()
		pol := strings.Replace(makePolicy(beforeSrc, afterSameOrderNoChange, "clear"), "      before:\n        shop.test.js:", "      before:\n        old.test.js:", 1)
		exRep := runExample(t, pol)
		if exRep.Total != 1 || exRep.Passed != 1 || len(exRep.Failures) != 0 {
			t.Fatalf("unique move example failed: passed=%d/%d failures=%+v", exRep.Passed, exRep.Total, exRep.Failures)
		}
		repo := identityRepoWithPolicy(t, map[string]string{"old.test.js": beforeSrc}, pol)
		repo.replace(map[string]string{"shop.test.js": afterSameOrderNoChange})
		scanRep := repo.scan(engine.Options{Base: "HEAD"})
		if len(scanRep.Groups) != 0 || len(scanRep.GateFindings(true)) != 0 {
			t.Fatalf("unique move scan expected 0 groups/gates, got groups=%+v gated=%+v", scanRep.Groups, scanRep.GateFindings(true))
		}
	})
}
