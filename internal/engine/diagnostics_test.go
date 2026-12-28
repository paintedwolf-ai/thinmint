package engine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

// A reader looks for a syntax error under parse_loss. A test that a defect kept
// from being read has none.
func TestStageOfATestThatWasNotRead(t *testing.T) {
	const why = "reading the test failed: no such scope"
	for name, c := range map[string]struct {
		mark  func(*graph.Test)
		stage string
	}{
		"failed":       {(*graph.Test).Fail, "not_read"},
		"syntax error": {(*graph.Test).Lose, "parse_loss"},
		"read":         {func(*graph.Test) {}, "no_checks"},
	} {
		t.Run(name, func(t *testing.T) {
			test := &graph.Test{Name: "test_total", Lang: "py", Span: graph.Span{Path: "test_a.py", Line: 3}}
			test.Unresolvable(why)
			c.mark(test)
			d := diagnostic(&Group{Test: test.Name, Declaration: test.Span, Reasons: test.Reasons}, test)
			if d.Stage != c.stage || len(d.Causes) == 0 || d.Causes[0].Reason != why {
				t.Errorf("stage %q with causes %+v, want %q and the reason", d.Stage, d.Causes, c.stage)
			}
		})
	}
}

func TestCompileCheckRecognition(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		test := &graph.Test{}
		if mixed {
			test.Checks = []*graph.Check{{Kind: "equal"}}
		}
		site := graph.Span{Path: "unit.test.ts", Line: 3}
		test.CompileCheck(site)
		test.CompileCheck(site)
		var report Report
		report.Run.Languages = make(map[string]int)
		report.count(test)
		d := diagnostic(&Group{}, test)
		want := len(test.Checks) + 1
		if d.Stage != "modeled" || len(d.Causes) > 0 || d.Checks != want || report.Run.Checks != want || report.Run.Unrecognized != 0 {
			t.Fatalf("mixed %v: diagnostic %+v, run %+v", mixed, d, report.Run)
		}
	}
}

func TestCollectAttributesOnlyPerhapsRunsGap(t *testing.T) {
	check := &graph.Check{Kind: "constant", Span: graph.Span{Path: "helper.py", Line: 2, Start: 10, End: 20}}
	region := &graph.Region{Kind: "helper", MayBe: "uninvoked", Checks: []*graph.Check{check}}
	tst := &graph.Test{
		Name:    "test_cb",
		Span:    graph.Span{Path: "test_cb.py", Line: 5, Start: 50, End: 90},
		Checks:  []*graph.Check{check},
		Regions: []*graph.Region{region},
	}
	if !tst.OnlyPerhapsRuns(check) {
		t.Fatal("precondition failed: expected OnlyPerhapsRuns(check) == true")
	}
	a := newArena()
	a.checkOwner[check] = tst
	rep := newReport("d1")
	g := &Group{Test: tst.Name, Declaration: tst.Span}
	rep.collect(g, a, query.Result{
		Matches: []query.Match{{
			Rule:    query.Rule{ID: "R1"},
			Subject: a.wrap(check),
		}},
	})
	if len(g.Findings) != 0 {
		t.Fatalf("expected finding withheld for OnlyPerhapsRuns check, got %+v", g.Findings)
	}
	if rep.Run.Unknown != 1 {
		t.Fatalf("Run.Unknown = %d, want 1", rep.Run.Unknown)
	}
	if got := rep.Run.Unknowns.Open["R1: check may not run"]; got != 1 {
		t.Fatalf("Run.Unknowns.Open = %+v, want R1: check may not run = 1", rep.Run.Unknowns.Open)
	}
}

