package main

import (
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/index"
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

// A recovered scanner defect can leave counts and even findings intact.
func mustScan(t *testing.T, plan *query.Plan, opts engine.Options) *engine.Report {
	t.Helper()
	report, err := engine.Scan(plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Run.Errors) != 0 {
		t.Fatalf("scanner errors: %+v", report.Run.Errors)
	}
	return report
}

// lossScan scans the working files (against base when given) and returns the
// report with per-declaration diagnostics. One and six workers must agree.
func lossScan(t *testing.T, base, working map[string]string) *engine.Report {
	t.Helper()
	r, _ := lossScanDir(t, base, working)
	return r
}

func lossScanDir(t *testing.T, base, working map[string]string) (*engine.Report, string) {
	t.Helper()
	dir, id := stageFixtureDir(t, base, working)
	p := bundledPlanForTests(t)
	var reports []*engine.Report
	for _, workers := range []int{1, 6} {
		o := engine.Options{Dir: dir, Diagnostics: true, Severity: "low", Workers: workers}
		if base != nil {
			o.Base = "HEAD"
		}
		r := mustScan(t, p, o)
		if r.Run.Base != id {
			t.Fatalf("wrong source revision %q, expected %q", r.Run.Base, id)
		}
		reports = append(reports, r)
	}
	if !reflect.DeepEqual(reports[0].Groups, reports[1].Groups) || !reflect.DeepEqual(reports[0].Diagnostics, reports[1].Diagnostics) || !reflect.DeepEqual(reports[0].Run, reports[1].Run) {
		t.Fatal("report changed with worker count")
	}
	return reports[1], dir
}

func diagnosticsByTest(r *engine.Report) map[string]engine.Diagnostic {
	out := map[string]engine.Diagnostic{}
	for _, d := range r.Diagnostics {
		out[d.Test] = d
	}
	return out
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
	t.Parallel()
	const file = `package p

import "testing"

func TestFirst(t *testing.T) { if value(1) != 2 { t.Fatal("x") } }

func TestRows(t *testing.T) { rows := fetch(); for _, row := range rows { if row == nil { t.Fatal() } } }

func TestLost(t *testing.T) {
	t.Parallel()
	p := %s
	if *p != 3 { t.Fatal("x") }
}

func TestFourth(t *testing.T) { if value(2) != 3 { t.Fatal("x") } }

func TestFifth(t *testing.T) { if value(3) != 4 { t.Fatal("x") } }
`
	const prod = "package p\nimport \"os\"\nfunc fetch() []string { return os.Args[1:] }\n"
	lossy := lossScan(t, nil, map[string]string{"prod.go": prod, "five_test.go": strings.Replace(file, "%s", "1 +", 1)})
	control := lossScan(t, nil, map[string]string{"prod.go": prod, "five_test.go": strings.Replace(file, "%s", "1+1", 1)})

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
	if lost.Stage != "parse_loss" || lost.Skipped {
		t.Fatalf("lost declaration %+v", lost)
	}
	if _, ok := lossCause(want["TestLost"]); ok || want["TestLost"].Stage == "parse_loss" {
		t.Fatalf("control declaration %+v", want["TestLost"])
	}
	if !slices.ContainsFunc(lossy.Run.Warnings, func(w string) bool {
		return strings.HasPrefix(w, "five_test.go:") && strings.Contains(w, "could not be parsed")
	}) || len(control.Run.Warnings) != 0 {
		t.Fatalf("warnings %q and %q", lossy.Run.Warnings, control.Run.Warnings)
	}
}

// Loss inside the weak test suppresses its finding. The control is the same
// test with valid syntax.
func TestParseLossEmitsNoFinding(t *testing.T) {
	t.Parallel()
	const prod = "package p\nimport \"os\"\nfunc fetch(int) []string { return os.Args[1:] }\n"
	const file = "package p\nimport \"testing\"\nfunc TestRows(t *testing.T) { rows := fetch(%s); for _, row := range rows { if row == nil { t.Fatal() } } }\n"
	lossy := lossScan(t, nil, map[string]string{"prod.go": prod, "rows_test.go": strings.Replace(file, "%s", "1 +", 1)})
	control := lossScan(t, nil, map[string]string{"prod.go": prod, "rows_test.go": strings.Replace(file, "%s", "1+1", 1)})
	if len(lossy.Groups) != 0 || !slices.Contains(rulesFor(control, "TestRows"), "T621") {
		t.Fatalf("groups %d, control %v", len(lossy.Groups), rulesFor(control, "TestRows"))
	}
}

// Loss that crosses a declaration boundary affects every declaration it
// touches. No declaration after an unbalanced brace is analyzed: Go recovery
// leaves them undiscovered rather than guessing at the error node.
func TestBoundaryLossAffectsEveryDeclarationItTouches(t *testing.T) {
	t.Parallel()
	const file = `package p

import "testing"

func helper() int {
	if true {
		return 1
%s
}

func TestRows(t *testing.T) { rows := fetch(); for _, row := range rows { if row == nil { t.Fatal() } } }

func TestUses(t *testing.T) { if helper() != 1 { t.Fatal("x") } }
`
	const prod = "package p\nimport \"os\"\nfunc fetch() []string { return os.Args[1:] }\n"
	lossy := lossScan(t, nil, map[string]string{"prod.go": prod, "brace_test.go": strings.Replace(file, "%s", "", 1)})
	control := lossScan(t, nil, map[string]string{"prod.go": prod, "brace_test.go": strings.Replace(file, "%s", "\t}", 1)})
	if len(lossy.Groups) != 0 || len(control.Groups) == 0 {
		t.Fatalf("brace_test.go: groups %d, control %d", len(lossy.Groups), len(control.Groups))
	}
	got := diagnosticsByTest(lossy)
	if len(got) != 0 {
		t.Fatalf("brace_test.go: discovered %d declarations", len(got))
	}
	if !slices.ContainsFunc(lossy.Run.Warnings, func(w string) bool {
		return strings.HasPrefix(w, "brace_test.go:") && strings.Contains(w, "could not be parsed")
	}) {
		t.Fatalf("brace_test.go: warnings %q", lossy.Run.Warnings)
	}
}

// Package-level loss reaches a test in another file of the same package that
// reads the binding, and only that test.
func TestGoPackageLossReachesOtherFiles(t *testing.T) {
	t.Parallel()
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
	lossy := lossScan(t, nil, files("ptr(1 +)"))
	control := lossScan(t, nil, files("ptr(1+1)"))
	got, want := diagnosticsByTest(lossy), diagnosticsByTest(control)
	cause, ok := lossCause(got["TestReads"])
	if !ok || cause.Site.Path != "shared.go" || want["TestReads"].Stage == "parse_loss" {
		t.Fatalf("reader %+v, control %+v", got["TestReads"], want["TestReads"])
	}
	if !reflect.DeepEqual(got["TestIgnores"], want["TestIgnores"]) {
		t.Fatalf("non-reader changed:\n%+v\n%+v", got["TestIgnores"], want["TestIgnores"])
	}
	if !slices.ContainsFunc(lossy.Run.Warnings, func(w string) bool {
		return strings.HasPrefix(w, "shared.go:") && strings.Contains(w, "could not be parsed")
	}) {
		t.Fatalf("warnings %q", lossy.Run.Warnings)
	}
}

// Python confines parse loss to the declaration that contains it.
func TestParseLossOnPython(t *testing.T) {
	t.Parallel()
	const file = "from lib import compute\n\ndef test_keep():\n    assert compute(1) == 2\n\ndef test_lost():\n    value = compute(%s)\n    assert value == 2\n"
	lossy := diagnosticsByTest(lossScan(t, nil, map[string]string{"test_loss.py": strings.Replace(file, "%s", "1 +", 1)}))
	control := diagnosticsByTest(lossScan(t, nil, map[string]string{"test_loss.py": strings.Replace(file, "%s", "1", 1)}))
	if !reflect.DeepEqual(lossy["test_keep"], control["test_keep"]) {
		t.Fatalf("test_loss.py: neighbor changed:\n%+v\n%+v", lossy["test_keep"], control["test_keep"])
	}
	if lossy["test_lost"].Stage != "parse_loss" || control["test_lost"].Stage == "parse_loss" {
		t.Fatalf("test_loss.py: lost %+v, control %+v", lossy["test_lost"], control["test_lost"])
	}
}

// A declaration with loss on either side of a revision is never paired.
func TestParseLossIsNeverPaired(t *testing.T) {
	t.Parallel()
	const prod = "package p\nimport \"os\"\nfunc fetch(int) []string { return os.Args[1:] }\n"
	const file = "package p\nimport \"testing\"\nfunc TestRows(t *testing.T) { rows := fetch(%s); for _, row := range rows { if row == nil { t.Fatal() } } }\n"
	broken, valid := strings.Replace(file, "%s", "1 +", 1), strings.Replace(file, "%s", "1+1", 1)
	edited := strings.Replace(valid, "1+1", "1+2", 1)
	for _, c := range []struct {
		name         string
		base, after  string
		wantUnpaired bool
	}{
		{"base lost", broken, valid, true},
		{"working lost", valid, broken, true},
		{"neither lost", valid, edited, false},
	} {
		r := lossScan(t, map[string]string{"prod.go": prod, "rows_test.go": c.base}, map[string]string{"prod.go": prod, "rows_test.go": c.after})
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

func TestTypeScriptVarianceKeepsSiblingTest(t *testing.T) {
	t.Parallel()
	r := lossScan(t, nil, map[string]string{"forms.test.ts": `import { test, expect } from "vitest";
interface Box<in out T> { v: T }
test("plain", () => { expect(f(1)).toBe(2); });
`})
	if r.Run.Tests != 1 || r.Run.Languages["ts"] != 1 {
		t.Fatalf("expected one TypeScript test, got %d", r.Run.Tests)
	}
}

// Parse loss in a shared Python module binding or pytest fixture makes its
// reader incomplete with a typed diagnostic cause while leaving unaffected
// sibling tests' evidence identical to the valid control.
func TestPythonSharedBindingAndFixtureLossLocality(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, path, file, broken, valid, reader, sibling string
	}{
		{
			name:    "shared module binding",
			path:    "test_shared_binding.py",
			broken:  "1 +",
			valid:   "1+1",
			reader:  "test_reader",
			sibling: "test_plain",
			file: `from lib import compute, load

dep = load(%s)

def test_plain():
    assert compute(1) == 2

def test_reader():
    assert dep == 2
`,
		},
		{
			name:    "pytest fixture",
			path:    "test_fixture_loss.py",
			broken:  "1 +",
			valid:   "1+1",
			reader:  "test_uses_fixture",
			sibling: "test_plain",
			file: `import pytest
from lib import compute, make

@pytest.fixture
def shared():
    return make(%s)

def test_plain():
    assert compute(1) == 2

def test_uses_fixture(shared):
    assert shared == 2
`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lib := "def compute(x):\n    return x + 1\ndef load(x):\n    return x + 1\ndef make(x):\n    return x + 1\n"
			lossy := lossScan(t, nil, map[string]string{
				"lib.py": lib,
				tc.path:  strings.Replace(tc.file, "%s", tc.broken, 1),
			})
			control := lossScan(t, nil, map[string]string{
				"lib.py": lib,
				tc.path:  strings.Replace(tc.file, "%s", tc.valid, 1),
			})
			got, want := diagnosticsByTest(lossy), diagnosticsByTest(control)
			if !reflect.DeepEqual(got[tc.sibling], want[tc.sibling]) {
				t.Fatalf("unaffected sibling %s changed:\ngot:  %+v\nwant: %+v", tc.sibling, got[tc.sibling], want[tc.sibling])
			}
			if !reflect.DeepEqual(rulesFor(lossy, tc.sibling), rulesFor(control, tc.sibling)) {
				t.Fatalf("unaffected sibling %s rules changed: %v vs %v", tc.sibling, rulesFor(lossy, tc.sibling), rulesFor(control, tc.sibling))
			}
			readerDiag := got[tc.reader]
			if !readerDiag.Unresolved || len(readerDiag.Causes) == 0 {
				t.Fatalf("reader %s must be unresolved with a diagnostic cause, got %+v", tc.reader, readerDiag)
			}
			if want[tc.reader].Stage == "parse_loss" {
				t.Fatalf("valid control reader %s unexpectedly marked parse_loss: %+v", tc.reader, want[tc.reader])
			}
			if !slices.ContainsFunc(lossy.Run.Warnings, func(w string) bool {
				return strings.HasPrefix(w, tc.path+":") && strings.Contains(w, "could not be parsed")
			}) {
				t.Fatalf("expected parse loss warning for %s, got %q", tc.path, lossy.Run.Warnings)
			}
		})
	}
}

// Repairing syntax can expose a whole declaration or just a nested test.
// Only an unpaired finding from the damaged file lacks a reliable baseline.
func TestUnpairedWithBaseSyntaxLoss(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	const start = "package shop\nimport \"testing\"\nimport \"github.com/stretchr/testify/assert\"\n"
	const check = "assert.True(t, true)"
	const parent = "func TestParent(t *testing.T) { t.Run(\"sub\", func(t *testing.T) { " + check + " }) }\n"
	const sibling = "func TestOther(t *testing.T) { "
	for _, tc := range []struct {
		name, before, extra string
		exit                int
	}{
		{"missing registration argument separator", strings.Replace(parent, ", func", " func", 1), "", 0},
		{"missing parent body opener", strings.Replace(parent, "{ t.Run", " t.Run", 1), "", 0},
		{"readable sibling", strings.Replace(parent, ", func", " func", 1), check, 1},
		{"independent file", strings.Replace(parent, "{ t.Run", " t.Run", 1), weakTest, 1},
		{"actual addition", "", "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, rules := gateRepository(t, map[string]string{"shop_test.go": start + sibling + "}\n" + tc.before})
			files := map[string]string{"shop_test.go": start + sibling + "}\n" + parent}
			switch tc.extra {
			case check:
				files["shop_test.go"] = start + sibling + check + "}\n" + parent
			case weakTest:
				files["test_other.py"] = weakTest
			}
			writeGateFiles(t, repo, files)
			runGit(t, repo, "add", "--all")
			code, out, stderr := runBinary(t, bin, repo, "scan", "--changed", "HEAD", "--rules-file", rules, "--gate", "--format", "json", ".")
			r := decodeGateReport(t, out)
			if code != tc.exit || len(r.Run.Errors) != 0 {
				t.Fatalf("exit %d, want %d, errors %v: %s", code, tc.exit, r.Run.Errors, stderr)
			}
			for _, g := range r.Groups {
				if g.Test == "TestParent/sub" && len(g.Findings) == 1 && g.AmbiguousBase == (tc.before != "") {
					return
				}
			}
			t.Errorf("unexpected child finding or base identity: %+v", r.Groups)
		})
	}
}

