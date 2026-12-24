package conformance_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// all lists the tests of each file in the order of the paths.
func (r *reading) all() (out []*graph.Test) {
	for _, path := range slices.Sorted(maps.Keys(r.tests)) {
		out = append(out, r.tests[path]...)
	}
	return out
}

// lowered reads the only test of a small project.
func lowered(t *testing.T, files map[string]string) *graph.Test {
	t.Helper()
	r, err := readCore(files)
	if err != nil {
		t.Fatal(err)
	}
	all := r.all()
	if len(all) != 1 {
		t.Fatalf("%d tests, and %d declarations that may be tests", len(all), r.unclassified)
	}
	return all[0]
}

func python(src string) map[string]string { return map[string]string{"test_shop.py": src} }

func golang(src string) map[string]string {
	return map[string]string{"go.mod": "module example.com/shop\n\ngo 1.22\n", "shop_test.go": "package shop\n\n" + src}
}

// clique declares helpers that all call each other.
func clique(n int, header, call string) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, header, i)
		for j := range n {
			if i != j {
				fmt.Fprintf(&b, call, j, j)
			}
		}
		b.WriteString(map[bool]string{true: "}\n\n", false: "\n"}[strings.HasPrefix(header, "func")])
	}
	return b.String()
}

func TestWorkOnManyPathsIsBounded(t *testing.T) {
	var flat strings.Builder
	flat.WriteString("def test_total(a):\n")
	for i := range 400 {
		fmt.Fprintf(&flat, "    if a.f%d():\n        assert a.g%d() == %d\n", i, i, i)
	}
	for name, files := range map[string]map[string]string{
		"go helpers":     golang("import \"testing\"\n\n" + clique(9, "func f%d(t *testing.T, n int) {\n", "\tif n > %d { f%d(t, n-1) }\n") + "func TestClique(t *testing.T) { f0(t, 9) }\n"),
		"python helpers": python(clique(9, "def f%d(n):\n", "    if n > %d:\n        f%d(n - 1)\n") + "def test_clique():\n    f0(9)\n"),
		"branches":       python(flat.String()),
	} {
		start := time.Now()
		x := lowered(t, files)
		if took := time.Since(start); took > 20*time.Second {
			t.Errorf("%s: took %v", name, took)
		}
		if len(x.Unknowns) == 0 && !slices.ContainsFunc(x.Paths, func(p *graph.Path) bool { return p.Unknown || p.Merged }) {
			t.Errorf("%s: nothing says that something was left out", name)
		}
	}
}

func TestFactsAreTheSameOnEachRun(t *testing.T) {
	src := "import pytest\n\ndef helper(x):\n    if x:\n        assert x == 1\n\n@pytest.mark.parametrize('a', [1, 2, 3])\ndef test_total(a, b):\n    c, d = b.one(), b.two()\n    helper(c)\n    with pytest.raises(ValueError):\n        b.three(d, a)\n    assert c == d\n"
	read := func() string {
		r, err := readCore(python(src))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range r.all() {
			out = append(out, facts(x))
		}
		return strings.Join(out, "\n")
	}
	first := read()
	for range 20 {
		if again := read(); again != first {
			t.Fatalf("two runs differ:\n%s\n---\n%s", first, again)
		}
	}
}

// facts writes the lists of a test in their order.
func facts(x *graph.Test) string {
	var b strings.Builder
	fmt.Fprintln(&b, x.Name, x.Dependencies, x.Reasons, x.Assumed)
	for _, v := range x.Values {
		fmt.Fprint(&b, v.Kind, v.Raw, len(v.Deps), " ")
	}
	for _, o := range x.Operations {
		fmt.Fprint(&b, o.Name, o.Line, len(o.Arguments), o.FailureExits, " ")
	}
	for _, u := range x.Unknowns {
		fmt.Fprint(&b, u.Reason, u.Site.Line, " ")
	}
	for _, p := range x.Paths {
		fmt.Fprint(&b, len(p.Steps), len(p.Checks), p.Unknown, p.Merged, " ")
	}
	return b.String()
}

func TestExpectedFailureOfWholeTest(t *testing.T) {
	for name, src := range map[string]string{
		"xfail":           "import pytest\n\n@pytest.mark.xfail(strict=True)\ndef test_total():\n    total(None)\n",
		"expectedFailure": "import unittest\n\nclass TotalTest(unittest.TestCase):\n    @unittest.expectedFailure\n    def test_total(self):\n        total(None)\n",
	} {
		x := lowered(t, python(src))
		if len(x.Checks) == 0 && len(x.Unknowns) == 0 {
			t.Errorf("%s: neither a check nor an unknown", name)
		}
	}
}

func TestClassInsideTest(t *testing.T) {
	const in = "def test_total(run):\n    class Listener:\n        def changed(self, x):\n            %s\n    run(Listener())\n    run(1)\n"
	hides := func(body string) bool {
		x := lowered(t, python(fmt.Sprintf(in, body)))
		return slices.ContainsFunc(x.Unknowns, func(u *graph.Unknown) bool { return strings.Contains(u.Reason, "class") })
	}
	if !hides("assert x == 1") {
		t.Error("a check in a class disappears")
	}
	if hides("self.x = x") {
		t.Error("a class without a check leaves the test open")
	}
}

func TestFormsOfExpectedFailure(t *testing.T) {
	const head = "import pytest\n\ndef f(n):\n    return n\n\ndef test_total():\n"
	shape := func(body string) string {
		x := lowered(t, python(head+body))
		var out []string
		for _, c := range x.Checks {
			out = append(out, c.Kind+"/"+c.Variant)
		}
		for _, r := range x.Regions {
			out = append(out, r.Kind+"/"+r.Variant)
		}
		return fmt.Sprint(out, len(x.Unknowns))
	}
	block := shape("    with pytest.raises(ValueError):\n        f(-1)\n")
	call := shape("    pytest.raises(ValueError, f, -1)\n")
	if block != call {
		t.Errorf("the same row gives %s and %s", block, call)
	}
}

func TestFailureOfProductionCodeIsNoCheck(t *testing.T) {
	shop := func(files map[string]string, path, src string) map[string]string {
		files[path] = src
		return files
	}
	for name, files := range map[string]map[string]string{
		"go":     shop(golang("import \"testing\"\n\nfunc TestTotal(t *testing.T) { Total(3) }\n"), "shop.go", "package shop\n\nfunc Total(n int) int {\n\tif n < 0 {\n\t\tpanic(\"negative\")\n\t}\n\treturn n\n}\n"),
		"python": shop(python("from shop import total\n\ndef test_total():\n    total(3)\n"), "shop.py", "def total(n):\n    if n < 0:\n        raise ValueError('negative')\n    return n\n"),
	} {
		if x := lowered(t, files); len(x.Checks) != 0 {
			t.Errorf("%s: a guard in production code is the check %s", name, x.Checks[0].Kind)
		}
	}
	x := lowered(t, golang("import \"testing\"\n\nfunc need(n int) {\n\tif n != 3 {\n\t\tpanic(\"wrong\")\n\t}\n}\n\nfunc TestTotal(t *testing.T) { need(Total(3)) }\n"))
	if len(x.Checks) != 1 {
		t.Errorf("a guard in test code gives %d checks", len(x.Checks))
	}
}

func TestAssumptionsReachTheFacts(t *testing.T) {
	marked := func(mark string) map[string]string {
		return map[string]string{"test_a.py": "import pytest\n\n\n" + mark + "def test_a():\n    assert total() == 3\n"}
	}
	if x := lowered(t, marked("@pytest.mark.slow\n")); len(x.Assumed) == 0 {
		t.Error("a plugin may act on the mark, and nothing says that none does")
	}
	if x := lowered(t, marked("")); len(x.Assumed) != 0 {
		t.Errorf("nothing marks the test, yet it assumes %v", x.Assumed)
	}
}

// What a base from outside does for an operator is not known. One in the tree is
// read.
func TestAnOperatorOfABaseFromOutsideIsAssumed(t *testing.T) {
	of := func(base string) map[string]string {
		return map[string]string{"test_a.py": "import vendor\n\n\nclass Near:\n    pass\n\n\nclass Box(" + base + "):\n    pass\n\n\ndef test_a():\n    assert Box() == 3\n"}
	}
	assumes := func(x *graph.Test) bool {
		return slices.ContainsFunc(x.Assumed, func(a graph.Assumption) bool { return a.Reason == string(resolve.OperatorPlain) })
	}
	if x := lowered(t, of("vendor.Base")); !assumes(x) || len(x.Unknowns) != 0 {
		t.Errorf("a base from outside: assumes %v, unknown %v", x.Assumed, x.Unknowns)
	}
	if x := lowered(t, of("Near")); assumes(x) {
		t.Errorf("a base in the tree: assumes %v", x.Assumed)
	}
}

func TestFactsAboutTheWholeTest(t *testing.T) {
	r, err := readCore(golang("import \"testing\"\n\nfunc TestTotal(t *testing.T) {\n\tt.Run(\"one\", func(t *testing.T) { check(t, 1) })\n}\n\nfunc TestOther(t *testing.T) { check(t, 2) }\n"))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(r.all()); n != 3 {
		t.Errorf("%d tests, but the subtest is one of its own", n)
	}
	for _, x := range r.all() {
		for _, reason := range x.Reasons {
			if x.ReasonSites[reason].Line == 0 {
				t.Errorf("%s: %q has no place", x.Name, reason)
			}
		}
		if len(x.Values) > 0 && len(x.Flows) == 0 {
			t.Errorf("%s: no value flows", x.Name)
		}
	}
	if x := lowered(t, python("def test_total():\n    x = total(1\n    assert x == 1\n")); !x.ParseLoss() {
		t.Error("parse loss is not marked")
	}
	if x := lowered(t, python("def test_total():\n    x = total(1)\n    assert x == 1\n")); x.ParseLoss() {
		t.Error("source that parses is marked as lost")
	}
}

// members lowers tests that belong together, by name.
func members(t *testing.T, files map[string]string) map[string]*graph.Test {
	t.Helper()
	r, err := readCore(files)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]*graph.Test{}
	for _, x := range r.all() {
		out[x.Name] = x
	}
	return out
}

func TestSubtestIsATestOfItsOwn(t *testing.T) {
	const in = "import \"testing\"\n\nfunc TestTotal(t *testing.T) {\n\tr := total(1)\n\tt.Run(\"one\", func(t *testing.T) { %s })\n\tif r != 2 {\n\t\tt.Fatal(\"x\")\n\t}\n}\n"
	for body, want := range map[string]struct {
		checks, shared, elsewhere int
		skipped                   bool
	}{
		"if r != 1 { t.Fatal(1) }":               {1, 1, 1, false},
		"t.Skip()":                               {0, 0, 0, true},
		"t.Fatal(1)":                             {0, 0, 0, false},
		"t.Parallel(); if r != 1 { t.Error() }":  {1, 1, 1, false},
		"r := total(2); if r != 1 { t.Error() }": {1, 1, 0, false},
	} {
		all := members(t, golang(fmt.Sprintf(in, body)))
		x, y := all["TestTotal"], all["TestTotal/one"]
		if x == nil || y == nil || len(all) != 2 {
			t.Fatalf("%s: %d tests", body, len(all))
		}
		if len(x.Checks) != 1 || x.Skipped || x.MaySkip || !x.HasSubtests || len(x.Elsewhere) != want.elsewhere {
			t.Errorf("%s: parent has %d checks and %d elsewhere, skipped %v", body, len(x.Checks), len(x.Elsewhere), x.Skipped)
		}
		for _, p := range x.Paths {
			if len(p.Checks) != 1 && !p.HasExit("fail") {
				t.Errorf("%s: %d checks on a path of the parent", body, len(p.Checks))
			}
		}
		if len(y.Checks) != want.checks || y.Skipped != want.skipped || y.HasSubtests || len(y.Elsewhere) != want.elsewhere {
			t.Errorf("%s: subtest has %d checks and %d elsewhere, skipped %v", body, len(y.Checks), len(y.Elsewhere), y.Skipped)
		}
		if len(y.Checks) > 0 && len(y.Operations) == 0 {
			t.Errorf("%s: the subtest does not see the call that made the result", body)
		}
	}
	x := members(t, golang("import \"testing\"\n\nfunc TestTotal(t *testing.T) { t.Run(\"one\", elsewhere()) }\n"))["TestTotal"]
	if len(x.Unknowns) == 0 {
		t.Error("a subtest whose body is not known disappears")
	}
}

func TestRowsOfASubtest(t *testing.T) {
	all := members(t, golang("import \"testing\"\n\nfunc TestTotal(t *testing.T) {\n\tfor _, tc := range []struct{ in, want int }{{in: 1, want: 2}, {in: 2, want: 4}} {\n\t\tt.Run(\"row\", func(t *testing.T) {\n\t\t\tif total(tc.in) != tc.want { t.Error(tc) }\n\t\t})\n\t}\n}\n"))
	if len(all) != 3 || all["TestTotal/row[0]"] == nil || all["TestTotal/row[1]"] == nil {
		t.Fatalf("%d tests: %v", len(all), slices.Sorted(maps.Keys(all)))
	}
	for name, want := range map[string]string{"TestTotal/row[0]": "2", "TestTotal/row[1]": "4"} {
		if c := all[name].Checks; len(c) != 1 || len(c[0].Operands) != 2 || c[0].Operands[1].Raw != want {
			t.Errorf("%s: the check has not the value of its row: %d checks, %v", name, len(c), all[name].Reasons)
		}
	}
	if n := len(all["TestTotal"].Checks); n != 0 {
		t.Errorf("the parent has %d checks", n)
	}
}

