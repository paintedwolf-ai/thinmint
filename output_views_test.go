package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/display"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func exampleReport(private string) *engine.Report {
	span := graph.Span{Path: private, Line: 3, Column: 4}
	ruleSpan := query.Span{File: private, Line: 1, Column: 1}
	rule := query.Rule{ID: "T1", Span: ruleSpan, Severity: "medium", Title: private, Advice: private, Risk: private}
	finding := engine.Finding{
		ID:       "f-" + private,
		Rule:     rule,
		Evidence: private,
		Span:     span,
		Related:  []graph.Span{{Path: private, Line: 1}},
		Witness: &engine.Witness{
			Type:        "typed_value",
			Value:       private,
			Assumptions: private,
		},
		Assumed: []graph.Assumption{{Reason: private, Name: private, Span: span}},
		Proof:   []query.Step{{Op: private, Args: []string{private}, Span: ruleSpan, Truth: query.True}},
	}
	group := &engine.Group{ID: "g-" + private, Test: private, Declaration: span, Severity: "medium", Reasons: []string{private}, Findings: []engine.Finding{finding}}
	return &engine.Report{
		Run:         engine.Run{Version: "1", Source: private, Catalog: private, Base: private, Warnings: []string{private}},
		Groups:      []*engine.Group{group},
		Diagnostics: []engine.Diagnostic{{Test: private, Declaration: span, Language: "py", Framework: "pytest", Causes: []engine.Cause{{Reason: "unknown", Site: span}}}},
	}
}

func TestRemovedFormatsRejected(t *testing.T) {
	t.Parallel()
	for _, fmtName := range []string{"html", "jsonl", "diagnostics"} {
		if err := run([]string{"scan", "--format", fmtName}); err == nil {
			t.Fatalf("expected invalid format error for %q", fmtName)
		}
	}
}

func TestSARIFEvidenceAndIncompleteScan(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	report := exampleReport("bad #1?%.go")
	if err := writeSARIF(&out, report, nil, false); err != nil {
		t.Fatal(err)
	}
	var s struct {
		Runs []struct {
			Invocations []struct{ ToolExecutionNotifications []any }
			Results     []struct {
				PartialFingerprints map[string]string
				Locations           []struct {
					PhysicalLocation struct{ ArtifactLocation struct{ URI string } }
				}
				RelatedLocations []any
				CodeFlows        []struct{ ThreadFlows []struct{ Locations []any } }
			}
		}
	}
	if err := json.Unmarshal(out.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Runs) != 1 || len(s.Runs[0].Results) != 1 || len(s.Runs[0].Invocations) != 1 || len(s.Runs[0].Invocations[0].ToolExecutionNotifications) != 2 {
		t.Fatal(s)
	}
	result := s.Runs[0].Results[0]
	if len(result.Locations) != 1 || result.Locations[0].PhysicalLocation.ArtifactLocation.URI != "./bad%20%231%3F%25.go" || result.PartialFingerprints["thinmint/v1"] != report.Groups[0].Findings[0].ID || len(result.RelatedLocations) != 1 || len(result.CodeFlows) != 1 || len(result.CodeFlows[0].ThreadFlows) != 1 || len(result.CodeFlows[0].ThreadFlows[0].Locations) != 2 {
		t.Fatal(result)
	}
}