func TestStaleAcknowledgementsRequireIntactSources(t *testing.T) {
	t.Parallel()
	const path = "test_cases.py"
	const keep = "def test_live():\n    assert True\n\ndef test_block():\n    assert True\n\n"
	const intact = "def test_lost():\n    assert True\n"
	const damaged = "def test_lost(\n"
	idx := index.New(map[string]bool{path: true}, frameworks.Builtin())
	if err := idx.Add(path, []byte(keep+damaged)); err != nil {
		t.Fatal(err)
	}
	if code := idx.Open().Code(path, true); idx.Losses(path) == 0 || !code.Known || code.Discovered != 2 {
		t.Fatalf("need syntax loss outside two known tests, got %+v, losses=%d", code, idx.Losses(path))
	}

	files := func(tail string) map[string]string {
		return map[string]string{path: keep + tail, "test_other.py": "def test_other():\n    assert False\n"}
	}
	repo := newIdentityRepo(t, files(intact))
	ids := map[string]string{}
	for _, g := range repo.scan(engine.Options{}).Groups {
		for _, f := range g.Findings {
			ids[g.Test] = f.ID
		}
	}
	live, lost, block := ids["test_live"], ids["test_lost"], ids["test_block"]
	if live == "" || lost == "" || block == "" {
		t.Fatalf("expected all three finding identities, got %v", ids)
	}
	for _, tc := range []struct {
		name, tail string
		paths      []string
		stale      bool
	}{
		{"damaged sibling", damaged, nil, false},
		{"clean removal", "", nil, true},
		{"partial selection", "", []string{path}, false},
		{"all tests named", "", []string{path, "test_other.py"}, true},
		{"repaired sibling", intact, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo.replace(files(tc.tail))
			r := repo.scan(engine.Options{Paths: tc.paths, Acknowledgements: acknowledge([]string{live, lost})})
			if run := r.Run; run.Unresolved != 0 || run.Truncated != 0 || len(run.Errors)+len(run.UnanalyzedPaths)+len(run.PossibleTests) != 0 {
				t.Fatalf("unrelated coverage gap: %+v", run)
			}
			if got := r.GateFindings(false); len(got) != 1 || got[0].ID != block {
				t.Errorf("independent blocker changed: %+v", got)
			}
			matched := map[string]bool{}
			for _, a := range r.Acknowledged {
				matched[a.ID] = true
			}
			if !matched[live] || matched[lost] != (tc.tail == intact) {
				t.Errorf("matched acknowledgements: %v", matched)
			}
			stale := r.StaleAcknowledgements
			if tc.stale && (len(stale) != 1 || stale[0].ID != lost) || !tc.stale && len(stale) != 0 {
				t.Errorf("stale acknowledgements: %+v, want stale=%t", stale, tc.stale)
			}
		})
	}
}