// What is not known of a subtest is said there, and not of the test beside it.
func TestWhatIsNotKnownOfASubtest(t *testing.T) {
	const rows, handle = "the rows of the test are not known", "what a call does with the handle of the test is not known"
	const each = "cases := []struct{ in int }{%s}\n\tfor _, tc := range cases {\n\t\tt.Run(\"one\", func(t *testing.T) {\n\t\t\tif total(tc.in) != 2 {\n\t\t\t\tt.Fatal()\n\t\t\t}\n\t\t})\n\t}"
	const given = "t.Run(\"one\", func(t *testing.T) {\n\t\tif total(1) != 2 {\n\t\t\tt.Fatal()\n\t\t}\n\t\t%s\n\t})"
	for name, c := range map[string]struct{ source, reason string }{
		"a table with a call":            {fmt.Sprintf(each, "{in: total(3)}"), rows},
		"a constant table":               {fmt.Sprintf(each, "{in: 3}"), ""},
		"the handle to what a row holds": {fmt.Sprintf(given, "for _, c := range []struct{ run func(*testing.T) }{{known}} {\n\t\t\tc.run(t)\n\t\t}"), handle},
		"the handle to a function":       {fmt.Sprintf(given, "known(t)"), ""},
	} {
		files := golang("import \"testing\"\n\nfunc known(t *testing.T) {\n\tif total(2) != 3 {\n\t\tt.Fatal()\n\t}\n}\n\nfunc TestTotal(t *testing.T) {\n\t" + c.source + "\n\tt.Run(\"two\", func(t *testing.T) {\n\t\tif total(5) != 6 {\n\t\t\tt.Fatal()\n\t\t}\n\t})\n}\n")
		files["shop.go"] = "package shop\n\nfunc total(n int) int { return n + 1 }\n"
		all := members(t, files)
		if len(all) != 3 {
			t.Errorf("%s: %d tests", name, len(all))
		}
		for test, x := range all {
			if strings.HasPrefix(test, "TestTotal/one") && c.reason != "" {
				if !slices.Contains(x.Reasons, c.reason) {
					t.Errorf("%s: %s does not say that %s", name, test, c.reason)
				}
			} else if slices.Contains(x.Reasons, rows) || slices.Contains(x.Reasons, handle) {
				t.Errorf("%s: %s leaves open %q", name, test, x.Reasons)
			}
			if test == "TestTotal/two" && len(x.Unknowns) != 0 {
				t.Errorf("%s: the other subtest leaves open %q", name, x.Reasons)
			}
		}
	}
}

// A call that gets the handle leaves every answer open if nothing says what it
// does, and none if the walk follows it, in a subtest or outside one.
func TestAnswersWhereTheHandleGoesOn(t *testing.T) {
	plan := *pairPlan(t)
	const row = "for _, c := range []row{{run: %s}} {\n\t\tc.run(t)\n\t}"
	for name, c := range map[string]struct{ rule, body, want string }{
		"a check of two constants":       {"T405", fmt.Sprintf(row, "quiet") + "\n\tif 1 != 1 {\n\t\tt.Fatal()\n\t}", "match"},
		"two values instead":             {"T405", fmt.Sprintf(row, "quiet") + "\n\tif total(1) != 2 {\n\t\tt.Fatal()\n\t}", "clear"},
		"a function that nothing calls":  {"T409", "f := func() {\n\t\tif total(1) != 2 {\n\t\t\tt.Fatal()\n\t\t}\n\t}\n\t_ = f\n\t" + fmt.Sprintf(row, "quiet"), "match"},
		"a row runs it":                  {"T409", "f := func(t *testing.T) {\n\t\tif total(1) != 2 {\n\t\t\tt.Fatal()\n\t\t}\n\t}\n\t" + fmt.Sprintf(row, "f"), "clear"},
		"the row has a function of none": {"T702", "total(1)\n\t" + fmt.Sprintf(row, "quiet"), "match"},
		"the row has one that checks":    {"T702", "total(1)\n\t" + fmt.Sprintf(row, "known"), "clear"},
		"what decides is not known":      {"T622", "if missing(t) {\n\t\tif total(1) != 2 {\n\t\t\tt.Fatal()\n\t\t}\n\t}", "unknown"},
		"what it has is not known":       {"T702", "total(1)\n\tr := load()\n\tr.run(t)", "unknown"},
	} {
		for target, body := range map[string]string{"TestTotal": c.body, "TestTotal/one": "t.Run(\"one\", func(t *testing.T) {\n\t" + c.body + "\n\t})"} {
			files := golang("import \"testing\"\n\ntype row struct{ run func(*testing.T) }\n\nfunc known(t *testing.T) {\n\tif total(2) != 3 {\n\t\tt.Fatal()\n\t}\n}\n\nfunc quiet(t *testing.T) { t.Log(1) }\n\nfunc load() row { return row{run: known} }\n\nfunc TestTotal(t *testing.T) {\n\t" + body + "\n}\n")
			files["shop.go"] = "package shop\n\nfunc total(n int) int { return n + 1 }\n"
			got, detail, r := answer(plan, pair{Surface: "go", Rule: c.rule, Target: "shop_test.go::" + target}, &pairCase{Expect: []string{c.want}, files: files})
			if got != c.want || !strings.Contains(r.reasons(), "the handle of the test") {
				t.Errorf("%s, %s: %s says %s, want %s: %s [%s]", name, target, c.rule, got, c.want, detail, r.reasons())
			}
		}
	}
}

// An unfollowed handle-passing call records DeclarationExtent with MayCheck,
// MayExit, and typed Call/Reach at the call site so post-call checks and
// checkless tests stay unknown (preserving T622/T702 soundness), whereas a
// fully followed quiet helper keeps VariableExtent with no MayCheck/MayExit so
// OnModeledPath, calls_resolved, cannot_fail, check_reachable, and T702 all
// settle cleanly, both standalone and inside a subtest.
func TestHandleCallFlagsAndPostCallReach(t *testing.T) {
	plan := *pairPlan(t)
	const handle = "what a call does with the handle of the test is not known"
	for name, tc := range map[string]struct {
		body          string
		wantExtent    graph.Extent
		wantFlags     bool
		checkOnPath   bool
		wantOnPath    bool
		wantT702      string
		wantResolved  string
		wantExecOnly  string
		wantReachable string
	}{
		"followed quiet helper": {
			body:          "total(1)\n\tfor _, c := range []row{{run: quiet}} {\n\t\tc.run(t)\n\t}\n\tif total(1) != 2 {\n\t\tt.Fatal()\n\t}",
			wantExtent:    graph.VariableExtent,
			wantFlags:     false,
			checkOnPath:   true,
			wantOnPath:    true,
			wantT702:      "clear",
			wantResolved:  "match",
			wantExecOnly:  "clear",
			wantReachable: "match",
		},
		"followed quiet helper without post-call check": {
			body:          "total(1)\n\tfor _, c := range []row{{run: quiet}} {\n\t\tc.run(t)\n\t}",
			wantExtent:    graph.VariableExtent,
			wantFlags:     false,
			wantT702:      "match",
			wantResolved:  "match",
			wantExecOnly:  "match",
			wantReachable: "clear",
		},
		"check before followed quiet helper": {
			body:          "if total(1) != 2 {\n\t\tt.Fatal()\n\t}\n\tfor _, c := range []row{{run: quiet}} {\n\t\tc.run(t)\n\t}",
			wantExtent:    graph.VariableExtent,
			wantFlags:     false,
			checkOnPath:   true,
			wantOnPath:    true,
			wantT702:      "clear",
			wantResolved:  "match",
			wantExecOnly:  "clear",
			wantReachable: "match",
		},
		"unresolved handle callback": {
			body:          "total(1)\n\tunknownHelper(t)",
			wantExtent:    graph.DeclarationExtent,
			wantFlags:     true,
			wantT702:      "unknown",
			wantResolved:  "unknown",
			wantExecOnly:  "unknown",
			wantReachable: "unknown",
		},
		"unresolved handle callback before check": {
			body:          "total(1)\n\tunknownHelper(t)\n\tif total(1) != 2 {\n\t\tt.Fatal()\n\t}",
			wantExtent:    graph.DeclarationExtent,
			wantFlags:     true,
			checkOnPath:   true,
			wantOnPath:    false,
			wantT702:      "unknown",
			wantResolved:  "unknown",
			wantExecOnly:  "unknown",
			wantReachable: "unknown",
		},
	} {
		for target, body := range map[string]string{
			"TestTotal":     tc.body,
			"TestTotal/one": "t.Run(\"one\", func(t *testing.T) {\n\t" + tc.body + "\n\t})",
		} {
			files := golang("import \"testing\"\n\ntype row struct{ run func(*testing.T) }\n\nfunc quiet(t *testing.T) { t.Log(1) }\n\nfunc TestTotal(t *testing.T) {\n\t" + body + "\n}\n")
			files["shop.go"] = "package shop\n\nfunc total(n int) int { return n + 1 }\n"
			all := members(t, files)
			x := all[target]
			if x == nil {
				t.Fatalf("%s, %s: missing test in %v", name, target, all)
			}
			var found *graph.Unknown
			atSite := 0
			for _, u := range x.Unknowns {
				if u.Reason == handle {
					found = u
				}
			}
			if found == nil {
				t.Fatalf("%s, %s: missing handle gap in %+v", name, target, x.Unknowns)
			}
			for _, u := range x.Unknowns {
				if u.Site == found.Site {
					atSite++
				}
			}
			if atSite != 1 {
				t.Errorf("%s, %s: expected 1 unknown at call site %v, got %d (%+v)", name, target, found.Site, atSite, x.Unknowns)
			}
			if found.Extent != tc.wantExtent || found.MayCheck != tc.wantFlags || found.MayExit != tc.wantFlags {
				t.Errorf("%s, %s: handle gap got extent=%v mayCheck=%v mayExit=%v, want extent=%v flags=%v",
					name, target, found.Extent, found.MayCheck, found.MayExit, tc.wantExtent, tc.wantFlags)
			}
			if (found.Call != nil) != tc.wantFlags || (len(found.Reach) > 0) != tc.wantFlags {
				t.Errorf("%s, %s: handle gap got call=%v reach=%d, want typed call/reach=%v",
					name, target, found.Call != nil, len(found.Reach), tc.wantFlags)
			}
			if tc.checkOnPath {
				if len(x.Checks) == 0 {
					t.Fatalf("%s, %s: expected modeled check", name, target)
				}
				onPath, known := x.OnModeledPath(x.Checks[0])
				if onPath != tc.wantOnPath || known != tc.wantOnPath {
					t.Errorf("%s, %s: OnModeledPath = (%v, %v), want (%v, %v)", name, target, onPath, known, tc.wantOnPath, tc.wantOnPath)
				}
			}
			checkRule := func(rule, want string) {
				t.Helper()
				got, detail, r := answer(plan, pair{Surface: "go", Rule: rule, Target: "shop_test.go::" + target}, &pairCase{Expect: []string{want}, files: files})
				if got != want {
					t.Errorf("%s, %s: %s got %q, want %q: %s [%s]", name, target, rule, got, want, detail, r.reasons())
				}
			}
			checkRule("T702", tc.wantT702)
			checkRule("calls_resolved", tc.wantResolved)
			checkRule("cannot_fail", tc.wantExecOnly)
			checkRule("check_reachable", tc.wantReachable)
		}
	}
}

// An unresolved external call that receives the test handle directly, through
// an alias, or through a wrapper keeps a conditional bypass unknown, while an
// unrelated external call that does not receive the handle does not widen to
// DeclarationExtent.
func TestHandlePassedToUnresolvedExternal(t *testing.T) {
	plan := *pairPlan(t)
	for name, tc := range map[string]struct {
		body       string
		wantExtent graph.Extent
		wantT622   string
	}{
		"direct external with handle": {
			body:       "if ext.Check(t) {\n\t\tif total(1) != 2 {\n\t\t\tt.Fatal()\n\t\t}\n\t}",
			wantExtent: graph.DeclarationExtent,
			wantT622:   "unknown",
		},
		"aliased handle to external": {
			body:       "h := t\n\tif ext.Check(h) {\n\t\tif total(1) != 2 {\n\t\t\tt.Fatal()\n\t\t}\n\t}",
			wantExtent: graph.DeclarationExtent,
			wantT622:   "unknown",
		},
		"wrapper passing handle to external": {
			body:       "if wrap(t) {\n\t\tif total(1) != 2 {\n\t\t\tt.Fatal()\n\t\t}\n\t}",
			wantExtent: graph.DeclarationExtent,
			wantT622:   "unknown",
		},
		"production helper passing handle to external": {
			body:       "if mustCheck(t) {\n\t\tif total(1) != 2 {\n\t\t\tt.Fatal()\n\t\t}\n\t}",
			wantExtent: graph.DeclarationExtent,
			wantT622:   "unknown",
		},
		"production helper without handle does not widen": {
			body:       "if plainCheck() {\n\t\tif total(1) != 2 {\n\t\t\tt.Fatal()\n\t\t}\n\t}",
			wantExtent: 0,
			wantT622:   "match",
		},
		"external without handle does not widen": {
			body:       "t.Log(1)\n\tif ext.Flag() {\n\t\tif total(1) != 2 {\n\t\t\tt.Fatal()\n\t\t}\n\t}",
			wantExtent: graph.CallExtent,
			wantT622:   "unknown",
		},
		"ambient guard without handle matches": {
			body:       "if os.Getenv(\"RUN\") != \"\" {\n\t\tif total(1) != 2 {\n\t\t\tt.Fatal()\n\t\t}\n\t}",
			wantExtent: 0,
			wantT622:   "match",
		},
	} {
		for target, body := range map[string]string{
			"TestTotal":     tc.body,
			"TestTotal/one": "t.Run(\"one\", func(t *testing.T) {\n\t" + tc.body + "\n\t})",
		} {
			files := golang("import (\n\t\"os\"\n\t\"testing\"\n\t\"example.com/ext\"\n)\n\nfunc wrap(t *testing.T) bool { return ext.Check(t) }\n\nfunc TestTotal(t *testing.T) {\n\t" + body + "\n}\n")
			files["shop.go"] = "package shop\n\nimport (\n\t\"testing\"\n\t\"example.com/ext\"\n)\n\nfunc total(n int) int { return n + 1 }\n\nfunc mustCheck(t testing.TB) bool { return ext.Check(t) }\n\nfunc plainCheck() bool { return ext.Flag() }\n"
			all := members(t, files)
			x := all[target]
			if x == nil {
				t.Fatalf("%s, %s: missing test in %v", name, target, all)
			}
			if got := x.Widest(); got != tc.wantExtent {
				t.Errorf("%s, %s: widest extent = %v, want %v (unknowns=%+v)", name, target, got, tc.wantExtent, x.Unknowns)
			}
			got, detail, r := answer(plan, pair{Surface: "go", Rule: "T622", Target: "shop_test.go::" + target}, &pairCase{Expect: []string{tc.wantT622}, files: files})
			if got != tc.wantT622 {
				t.Errorf("%s, %s: T622 got %q, want %q: %s [%s]", name, target, got, tc.wantT622, detail, r.reasons())
			}
		}
	}
}