func TestDefaultScanOutputBehavior(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)

	t.Run("quiet_run_with_routine_unresolved_is_quiet", func(t *testing.T) {
		t.Parallel()
		repo, _ := gateRepository(t, map[string]string{
			"calc.py":       "def add(a, b):\n    return a + b\n",
			"test_quiet.py": "from calc import add\n\ndef test_clean():\n    helper()\n    assert add(1, 2) == 3\n",
		})
		code, stdout, stderr := runBinary(t, bin, repo, "scan", "--workers", "1", ".")
		if code != 0 {
			t.Fatalf("exit %d (want 0)\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
		}
		if stdout != "" || stderr != "" {
			t.Fatalf("quiet scan with routine unresolved helper should be quiet;\nstdout=%q\nstderr=%q", stdout, stderr)
		}
		// Confirm the test really had an unresolved helper internally (via JSON).
		jCode, jOut, _ := runBinary(t, bin, repo, "scan", "--workers", "1", "--format", "json", ".")
		if jCode != 0 {
			t.Fatalf("json scan exit %d", jCode)
		}
		rep := decodeGateReport(t, jOut)
		if rep.Run.Unresolved == 0 || len(rep.Groups) != 0 {
			t.Fatalf("expected internal unresolved > 0 and 0 findings, got unresolved=%d groups=%d", rep.Run.Unresolved, len(rep.Groups))
		}
	})

	t.Run("mixed_repo_finding_locates_check_line_and_keeps_quiet_sibling_silent", func(t *testing.T) {
		t.Parallel()
		repo, _ := gateRepository(t, map[string]string{
			"README.md": "# docs\n",
			"calc.py":   "def add(a, b):\n    return a + b\n",
			"test_mixed.py": "from calc import add\n\n" +
				"def test_weak():\n" +
				"    got = add(1, 2)\n" +
				"    assert True\n\n" +
				"def test_clean_with_helper():\n" +
				"    helper()\n" +
				"    assert add(1, 2) == 3\n",
		})
		code, stdout, stderr := runBinary(t, bin, repo, "scan", "--workers", "1", ".")
		if code != 0 {
			t.Fatalf("exit %d (want 0)\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
		}
		if stderr != "" {
			t.Fatalf("expected empty stderr on clean mixed repo with finding, got:\n%s", stderr)
		}
		// Compare default text output against the JSON report for the same scan:
		// both the test declaration (line 3) and decisive check span (line 5) must appear,
		// along with the finding's rule ID, ID, and evidence.
		jCode, jOut, _ := runBinary(t, bin, repo, "scan", "--workers", "1", "--format", "json", ".")
		if jCode != 0 {
			t.Fatalf("json scan exit %d", jCode)
		}
		rep := decodeGateReport(t, jOut)
		if len(rep.Groups) != 1 || len(rep.Groups[0].Findings) != 1 {
			t.Fatalf("expected 1 finding group with 1 finding, got %d groups", len(rep.Groups))
		}
		f := rep.Groups[0].Findings[0]
		if f.Span.Line != 5 {
			t.Fatalf("expected finding span on line 5, got %s:%d", f.Span.Path, f.Span.Line)
		}
		for _, want := range []string{
			"test_mixed.py:3 test_weak",
			fmt.Sprintf("%s %s:%d", f.Rule.ID, f.Span.Path, f.Span.Line),
			strings.Join(strings.Fields(f.Evidence), " "),
		} {
			if !strings.Contains(stdout, want) {
				t.Fatalf("default output missing %q:\n%s", want, stdout)
			}
		}
		if strings.Count(stdout, f.ID) != 1 || !strings.Contains(stdout, "id "+f.ID) {
			t.Fatalf("expected one labeled ID for %s:\n%s", f.ID, stdout)
		}
		if strings.Contains(stdout, "test_clean_with_helper") {
			t.Fatalf("quiet sibling test should not appear in default output:\n%s", stdout)
		}
	})

	t.Run("assumptions_summarized_in_default_text_and_expanded_in_explain", func(t *testing.T) {
		t.Parallel()
		rep := &engine.Report{
			Groups: []*engine.Group{{
				ID:          "g1",
				Test:        "test_cli",
				Severity:    "medium",
				Declaration: graph.Span{Path: "test_cli.py", Line: 10},
				Findings: []engine.Finding{{
					ID:       "assumed-result",
					Rule:     query.Rule{ID: "T409", Title: "Check runs on no successful path", Claim: "cannot_fail", Severity: "medium"},
					Evidence: "self.assertEqual(a, b)",
					Span:     graph.Span{Path: "test_cli.py", Line: 20},
					Assumed: []graph.Assumption{
						{Reason: "the call returns", Name: "StringIO", Span: graph.Span{Path: "test_cli.py", Line: 81, Column: 15, Start: 200}},
						{Reason: "the call returns", Name: "StringIO", Span: graph.Span{Path: "test_cli.py", Line: 81, Column: 27, Start: 212}},
						{Reason: "the call returns", Name: "dedent", Span: graph.Span{Path: "test_cli.py", Line: 109, Column: 10, Start: 300}},
					},
				}},
			}},
		}
		var defBuf, expBuf bytes.Buffer
		writeText(&defBuf, rep, false, nil)
		defOut := defBuf.String()
		if strings.Contains(defOut, "assumes:") {
			t.Fatalf("default text should not dump raw assumption list:\n%s", defOut)
		}
		id := rep.Groups[0].Findings[0].ID
		if strings.Count(defOut, id) != 1 || !strings.Contains(defOut, "thinmint explain "+id) {
			t.Fatalf("default text missing usable explain hint:\n%s", defOut)
		}
		writeText(&expBuf, rep, true, nil)
		expOut := expBuf.String()
		if strings.Count(expOut, "assumes:") != 3 {
			t.Fatalf("explain text should list all 3 assumptions:\n%s", expOut)
		}
		for _, want := range []string{"test_cli.py:81:15", "test_cli.py:81:27", "test_cli.py:109)"} {
			if !strings.Contains(expOut, want) {
				t.Fatalf("explain text missing disambiguated location %q:\n%s", want, expOut)
			}
		}
	})

	t.Run("requested_broken_file_emits_one_notice_on_stderr_without_duplication", func(t *testing.T) {
		t.Parallel()
		repo, _ := gateRepository(t, map[string]string{
			"calc.py":        "def add(a, b):\n    return a + b\n",
			"test_good.py":   strongTest,
			"test_broken.py": "def test_a():\n    assert ((True\n",
		})
		code, stdout, stderr := runBinary(t, bin, repo, "scan", "--workers", "1", "--gate", "test_good.py", "test_broken.py")
		if code != 2 {
			t.Fatalf("exit %d (want 2 for broken requested file)\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
		}
		if stdout != "" {
			t.Fatalf("broken requested file notice should not be duplicated to stdout:\nstdout=%q\nstderr=%q", stdout, stderr)
		}
		if !strings.Contains(stderr, "test_broken.py") {
			t.Fatalf("expected actionable notice naming test_broken.py on stderr, got:\n%s", stderr)
		}
	})

	t.Run("mixed_repo_with_unrelated_unsupported_file_stays_quiet_unless_requested", func(t *testing.T) {
		t.Parallel()
		unsupportedFile := "sample_test.unknown"
		repo, _ := gateRepository(t, map[string]string{
			"calc.py":       "def add(a, b):\n    return a + b\n",
			"test_ok.py":    strongTest,
			unsupportedFile: "// unsupported surface file\n",
		})
		jCode, jOut, _ := runBinary(t, bin, repo, "scan", "--workers", "1", "--format", "json", ".")
		if jCode != 0 {
			t.Fatalf("json scan exit %d", jCode)
		}
		rep := decodeGateReport(t, jOut)
		if rep.Run.Tests != 1 || len(rep.Run.UnanalyzedPaths) != 0 {
			t.Fatalf("mixed selection: %+v", rep.Run)
		}
		code, stdout, stderr := runBinary(t, bin, repo, "scan", "--workers", "1", ".")
		if code != 0 {
			t.Fatalf("mixed scan exit %d (want 0)\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
		}
		if stdout != "" || stderr != "" {
			t.Fatalf("automatic scan . of clean mixed repo should not emit incomplete notice;\nstdout=%q\nstderr=%q", stdout, stderr)
		}
		// 1b. Automatic mixed --changed BASE: changing an unrelated unsupported file
		// alongside a clean supported test has the same clean scope as scan .
		writeGateFiles(t, repo, map[string]string{
			"test_ok.py":    strongTest + "\ndef test_ok2():\n    assert add(2, 3) == 5\n",
			unsupportedFile: "// updated unsupported surface file\n",
		})
		runGit(t, repo, "add", ".")
		runGit(t, repo, "commit", "-q", "-m", "mixed change")
		cCode, cOut, cErr := runBinary(t, bin, repo, "scan", "--workers", "1", "--changed", "HEAD~1", ".")
		if cCode != 0 {
			t.Fatalf("mixed --changed scan exit %d (want 0)\nstdout:\n%s\nstderr:\n%s", cCode, cOut, cErr)
		}
		if cOut != "" || cErr != "" {
			t.Fatalf("automatic mixed --changed scan should not emit incomplete notice;\nstdout=%q\nstderr=%q", cOut, cErr)
		}
		// 2. Explicitly requesting the unsupported file emits one notice on stderr,
		// nothing duplicated on stdout, and exits 2 under --gate.
		eCode, eOut, eErr := runBinary(t, bin, repo, "scan", "--workers", "1", "--gate", unsupportedFile)
		if eCode != 2 {
			t.Fatalf("explicit unsupported target exit %d (want 2)\nstdout:\n%s\nstderr:\n%s", eCode, eOut, eErr)
		}
		if eOut != "" {
			t.Fatalf("explicit unsupported target should not duplicate notice to stdout:\nstdout=%q\nstderr=%q", eOut, eErr)
		}
		if strings.Count(eErr, unsupportedFile) != 1 {
			t.Fatalf("expected one actionable notice naming %s on stderr, got:\n%s", unsupportedFile, eErr)
		}
		// 3. Scanning a repo with ZERO supported tests and only unsupported files
		// emits one notice on stderr and exits 2 under --gate.
		onlyUnsupported, _ := gateRepository(t, map[string]string{
			unsupportedFile: "// unsupported surface file\n",
		})
		uCode, uOut, uErr := runBinary(t, bin, onlyUnsupported, "scan", "--workers", "1", "--gate", ".")
		if uCode != 2 {
			t.Fatalf("unsupported-only repo exit %d (want 2)\nstdout:\n%s\nstderr:\n%s", uCode, uOut, uErr)
		}
		if uOut != "" {
			t.Fatalf("unsupported-only repo should not duplicate notice to stdout:\nstdout=%q\nstderr=%q", uOut, uErr)
		}
		if !strings.Contains(uErr, "not analyzed") {
			t.Fatalf("expected actionable notice on stderr for unsupported-only repo, got:\n%s", uErr)
		}
	})
}

func TestGroupedFindingIDsExplainIndividualProofs(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	dir := initGitFixture(t, map[string]string{
		"prod.py":      "COLORS = {'a': 'red', 'b': 'blue'}\ndef pick(x):\n    return COLORS[x]\n",
		"test_args.py": "import sys\nfrom prod import pick\n\ndef test_palette():\n    for x in sys.argv[1:]:\n        color = pick(x)\n        assert color in ['red','blue']\n        assert 'ok'\n",
	})
	code, text, err := runBinary(t, bin, dir, "scan")
	if code != 0 {
		t.Fatal(err)
	}
	code, out, err := runBinary(t, bin, dir, "scan", "--format", "json")
	if code != 0 {
		t.Fatal(err)
	}
	r := decodeGateReport(t, out)
	if len(r.Groups) != 1 || len(r.Groups[0].Findings) != 2 {
		t.Fatalf("expected two findings in a single group: %s", out)
	}
	group := r.Groups[0]
	for _, f := range group.Findings {
		if strings.Count(text, f.ID) != 1 {
			t.Fatalf("expected one ID for %s in %s", f.Rule.ID, text)
		}
		code, out, err := runBinary(t, bin, dir, "explain", "--format", "json", f.ID)
		if code != 0 {
			t.Fatal(err)
		}
		result := decodeGateReport(t, out)
		if len(result.Groups) != 1 || len(result.Groups[0].Findings) != 1 {
			t.Fatalf("ID %s did not select a single finding", f.ID)
		}
		proof := result.Groups[0].Findings[0]
		if proof.ID != f.ID || proof.Rule.ID != f.Rule.ID || proof.Span != f.Span || len(proof.Proof) == 0 {
			t.Fatalf("wrong proof for %s: %+v", f.ID, proof)
		}
	}
	if code, out, _ := runBinary(t, bin, dir, "explain", group.ID); code != 2 || out != "" {
		t.Fatalf("a declaration ID should not select an individual proof: exit %d, %s", code, out)
	}
}

func TestFindingPathsRoundTrip(t *testing.T) {
	t.Parallel()
	const ordinary = "folder/naïve test #2.py"
	if display.Path(ordinary) != ordinary {
		t.Error("ordinary path was altered")
	}
	for _, path := range []string{"test_\n.py", "test_\\u000a.py", "test_\xff.py", "test_\\xff.py", "test_\u202e.py", "\"test.py\""} {
		encoded := display.Path(path)
		if got, err := strconv.Unquote(encoded); err != nil || got != path || terminal(encoded) != encoded {
			t.Errorf("cannot recover %q safely from %q: %q, %v", path, encoded, got, err)
		}
	}
}

func TestChangedGateQualifiesUnresolvedPass(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	for _, tc := range []struct {
		before, extra string
		open, total   int
	}{
		{"", "", 0, 1},
		{"", "helper()", 1, 1},
		{"", "helper()", 1, 2},
		{"", "helper()", 2, 2},
		{"helper()", "other()", 1, 1},
	} {
		body := func(extra string) string {
			if extra == "" {
				return strongTest
			}
			return strings.Replace(strongTest, "    assert", "    "+extra+"\n    assert", 1)
		}
		files := map[string]string{"calc.py": "def add(a, b):\n    return a+b\n"}
		if tc.before != "" {
			files["test_new.py"] = body(tc.before)
		}
		repo, rules := gateRepository(t, files)
		source := body(tc.extra)
		if tc.total == 2 {
			source += "\ndef test_more():\n"
			if tc.open == 2 {
				source += "    other()\n"
			}
			source += "    assert add(2, 3) == 5\n"
		}
		writeGateFiles(t, repo, map[string]string{"test_new.py": source})
		runGit(t, repo, "add", "test_new.py")
		scan := func(format string) string {
			t.Helper()
			code, out, stderr := runBinary(t, bin, repo, "scan", "--changed", "HEAD", "--direct", "--gate", "--rules-file", rules, "--format", format, ".")
			if code != 0 || stderr != "" {
				t.Fatalf("%s exit %d: %s\n%s", format, code, stderr, out)
			}
			return out
		}
		r := decodeGateReport(t, scan("json"))
		if r.Run.Tests != tc.total || r.Run.Unresolved != tc.open || len(r.NewlyUnresolved) != 0 || len(r.Groups) != 0 || r.Run.Incomplete(true) {
			t.Fatalf("before=%q extra=%q: %+v, transitions %v", tc.before, tc.extra, r.Run, r.NewlyUnresolved)
		}
		_, inv := readGateSARIF(t, scan("sarif"))
		if !*inv.ExecutionSuccessful || (len(inv.ToolExecutionNotifications) > 0) != (tc.open > 0) {
			t.Fatalf("SARIF: %+v", inv)
		}
		for _, format := range []string{"text", "markdown"} {
			out := scan(format)
			want := 0
			if tc.open > 0 {
				want = 1
			}
			if strings.Count(out, fmt.Sprintf("%d of %d", tc.open, tc.total)) != want {
				t.Fatalf("%s unresolved=%d: %s", format, tc.open, out)
			}
		}
	}
}

func TestIncompleteAdviceScope(t *testing.T) {
	t.Parallel()
	f := engine.Finding{Recommendation: "Check the selected value."}
	_, _, advice := mdFinding(f, false)
	_, _, held := mdFinding(f, true)
	_, _, empty := mdFinding(engine.Finding{}, true)
	if advice != f.Recommendation || held == advice || held == empty || empty != "" {
		t.Fatalf("advice %q, withheld %q, absent %q", advice, held, empty)
	}
}