func TestUnreadSourceCoverage(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			const head = "import {test,expect} from 'vitest';\n"
			path, peer := "suite/body.test."+ext, "suite/peer.test."+ext
			files := func(data string) map[string]string {
				return map[string]string{
					path: head + "const x = `" + data + "\ntest('fake',()=>{expect(6).toBe(6)});\n`;\ntest('actual',()=>{expect(2).toBe(2)});\n",
					peer: head + "test('peer',()=>{expect(3).toBe(3)});\n",
				}
			}
			repo := newIdentityRepo(t, files("\\0"))
			good := repo.scan(engine.Options{})
			ids := map[string]string{}
			for _, g := range good.Groups {
				for _, f := range g.Findings {
					ids[g.Test] = f.ID
				}
			}
			if good.Run.Tests != 2 || good.Run.Incomplete(true) || ids["actual"] == "" || ids["peer"] == "" {
				t.Fatalf("escaped payload: %+v, %v", good.Run, ids)
			}
			repo.replace(files("\x02\x00\x10"))
			for _, o := range []engine.Options{{Acknowledgements: acknowledge([]string{ids["actual"]})}, {Paths: []string{"suite"}}, {Base: "HEAD", Direct: true}} {
				r := repo.scan(o)
				requireUnreadSource(t, r, path)
				if len(r.Acknowledged)+len(r.StaleAcknowledgements) != 0 {
					t.Fatal("unavailable test cannot settle an acknowledgement")
				}
				got := r.GateFindings(o.Base != "")
				if o.Base != "" {
					if len(got) != 0 {
						t.Fatalf("no new blockers expected: %+v", got)
					}
					continue
				}
				if r.Run.Tests != 1 || len(got) != 1 || got[0].ID != ids["peer"] {
					t.Fatalf("independent blocker: %+v, %v", r.Run, got)
				}
			}
			if r := repo.scan(engine.Options{Paths: []string{peer}}); r.Run.Incomplete(true) || len(r.GateFindings(false)) != 1 {
				t.Fatalf("peer only: %+v", r.Run)
			}
		})
	}
}