// An unfollowed handle-passing call records its unknown and possible throw
// effect once (no duplicate Test.Record or mayLeave entries), while preserving
// earlier independent checks. Removing only that call in a paired control makes
// the extra throw disappear.
func TestUnfollowedHandleCallRecordedOnce(t *testing.T) {
	countThrows := func(x *graph.Test) (int, map[graph.Span]int) {
		seen := map[*graph.Exit]bool{}
		bySpan := map[graph.Span]int{}
		for _, p := range x.Paths {
			for _, ex := range p.Exits {
				if ex.Kind == "throw" && !seen[ex] {
					seen[ex] = true
					bySpan[ex.Span]++
				}
			}
		}
		return len(seen), bySpan
	}
	const baseBody = "defer func() { recover() }()\n\tif total(1) != 2 {\n\t\tt.Fatal()\n\t}"
	const shopSrc = "package shop\n\nimport (\n\t\"testing\"\n\t\"example.com/ext\"\n)\n\nfunc total(n int) int { return n + 1 }\n\nfunc mustCheck(t testing.TB) bool { return ext.Check(t) }\n"
	for name, call := range map[string]string{
		"direct unresolved handle call": "unknownHelper(t)",
		"production helper with handle": "mustCheck(t)",
	} {
		withCall := baseBody + "\n\t" + call
		for target, bodies := range map[string][2]string{
			"TestTotal":     {baseBody, withCall},
			"TestTotal/one": {"t.Run(\"one\", func(t *testing.T) {\n\t" + baseBody + "\n\t})", "t.Run(\"one\", func(t *testing.T) {\n\t" + withCall + "\n\t})"},
		} {
			ctrlFiles := golang("import \"testing\"\n\nfunc TestTotal(t *testing.T) {\n\t" + bodies[0] + "\n}\n")
			ctrlFiles["shop.go"] = shopSrc
			ctrl := members(t, ctrlFiles)[target]
			if ctrl == nil {
				t.Fatalf("%s, %s: missing control test", name, target)
			}
			ctrlThrows, ctrlSpans := countThrows(ctrl)

			files := golang("import \"testing\"\n\nfunc TestTotal(t *testing.T) {\n\t" + bodies[1] + "\n}\n")
			files["shop.go"] = shopSrc
			x := members(t, files)[target]
			if x == nil {
				t.Fatalf("%s, %s: missing test", name, target)
			}
			if len(x.Checks) != 1 {
				t.Errorf("%s, %s: expected 1 preserved earlier check, got %d", name, target, len(x.Checks))
			}
			var declUnknowns []*graph.Unknown
			for _, u := range x.Unknowns {
				if u.Extent == graph.DeclarationExtent && u.MayCheck && u.MayExit && u.Call != nil {
					declUnknowns = append(declUnknowns, u)
				}
			}
			if len(declUnknowns) != 1 {
				t.Fatalf("%s, %s: expected 1 DeclarationExtent call unknown, got %d (%+v)", name, target, len(declUnknowns), x.Unknowns)
			}
			site := declUnknowns[0].Site
			unknownsAtSite := 0
			for _, u := range x.Unknowns {
				if u.Site == site {
					unknownsAtSite++
				}
			}
			if unknownsAtSite != 1 {
				t.Errorf("%s, %s: expected 1 unknown at %v, got %d (%+v)", name, target, site, unknownsAtSite, x.Unknowns)
			}
			gotThrows, gotSpans := countThrows(x)
			if gotThrows != ctrlThrows+1 {
				t.Errorf("%s, %s: expected %d throw exits (1 over control %d), got %d (ctrl=%v got=%v)", name, target, ctrlThrows+1, ctrlThrows, gotThrows, ctrlSpans, gotSpans)
			}
			newSpans := 0
			for sp, n := range gotSpans {
				if ctrlSpans[sp] == 0 {
					newSpans += n
				}
			}
			if newSpans != 1 {
				t.Errorf("%s, %s: expected 1 new throw exit outside control spans %v, got %d (%v)", name, target, ctrlSpans, newSpans, gotSpans)
			}
		}
	}
}

// A check on the values of a row that is not known has an unknown operand, and
// what holds for every row is not known either.
func TestCheckOnRowsThatAreNotKnown(t *testing.T) {
	plan := *pairPlan(t)
	for name, c := range map[string]struct {
		rows  string
		known bool
		every string // whether one response passes every row (T308)
	}{
		"constant rows":     {"{in: 1, most: 9}, {in: 2, most: 8}", true, "match"},
		"a row with a call": {"{in: 1, most: 9}, {in: 2, most: total(7)}", false, "no_evaluated_targets"}, // a family has only cases with known inputs
	} {
		files := golang("import \"testing\"\n\nfunc TestTotal(t *testing.T) {\n\tcases := []struct{ in, most int }{" + c.rows + "}\n\tfor _, tc := range cases {\n\t\tt.Run(\"one\", func(t *testing.T) {\n\t\t\tif total(tc.in) >= tc.most {\n\t\t\t\tt.Fatal()\n\t\t\t}\n\t\t})\n\t}\n}\n\nfunc TestOther(t *testing.T) {\n\tif total(5) >= 9 {\n\t\tt.Fatal()\n\t}\n}\n")
		files["shop.go"] = "package shop\n\nfunc total(n int) int { return n + 1 }\n"
		checks := 0
		for test, x := range members(t, files) {
			if test == "TestOther" {
				continue // it makes a family of two
			}
			for _, check := range x.Checks {
				checks++
				for _, o := range check.Operands[1:] {
					if (o.Kind == "number") != c.known {
						t.Errorf("%s: %s compares with %s %q", name, x.Name, o.Kind, o.Raw)
					}
				}
			}
		}
		if checks == 0 {
			t.Errorf("%s: no check", name)
		}
		if got, detail, r := answer(plan, pair{Surface: "go", Rule: "T308"}, &pairCase{Expect: []string{c.every}, files: files}); got != c.every {
			t.Errorf("%s: T308 says %s, want %s: %s [%s]", name, got, c.every, detail, r.reasons())
		}
	}
}

func TestFunctionThatNothingCalls(t *testing.T) {
	uninvoked := func(files map[string]string) (dead, open bool) {
		x := lowered(t, files)
		return slices.ContainsFunc(x.Regions, func(r *graph.Region) bool { return r.Kind == "uninvoked" && len(r.Checks) > 0 }), len(x.Unknowns) > 0
	}
	goTest := func(uses string) map[string]string {
		files := golang("import \"testing\"\n\nfunc TestRun(t *testing.T) {\n\trun := func(n int) { if n != 1 { t.Error(n) } }\n\t" + uses + "\n}\n")
		files["shop.go"] = "package shop\n\ntype Command struct { Run func(int) }\n\nvar kept func(int)\n\nfunc (c *Command) Set(f func(int)) { c.Run = f }\n\nfunc (c *Command) Execute() { c.Run(1) }\n\nfunc keep(f func(int)) { kept = f }\n"
		return files
	}
	pyTest := func(uses string) map[string]string {
		return python("def test_run():\n    def run(n):\n        assert n == 1\n    " + uses + "\n")
	}
	for name, files := range map[string]map[string]string{
		"go only named": goTest("_ = 1"),
		"py only named": pyTest("pass"),
	} {
		if dead, _ := uninvoked(files); !dead {
			t.Errorf("%s: nothing calls it", name)
		}
	}
	for name, files := range map[string]map[string]string{
		"go in a struct":         goTest("c := &Command{Run: run}\n\tc.Execute()"),
		"go in a field":          goTest("c := &Command{}\n\tc.Run = run\n\tc.Execute()"),
		"go by a method":         goTest("c := &Command{}\n\tc.Set(run)\n\tc.Execute()"),
		"go kept elsewhere":      goTest("keep(run)"),
		"go in another function": goTest("keep(func(n int) { run(n) })"),
		"py in a member":         pyTest("shop.run = run"),
		"py in a list":           pyTest("total([run])"),
		"py in another function": pyTest("total(lambda n: run(n))"),
	} {
		if dead, open := uninvoked(files); dead || !open && !checked(lowered(t, files)) {
			t.Errorf("%s: reported as never called %v, open %v", name, dead, open)
		}
	}
}

// A check that fails when a comparison holds states its opposite only where every
// two values have an order.
func TestOppositeOfAnOrder(t *testing.T) {
	for name, c := range map[string]struct{ result, compares, want string }{
		"int":                     {"int", "x <= 1", "gt "},
		"int on the right":        {"int", "1 >= x", "lt "},
		"text":                    {"string", `x <= "a"`, "gt "},
		"float":                   {"float64", "x <= 1", "le negated"},
		"the size":                {"[]int", "len(x) < 1", "ge "},
		"a type over int":         {"count", "x <= 1", "gt "},
		"a type over float":       {"price", "x <= 1", "le negated"},
		"a type from elsewhere":   {"other.Count", "x <= 1", "le negated"},
		"beside an unknown value": {"int", "x <= rest()", "le negated"},
	} {
		files := golang("import \"testing\"\n\nfunc TestTotal(t *testing.T) {\n\tx := total(1)\n\tif " + c.compares + " {\n\t\tt.Fatal(x)\n\t}\n}\n")
		files["shop.go"] = "package shop\n\nimport \"example.com/other\"\n\ntype price float64\n\ntype count int\n\nvar _ other.Count\n\nfunc total(n int) " + c.result + " { return value }\n"
		x := lowered(t, files)
		if len(x.Checks) != 1 || x.Checks[0].Kind+" "+x.Checks[0].Variant != c.want {
			t.Errorf("%s: got %d checks, want %q: %+v", name, len(x.Checks), c.want, x.Checks)
		}
	}
	for name, c := range map[string]struct{ result, want string }{"int": {" -> int", "gt "}, "float": {" -> float", "le negated"}, "nothing said": {"", "le negated"}} {
		x := lowered(t, map[string]string{"shop.py": "def total(n)" + c.result + ":\n    return value\n", "test_shop.py": "from shop import total\n\ndef test_total():\n    assert not total(1) <= 1\n"})
		if len(x.Checks) != 1 || x.Checks[0].Kind+" "+x.Checks[0].Variant != c.want {
			t.Errorf("py, %s: got %+v, want %q", name, x.Checks, c.want)
		}
	}
}

// A handler that takes the failure of a check hides it, and the path says so.
func TestCaughtFailureOfACheck(t *testing.T) {
	for name, c := range map[string]struct {
		fails, handler string
		check, caught  bool
	}{
		"its type":               {"assert False", "except AssertionError", true, true},
		"a type above it":        {"assert False", "except Exception", true, true},
		"any":                    {"assert False", "except", true, true},
		"another type":           {"assert False", "except ValueError", true, false},
		"fail and Exception":     {"pytest.fail()", "except Exception", false, false},
		"fail and BaseException": {"pytest.fail()", "except BaseException", false, true},
		"fail and any":           {"pytest.fail()", "except", false, true},
	} {
		x := lowered(t, map[string]string{"test_shop.py": "import pytest\n\ndef test_total():\n    try:\n        " + c.fails + "\n    " + c.handler + ":\n        pass\n"})
		caught, check := false, false
		for _, p := range x.Paths {
			for _, e := range p.Exits {
				caught, check = caught || e.Caught, check || e.Check != nil
			}
			if x.IsPathSuccessful(p) != c.caught {
				t.Errorf("%s: a path succeeds: %v", name, !c.caught)
			}
		}
		if caught != c.caught || check != c.check || len(x.Paths) == 0 {
			t.Errorf("%s: caught %v, of a check %v, on %d paths", name, caught, check, len(x.Paths))
		}
	}
}

