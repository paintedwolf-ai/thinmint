package main

import (
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

var (
	testBundledOnce sync.Once
	testBundledPlan *query.Plan
	testBundledErr  error
)

func bundledPlanForTests(t *testing.T) *query.Plan {
	t.Helper()
	testBundledOnce.Do(func() {
		testBundledPlan, testBundledErr = compile("", false)
	})
	if testBundledErr != nil {
		t.Fatal(testBundledErr)
	}
	return testBundledPlan
}

// lossScan scans the working files (against base when given) and returns the
// report with per-declaration diagnostics. One and six workers must agree.
func lossScan(t *testing.T, base, working map[string]string) *engine.Report {
	t.Helper()
	if base == nil {
		base = map[string]string{"README": "fixture\n"}
	}
	scanRevisions(t, base, working)
	p := bundledPlanForTests(t)
	var reports []*engine.Report
	for _, workers := range []int{1, 6} {
		o := engine.Options{Diagnostics: true, Severity: "low", Workers: workers}
		if base["README"] == "" {
			o.Base = "HEAD"
		}
		r, err := engine.Scan(p, o)
		if err != nil {
			t.Fatal(err)
		}
		reports = append(reports, r)
	}
	if !reflect.DeepEqual(reports[0].Groups, reports[1].Groups) || !reflect.DeepEqual(reports[0].Diagnostics, reports[1].Diagnostics) || !reflect.DeepEqual(reports[0].Run, reports[1].Run) {
		t.Fatal("report changed with worker count")
	}
	return reports[1]
}

func diagnosticsByTest(r *engine.Report) map[string]engine.Diagnostic {
	out := map[string]engine.Diagnostic{}
	for _, d := range r.Diagnostics {
		out[d.Test] = d
	}
	return out
}

// sameEvidence compares what a reviewer sees for a declaration, independent
// of byte offsets that shift when an earlier statement changes length.
func sameEvidence(a, b engine.Diagnostic) bool {
	type view struct {
		Stage, Test         string
		Line, Checks        int
		Skipped, Unresolved bool
		Reasons             []string
	}
	project := func(d engine.Diagnostic) view {
		v := view{d.Stage, d.Test, d.Declaration.Line, d.Checks, d.Skipped, d.Unresolved, nil}
		for _, c := range d.Causes {
			v.Reasons = append(v.Reasons, c.Reason)
		}
		return v
	}
	return reflect.DeepEqual(project(a), project(b))
}

func lossCause(d engine.Diagnostic) (engine.Cause, bool) {
	for _, c := range d.Causes {
		if c.Reason == "source that could not be read" {
			return c, true
		}
	}
	return engine.Cause{}, false
}

func rulesFor(r *engine.Report, test string) []string {
	var out []string
	for _, g := range r.Groups {
		if g.Test == test {
			for _, f := range g.Findings {
				out = append(out, f.Rule.ID)
			}
		}
	}
	return out
}

// Only the declaration that contains the loss changes. Its neighbors keep
// their stage, causes and findings, and the lost one reports its site.
func TestParseLossStaysInsideItsDeclaration(t *testing.T) {
	const file = `package p

import "testing"

func TestFirst(t *testing.T) { if value(1) != 2 { t.Fatal("x") } }

func TestRows(t *testing.T) { rows := fetch(); for _, row := range rows { if row == nil { t.Fatal() } } }

func TestLost(t *testing.T) {
	p := %s
	if *p != 3 { t.Fatal("x") }
}

func TestFourth(t *testing.T) { if value(2) != 3 { t.Fatal("x") } }

func TestFifth(t *testing.T) { if value(3) != 4 { t.Fatal("x") } }
`
	lossy := lossScan(t, nil, map[string]string{"five_test.go": strings.Replace(file, "%s", "new(int64(3))", 1)})
	control := lossScan(t, nil, map[string]string{"five_test.go": strings.Replace(file, "%s", "ptr(int64(3))", 1)})

	got, want := diagnosticsByTest(lossy), diagnosticsByTest(control)
	if len(got) != 5 || len(want) != 5 {
		t.Fatalf("declarations %d and %d", len(got), len(want))
	}
	for _, name := range []string{"TestFirst", "TestRows", "TestFourth", "TestFifth"} {
		if !reflect.DeepEqual(got[name], want[name]) {
			t.Fatalf("%s changed:\n%+v\n%+v", name, got[name], want[name])
		}
	}
	if !slices.Contains(rulesFor(lossy, "TestRows"), "T621") || !reflect.DeepEqual(rulesFor(lossy, "TestRows"), rulesFor(control, "TestRows")) {
		t.Fatalf("neighbor finding lost: %v vs %v", rulesFor(lossy, "TestRows"), rulesFor(control, "TestRows"))
	}
	lost := got["TestLost"]
	cause, ok := lossCause(lost)
	if lost.Stage != "parse_loss" || !lost.Unresolved || lost.Skipped || !ok || cause.Site.Line != 10 {
		t.Fatalf("lost declaration %+v", lost)
	}
	if _, ok := lossCause(want["TestLost"]); ok || want["TestLost"].Stage == "parse_loss" {
		t.Fatalf("control declaration %+v", want["TestLost"])
	}
	if !slices.Contains(lossy.Run.Warnings, "five_test.go: incomplete parse affects 1 declarations") || len(control.Run.Warnings) != 0 {
		t.Fatalf("warnings %q and %q", lossy.Run.Warnings, control.Run.Warnings)
	}
}

// Loss inside the weak test suppresses its finding. The control is the same
// test with valid syntax.
func TestParseLossEmitsNoFinding(t *testing.T) {
	const file = "package p\nimport \"testing\"\nfunc TestRows(t *testing.T) { rows := fetch(%s); for _, row := range rows { if row == nil { t.Fatal() } } }\n"
	lossy := lossScan(t, nil, map[string]string{"rows_test.go": strings.Replace(file, "%s", "new(1)", 1)})
	control := lossScan(t, nil, map[string]string{"rows_test.go": strings.Replace(file, "%s", "one(1)", 1)})
	if len(lossy.Groups) != 0 || !slices.Contains(rulesFor(control, "TestRows"), "T621") {
		t.Fatalf("groups %d, control %v", len(lossy.Groups), rulesFor(control, "TestRows"))
	}
}

// A lossy module-level statement costs only the declarations that read a
// name it binds. vi.mock binds nothing the tests read.
func TestModuleLossCostsOnlyItsReaders(t *testing.T) {
	const file = `import { vi, test, expect } from "vitest";
import { f } from "./f";

vi.mock("./dep", async (orig) => {
  const mod = await orig<typeof import("./dep")>();
  return { ...mod };
});
const dep = load<%s>();

test("plain", () => {
  expect(f(1)).toBe(2);
});
test("reader", () => {
  expect(dep.value).toBe(2);
});
`
	for _, ext := range []string{"ts", "tsx"} {
		path := "module.test." + ext
		lossy := lossScan(t, nil, map[string]string{path: strings.Replace(file, "%s", `typeof import("./dep")`, 1)})
		control := lossScan(t, nil, map[string]string{path: strings.Replace(strings.Replace(file, "%s", "Dep", 1), `orig<typeof import("./dep")>()`, "orig<Dep>()", 1)})
		got, want := diagnosticsByTest(lossy), diagnosticsByTest(control)
		if !sameEvidence(got["plain"], want["plain"]) {
			t.Fatalf("%s: plain changed:\n%+v\n%+v", ext, got["plain"], want["plain"])
		}
		cause, ok := lossCause(got["reader"])
		if !ok || got["reader"].Stage != "parse_loss" || cause.Site.Line != 8 {
			t.Fatalf("%s: reader %+v", ext, got["reader"])
		}
		if _, ok := lossCause(want["reader"]); ok {
			t.Fatalf("%s: control reader %+v", ext, want["reader"])
		}
		if !slices.Contains(lossy.Run.Warnings, path+": incomplete parse affects 1 declarations") {
			t.Fatalf("%s: warnings %q", ext, lossy.Run.Warnings)
		}
	}
}

// A hook assigns what its suite's tests read. Loss in the hook reaches the
// test that reads the value, and no test in a sibling suite.
func TestHookLossReachesItsReaders(t *testing.T) {
	const file = `import { test, expect, describe, beforeEach } from "vitest";

describe("suite", () => {
  let value: number;
  beforeEach(() => {
    value = make<%s>();
  });
  test("reads", () => {
    expect(value).toBe(2);
  });
});
describe("sibling", () => {
  test("other", () => {
    expect(f(1)).toBe(2);
  });
});
`
	lossy := diagnosticsByTest(lossScan(t, nil, map[string]string{"hook.test.ts": strings.Replace(file, "%s", `typeof import("./x")`, 1)}))
	control := diagnosticsByTest(lossScan(t, nil, map[string]string{"hook.test.ts": strings.Replace(file, "%s", "X", 1)}))
	if lossy["reads"].Stage != "parse_loss" || control["reads"].Stage == "parse_loss" {
		t.Fatalf("reader %+v, control %+v", lossy["reads"], control["reads"])
	}
	if !sameEvidence(lossy["other"], control["other"]) {
		t.Fatalf("sibling changed:\n%+v\n%+v", lossy["other"], control["other"])
	}
}

// Loss that crosses a declaration boundary affects every declaration it
// touches. No declaration after an unbalanced brace is analyzed: JavaScript
// nests the later tests in the open function, and Go recovery leaves them
// undiscovered rather than guessing at the error node.
func TestBoundaryLossAffectsEveryDeclarationItTouches(t *testing.T) {
	cases := []struct {
		path, file string
		discovered bool
	}{
		{"brace.test.js", `import { test, expect } from "vitest";

function helper() {
  if (ready) {
    return 1;
%s
}

test("rows", () => { const rows = fetch(); for (const row of rows) { expect(row).toBeTruthy(); } });
test("uses", () => { expect(helper()).toBe(1); });
`, true},
		{"brace_test.go", `package p

import "testing"

func helper() int {
	if true {
		return 1
%s
}

func TestRows(t *testing.T) { rows := fetch(); for _, row := range rows { if row == nil { t.Fatal() } } }

func TestUses(t *testing.T) { if helper() != 1 { t.Fatal("x") } }
`, false},
	}
	for _, c := range cases {
		closing := "\t}"
		if strings.HasSuffix(c.path, ".js") {
			closing = "  }"
		}
		lossy := lossScan(t, nil, map[string]string{c.path: strings.Replace(c.file, "%s", "", 1)})
		control := lossScan(t, nil, map[string]string{c.path: strings.Replace(c.file, "%s", closing, 1)})
		if len(lossy.Groups) != 0 || len(control.Groups) == 0 {
			t.Fatalf("%s: groups %d, control %d", c.path, len(lossy.Groups), len(control.Groups))
		}
		got := diagnosticsByTest(lossy)
		if c.discovered != (len(got) == 2) || !c.discovered && len(got) != 0 {
			t.Fatalf("%s: discovered %d declarations", c.path, len(got))
		}
		for name, d := range got {
			if d.Stage != "parse_loss" {
				t.Fatalf("%s: %s escaped the loss: %+v", c.path, name, d)
			}
		}
		if !slices.ContainsFunc(lossy.Run.Warnings, func(w string) bool { return strings.HasPrefix(w, c.path+": incomplete parse") }) {
			t.Fatalf("%s: warnings %q", c.path, lossy.Run.Warnings)
		}
	}
}

// Package-level loss reaches a test in another file of the same package that
// reads the binding, and only that test.
func TestGoPackageLossReachesOtherFiles(t *testing.T) {
	files := func(value string) map[string]string {
		return map[string]string{
			"shared.go": "package p\n\nvar limit = " + value + "\n",
			"use_test.go": `package p
import "testing"
func TestReads(t *testing.T) { if compute(limit) != 2 { t.Fatal("x") } }
func TestIgnores(t *testing.T) { if compute(1) != 2 { t.Fatal("x") } }
`,
		}
	}
	lossy := lossScan(t, nil, files("new(int64(3))"))
	control := lossScan(t, nil, files("ptr(int64(3))"))
	got, want := diagnosticsByTest(lossy), diagnosticsByTest(control)
	cause, ok := lossCause(got["TestReads"])
	if !ok || cause.Site.Path != "shared.go" || want["TestReads"].Stage == "parse_loss" {
		t.Fatalf("reader %+v, control %+v", got["TestReads"], want["TestReads"])
	}
	if !reflect.DeepEqual(got["TestIgnores"], want["TestIgnores"]) {
		t.Fatalf("non-reader changed:\n%+v\n%+v", got["TestIgnores"], want["TestIgnores"])
	}
	if !slices.Contains(lossy.Run.Warnings, "shared.go: incomplete parse affects 1 declarations") {
		t.Fatalf("warnings %q", lossy.Run.Warnings)
	}
}

// Python and Rust confine loss to the declaration the same way.
func TestParseLossOnPythonAndRust(t *testing.T) {
	cases := []struct{ path, file, broken, valid string }{
		{"test_loss.py", "from lib import compute\n\ndef test_keep():\n    assert compute(1) == 2\n\ndef test_lost():\n    value = compute(%s)\n    assert value == 2\n", "1 +", "1"},
		{"loss.rs", "#[test]\nfn keep() { assert_eq!(compute(1), 2); }\n\n#[test]\nfn lost() { let value = compute(%s); assert_eq!(value, 2); }\n", "1 +", "1"},
	}
	for _, c := range cases {
		t.Run(c.path, func(t *testing.T) {
			lossy := diagnosticsByTest(lossScan(t, nil, map[string]string{c.path: strings.Replace(c.file, "%s", c.broken, 1)}))
			control := diagnosticsByTest(lossScan(t, nil, map[string]string{c.path: strings.Replace(c.file, "%s", c.valid, 1)}))
			keep, lost := "test_keep", "test_lost"
			if strings.HasSuffix(c.path, ".rs") {
				keep, lost = "keep", "lost"
			}
			if !reflect.DeepEqual(lossy[keep], control[keep]) {
				t.Fatalf("%s: neighbor changed:\n%+v\n%+v", c.path, lossy[keep], control[keep])
			}
			if lossy[lost].Stage != "parse_loss" || control[lost].Stage == "parse_loss" {
				t.Fatalf("%s: lost %+v, control %+v", c.path, lossy[lost], control[lost])
			}
		})
	}
}

// A declaration with loss on either side of a revision is never paired.
func TestParseLossIsNeverPaired(t *testing.T) {
	const file = "package p\nimport \"testing\"\nfunc TestRows(t *testing.T) { rows := fetch(%s); for _, row := range rows { if row == nil { t.Fatal() } } }\n"
	broken, valid := strings.Replace(file, "%s", "new(1)", 1), strings.Replace(file, "%s", "one(1)", 1)
	edited := strings.Replace(valid, "one(1)", "one(2)", 1)
	for _, c := range []struct {
		name         string
		base, after  string
		wantUnpaired bool
	}{
		{"base lost", broken, valid, true},
		{"working lost", valid, broken, true},
		{"neither lost", valid, edited, false},
	} {
		r := lossScan(t, map[string]string{"rows_test.go": c.base}, map[string]string{"rows_test.go": c.after})
		unpaired := false
		for _, g := range r.Groups {
			unpaired = unpaired || slices.Contains(g.Reasons, "unpaired declaration")
		}
		for _, d := range r.Diagnostics {
			unpaired = unpaired || slices.ContainsFunc(d.Causes, func(cause engine.Cause) bool { return cause.Reason == "unpaired declaration" })
		}
		if unpaired != c.wantUnpaired {
			t.Fatalf("%s: unpaired %v, groups %+v, diagnostics %+v", c.name, unpaired, r.Groups, r.Diagnostics)
		}
	}
}

// Each TypeScript form the grammar rejects costs only what reads from it.
func TestTypeScriptLossFormsKeepUnrelatedTests(t *testing.T) {
	const file = `import { test, expect } from "vitest";
import { f } from "./f";

%s

test("plain", () => {
  expect(f(1)).toBe(2);
});
`
	forms := []struct{ name, lossy, valid string }{
		{"variance modifiers", "interface Box<in out T> { v: T }", "interface Box<T> { v: T }"},
		{"exported import alias", `export import X = require("./x");`, `import X = require("./x");`},
		{"inline import type argument", `const value = load<import("./x").T>();`, `const value = load<X.T>();`},
		{"typeof import type argument", `const mod = load<typeof import("./x")>();`, `const mod = load<typeof X>();`},
	}
	for _, form := range forms {
		lossy := lossScan(t, nil, map[string]string{"forms.test.ts": strings.Replace(file, "%s", form.lossy, 1)})
		control := lossScan(t, nil, map[string]string{"forms.test.ts": strings.Replace(file, "%s", form.valid, 1)})
		if !slices.Contains(lossy.Run.Warnings, "forms.test.ts: incomplete parse affects 0 declarations") || len(control.Run.Warnings) != 0 {
			t.Fatalf("%s: warnings %q and %q", form.name, lossy.Run.Warnings, control.Run.Warnings)
		}
		got, want := diagnosticsByTest(lossy)["plain"], diagnosticsByTest(control)["plain"]
		if got.Stage == "parse_loss" || !sameEvidence(got, want) {
			t.Fatalf("%s: plain changed:\n%+v\n%+v", form.name, got, want)
		}
	}
}

// A value whose source could not be read is none, so no check on it is known to
// hold. The controls have the same check on a value that was read.
func TestLostValueIsNoConstant(t *testing.T) {
	const use = "package p\n\nimport \"testing\"\n\nfunc TestLimit(t *testing.T) {\n\tif limit != 3 {\n\t\tt.Fatal(limit)\n\t}\n}\n"
	for name, c := range map[string]struct {
		shared string
		holds  bool
	}{
		"read":              {"package p\n\nconst limit = 3\n", true},
		"lost":              {"package p\n\nconst limit = new(int64(3))\n", false},
		"lost in a package": {"package p\n\nvar limit = new(int64(3))\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			r := lossScan(t, nil, map[string]string{"shared.go": c.shared, "use_test.go": use})
			if got := rulesFor(r, "TestLimit"); slices.Contains(got, "T405") != c.holds {
				t.Errorf("rules %v, want T405: %v", got, c.holds)
			}
		})
	}
}