func requireUnreadSource(t *testing.T, r *engine.Report, path string) {
	t.Helper()
	u := r.Run.UnanalyzedPaths
	if !r.Run.Incomplete(true) || r.Run.Incomplete(false) || len(u) != 1 || u[0].Path != path || u[0].Reason == "" {
		t.Fatalf("expected one unavailable source %s: %+v", path, r.Run)
	}
}

func TestUnavailableSourceNeedsPositiveEquality(t *testing.T) {
	t.Parallel()
	const path = "suite/test_data.py"
	const live = "def test_peer():\n    assert True\n"
	for _, payload := range []string{"\x00", strings.Repeat("x", 4<<20)} {
		oversize := len(payload) > 1
		files := map[string]string{path: "#" + payload, "suite/test_peer.py": live}
		repo := newIdentityRepo(t, files)
		files["suite/test_peer.py"] += "\n"
		repo.replace(files)
		o := engine.Options{Base: "HEAD", Paths: []string{"suite"}}
		if r := repo.scan(o); oversize {
			requireUnreadSource(t, r, path)
		} else if r.Run.Incomplete(true) {
			t.Fatalf("identical bytes: %+v", r.Run)
		}
		requireUnreadSource(t, repo.scan(engine.Options{Base: "HEAD", Paths: []string{path}}), path)
		files[path] += "!"
		repo.replace(files)
		requireUnreadSource(t, repo.scan(o), path)
		requireUnreadSource(t, repo.scan(engine.Options{}), path)
	}
}