// An expected failure that the test names or uses may be checked further.
func TestCaughtFailureThatTheTestLooksAt(t *testing.T) {
	for name, c := range map[string]struct {
		body string
		want bool
	}{
		"no name":          {"with pytest.raises(ValueError):\n        total(1)", false},
		"a name":           {"with pytest.raises(ValueError) as e:\n        total(1)", true},
		"a call":           {"pytest.raises(ValueError, total, 1)", false},
		"a call with name": {"e = pytest.raises(ValueError, total, 1)", true},
	} {
		x := lowered(t, map[string]string{"test_shop.py": "import pytest\nfrom shop import total\n\ndef test_total():\n    " + c.body + "\n", "shop.py": "def total(n):\n    raise ValueError(n)\n"})
		if len(x.Checks) != 1 || (x.Checks[0].Caught != nil) != c.want {
			t.Errorf("%s: %d checks, want that the failure can be looked at: %v", name, len(x.Checks), c.want)
		}
	}
}

// The code after an expected failure runs if what is thrown is all that the
// check asks for.
func TestExpectedFailureLetsTheTestGoOn(t *testing.T) {
	const always, never, open = "always", "never", "unknown"
	py := func(expects, thrown string) map[string]string {
		return python("import pytest\nfrom shop import total, make, Local, message\n\ndef fails(x):\n    raise x\n\ndef test_total():\n    with pytest.raises(" + expects + "):\n        raise " + thrown + "\n    assert total(1) == 2\n")
	}
	call := func(expects, thrown string) map[string]string {
		return python("import pytest\nfrom shop import total\n\ndef fails():\n    raise " + thrown + "\n\ndef test_total():\n    pytest.raises(" + expects + ", fails)\n    assert total(1) == 2\n")
	}
	gone := func(check, thrown string) map[string]string {
		return golang("import (\n\t\"testing\"\n\n\t\"github.com/stretchr/testify/require\"\n)\n\nfunc TestTotal(t *testing.T) {\n\trequire." + check + "func() { panic(" + thrown + ") })\n\trequire.Equal(t, 2, total(1))\n}\n")
	}
	// The function under test is outside the tree, in it, or in the test file.
	loaded := func(expects, where string) map[string]string {
		load := "def load(x):\n    if x < 0:\n        raise ValueError(f'bad {x}')\n    return x\n"
		files := map[string]string{"test_shop.py": "import pytest\nfrom shop import total\nfrom other import load\n\ndef test_total():\n    with pytest.raises(" + expects + "):\n        load(-1)\n    assert total(1) == 2\n"}
		switch where {
		case "tree":
			files["other.py"] = load
		case "test":
			files["test_shop.py"] = strings.Replace(files["test_shop.py"], "from other import load\n", "\n"+load, 1)
		}
		return files
	}
	constant := loaded("ValueError, match='y'", "tree")
	constant["other.py"] = "def load(x):\n    raise ValueError('x')\n"
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"in the tree, constant message": {constant, always}, // what a call throws is for the check to say
		"outside":                       {loaded("ValueError", ""), always},
		"outside, message":              {loaded("ValueError, match='bad'", ""), always},
		"in the tree":                   {loaded("ValueError", "tree"), always},
		"in the tree, message":          {loaded("ValueError, match='bad'", "tree"), always},
		"in the test":                   {loaded("ValueError", "test"), always},
		"in the test, message":          {loaded("ValueError, match='bad'", "test"), always},

		"type":                       {py("ValueError", "ValueError('x')"), always},
		"other type":                 {py("ValueError", "KeyError('x')"), never},
		"tuple with the type":        {py("(KeyError, ValueError)", "ValueError('x')"), always},
		"tuple with a base":          {py("(KeyError, Exception)", "ValueError('x')"), always},
		"tuple without it":           {py("(KeyError, TypeError)", "ValueError('x')"), never},
		"tuple in a tuple":           {py("(KeyError, (TypeError, ValueError))", "ValueError('x')"), always},
		"tuple with something else":  {py("(KeyError, *make())", "ValueError('x')"), open},
		"tuple with an unknown type": {py("(KeyError, make())", "ValueError('x')"), open},
		"message":                    {py("ValueError, match='y'", "ValueError('x')"), open},
		"message that fits":          {py("ValueError, match='x'", "ValueError('x')"), always},
		"message that fits in part":  {py("ValueError, match='bad'", "ValueError('a bad x')"), always},
		"message by a pattern":       {py("ValueError, match='y+'", "ValueError('x')"), always},
		"message of no text":         {py("ValueError, match='y'", "ValueError(3)"), always},
		"message made at run time":   {py("ValueError, match='y'", "ValueError(message())"), always},
		"message and another type":   {py("ValueError, match='y'", "KeyError('x')"), never},
		"message that is null":       {py("ValueError, match=None", "ValueError('x')"), always},
		"called":                     {call("ValueError", "ValueError('x')"), always},
		"called, other type":         {call("(KeyError, TypeError)", "ValueError('x')"), never},
		"called, base in a tuple":    {call("(KeyError, Exception)", "ValueError('x')"), always},
		"made by a function":         {py("ValueError", "make()"), open},

		"go panic":                {gone("Panics(t, ", "3"), always},
		"go value":                {gone("PanicsWithValue(t, \"x\", ", "\"x\""), always},
		"go other value":          {gone("PanicsWithValue(t, \"y\", ", "\"x\""), never},
		"go other number":         {gone("PanicsWithValue(t, 3, ", "4"), never},
		"go number and real":      {gone("PanicsWithValue(t, 3, ", "3.0"), open},
		"go value made elsewhere": {gone("PanicsWithValue(t, \"y\", ", "total(1)"), always},
		"go message":              {gone("PanicsWithError(t, \"y\", ", "total(1)"), always},
	} {
		x := lowered(t, c.files)
		last := x.Checks[len(x.Checks)-1]
		got := never
		for _, p := range x.Paths {
			if !slices.Contains(p.Checks, last) {
				continue
			}
			if got = always; p.Unknown {
				got = open
			}
		}
		if got != c.want {
			t.Errorf("%s: the check after it runs: %s, want %s", name, got, c.want)
		}
		on, known := x.OnModeledPath(last)
		if on && c.want != always || known && (c.want == open || !on && c.want == always) {
			t.Errorf("%s: on a modeled path: %v, known: %v, want %s", name, on, known, c.want)
		}
	}
}

// What a handler takes of a value that nothing is known of is not known.
func TestHandlerOfAnUnknownFailure(t *testing.T) {
	for thrown, certain := range map[string]bool{"make_error()": false, "ValueError('x')": true, "local()": false} {
		x := lowered(t, python("def local():\n    return ValueError('x') if flag() else SystemExit()\n\ndef test_total():\n    try:\n        raise "+thrown+"\n    except Exception:\n        pass\n"))
		if got := slices.ContainsFunc(x.Paths, func(p *graph.Path) bool { return p.HasCaughtFailure() && !p.Unknown }); got != certain {
			t.Errorf("raise %s: a path on which it is surely caught: %v", thrown, got)
		}
	}
}

// A handler sees what every call before it may have left in a variable. A
// variable that all of them leave alone keeps its value.
func TestVariableAfterOneOfManyCalls(t *testing.T) {
	for name, c := range map[string]struct {
		check string
		fails bool
	}{
		"set between the calls": {"x == 1", false},
		"set before them":       {"y == 1", true},
	} {
		x := lowered(t, python("from shop import first, second, third\n\ndef test_total():\n    y = 2\n    x = 0\n    try:\n        x = 1\n        first()\n        x = 2\n        second()\n        x = 3\n        third()\n    except ValueError:\n        assert "+c.check+"\n"))
		passes := false
		for _, p := range x.Paths {
			passes = passes || len(p.Checks) == 1 && x.IsPathSuccessful(p)
		}
		if passes == c.fails {
			t.Errorf("%s: the check in the handler can pass: %v", name, passes)
		}
	}
}

// A provider that two others need runs once for a test, and both get its value.
func TestProviderNeededTwiceRunsOnce(t *testing.T) {
	x := lowered(t, python("import pytest\n\n@pytest.fixture\ndef base():\n    v = make()\n    assert v.ready\n    yield v\n    assert v.closed\n\n@pytest.fixture\ndef left(base):\n    return base\n\n@pytest.fixture\ndef right(base):\n    return base\n\ndef test_total(left, right):\n    assert left == right\n"))
	var made int
	for _, op := range x.Operations {
		if op.Name == "make" {
			made++
		}
	}
	if made != 1 || len(x.Checks) != 3 {
		t.Errorf("the provider ran %d times, and the test has %d checks, want 1 and 3", made, len(x.Checks))
	}
	if c := x.Checks[2]; len(c.Operands) != 2 || c.Operands[0] != c.Operands[1] {
		t.Errorf("both sides are the value of one provider: %v", c.Operands)
	}
}

// Calls that may fail are one way out into a cleanup. What one of them did before
// it is then open there, and not certain.
func TestCleanupAfterOneOfManyCalls(t *testing.T) {
	body := func(guarded, finally string) *graph.Test {
		return lowered(t, python("from unittest.mock import Mock\nfrom shop import first, second\n\ndef test_total():\n    m = Mock()\n    a = None\n    try:\n"+guarded+"    finally:\n"+finally+"\n"))
	}
	// The value of the first call reaches the cleanup if the second one failed.
	x := body("        a = first()\n        b = second()\n", "        a.close()")
	from := func(v *graph.Value) bool { return v.Origin != nil && v.Origin.Name == "first" }
	found := false
	for _, op := range x.Operations {
		if op.Name != "a.close" {
			continue
		}
		for _, d := range op.Results[0].Deps {
			found = found || from(d) || slices.ContainsFunc(d.Deps, from)
		}
	}
	if !found {
		t.Error("the cleanup does not see the value of the first call")
	}
	// A check in the cleanup of a double that some ways out have not called.
	for name, guarded := range map[string]string{
		"called between":   "        first()\n        m(1)\n        second()\n",
		"called before it": "        m(1)\n        first()\n        second()\n",
	} {
		x := body(guarded, "        m.assert_called_once_with(1)")
		if len(x.Checks) != 1 {
			t.Errorf("%s: %d checks", name, len(x.Checks))
		}
		if slices.ContainsFunc(x.Exits, func(e *graph.Exit) bool { return e.Check != nil && e.Certain }) {
			t.Errorf("%s: the check is sure to fail on a path", name)
		}
	}
	// A deferred function reads a variable that only some ways out have set.
	deferred := "n := 0\n\tdefer func() {\n\t\tif n != 1 {\n\t\t\tt.Error(n)\n\t\t}\n\t}()\n\t"
	for name, c := range map[string]struct {
		rest  string
		fails bool
	}{
		"set on some": {"if bad() {\n\t\treturn\n\t}\n\tn = 1", true},
		"set on all":  {"n = 1\n\tif bad() {\n\t\treturn\n\t}", false},
	} {
		x := lowered(t, golang("import \"testing\"\n\nfunc TestTotal(t *testing.T) {\n\t"+deferred+c.rest+"\n}\n"))
		// The failure of a check is no path of its own, so none is left that returned early.
		if got := !slices.ContainsFunc(x.Paths, func(p *graph.Path) bool { return p.Guard == nil || p.TookThen }); got != c.fails {
			t.Errorf("%s: the deferred check fails after the early return: %v, want %v", name, got, c.fails)
		}
	}
}

// What a call on one branch may have changed is unknown after both, because of
// that call, and it does not matter where it is read first.
func TestMemberChangedOnOneBranch(t *testing.T) {
	for name, c := range map[string]struct {
		body   string
		writer string
	}{
		"read after":                     {"    if flag():\n        a.run()\n    assert a.n == 1", "a.run"},
		"read on the other branch first": {"    if flag():\n        a.run()\n    else:\n        show(a.n)\n    assert a.n == 1", "a.run"},
		"read on the branch first":       {"    if flag():\n        a.run()\n        show(a.n)\n    assert a.n == 1", "a.run"},
		"set again":                      {"    if flag():\n        a.run()\n    a.n = 1\n    assert a.n == 1", ""},
		"nothing called":                 {"    if flag():\n        run()\n    assert a.n == 1", ""},
	} {
		x := lowered(t, python("from other import make, flag, show, run\n\ndef test_total():\n    a = make()\n    a.n = 1\n"+c.body+"\n"))
		v := x.Checks[0].Operands[0]
		writer := ""
		if v.PossibleWriter != nil {
			writer = v.PossibleWriter.Name
		}
		if writer != c.writer || v.Unknown != (c.writer != "") {
			t.Errorf("%s: unknown %v because of %q, want %q", name, v.Unknown, writer, c.writer)
		}
	}
}