func TestExplainRulePreservesPerBindingWithheldCause(t *testing.T) {
	const customRules = `schema: thinmint.rules/v1
rules:
  - id: XCHK
    title: check probe
    scope: test
    severity: low
    claim: cannot_fail
    witness: source_span
    advice: probe
    risk: probe
    select:
      from: test.checks
      as: item
      where:
        fact: [same, item, item]
  - id: XADMIT
    title: admits check probe
    scope: test
    severity: low
    claim: admits
    witness: paired_slice
    advice: probe
    risk: probe
    select:
      from: test.checks
      as: item
      where:
        fact: [same, item, item]
  - id: XOBS
    title: admits observation probe
    scope: test
    severity: low
    claim: admits
    witness: observation_trace
    advice: probe
    risk: probe
    select:
      from: test.constraints
      as: link
      where:
        fact: [production, link.operation]
`
	customPlan, err := query.Compile([]query.Source{{Name: "probe.yaml", Data: []byte(customRules)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	var bundledSrc []query.Source
	for _, dir := range []string{"../../predicates", "../../rules"} {
		mods, err := query.LoadModules(filepath.FromSlash(dir))
		if err != nil {
			t.Fatal(err)
		}
		bundledSrc = append(bundledSrc, mods...)
	}
	bundledPlan, err := query.Compile(bundledSrc, Registry())
	if err != nil {
		t.Fatal(err)
	}
	conventions := frameworks.Builtin()

	setupRepo := func(t *testing.T, files map[string]string) []string {
		t.Helper()
		dir := t.TempDir()
		t.Chdir(dir)
		testgit.IsolateProcess(t)
		var paths []string
		for name, body := range files {
			if err := os.WriteFile(name, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			paths = append(paths, name)
		}
		slices.Sort(paths)
		testgit.Run(t, dir, "init", "-q")
		testgit.Run(t, dir, append([]string{"add"}, paths...)...)
		testgit.Run(t, dir, "commit", "-qm", "base")
		return paths
	}

	// 1. Escaped helper handed to opaque production consumer triggers OnlyPerhapsRuns:
	// verify nonempty withholding cause agrees with independent Scan open-gap
	// attribution across both cannot_fail and admits rules.
	escapedFiles := map[string]string{
		"prod.py": "import ext\ndef register(fn):\n    ext.store(fn)\ndef bump(n):\n    return n + 1\n",
		"test_cb.py": `from prod import register, bump

def helper():
    assert bump(1) == bump(1)

def test_x():
    register(helper)
`,
	}
	uncertainCauses := map[string]string{}
	for _, ruleID := range []string{"XCHK", "XADMIT"} {
		t.Run("only_perhaps_runs_"+ruleID, func(t *testing.T) {
			paths := setupRepo(t, escapedFiles)
			opts := Options{Frameworks: conventions, Workers: 1, Paths: paths, Rules: []string{ruleID}, Severity: "low"}
			scanRep, err := Scan(customPlan, opts)
			if err != nil {
				t.Fatalf("Scan: %v", err)
			}
			for _, g := range scanRep.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == ruleID {
						t.Fatalf("expected Scan to withhold %s finding, got %+v", ruleID, f)
					}
				}
			}
			exp, err := ExplainRule(customPlan, opts, ruleID, "test_cb.py::test_x")
			if err != nil {
				t.Fatalf("ExplainRule: %v", err)
			}
			if len(exp.Bindings) != 1 || exp.Bindings[0].Truth != query.True || exp.Bindings[0].Emitted {
				t.Fatalf("unexpected bindings: %+v", exp.Bindings)
			}
			cause := exp.Bindings[0].WithheldReason
			if cause == "" {
				t.Fatalf("expected nonempty WithheldReason for %s", ruleID)
			}
			if got := scanRep.Run.Unknowns.Open[ruleID+": "+cause]; got != 1 {
				t.Fatalf("ExplainRule cause %q disagreed with Scan open gaps %+v", cause, scanRep.Run.Unknowns.Open)
			}
			uncertainCauses[ruleID] = cause
		})
	}
	if uncertainCauses["XCHK"] == "" || uncertainCauses["XCHK"] != uncertainCauses["XADMIT"] {
		t.Fatalf("expected matching uncertain-execution causes across claim types, got %+v", uncertainCauses)
	}

	// 2. Direct helper call positive control emits finding with exact FindingID matching Scan.
	directFiles := map[string]string{
		"prod.py": "def bump(n):\n    return n + 1\n",
		"test_cb.py": `from prod import bump

def helper():
    assert bump(1) == bump(1)

def test_x():
    helper()
`,
	}
	for _, ruleID := range []string{"XCHK", "XADMIT"} {
		t.Run("direct_positive_"+ruleID, func(t *testing.T) {
			paths := setupRepo(t, directFiles)
			opts := Options{Frameworks: conventions, Workers: 1, Paths: paths, Rules: []string{ruleID}, Severity: "low"}
			scanRep, err := Scan(customPlan, opts)
			if err != nil {
				t.Fatalf("Scan: %v", err)
			}
			var wantID string
			for _, g := range scanRep.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == ruleID {
						wantID = f.ID
					}
				}
			}
			if wantID == "" {
				t.Fatalf("expected emitted %s finding from Scan", ruleID)
			}
			exp, err := ExplainRule(customPlan, opts, ruleID, "test_cb.py::test_x")
			if err != nil {
				t.Fatalf("ExplainRule: %v", err)
			}
			if len(exp.Bindings) != 1 || exp.Bindings[0].Truth != query.True || !exp.Bindings[0].Emitted || exp.Bindings[0].FindingID != wantID {
				t.Fatalf("ExplainRule bindings = %+v, want emitted FindingID %q", exp.Bindings, wantID)
			}
		})
	}

	// 3. Genuine unavailable witness replay agrees with independent Scan open-gap
	// attribution and remains distinct from uncertain-execution withholding.
	var replayCause string
	t.Run("unavailable_replay_distinct", func(t *testing.T) {
		paths := setupRepo(t, map[string]string{
			"prod.py":         "def fetch(n):\n    return [1, 2][:n]\n",
			"test_explain.py": "from prod import fetch\n\ndef test_withheld():\n    res = fetch(2)\n    assert len(res) == 2\n",
		})
		opts := Options{Frameworks: conventions, Workers: 1, Paths: paths, Rules: []string{"T703"}, Severity: "low"}
		scanRep, err := Scan(bundledPlan, opts)
		if err != nil {
			t.Fatalf("Scan: %v", err)
		}
		for _, g := range scanRep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T703" {
					t.Fatalf("expected Scan to withhold T703 finding, got %+v", f)
				}
			}
		}
		exp, err := ExplainRule(bundledPlan, opts, "T703", "test_explain.py::test_withheld")
		if err != nil {
			t.Fatalf("ExplainRule: %v", err)
		}
		foundTrue := false
		for _, b := range exp.Bindings {
			if b.Truth == query.True {
				foundTrue = true
				if b.Emitted {
					t.Fatalf("expected T703 binding withheld, got emitted %+v", b)
				}
				if b.WithheldReason == "" {
					t.Fatal("expected nonempty WithheldReason for unavailable replay")
				}
				if got := scanRep.Run.Unknowns.Open["T703: "+b.WithheldReason]; got != 1 {
					t.Fatalf("ExplainRule replay cause %q disagreed with Scan open gaps %+v", b.WithheldReason, scanRep.Run.Unknowns.Open)
				}
				replayCause = b.WithheldReason
			}
		}
		if !foundTrue {
			t.Fatalf("expected at least one True T703 binding, got %+v", exp.Bindings)
		}
	})
	if replayCause == "" || replayCause == uncertainCauses["XCHK"] || replayCause == uncertainCauses["XADMIT"] {
		t.Fatalf("expected distinct withholding causes for uncertain execution (%+v) vs unavailable replay (%q)", uncertainCauses, replayCause)
	}

	// 4. Simultaneous True bindings within one test (one direct helper call + one
	// escaped helper call) must preserve exact per-binding emitted vs withheld
	// outcomes by span without leaking WithheldReason onto emitted findings.
	t.Run("mixed_direct_and_escaped_in_same_test", func(t *testing.T) {
		paths := setupRepo(t, map[string]string{
			"prod.py": "import ext\ndef register(fn):\n    ext.store(fn)\ndef bump(n):\n    return n + 1\n",
			"test_mixed.py": `from prod import register, bump

def direct_helper():
    assert bump(1) == bump(1)

def escaped_helper():
    assert bump(2) == bump(2)

def test_mixed():
    direct_helper()
    register(escaped_helper)
`,
		})
		opts := Options{Frameworks: conventions, Workers: 1, Paths: paths, Rules: []string{"XCHK"}, Severity: "low"}
		scanRep, err := Scan(customPlan, opts)
		if err != nil {
			t.Fatalf("Scan: %v", err)
		}
		var scanIDs []string
		for _, g := range scanRep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "XCHK" {
					scanIDs = append(scanIDs, f.ID)
				}
			}
		}
		if len(scanIDs) != 1 {
			t.Fatalf("expected 1 emitted XCHK finding for direct_helper, got %v", scanIDs)
		}
		exp, err := ExplainRule(customPlan, opts, "XCHK", "test_mixed.py::test_mixed")
		if err != nil {
			t.Fatalf("ExplainRule: %v", err)
		}
		var sawDirect, sawEscaped bool
		for _, b := range exp.Bindings {
			if b.Truth != query.True {
				continue
			}
			switch b.Span.Line {
			case 4:
				sawDirect = true
				if !b.Emitted || b.FindingID != scanIDs[0] || b.WithheldReason != "" {
					t.Errorf("direct binding (line 4) = %+v, want emitted=%q and empty WithheldReason", b, scanIDs[0])
				}
			case 7:
				sawEscaped = true
				if b.Emitted || b.FindingID != "" || b.WithheldReason == "" {
					t.Errorf("escaped binding (line 7) = %+v, want withheld with empty FindingID and nonempty WithheldReason", b)
				}
				if got := scanRep.Run.Unknowns.Open["XCHK: "+b.WithheldReason]; got != 1 {
					t.Errorf("escaped binding cause %q disagreed with Scan open gaps %+v", b.WithheldReason, scanRep.Run.Unknowns.Open)
				}
			}
		}
		if !sawDirect || !sawEscaped {
			t.Fatalf("expected both direct (line 4) and escaped (line 7) True bindings, got %+v", exp.Bindings)
		}
	})

	// 5. Simultaneous withheld True bindings for the SAME rule in one test must
	// preserve distinct per-binding withholding causes (uncertain execution vs
	// unavailable replay) and agree with independent Scan open-gap counts.
	t.Run("simultaneous_distinct_withheld_reasons_same_rule", func(t *testing.T) {
		paths := setupRepo(t, map[string]string{
			"prod.py": "import ext\ndef register(fn):\n    ext.store(fn)\ndef fetch(n):\n    return [1, 2][:n]\n",
			"test_both.py": `from prod import register, fetch

def escaped_helper():
    res = fetch(2)
    assert len(res) == 2

def test_both_withheld():
    direct = fetch(2)
    assert len(direct) == 2
    register(escaped_helper)
`,
		})
		opts := Options{Frameworks: conventions, Workers: 1, Paths: paths, Rules: []string{"XOBS"}, Severity: "low"}
		scanRep, err := Scan(customPlan, opts)
		if err != nil {
			t.Fatalf("Scan: %v", err)
		}
		for _, g := range scanRep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "XOBS" {
					t.Fatalf("expected Scan to withhold all XOBS findings, got %+v", f)
				}
			}
		}
		exp, err := ExplainRule(customPlan, opts, "XOBS", "test_both.py::test_both_withheld")
		if err != nil {
			t.Fatalf("ExplainRule: %v", err)
		}
		causesByLine := map[int]string{}
		for _, b := range exp.Bindings {
			if b.Truth != query.True {
				continue
			}
			if b.Emitted || b.FindingID != "" {
				t.Errorf("binding at line %d unexpectedly emitted: %+v", b.Span.Line, b)
			}
			if b.WithheldReason == "" {
				t.Errorf("binding at line %d missing WithheldReason: %+v", b.Span.Line, b)
				continue
			}
			causesByLine[b.Span.Line] = b.WithheldReason
			if got := scanRep.Run.Unknowns.Open["XOBS: "+b.WithheldReason]; got != 1 {
				t.Errorf("line %d cause %q disagreed with Scan open gaps %+v", b.Span.Line, b.WithheldReason, scanRep.Run.Unknowns.Open)
			}
		}
		escapedReason, hasEscaped := causesByLine[5]
		directReason, hasDirect := causesByLine[9]
		if !hasEscaped || !hasDirect {
			t.Fatalf("expected withheld True bindings at line 5 (escaped) and line 9 (direct), got %+v (bindings=%+v)", causesByLine, exp.Bindings)
		}
		if escapedReason == directReason {
			t.Fatalf("expected distinct simultaneous withheld causes for escaped (%q) vs direct (%q)", escapedReason, directReason)
		}
		if escapedReason != uncertainCauses["XADMIT"] {
			t.Errorf("escaped binding cause = %q, want uncertain-execution cause %q", escapedReason, uncertainCauses["XADMIT"])
		}
		if directReason != replayCause {
			t.Errorf("direct binding cause = %q, want unavailable-replay cause %q", directReason, replayCause)
		}
	})
}