func TestCoverageViaSharedSource(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	const header = "package p\nimport \"testing\"\n"
	const reader = header + "func TestReads(t *testing.T){_ = limit; if false {t.Fatal()}}\n"
	const other = "func TestOther(t *testing.T){if current()!=1{t.Fatal()}}\n"
	const supplier = header + "func current()int{return 1}\n" + other
	const bad = "var limit = ptr(1 +)\n"
	const owner = "use_test.go"
	repo, rules := gateRepository(t, map[string]string{owner: reader, "shared_test.go": supplier + "var limit = 1\n"})
	check := func(exit int, args ...string) engine.Report {
		t.Helper()
		code, out, why := runBinary(t, bin, repo, append([]string{"scan", "--format", "json", "--rules-file", rules, "--gate"}, args...)...)
		report := decodeGateReport(t, out)
		if code != exit || len(report.Run.Errors) > 0 {
			t.Fatalf("%v: exit %d, want %d: %s %+v", args, code, exit, why, report.Run)
		}
		if exit == 2 {
			requireUnreadSource(t, &report, owner)
		} else if report.Run.Incomplete(true) {
			t.Fatalf("%v: %+v", args, report.Run)
		}
		return report
	}
	check(1, owner)
	writeGateFiles(t, repo, map[string]string{"shared_test.go": supplier + bad})
	if r := check(2, owner); r.Run.Unresolved != 1 || len(r.Groups) != 1 || !r.Groups[0].Incomplete || len(r.Groups[0].Findings) != 1 {
		t.Fatalf("lost local evidence: %+v", r)
	}
	check(2)
	check(0, "shared_test.go")
	check(2, "--changed", "HEAD")
	if r := check(2, "--changed", "HEAD", "--direct"); r.Run.Tests != 0 {
		t.Fatalf("dependency counted as direct: %+v", r.Run)
	}
	runGit(t, repo, "commit", "-qam", "existing loss")
	check(0, "--changed", "HEAD")
	check(2, "--changed", "HEAD", owner)
	writeGateFiles(t, repo, map[string]string{"shared_test.go": supplier + bad + "// unrelated edit\n"})
	check(0, "--changed", "HEAD", "--direct")
	writeGateFiles(t, repo, map[string]string{owner: reader + "func TestSibling(t *testing.T){if current()!=1{t.Fatal()}}\n"})
	if r := check(0, owner); r.Run.Tests != 2 || r.Run.Unresolved != 1 {
		t.Fatalf("mixed owner: %+v", r.Run)
	}
	writeGateFiles(t, repo, map[string]string{owner: reader + bad, "shared_test.go": supplier})
	check(2, owner)
}