// A call into the code under test that is not entered may throw, may change
// what it is given, and gives a value that is not known.
func TestProductionCallThatIsNotEntered(t *testing.T) {
	files := func(own, body string) map[string]string {
		out := python("from shop import Order, pay\n" + own + "\ndef test_total():\n" + body)
		out["shop.py"] = "from bank import send\n\nclass Order:\n    def __init__(self):\n        self.total = 0\n        self.lines = {}\n\n    def note(self):\n        pass\n\ndef pay(order):\n    order.total = 2\n    order.lines['a'] = 2\n    order.note()\n    return send(order)\n"
		return out
	}
	x := lowered(t, files("", "    o = Order()\n    o.total = 1\n    o.lines = {'a': 1}\n    r = pay(o)\n    assert o.total == 1\n    assert o.lines['a'] == 1\n    assert r == 3\n"))
	if len(x.Checks) != 3 {
		t.Fatalf("%d checks", len(x.Checks))
	}
	for i, c := range x.Checks[:2] {
		if v := c.Operands[0]; !v.Unknown || v.PossibleWriter == nil || v.PossibleWriter.Name != "pay" {
			t.Errorf("check %d: the call may have changed %q, but it is unknown %v because of %v", i, v.Raw, v.Unknown, v.PossibleWriter)
		}
	}
	if o := x.Checks[2].Operands[0].Origin; o == nil || o.Name != "pay" || !o.Unknown {
		t.Errorf("the result is that of a call that is not known: %+v", o)
	}
	x = lowered(t, files("", "    try:\n        pay(Order())\n    except ValueError:\n        assert flag()\n"))
	if len(x.Checks) != 1 || !slices.ContainsFunc(x.Paths, func(p *graph.Path) bool { return slices.Contains(p.Checks, x.Checks[0]) }) {
		t.Error("the call may throw, but nothing reaches the handler")
	}
	// The object of a class in the test acts for it, also if the class derives from
	// one of the code under test, or if another object holds it.
	for name, body := range map[string]string{
		"itself":         "    pay(Fake())\n",
		"inside another": "    o = Order()\n    o.note = Fake().note\n    pay(o)\n",
	} {
		x := lowered(t, files("\nclass Fake(Order):\n    def note(self):\n        assert self.total == 2\n", body))
		if len(x.Checks) != 1 {
			t.Errorf("%s: %d checks run in the object of the test, want 1", name, len(x.Checks))
		}
	}
}

// A variable that is declared before a branch has a value on both sides of it.
func TestVariableDeclaredBeforeABranch(t *testing.T) {
	for name, c := range map[string]struct {
		body string
		want bool
	}{
		"declared without a value": {"var x int\n\tif on() {\n\t\tx = 1\n\t}\n\tif x == 1 {\n\t\treturn\n\t}\n\tt.Fatal(x)", true},
		"set on both sides":        {"var x int\n\tif on() {\n\t\tx = 1\n\t} else {\n\t\tx = 1\n\t}\n\tif x == 1 {\n\t\treturn\n\t}\n\tt.Fatal(x)", false},
	} {
		x := lowered(t, golang("import \"testing\"\n\nfunc TestTotal(t *testing.T) {\n\t"+c.body+"\n}\n"))
		fails := slices.ContainsFunc(x.Paths, func(p *graph.Path) bool { return !x.IsPathSuccessful(p) })
		if fails != c.want {
			t.Errorf("%s: the test can fail: %v, want %v", name, fails, c.want)
		}
	}
}

// An expected failure that takes anything is broad, and one that also asks for a
// message is not.
func TestBreadthOfAnExpectedFailure(t *testing.T) {
	for expects, want := range map[string]string{
		"Exception": "root_failure", "ValueError": "", "Exception, match='x'": "", "(ValueError, Exception)": "root_failure", "(KeyError, ValueError)": "",
	} {
		x := lowered(t, python("import pytest\nfrom shop import total\n\ndef test_total():\n    with pytest.raises("+expects+"):\n        total(1)\n"))
		if c := x.Checks[0]; c.Kind != "throws" || c.Variant != want {
			t.Errorf("%s: %s %q, want throws %q", expects, c.Kind, c.Variant, want)
		}
	}
}

// checked says that a check of the test runs on a path.
func checked(x *graph.Test) bool {
	return slices.ContainsFunc(x.Paths, func(p *graph.Path) bool { return len(p.Checks) > 0 })
}

func TestResultsOfACall(t *testing.T) {
	files := golang("import \"testing\"\n\nfunc TestTotal(t *testing.T) {\n\tn, err := total(1)\n\tif err != nil {\n\t\tt.Fatal(err)\n\t}\n\tif len(n) != 2 {\n\t\tt.Fatal(n)\n\t}\n}\n")
	files["shop.go"] = "package shop\n\nfunc total(n int) ([]int, error) { return nil, nil }\n"
	x := lowered(t, files)
	if len(x.Checks) != 2 {
		t.Fatalf("%d checks", len(x.Checks))
	}
	kind := func(v *graph.Value) string {
		if of := graph.SizeOf(v); of != nil {
			v = of
		}
		return graph.GoResult(v)
	}
	if a, b := kind(x.Checks[0].Operands[0]), kind(x.Checks[1].Operands[0]); a != "error" || b != "slice" {
		t.Errorf("the checks are about %q and %q, and the second operand is %+v", a, b, *x.Checks[1].Operands[0])
	}
}

// What a test does in an unusual place is a check or an unknown, never nothing.
func TestNothingIsLostInSilence(t *testing.T) {
	const helper = "\n\ndef check(v):\n    assert v == 1\n    return v\n"
	for name, c := range map[string]struct {
		files map[string]string
		quiet bool
	}{
		"py cause of a failure":       {files: python("def test_a():\n    raise ValueError() from check(total())" + helper)},
		"py form of a text":           {files: python("def test_a():\n    f'{total():{check(total())}}'" + helper)},
		"py generator that checks":    {files: python("def test_a():\n    for x in values():\n        pass\n\n\ndef values():\n    yield 1\n    assert total() == 1\n")},
		"py generator without checks": {files: python("def test_a():\n    for x in values():\n        pass\n\n\ndef values():\n    yield 1\n"), quiet: true},
		"go what a select waits for":  {files: golang("import \"testing\"\n\nfunc TestA(t *testing.T) {\n\tch := make(chan int, 1)\n\tselect {\n\tcase ch <- check(t):\n\tdefault:\n\t}\n}\n\nfunc check(t *testing.T) int {\n\tif total() != 1 {\n\t\tt.Fatal()\n\t}\n\treturn 1\n}\n")},
	} {
		x := lowered(t, c.files)
		open := slices.ContainsFunc(x.Unknowns, func(u *graph.Unknown) bool { return u.MayCheck })
		if c.quiet && (open || len(x.Checks) > 0) {
			t.Errorf("%s: %d checks, %v", name, len(x.Checks), x.Reasons)
		}
		if !c.quiet && !open && len(x.Checks) == 0 {
			t.Errorf("%s: the check disappeared", name)
		}
	}
}

// A check in a sibling counts for a shared result only if it runs.
func TestSubtestCheckThatMayNotRun(t *testing.T) {
	const in = "import \"testing\"\n\nfunc TestTotal(t *testing.T) {\n\tr := total(1)\n\t%s\n\tt.Run(\"size\", func(t *testing.T) { if len(r) != 2 { t.Fatal() } })\n}\n"
	for name, c := range map[string]struct {
		sibling   string
		elsewhere int
		open      bool
	}{
		"always":             {`t.Run("one", func(t *testing.T) { if r != "ok" { t.Fatal() } })`, 1, false},
		"skipped":            {`t.Run("one", func(t *testing.T) { t.Skip(); if r != "ok" { t.Fatal() } })`, 0, false},
		"skipped sometimes":  {`t.Run("one", func(t *testing.T) { if testing.Short() { t.Skip() }; if r != "ok" { t.Fatal() } })`, 0, true},
		"started sometimes":  {`if testing.Short() { t.Run("one", func(t *testing.T) { if r != "ok" { t.Fatal() } }) }`, 0, true},
		"under a condition":  {`t.Run("one", func(t *testing.T) { if testing.Short() { if r != "ok" { t.Fatal() } } })`, 0, true},
		"for rows in a loop": {`for _, x := range []string{"ok", "no"} { t.Run("one", func(t *testing.T) { if r != x { t.Fatal() } }) }`, 2, false},
	} {
		x := members(t, golang(fmt.Sprintf(in, c.sibling)))["TestTotal/size"]
		if x == nil {
			t.Fatalf("%s: the subtest is missing", name)
		}
		open := slices.ContainsFunc(x.Unknowns, func(u *graph.Unknown) bool { return u.MayCheck })
		if len(x.Elsewhere) != c.elsewhere || open != c.open {
			t.Errorf("%s: %d checks elsewhere and open %v, for %v", name, len(x.Elsewhere), open, x.Reasons)
		}
	}
}

func TestValueThatIsReplacedBeforeItIsRead(t *testing.T) {
	const python, goHead = "from prod import bump\n\n\ndef test_a(rows):\n", "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n"
	for name, c := range map[string]struct {
		python, golang string
		lost           bool
	}{
		"replaced":                       {"    got = bump(1)\n    got = 2\n    assert got == 2\n", "\tgot := bump(1)\n\tgot = 2\n\tif got != 2 {\n\t\tt.Fatal()\n\t}\n}\n", true},
		"in one branch":                  {"    got = bump(1)\n    if ready():\n        got = 2\n    assert got == 2\n", "\tgot := bump(1)\n\tif ready() {\n\t\tgot = 2\n\t}\n\tif got != 2 {\n\t\tt.Fatal()\n\t}\n}\n", false},
		"in a loop":                      {"    got = bump(1)\n    for row in rows:\n        got = row\n    assert got == 2\n", "\tgot := bump(1)\n\tfor _, row := range rows() {\n\t\tgot = row\n\t}\n\tif got != 2 {\n\t\tt.Fatal()\n\t}\n}\n", false},
		"read in the next round":         {"    last = 0\n    while more(last):\n        last = bump(1)\n    last = 2\n    assert last == 2\n", "\tlast := 0\n\tfor more(last) {\n\t\tlast = bump(1)\n\t}\n\tlast = 2\n\tif last != 2 {\n\t\tt.Fatal()\n\t}\n}\n", false},
		"read by a function before":      {"    got = bump(1)\n    def show():\n        return got\n    first = show()\n    got = 2\n    assert got == 2\n", "\tgot := bump(1)\n\tshow := func() int { return got }\n\tfirst := show()\n\tgot = 2\n\tif got != 2 {\n\t\tt.Fatal(first)\n\t}\n}\n", false},
		"read by code that may have run": {"    got = bump(1)\n    register(lambda: got)\n    got = 2\n    assert got == 2\n", "\tgot := bump(1)\n\tregister(func() int { return got })\n\tgot = 2\n\tif got != 2 {\n\t\tt.Fatal()\n\t}\n}\n", false},
	} {
		for surface, files := range map[string]map[string]string{
			"py": {"prod.py": "def bump(n):\n    return n + 1\n", "test_a.py": python + c.python},
			"go": {"prod.go": "package a\n\nfunc bump(n int) int { return n + 1 }\n", "a_test.go": goHead + c.golang},
		} {
			lost := false
			for _, v := range lowered(t, files).Values {
				lost = lost || v.Killed
			}
			if lost != c.lost {
				t.Errorf("%s, %s: replaced before it was read is %t", surface, name, lost)
			}
		}
	}
}

// A condition that the test itself takes is what sends a path its way. What a
// check states is not.
func TestConditionThatSendsAPathItsWay(t *testing.T) {
	const python, goHead = "from prod import total\n\n\ndef test_a():\n", "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n"
	for name, c := range map[string]struct {
		python, golang string
		guards         string
	}{
		"a check":              {"    assert total(1) == 2\n", "\tif total(1) != 2 {\n\t\tt.Fatal()\n\t}\n}\n", ""},
		"two checks":           {"    assert total(1) == 2\n    assert total(2) == 3\n", "\tif total(1) != 2 {\n\t\tt.Fatal()\n\t}\n\tif total(2) != 3 {\n\t\tt.Fatal()\n\t}\n}\n", ""},
		"a return":             {"    if ready():\n        return\n    assert total(1) == 2\n", "\tif ready() {\n\t\treturn\n\t}\n\tif total(1) != 2 {\n\t\tt.Fatal()\n\t}\n}\n", "ready()=false ready()=true"},
		"a check that is last": {"    if ready:\n        run()\n        return\n    assert total(1) == 2\n", "\tif total(1) == 2 {\n\t\trun()\n\t} else {\n\t\tt.Fatal()\n\t}\n}\n", ""},
	} {
		for surface, files := range map[string]map[string]string{
			"py": {"prod.py": "def total(n):\n    return n + 1\n", "test_a.py": python + c.python},
			"go": {"prod.go": "package a\n\nfunc total(n int) int { return n + 1 }\n", "a_test.go": goHead + c.golang},
		} {
			if surface == "py" && name == "a check that is last" {
				continue // an assert has no other side
			}
			var guards []string
			for _, p := range lowered(t, files).Paths {
				if p.Guard != nil {
					guards = append(guards, fmt.Sprintf("%s=%t", p.Guard.Raw, p.TookThen))
				}
			}
			slices.Sort(guards)
			if got := strings.Join(guards, " "); got != c.guards {
				t.Errorf("%s, %s: paths depend on %q, want %q", surface, name, got, c.guards)
			}
		}
	}
}

// What a call writes is a fact about the value that the test holds.
func TestWhatACallWrites(t *testing.T) {
	const python, goHead = "from prod import act\n\n\ndef test_a():\n", "package a\n\nimport \"testing\"\n\ntype Box struct{ on bool }\n\nfunc TestA(t *testing.T) {\n\ta, b := makeA(), makeB()\n\tact(a, b)\n}\n"
	for name, c := range map[string]struct {
		python, call, golang string
		writes               string
	}{
		"the first argument":            {"def act(x, y):\n    x.on = True\n", "act(a, b)", "func act(x, y *Box) { x.on = true }", "makeA()"},
		"the second argument":           {"def act(x, y):\n    y.on = True\n", "act(a, b)", "func act(x, y *Box) { y.on = true }", "makeB()"},
		"through another function":      {"def act(x, y):\n    turn(y)\n\n\ndef turn(z):\n    z.on = True\n", "act(a, b)", "func act(x, y *Box) { turn(y) }\n\nfunc turn(z *Box) { z.on = true }", "makeB()"},
		"one of two":                    {"def act(x, y):\n    z = x or y\n    z.on = True\n", "act(a, b)", "func act(x, y *Box) {\n\tz := x\n\tif x.on {\n\t\tz = y\n\t}\n\tz.on = true\n}", "perhaps perhaps"},
		"an argument given by its name": {"def act(x, y):\n    x.on = True\n", "act(y=a, x=b)", "", "makeB()"},
		"nothing":                       {"def act(x, y):\n    return x.on\n", "act(a, b)", "func act(x, y *Box) bool { return x.on }", ""},
		"a copy":                        {"", "", "func act(x *Box, y *Box) {\n\tz := *x\n\tz.on = true\n}", "perhaps"},
	} {
		for surface, files := range map[string]map[string]string{
			"py": {"prod.py": c.python, "test_a.py": python + "    a, b = makeA(), makeB()\n    " + c.call + "\n"},
			"go": {"prod.go": "package a\n\n" + c.golang + "\n", "a_test.go": goHead},
		} {
			if surface == "py" && c.python == "" || surface == "go" && c.golang == "" {
				continue
			}
			var writes []string
			for _, op := range lowered(t, files).Operations {
				for _, e := range op.Effects {
					if e.Escapes {
						writes = append(writes, "perhaps")
					} else {
						writes = append(writes, e.Subject.Raw)
					}
				}
			}
			if got := strings.Join(writes, " "); got != c.writes {
				t.Errorf("%s, %s: writes %q, want %q", surface, name, got, c.writes)
			}
		}
	}
}