func TestCoverageWithoutDiscoveredTests(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ path, broken, intact string }{
		{"test_total.py", "def test_total(\n", "def helper(): return 1\n"},
		{"total_test.go", "package p\nfunc TestTotal(\n", "package p\n"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			files := map[string]string{"test_other.py": "def test_live(tmp_path): assert tmp_path\ndef test_partial(\n"}
			repo := newIdentityRepo(t, files)
			changed := engine.Options{Base: "HEAD", Direct: true}
			files[tc.path] = tc.intact
			repo.replace(files)
			if r := repo.scan(changed); r.Run.Incomplete(true) {
				t.Fatalf("unrelated loss: %+v", r.Run)
			}
			files[tc.path] = tc.broken
			repo.replace(files)
			requireUnreadSource(t, repo.scan(changed), tc.path)
			requireUnreadSource(t, repo.scan(engine.Options{}), tc.path)
			runGit(t, repo.dir, "commit", "-qm", "lost test")
			if r := repo.scan(changed); r.Run.Incomplete(true) {
				t.Fatalf("existing loss alongside readable tests: %+v", r.Run)
			}
			changed.Paths = []string{tc.path}
			requireUnreadSource(t, repo.scan(changed), tc.path)
		})
	}
}

func TestModuleMemberLoss(t *testing.T) {
	t.Parallel()
	for _, surface := range []string{"py", "js", "ts", "tsx", "rs"} {
		t.Run(surface, func(t *testing.T) {
			files := map[string]string{}
			var library string
			line := 2
			switch surface {
			case "py":
				library = "shop.py"
				line = 3
				files[library] = "def price(x): return x+1\ndef other(x):\n    v = run(x +)\n    return v\n"
				files["test_price.py"] = `import shop
from shop import price as first, other as second
def test_keep(): assert shop.price(2) == 3
def test_keep_alias(): assert first(2) == 3
def test_lost(): assert shop.other(2) == 3
def test_lost_alias(): assert second(2) == 3
`
			case "rs":
				library = "src/lib.rs"
				files["Cargo.toml"] = "[package]\nname='shop'\nversion='0.1.0'\nedition='2015'\n[lib]\n"
				files[library] = `pub fn price(x:i32)->i32{x+1}
pub fn other(x:i32)->Result<i32,()>{let y = try!(Ok::<i32,()>(x)); Ok(y+1)}`
				files["tests/price.rs"] = `extern crate shop;
use shop::price as first;
use shop::other as second;
#[test] fn test_keep(){ assert_eq!(shop::price(2),3); }
#[test] fn test_keep_alias(){ assert_eq!(first(2),3); }
#[test] fn test_lost(){ assert_eq!(shop::other(2),Ok(3)); }
#[test] fn test_lost_alias(){ assert_eq!(second(2),Ok(3)); }`
			default:
				library = "shop." + surface
				files[library] = "export function price(x){return x+1}\nexport function other(x){return x+;}"
				files["price.test."+surface] = `import * as shop from './shop';
import {price as first, other as second} from './shop';
import {test,expect,vi} from 'vitest';
test('test_keep',()=>{expect(shop.price(2)).toBe(3)})
test('test_keep_alias',()=>{expect(first(2)).toBe(3)})
test('test_lost',()=>{expect(shop.other(2)).toBe(3)})
test('test_lost_alias',()=>{expect(second(2)).toBe(3)})
test('test_keep_key',()=>{expect(shop['price'](2)).toBe(3)})
test('test_lost_key',()=>{expect(shop['other'](2)).toBe(3)})
test('test_keep_pattern',()=>{const {price: f}=shop; expect(f(2)).toBe(3)})
test('test_lost_pattern',()=>{const {other: f}=shop; expect(f(2)).toBe(3)})
test('test_lost_all',()=>{expect(opaque(shop)).toBe(3)})
test('test_lost_array',()=>{expect(opaque([shop])).toBe(3)})
test('test_lost_object',()=>{expect(opaque({m:shop})).toBe(3)})
test('test_lost_assigned_prop',()=>{const box={}; box.m=shop; expect(opaque(box)).toBe(3)})
test('test_lost_overwritten_prop',()=>{const box={}; box.m=shop; box.m=1; expect(opaque(box)).toBe(3)})
test('test_lost_assigned_index',()=>{const arr=[]; arr[0]=shop; expect(opaque(arr)).toBe(3)})
test('test_lost_cyclic_alias',()=>{const a={}; a.self=a; a.m=shop; const b=a; expect(opaque(b)).toBe(3)})
test('test_keep_array_member',()=>{expect(opaque([shop.price])).toBe(3)})
test('test_keep_object_member',()=>{expect(opaque({m:shop.price})).toBe(3)})
test('test_keep_assigned_member',()=>{const box={}; box.m=shop.price; expect(opaque(box)).toBe(3)})
test('test_lost_dynamic_key',()=>{expect(shop[opaqueKey()](2)).toBe(3)})
test('test_keep_spy',()=>{vi.spyOn(shop,'price'); expect(shop.price(2)).toBe(3)})
test('test_keep_replaced',()=>{vi.spyOn(shop,'other').mockReturnValue(3); expect(shop.other(2)).toBe(3)})
test('test_keep_unused',()=>{vi.spyOn(shop,'other'); expect(shop.price(2)).toBe(3)})
test('test_lost_spy',()=>{vi.spyOn(shop,'other'); expect(shop.other(2)).toBe(3)})
test('test_lost_restore',()=>{vi.spyOn(shop,'other').mockRestore(); expect(shop.other(2)).toBe(3)})`
			}
			keep := []string{"test_keep", "test_keep_alias"}
			lost := []string{"test_lost", "test_lost_alias"}
			if surface != "rs" && surface != "py" {
				keep = append(keep, "test_keep_key", "test_keep_pattern", "test_keep_array_member", "test_keep_object_member", "test_keep_assigned_member", "test_keep_spy", "test_keep_replaced", "test_keep_unused")
				lost = append(lost, "test_lost_key", "test_lost_pattern", "test_lost_all", "test_lost_array", "test_lost_object", "test_lost_assigned_prop", "test_lost_overwritten_prop", "test_lost_assigned_index", "test_lost_cyclic_alias", "test_lost_dynamic_key", "test_lost_spy", "test_lost_restore")
			}
			got := diagnosticsByTest(lossScan(t, nil, files))
			for _, name := range keep {
				d, ok := got[name]
				if !ok || d.Stage == "parse_loss" || d.Checks != 1 {
					t.Errorf("lost independent check %s: %+v", name, d)
				}
			}
			for _, name := range lost {
				d := got[name]
				c, ok := lossCause(d)
				if !ok || d.Stage != "parse_loss" || d.Checks != 1 || c.Site.Path != library || c.Site.Line != line {
					t.Errorf("missing selected loss %s: %+v", name, d)
				}
			}
			if surface == "js" {
				cleanFiles := map[string]string{
					library: "export function price(x){return x+1}\nexport function other(x){return x+1}\n",
					"price.test.js": `import * as shop from './shop';
import {test,expect} from 'vitest';
test('clean_array',()=>{expect(opaque([shop])).toBe(3)})
test('clean_object',()=>{expect(opaque({m:shop})).toBe(3)})
test('clean_dynamic_key',()=>{expect(shop[opaqueKey()](2)).toBe(3)})`,
				}
				cleanGot := diagnosticsByTest(lossScan(t, nil, cleanFiles))
				for _, name := range []string{"clean_array", "clean_object", "clean_dynamic_key"} {
					d, ok := cleanGot[name]
					if !ok || d.Stage == "parse_loss" || d.Checks != 1 {
						t.Errorf("clean library control %s: %+v", name, d)
					}
				}
			}
		})
	}
}

func TestMissingModuleDeclaration(t *testing.T) {
	t.Parallel()
	const use = "import shop\ndef test_read(): assert shop.price(2) == 3\n"
	for i, other := range []string{"def other(x): return x +\n", "def other(x): return x + 1\n"} {
		r := lossScan(t, nil, map[string]string{"shop.py": "def price(x): return x+1\n" + other, "test_price.py": use})
		d := diagnosticsByTest(r)["test_read"]
		if d.Checks != 1 || (d.Stage == "parse_loss") != (i == 0) {
			t.Errorf("whole declaration loss: %+v", d)
		}
	}
}