// Subtests that share a result are read together. What an unknown reaches has to
// stay as it was found.
func TestWhatAnUnknownReachesBesideSubtests(t *testing.T) {
	r, err := readCore(map[string]string{
		"prod.go":   "package a\n\nfunc total(n int) int { return n + 1 }\n",
		"a_test.go": "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n\tgot := total(1)\n\tt.Run(\"one\", func(t *testing.T) {\n\t\tother := total(2)\n\t\tregister(got, other)\n\t})\n\tt.Run(\"two\", func(t *testing.T) {\n\t\tif got != 2 {\n\t\t\tt.Fatal()\n\t\t}\n\t})\n}\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, x := range r.all() {
		for _, u := range x.Unknowns {
			var reach []string
			for _, v := range u.Reach {
				if v == nil {
					t.Fatalf("%s: %s reaches a value that is missing", x.Name, u.Reason)
				}
				reach = append(reach, v.Raw)
			}
			if u.Reason == "unresolved call" {
				found = true
				// The others share only the result that was there before the subtests.
				want := map[bool]string{true: "total(1) total(2)", false: "total(1)"}[strings.HasSuffix(x.Name, "/one")]
				if got := strings.Join(reach, " "); got != want {
					t.Errorf("%s: the call reaches %q, want %q", x.Name, got, want)
				}
			}
		}
	}
	if !found {
		t.Error("no unresolved call was found")
	}
}

// A call that is not resolved reaches what it is given, in whatever way. That
// it does not reach a value needs a proof.
func TestWhatAnUnresolvedCallReaches(t *testing.T) {
	const goHead = "package a\n\nimport \"testing\"\n\ntype Box struct{ part *Box }\n\nfunc TestA(t *testing.T) {\n\ta := makeA()\n\tb := makeB()\n\tbox := &Box{}\n"
	for name, c := range map[string]struct {
		python, golang string
		want           bool
	}{
		"an argument":          {"send(a)", "send(a)", true},
		"in a list":            {"send([b, a])", "send([]any{b, a})", true},
		"in a list of lists":   {"send([[a]])", "send([][]any{{a}})", true},
		"the receiver":         {"a.send()", "a.send()", true},
		"a part of it":         {"send(a.part)", "send(a.part)", true},
		"a member":             {"box.part = a\n    send(box)", "box.part = a\n\tsend(box)", true},
		"a member of a member": {"box.part = make()\n    box.part.part = a\n    send(box)", "box.part = &Box{}\n\tbox.part.part = a\n\tsend(box)", true},
		"in a function":        {"send(lambda: a)", "send(func() any { return a })", true},
		"inside a function":    {"box.part = a\n    send(lambda: box)", "box.part = a\n\tsend(func() any { return box })", true},
		"another value":        {"send(b)", "send(b)", false},
		"a member of another":  {"box.part = a\n    send(b)", "box.part = a\n\tsend(b)", false},
		"no longer a member":   {"box.part = a\n    box.part = b\n    send(box)", "box.part = a\n\tbox.part = b\n\tsend(box)", false},
	} {
		for surface, files := range map[string]map[string]string{
			"py": {"test_a.py": "class Box:\n    pass\n\n\ndef test_a():\n    a = makeA()\n    b = makeB()\n    box = Box()\n    " + c.python + "\n"},
			"go": {"a_test.go": goHead + "\t" + c.golang + "\n}\n"},
		} {
			test := lowered(t, files)
			reached := false
			for _, u := range test.Unknowns {
				if u.Call == nil || strings.HasPrefix(u.Call.Name, "make") {
					continue
				}
				for _, v := range test.Values {
					if v.Kind == "call" && v.Name == "makeA" {
						is, perhaps := u.Reaches(v)
						reached = reached || is || perhaps
					}
				}
			}
			settle(t, surface+" reaches "+name, reached == c.want, reached, fmt.Sprintf("%s, %s: reached is %t, want %t", surface, name, reached, c.want))
		}
	}
}

// Nothing comes after a call that always throws.
func TestCallThatAlwaysThrows(t *testing.T) {
	for name, c := range map[string]struct {
		python, golang string
		want           bool
	}{
		"it throws":            {"    raise ValueError('bad')\n", "\tpanic(\"bad\")\n", false},
		"it calls before":      {"    log(n)\n    raise ValueError('bad')\n", "\tlog(n)\n\tpanic(\"bad\")\n", false},
		"it throws sometimes":  {"    if n:\n        raise ValueError('bad')\n", "\tif n > 0 {\n\t\tpanic(\"bad\")\n\t}\n", true},
		"it returns sometimes": {"    if n:\n        return\n    raise ValueError('bad')\n", "\tif n > 0 {\n\t\treturn\n\t}\n\tpanic(\"bad\")\n", true},
		"it recovers":          {"    try:\n        raise ValueError('bad')\n    except ValueError:\n        pass\n", "\tdefer func() { recover() }()\n\tpanic(\"bad\")\n", true},
	} {
		for surface, files := range map[string]map[string]string{
			"py": {"prod.py": "def act(n):\n" + c.python + "\n\ndef total(n):\n    return n + 1\n", "test_a.py": "from prod import act, total\n\n\ndef test_a():\n    act(1)\n    total(1)\n"},
			"go": {"prod.go": "package a\n\nfunc act(n int) {\n" + c.golang + "}\n\nfunc total(n int) int { return n + 1 }\n", "a_test.go": "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n\tact(1)\n\ttotal(1)\n}\n"},
		} {
			got := slices.ContainsFunc(lowered(t, files).Paths, func(p *graph.Path) bool {
				return slices.ContainsFunc(p.Operations, func(o *graph.Operation) bool { return o.Name == "total" })
			})
			if got != c.want {
				t.Errorf("%s, %s: a later call is made: %t, want %t", surface, name, got, c.want)
			}
		}
	}
}

// What a function that nobody knows makes can be of any type, so a handler for
// one type takes it perhaps. The test then says which handler that is.
func TestHandlerOfSomethingUnknown(t *testing.T) {
	const made = "from shop import bad\nfrom vendor import make_error, Refused\n\n\ndef test_a():\n    try:\n        raise %s\n    except %s:\n        pass\n"
	for name, c := range map[string]struct {
		thrown, handler string
		want            verdictOfHandler
	}{
		"a type":                       {"ValueError('x')", "Exception", taken},
		"what the project makes":       {"bad()", "Exception", taken},
		"what is not known":            {"make_error()", "Exception", perhapsTaken},
		"what is not known, by all":    {"make_error()", "BaseException", taken},
		"a handler that is not known":  {"ValueError('x')", "Refused", perhapsTaken},
		"a handler of an unlike type":  {"ValueError('x')", "KeyError", notTaken},
		"one that the project derives": {"bad()", "KeyError", notTaken},
	} {
		x := lowered(t, map[string]string{
			"shop.py":   "def bad():\n    return ValueError('bad')\n",
			"test_a.py": fmt.Sprintf(made, c.thrown, c.handler),
		})
		got := handled(x)
		if got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
		said := slices.ContainsFunc(x.Unknowns, func(u *graph.Unknown) bool {
			return u.Reason == "a handler that may not take what is thrown"
		})
		if said != (c.want == perhapsTaken) {
			t.Errorf("%s: the handler is named as unknown: %t", name, said)
		}
	}
}

type verdictOfHandler int

const (
	notTaken verdictOfHandler = iota
	taken
	perhapsTaken
)

// handled says whether a handler stops what a test throws by itself.
func handled(x *graph.Test) verdictOfHandler {
	got := notTaken
	for _, p := range x.Paths {
		for _, e := range p.Exits {
			switch {
			case !e.Caught || e.Implicit:
			case p.Unknown:
				return perhapsTaken
			default:
				got = taken
			}
		}
	}
	return got
}

// An arm that takes whatever is left is the default, however it is written.
func TestLastPatternTakesAll(t *testing.T) {
	const test = "from shop import total\n\n\ndef test_a():\n    n = total(1)\n    match n:\n        case 2:\n            pass\n        case %s:\n            raise AssertionError(n)\n"
	for last, want := range map[string]string{"_": "equal", "other": "equal", "3": "not_equal", "_ if ready(n)": ""} {
		x := lowered(t, map[string]string{"shop.py": "def total(n):\n    return n + 1\n", "test_a.py": fmt.Sprintf(test, last)})
		if want == "" {
			if slices.ContainsFunc(x.Checks, func(c *graph.Check) bool { return c.Kind == "equal" }) {
				t.Errorf("case %s: a condition stands on it, and the match counts as an equality", last)
			}
			continue
		}
		if len(x.Checks) != 1 || x.Checks[0].Kind != want {
			t.Errorf("case %s: %d checks, want one that is %s", last, len(x.Checks), want)
		}
	}
}

// Some constructors choose a type below their own by the arguments they get.
func TestTypeThatAConstructorChooses(t *testing.T) {
	const test = "class Own(OSError):\n    pass\n\n\ndef test_a():\n    parts = read()\n    try:\n        raise %s\n    except %s:\n        pass\n"
	for name, c := range map[string]struct {
		thrown, handler string
		want            verdictOfHandler
	}{
		"below, two arguments":            {"OSError(2, 'x')", "FileNotFoundError", perhapsTaken},
		"below, one argument":             {"OSError('x')", "FileNotFoundError", notTaken},
		"below, no argument":              {"OSError()", "FileNotFoundError", notTaken},
		"below, without a call":           {"OSError", "FileNotFoundError", notTaken},
		"below, any number":               {"OSError(*parts)", "FileNotFoundError", perhapsTaken},
		"the type itself":                 {"OSError(2, 'x')", "OSError", taken},
		"above":                           {"OSError(2, 'x')", "Exception", taken},
		"beside":                          {"OSError(2, 'x')", "ValueError", notTaken},
		"a class of the project":          {"Own(2, 'x')", "FileNotFoundError", notTaken},
		"a class of the project, by it":   {"Own(2, 'x')", "Own", taken},
		"by a class of the project":       {"OSError(2, 'x')", "Own", notTaken},
		"another type with two arguments": {"LookupError(2, 'x')", "KeyError", notTaken},
		"a group, by its other parent":    {"BaseExceptionGroup('x', [ValueError()])", "Exception", perhapsTaken},
		"a group, by what is above both":  {"BaseExceptionGroup('x', [ValueError()])", "BaseException", taken},
	} {
		if got := handled(lowered(t, map[string]string{"test_a.py": fmt.Sprintf(test, c.thrown, c.handler)})); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// Above the limit, exits that lead to the same place are one path. What only
// some of them did is then not known of it.
func TestExitsThatBecomeOnePath(t *testing.T) {
	many := func(n int, first, last string) *graph.Test {
		return lowered(t, golang("import \"testing\"\n\nfunc TestTotal(t *testing.T) {\n\tn := 0\n\tdefer func() {\n\t\tif n != 1 {\n\t\t\tt.Error(n)\n\t\t}\n\t}()\n"+first+strings.Repeat("\tif flag() {\n\t\treturn\n\t}\n\tif total(1) != 2 {\n\t\tt.Error()\n\t}\n", n)+last+"}\n"))
	}
	for name, c := range map[string]struct {
		first, last string
		known       bool // the check in the deferred function reads one value on every path
	}{
		"set before all": {"\tn = 1\n", "", true},
		"set after all":  {"", "\tn = 1\n", false},
	} {
		x := many(300, c.first, c.last)
		if len(x.Paths) != 1 {
			t.Fatalf("%s: %d paths, want the case to be above the limit", name, len(x.Paths))
		}
		var deferred *graph.Check
		for _, k := range x.Checks {
			if len(k.Operands) == 2 && k.Operands[1].Raw == "1" {
				deferred = k
			}
		}
		if deferred == nil {
			t.Fatalf("%s: the deferred check is missing", name)
		}
		if got := !deferred.Operands[0].Unknown; got != c.known {
			t.Errorf("%s: the value in the deferred check is known: %t, want %t", name, got, c.known)
		}
		p := x.Paths[0]
		if !p.Unknown || x.IsPathSuccessful(p) {
			t.Errorf("%s: the path stands for others that ran other checks, and is not unknown", name)
		}
		if n := len(p.Checks); n > 1 {
			t.Errorf("%s: %d checks are certain on the one path, though some paths left before them", name, n)
		}
	}
}

// What recover gives depends on whether the code before it panicked. Neither
// side of a condition on it is certain, and the reason says so.
func TestConditionOnARecoveredFailure(t *testing.T) {
	const head = "import \"testing\"\n\nfunc TestTotal(t *testing.T) {\n"
	for name, c := range map[string]struct {
		body    string
		certain bool // a path is known to be possible
	}{
		"a check if it panicked":    {"\tdefer func() {\n\t\tif r := recover(); r != nil {\n\t\t\tif r != 1 {\n\t\t\t\tt.Error(r)\n\t\t\t}\n\t\t}\n\t}()\n\ttotal(1)\n", false},
		"a failure if it did not":   {"\tdefer func() {\n\t\tif r := recover(); r == nil {\n\t\t\tt.Fatal(\"no panic\")\n\t\t}\n\t}()\n\ttotal(1)\n", false},
		"through a variable":        {"\tdefer func() {\n\t\tr := recover()\n\t\tdid := r != nil\n\t\tif did {\n\t\t\tt.Error(r)\n\t\t}\n\t}()\n\ttotal(1)\n", false},
		"not in a deferred call":    {"\tif r := recover(); r != nil {\n\t\tt.Error(r)\n\t}\n", false},
		"a panic that it may stop":  {"\tdefer func() { recover() }()\n\tpanic(1)\n", false},
		"nothing asks":              {"\tdefer func() { recover() }()\n\ttotal(1)\n", true},
		"another function is asked": {"\tdefer func() {\n\t\tif r := other(); r != nil {\n\t\t\tt.Error(r)\n\t\t}\n\t}()\n\ttotal(1)\n", true},
	} {
		x := lowered(t, golang(head+c.body+"}\n"))
		if got := slices.ContainsFunc(x.Paths, func(p *graph.Path) bool { return !p.Unknown }); got != c.certain {
			t.Errorf("%s: a path is certain: %t, want %t", name, got, c.certain)
		}
		said := slices.ContainsFunc(x.Unknowns, func(u *graph.Unknown) bool {
			return u.Reason == "what this gives depends on how the code before it ended"
		})
		if want := strings.Contains(c.body, "recover"); said != want {
			t.Errorf("%s: the reason is given: %t, want %t", name, said, want)
		}
	}
}

// A check that is sure to fail ends the test, also where nothing looks at how.
func TestCheckThatIsSureToFail(t *testing.T) {
	for name, c := range map[string]struct {
		python, golang string
		want           bool // the rest runs
	}{
		"it fails":           {"    n = 1\n    assert n == 2\n", "\tn := 1\n\tif n != 2 {\n\t\tt.Fatal(n)\n\t}\n", false},
		"it holds":           {"    n = 1\n    assert n == 1\n", "\tn := 1\n\tif n != 1 {\n\t\tt.Fatal(n)\n\t}\n", true},
		"it is not known":    {"    n = make()\n    assert n == 2\n", "\tn := make2()\n\tif n != 2 {\n\t\tt.Fatal(n)\n\t}\n", true},
		"it fails and stays": {"", "\tn := 1\n\tif n != 2 {\n\t\tt.Error(n)\n\t}\n", true},
	} {
		for surface, files := range map[string]map[string]string{
			"py": {"test_a.py": "def test_a():\n" + c.python + "    total(1)\n"},
			"go": {"a_test.go": "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n" + c.golang + "\ttotal(1)\n}\n"},
		} {
			if surface == "py" && c.python == "" {
				continue // each failed check ends a test in Python
			}
			got := slices.ContainsFunc(lowered(t, files).Paths, func(p *graph.Path) bool {
				return slices.ContainsFunc(p.Operations, func(o *graph.Operation) bool { return o.Name == "total" })
			})
			if got != c.want {
				t.Errorf("%s, %s: the rest runs: %t, want %t", surface, name, got, c.want)
			}
		}
	}
}

// A fixture can end before its yield, if what it opens may take a failure. The
// framework then fails, so no path on which the test passes leaves out its check.
func TestProviderThatEndsBeforeItsYield(t *testing.T) {
	const fixture = "import pytest\nfrom vendor import opened\n\n\n@pytest.fixture\ndef path():\n    with opened() as p:\n        yield %s\n\n\ndef test_a(path):\n    assert path\n"
	for _, value := range []string{"p", "str(p)", "p.name()"} {
		x := lowered(t, map[string]string{"test_a.py": fmt.Sprintf(fixture, value)})
		if len(x.Checks) != 1 {
			t.Fatalf("yield %s: %d checks", value, len(x.Checks))
		}
		for _, p := range x.Paths {
			failed := slices.ContainsFunc(p.Exits, func(e *graph.Exit) bool { return !e.Caught })
			if !failed && !slices.Contains(p.Checks, x.Checks[0]) {
				t.Errorf("yield %s: a path passes without the check", value)
			}
		}
	}
}

// Which value a fixture gives is open if it has several places that yield.
func TestProviderThatYieldsAtSeveralPlaces(t *testing.T) {
	for body, open := range map[string]bool{"    yield 1\n": false, "    if on():\n        yield 1\n    else:\n        yield 2\n": true} {
		x := lowered(t, map[string]string{"test_a.py": "import pytest\nfrom vendor import on\n\n\n@pytest.fixture\ndef size():\n" + body + "\n\ndef test_a(size):\n    assert size == 1\n"})
		got := slices.ContainsFunc(x.Unknowns, func(u *graph.Unknown) bool { return u.Extent == graph.DeclarationExtent })
		if got != open {
			t.Errorf("%q: the value is open: %t, want %t", body, got, open)
		}
	}
}

// TestReasonOfAPath asks what a loop of open length says of its test. It is why
// one path is unknown, and no gap in what the test holds.
func TestReasonOfAPath(t *testing.T) {
	for name, c := range map[string]struct {
		code       string
		incomplete bool
	}{
		"open length":     {"for x in ITEMS:\n        assert x", false},
		"known length":    {"for x in [1]:\n        assert x", false},
		"unresolved call": {"for x in ITEMS:\n        assert away(x)", true},
	} {
		x := lowered(t, map[string]string{"test_a.py": "from vendorlib import away\nITEMS = list(range(3))\n\ndef test_a():\n    " + c.code + "\n"})
		if name == "open length" && !slices.Contains(x.Reasons, "how many elements a value has") {
			t.Errorf("%s: the reasons are %q", name, x.Reasons)
		}
		if x.Incomplete() != c.incomplete {
			t.Errorf("%s: incomplete is %t", name, x.Incomplete())
		}
	}
}

// TestResourceMayFail tells a file, which can be missing, from a setting that
// holds for a block. Neither is followed yet.
func TestResourceMayFail(t *testing.T) {
	for call, setup := range map[string]bool{"open(\"a\")": false, "warnings.catch_warnings()": true} {
		test := lowered(t, map[string]string{"test_a.py": "import warnings\n\ndef test_it():\n    with " + call + ":\n        assert 1 == 1\n"})
		if len(test.Operations) == 0 {
			t.Fatalf("%s: no operation", call)
		}
		if op := test.Operations[0]; op.MockSetup != setup || op.Total || op.Pure || !op.Unknown {
			t.Errorf("%s: setup %t, total %t, pure %t, unknown %t", call, op.MockSetup, op.Total, op.Pure, op.Unknown)
		}
	}
}

// A constant is known where it is read through the package or module that has it,
// as long as nothing can have put another value there.
func TestConstantOfAModule(t *testing.T) {
	py := func(body string) map[string]string {
		return map[string]string{"limits.py": "SIZE = 3\nopen_size = 3\n\ndef grow():\n    global open_size\n    open_size = 4\n", "test_a.py": "import limits\n\ndef test_a(monkeypatch):\n" + body}
	}
	golang := func(body string) map[string]string {
		return map[string]string{"go.mod": "module example.com/shop\n", "limits/limits.go": "package limits\n\nconst Size = 3\n\nvar Open = 3\n\nfunc Grow() { Open = 4 }\n",
			"a_test.go": "package shop\n\nimport (\n\t\"testing\"\n\n\t\"example.com/shop/limits\"\n)\n\nfunc TestA(t *testing.T) {\n" + body + "}\n"}
	}
	for name, c := range map[string]struct {
		files map[string]string
		value string // of the last operand, or nothing if it is not known
	}{
		"py":                          {py("    assert make() == limits.SIZE\n"), "3"},
		"py, that a function writes":  {py("    assert make() == limits.open_size\n"), ""},
		"py, after the test wrote it": {py("    got = make()\n    limits.SIZE = 5\n    assert got == limits.SIZE\n"), "5"},
		"py, written and then a call": {py("    limits.SIZE = 5\n    assert make() == limits.SIZE\n"), ""}, // which can write it too
		"py, replaced for the test":   {py("    monkeypatch.setattr(limits, 'SIZE', 5)\n    assert make() == limits.SIZE\n"), "5"},
		"go":                          {golang("\tif got := make1(); got != limits.Size {\n\t\tt.Fatal()\n\t}\n"), "3"},
		"go, that a function writes":  {golang("\tif got := make1(); got != limits.Open {\n\t\tt.Fatal()\n\t}\n"), ""},
	} {
		x := lowered(t, c.files)
		if len(x.Checks) != 1 || len(x.Checks[0].Operands) != 2 {
			t.Fatalf("%s: %d checks", name, len(x.Checks))
		}
		got := ""
		if v := x.Checks[0].Operands[1]; v.Kind == "number" && !v.Unknown {
			got = v.Raw
		}
		if got != c.value {
			t.Errorf("%s: the constant is %q, want %q", name, got, c.value)
		}
	}
}

// TestResourcePostponedBinding verifies that opening a postponed (generator)
// context manager binds the `as` target to an unknown opened value rather than
// the always-truthy waiting generator object, while calling it without `with`
// keeps the always-truthy generator object.
func TestResourcePostponedBinding(t *testing.T) {
	base := "from contextlib import contextmanager\n\n@contextmanager\ndef open_it():\n    yield 0\n\n"
	opened := lowered(t, map[string]string{"test_a.py": base + "def test_a():\n    with open_it() as got:\n        assert got\n"})
	if len(opened.Checks) != 1 || len(opened.Checks[0].Operands) != 1 {
		t.Fatalf("with open_it(): got %d checks", len(opened.Checks))
	}
	v := opened.Checks[0].Operands[0]
	if v.Kind != "opened" || !v.Unknown || v.AlwaysTruthy {
		t.Errorf("with open_it() as got: kind=%q unknown=%t alwaysTruthy=%t, want kind=opened unknown=true alwaysTruthy=false", v.Kind, v.Unknown, v.AlwaysTruthy)
	}

	direct := lowered(t, map[string]string{"test_a.py": base + "def test_a():\n    got = open_it()\n    assert got\n"})
	if len(direct.Checks) != 1 || len(direct.Checks[0].Operands) != 1 {
		t.Fatalf("direct open_it(): got %d checks", len(direct.Checks))
	}
	d := direct.Checks[0].Operands[0]
	if !d.AlwaysTruthy || d.Kind == "opened" {
		t.Errorf("direct open_it(): kind=%q alwaysTruthy=%t, want alwaysTruthy=true and kind!=opened", d.Kind, d.AlwaysTruthy)
	}
}

// TestThrowingOperatorAndAccessorLeavesUnresolved verifies that a user-defined
// operator or property getter that raises without writing variables produces an
// unresolved, non-total operation and an Unknown at the expression line (making
// the test incomplete), while a plain returning control produces no unresolved
// operation, zero unknowns, and keeps the following check on a modeled path.
func TestThrowingOperatorAndAccessorLeavesUnresolved(t *testing.T) {
	for name, c := range map[string]struct {
		code       string
		exprLine   int
		afterLine  int
		unresolved bool
	}{
		"throwing operator": {
			"class Box:\n    def __eq__(self, other):\n        raise ValueError()\n\ndef test_a():\n    b = Box()\n    b == 1\n    assert 1 == 1\n",
			7, 8, true,
		},
		"plain operator control": {
			"class Box:\n    def __eq__(self, other):\n        return True\n\ndef test_a():\n    b = Box()\n    b == 1\n    assert 1 == 1\n",
			7, 8, false,
		},
		"throwing property": {
			"class Box:\n    @property\n    def value(self):\n        raise ValueError()\n\ndef test_a():\n    b = Box()\n    _ = b.value\n    assert 1 == 1\n",
			8, 9, true,
		},
		"plain property control": {
			"class Box:\n    @property\n    def value(self):\n        return 1\n\ndef test_a():\n    b = Box()\n    _ = b.value\n    assert 1 == 1\n",
			8, 9, false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			x := lowered(t, map[string]string{"test_a.py": c.code})
			hasUnresolvedAtLine := slices.ContainsFunc(x.Operations, func(op *graph.Operation) bool {
				return op.Unknown && !op.Total && op.Line == c.exprLine
			})
			if hasUnresolvedAtLine != c.unresolved {
				t.Errorf("unresolved non-total op at line %d = %t, want %t (ops=%v)", c.exprLine, hasUnresolvedAtLine, c.unresolved, x.Operations)
			}
			hasUnknownAtLine := slices.ContainsFunc(x.Unknowns, func(u *graph.Unknown) bool {
				return u.Site.Line == c.exprLine
			})
			if hasUnknownAtLine != c.unresolved {
				t.Errorf("unknown at line %d = %t, want %t (unknowns=%v)", c.exprLine, hasUnknownAtLine, c.unresolved, x.Unknowns)
			}
			if x.Incomplete() != c.unresolved {
				t.Errorf("Incomplete() = %t, want %t (unknowns=%v)", x.Incomplete(), c.unresolved, x.Unknowns)
			}
			if !c.unresolved && len(x.Unknowns) != 0 {
				t.Errorf("control should have no unknowns, got %v", x.Unknowns)
			}
			i := slices.IndexFunc(x.Checks, func(k *graph.Check) bool { return k.Line == c.afterLine })
			if i < 0 {
				t.Fatalf("no check on line %d (checks=%v)", c.afterLine, x.Checks)
			}
			if !c.unresolved {
				if on, known := x.OnModeledPath(x.Checks[i]); !on || !known {
					t.Errorf("control check (line %d): on=%v known=%v, want true, true", c.afterLine, on, known)
				}
			}
		})
	}
}

// TestCheckOfAFailureRuns verifies execution reachability for expected-failure
// checks: activation after setup is distinct from accepting a failure,
// satisfying the check, and continuing beyond it.
func TestCheckOfAFailureRuns(t *testing.T) {
	const defs = "import pytest\nimport vendor\nfrom shop import total\n\ndef fails(x):\n    if x < 0:\n        raise ValueError('x')\n    raise RuntimeError('y')\n\ndef boom():\n    raise KeyError('setup')\n\ndef test_total():\n"
	type want struct{ on, known bool }
	yes, no, open := want{true, true}, want{false, true}, want{false, false}
	checkAt := func(t *testing.T, x *graph.Test, line int) *graph.Check {
		t.Helper()
		i := slices.IndexFunc(x.Checks, func(k *graph.Check) bool { return k.Line == line })
		if i < 0 {
			t.Fatalf("no check on line %d (checks: %v)", line, x.Checks)
		}
		return x.Checks[i]
	}
	assertReach := func(t *testing.T, x *graph.Test, label string, line int, w want) *graph.Check {
		t.Helper()
		k := checkAt(t, x, line)
		if on, known := x.OnModeledPath(k); on != w.on || known != w.known {
			t.Errorf("%s (line %d): on=%v known=%v, want %v, %v", label, line, on, known, w.on, w.known)
		}
		return k
	}
	type probe struct {
		label string
		line  int
		want  want
	}
	for name, c := range map[string]struct {
		body   string
		probes []probe
		extra  func(*testing.T, *graph.Test)
	}{
		"several failures": {
			body:   "    with pytest.raises(Exception):\n        fails(1)\n        vendor.work()\n",
			probes: []probe{{"outer", 14, yes}},
		},
		"a check in the block": {
			body:   "    with pytest.raises(Exception):\n        assert total(1) == 2\n        fails(1)\n",
			probes: []probe{{"outer", 14, yes}, {"inner assert", 15, yes}},
		},
		"setup failure prevents activation": {
			body:   "    with pytest.raises(boom()):\n        raise ValueError('x')\n",
			probes: []probe{{"raises", 14, no}},
		},
		"nested setup failure leaves outer active and inner unactivated": {
			body:   "    with pytest.raises(Exception):\n        with pytest.raises(boom()):\n            raise ValueError('x')\n",
			probes: []probe{{"outer", 14, yes}, {"inner", 15, no}},
		},
		"normal completion without throw still executes expected_failure check": {
			body:   "    with pytest.raises(Exception):\n        x = 1\n    assert total(1) == 2\n",
			probes: []probe{{"raises", 14, yes}, {"post-outer", 16, no}},
			extra: func(t *testing.T, x *graph.Test) {
				c := checkAt(t, x, 14)
				if exited, known := x.AllPathsExitBefore(c); exited || !known {
					t.Errorf("AllPathsExitBefore: exited=%v known=%v, want false, true", exited, known)
				}
				for _, p := range x.Paths {
					if nothing, known := x.ChecksNothingOn(p); nothing || !known {
						t.Errorf("ChecksNothingOn: nothing=%v known=%v, want false, true", nothing, known)
					}
				}
			},
		},
		"known matching continues past block": {
			body:   "    with pytest.raises(ValueError):\n        raise ValueError('x')\n    assert total(1) == 2\n",
			probes: []probe{{"raises", 14, yes}, {"post-outer", 16, yes}},
		},
		"known nonmatching inner skips post-inner and satisfies outer": {
			body: "    with pytest.raises(Exception):\n        with pytest.raises(KeyError):\n            raise ValueError('x')\n        assert total(1) == 2\n    assert total(2) == 3\n",
			probes: []probe{
				{"outer", 14, yes},
				{"inner", 15, yes},
				{"post-inner", 17, no},
				{"post-outer", 18, yes},
			},
		},
		"unresolved inner handler keeps both activations and doubts both post checks": {
			body: "    with pytest.raises(Exception):\n        with pytest.raises(vendor.Error):\n            raise ValueError('x')\n        assert total(1) == 2\n    assert total(2) == 3\n",
			probes: []probe{
				{"outer", 14, yes},
				{"inner", 15, yes},
				{"post-inner", 17, open},
				{"post-outer", 18, open},
			},
		},
		"earlier doubtful handler before block doubts activation": {
			body:   "    try:\n        raise ValueError('x')\n    except vendor.Error:\n        pass\n    with pytest.raises(Exception):\n        raise RuntimeError('y')\n",
			probes: []probe{{"raises", 18, open}},
		},
		"earlier doubtful handler enclosing block doubts activation": {
			body:   "    try:\n        raise ValueError('x')\n    except vendor.Error:\n        with pytest.raises(Exception):\n            raise RuntimeError('y')\n",
			probes: []probe{{"raises", 17, open}},
		},
		"doubtful handler inside block keeps outer activation and doubts checks behind it": {
			body: "    with pytest.raises(Exception):\n        try:\n            raise ValueError('x')\n        except vendor.Error:\n            pass\n        assert total(1) == 2\n    assert total(2) == 3\n",
			probes: []probe{
				{"outer", 14, yes},
				{"post-handler in block", 19, open},
				{"post-outer", 20, open},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			x := lowered(t, python(defs+c.body))
			for _, p := range c.probes {
				assertReach(t, x, p.label, p.line, p.want)
			}
			if c.extra != nil {
				c.extra(t, x)
			}
		})
	}
}

// TestResourceUncertainSuppressionMarksCheckUncertain exercises resource exit
// suppression and cleanup reachability using OnModeledPath:
//   - possible suppression marks a post-block check unknown (false, false) while
//     a check before the block stays on a modeled path (true, true),
//   - definite True reaches the post-block check (true, true),
//   - definite False and effect=resource propagate (false, true),
//   - a cleanup that raises independently prevents reaching the post-block check.
func TestResourceUncertainSuppressionMarksCheckUncertain(t *testing.T) {
	type want struct{ on, known bool }
	yes, no, open := want{true, true}, want{false, true}, want{false, false}
	for name, c := range map[string]struct {
		code       string
		beforeLine int
		afterLine  int
		wantBefore want
		wantAfter  want
	}{
		"possible suppression": {
			"import vendor\n\nclass Guard:\n    def __enter__(self): return self\n    def __exit__(self, *a): return vendor.flag\n\ndef test_a():\n    assert 1 == 1\n    with Guard():\n        raise ValueError()\n    assert 1 == 2\n",
			8, 11, yes, open,
		},
		"definite true absorbs": {
			"class Guard:\n    def __enter__(self): return self\n    def __exit__(self, *a): return True\n\ndef test_a():\n    assert 1 == 1\n    with Guard():\n        raise ValueError()\n    assert 1 == 2\n",
			6, 9, yes, yes,
		},
		"definite false propagates": {
			"class Guard:\n    def __enter__(self): return self\n    def __exit__(self, *a): return False\n\ndef test_a():\n    assert 1 == 1\n    with Guard():\n        raise ValueError()\n    assert 1 == 2\n",
			6, 9, yes, no,
		},
		"builtin open resource propagates": {
			"def test_a():\n    assert 1 == 1\n    with open('a'):\n        raise ValueError()\n    assert 1 == 2\n",
			2, 5, yes, no,
		},
		"cleanup raises independently": {
			"class Guard:\n    def __enter__(self): return self\n    def __exit__(self, *a): raise RuntimeError()\n\ndef test_a():\n    assert 1 == 1\n    with Guard():\n        pass\n    assert 1 == 2\n",
			6, 9, yes, no,
		},
	} {
		t.Run(name, func(t *testing.T) {
			x := lowered(t, map[string]string{"test_a.py": c.code})
			checkAt := func(line int) *graph.Check {
				i := slices.IndexFunc(x.Checks, func(k *graph.Check) bool { return k.Line == line })
				if i < 0 {
					t.Fatalf("no check on line %d (checks=%v)", line, x.Checks)
				}
				return x.Checks[i]
			}
			if on, known := x.OnModeledPath(checkAt(c.beforeLine)); on != c.wantBefore.on || known != c.wantBefore.known {
				t.Errorf("before check (line %d): on=%v known=%v, want %v, %v", c.beforeLine, on, known, c.wantBefore.on, c.wantBefore.known)
			}
			if on, known := x.OnModeledPath(checkAt(c.afterLine)); on != c.wantAfter.on || known != c.wantAfter.known {
				t.Errorf("after check (line %d): on=%v known=%v, want %v, %v", c.afterLine, on, known, c.wantAfter.on, c.wantAfter.known)
			}
		})
	}
}

func TestHandlerRethrowAndExitPreservation(t *testing.T) {
	// Handler throw soundness: bare, named, aliased, and nested-handler rethrows
	// of any active caught failure stay failing exit paths without fabricating
	// a guard check; throwing a new assertion failure (or a distinct exception
	// saved from an already-exited handler) preserves both the independent check
	// identity and the failing exit path.
	for name, tc := range map[string]struct {
		prefix         string
		handler        string
		wantGuardCheck bool
	}{
		"bare rethrow":                {"", "if os.environ.get('STRICT'):\n            raise", false},
		"named rethrow":               {"", "if os.environ.get('STRICT'):\n            raise failure", false},
		"aliased named rethrow":       {"", "alias = failure\n        if os.environ.get('STRICT'):\n            raise alias", false},
		"new assertion failure guard": {"", "if os.environ.get('STRICT'):\n            raise AssertionError('new')", true},
		"nested handler rethrowing outer caught failure": {
			"",
			"try:\n            raise ValueError('inner')\n        except ValueError:\n            if os.environ.get('STRICT'):\n                raise failure",
			false,
		},
		"exception saved from exited handler": {
			"saved = None\n    try:\n        raise ValueError('prior')\n    except ValueError as prior:\n        saved = prior\n    ",
			"if os.environ.get('STRICT'):\n            raise saved",
			true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			src := "import os\n\ndef test_h():\n    " + tc.prefix + "try:\n        assert False\n    except AssertionError as failure:\n        " + tc.handler + "\n"
			assertLine := 5 + strings.Count(tc.prefix, "\n")
			x := lowered(t, python(src))
			var assertCheck, guardCheck *graph.Check
			for _, k := range x.Checks {
				if k.Line == assertLine {
					assertCheck = k
				} else {
					guardCheck = k
				}
			}
			if assertCheck == nil {
				t.Fatalf("%s: missing caught assert False check on line %d", name, assertLine)
			}
			if tc.wantGuardCheck && guardCheck == nil {
				t.Errorf("%s: expected independent guard check inside handler, got only %+v", name, x.Checks)
			}
			if !tc.wantGuardCheck && guardCheck != nil {
				t.Errorf("%s: rethrow must not fabricate a guard check, got %+v", name, guardCheck)
			}
			hasCaughtFail, hasCaughtPass := false, false
			for _, p := range x.Paths {
				caughtAssert := slices.ContainsFunc(p.Exits, func(ex *graph.Exit) bool {
					return ex != nil && ex.Kind == "throw" && ex.Caught && ex.Check == assertCheck
				})
				if !caughtAssert {
					continue
				}
				if p.IsSuccessful() {
					hasCaughtPass = true
				} else if slices.ContainsFunc(p.Exits, func(ex *graph.Exit) bool {
					return ex != nil && ex.Kind == "throw" && !ex.Caught
				}) {
					hasCaughtFail = true
				}
			}
			if !hasCaughtFail || !hasCaughtPass {
				t.Errorf("%s: want both caught-failing (uncaught throw exit) and caught-passing paths, got fail=%v pass=%v", name, hasCaughtFail, hasCaughtPass)
			}
		})
	}

	// Verify actual bundled T624 rule output on the nested-handler outer rethrow:
	// the test still matches T624 (swallowing path exists) with exactly 1 check
	// executed (no spurious guard check fabricated on the rethrow condition).
	t.Run("bundled T624 output on nested handler outer rethrow", func(t *testing.T) {
		plan := *pairPlan(t)
		src := "import os\n\ndef test_h():\n    try:\n        assert False\n    except AssertionError as failure:\n        try:\n            raise ValueError('inner')\n        except ValueError:\n            if os.environ.get('STRICT'):\n                raise failure\n"
		got, detail, _ := answer(plan, pair{Surface: "py", Rule: "T624"}, &pairCase{Expect: []string{"match"}, files: python(src)})
		if got != "match" {
			t.Fatalf("bundled T624 got %s (%s), want match", got, detail)
		}
	})
}
