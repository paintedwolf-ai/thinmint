package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/cli"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/invariants/cliinterface"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func TestCommandOptions(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	const target = "test_choice.py::test_choice"
	dir := initGitFixture(t, map[string]string{"test_choice.py": "def test_choice():\n    assert True\n"})
	for _, args := range [][]string{
		{"scan", "--diff=false"},
		{"scan", "--entity", "Check"},
		{"languages", "--gate"},
		{"frameworks", "--format", "text"},
		{"rules", "--format", "json", "schema"},
		{"rules", "--by", "question", "test"},
		{"rules", "test", "--by", "entity"},
		{"predicates", "--limit", "1"},
		{"facts", "--format", "markdown", target},
		{"facts", "--workers", "-1", target},
		{"facts", "--entity=", target},
		{"facts", "--fact=", target},
		{"facts", "--entity", "Checkers", target},
		{"facts", "--entity", "Exit", target},
		{"facts", "--fact", "check_kinds", target},
		{"facts", "--fact", "exit_kind", target},
		{"facts", "--entity", "Loop", "--fact", "check_kind", target},
		{"facts", "--diff", "--entity", "Checkers", target, target},
		{"explain", "--rule", "T405", "--workers", "7", target},
		{"explain", "--rule", "T405", "--format", "sarif", target},
		{"explain", "--rule", "T405", "--gate", target},
		{"explain", "--rule", "T405", target, target},
	} {
		if code, out, err := runBinary(t, bin, dir, args...); code != 2 || out != "" || err == "" {
			t.Errorf("%v: exit %d, stdout=%q stderr=%q", args, code, out, err)
		}
	}
	for _, tc := range []struct {
		kind, name string
		count      int
	}{
		{"cHeCk", "check_kind", 1},
		{"Loop", "item_iteration", 0},
	} {
		code, out, stderr := runBinary(t, bin, dir, "facts", "--entity", tc.kind, "--fact", tc.name, "--format", "json", target)
		var facts engine.FactReport
		if code != 0 || json.Unmarshal([]byte(out), &facts) != nil || facts.Test != "test_choice" || len(facts.Entities) != tc.count {
			t.Fatalf("facts for %s: exit %d, %s %s", tc.kind, code, out, stderr)
		}
		for _, item := range facts.Entities {
			if !strings.EqualFold(item.Kind, tc.kind) || len(item.Facts) == 0 {
				t.Fatalf("missing facts: %+v", item)
			}
			for _, fact := range item.Facts {
				if fact.Name != tc.name {
					t.Errorf("unexpected fact: %+v", fact)
				}
			}
		}
	}
	for _, args := range [][]string{
		{"rules", "--rule", "T405", "test", "--format", "json"},
		{"rules", "--format", "json", "test", "--rule", "T405"},
	} {
		code, out, stderr := runBinary(t, bin, dir, args...)
		var results engine.ExampleTestReport
		if code != 0 || json.Unmarshal([]byte(out), &results) != nil || results.Passed == 0 || results.Passed != results.Total || len(results.Coverage) != 1 || results.Coverage[0].RuleID != "T405" {
			t.Fatalf("%v: exit %d, %s %s", args, code, out, stderr)
		}
	}
}

func TestUsageErrorSafety(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	dir := t.TempDir()
	code, _, stderr := runBinary(t, bin, dir, "unknown")
	if got := cliinterface.ParseTopLevelHelpCommands(stderr); code != 2 || !slices.Equal(got, cliinterface.ExpectedCommands) {
		t.Fatalf("usage: exit %d, commands %v", code, got)
	}
	for _, args := range [][]string{{"scan", "--bad\n\x1b[2J"}, {"rules", "test", "--bad\n\x1b[2J"}, {"facts", "--format", "bad\n\x1b[2J"}} {
		code, _, stderr := runBinary(t, bin, dir, args...)
		if code != 2 || stderr == "" || strings.ContainsAny(strings.TrimSuffix(stderr, "\n"), "\n\x1b") {
			t.Errorf("unsafe diagnostic for %q: exit %d, %q", args, code, stderr)
		}
	}
}

func TestCommandFindingSelection(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	dir := initGitFixture(t, map[string]string{
		"test_choice.py": "def test_choice():\n    assert True\n",
		"test_other.py":  "def test_other():\n    assert True\n",
	})
	code, out, stderr := runBinary(t, bin, dir, "scan", "--format", "json", "test_choice.py")
	if code != 0 {
		t.Fatal(stderr)
	}
	r := decodeGateReport(t, out)
	if len(r.Groups) != 1 || len(r.Groups[0].Findings) != 1 {
		t.Fatal(out)
	}
	id := r.Groups[0].Findings[0].ID
	for _, args := range [][]string{{id}, {id, "test_choice.py"}, {id, "test_other.py", "test_choice.py"}} {
		code, out, stderr := runBinary(t, bin, dir, append([]string{"explain", "--format", "json"}, args...)...)
		if code != 0 {
			t.Fatalf("%v: %s", args, stderr)
		}
		result := decodeGateReport(t, out)
		if len(result.Groups) != 1 || len(result.Groups[0].Findings) != 1 || result.Groups[0].Findings[0].ID != id {
			t.Fatalf("%v: %s", args, out)
		}
	}
	for _, args := range [][]string{{"explain", id, "test_other.py"}, {"explain", "--rule", r.Groups[0].Findings[0].Rule.ID, id}} {
		if code, out, _ := runBinary(t, bin, dir, args...); code != 2 || out != "" {
			t.Fatalf("%v: exit %d, %s", args, code, out)
		}
	}
}

type failingWriter struct {
	limit   int
	written int
	err     error
}

func (f *failingWriter) Write(p []byte) (int, error) {
	if f.written >= f.limit {
		return 0, f.err
	}
	remain := f.limit - f.written
	if len(p) <= remain {
		f.written += len(p)
		return len(p), nil
	}
	f.written += remain
	return remain, f.err
}

func TestReportRenderersPropagateWriteErrors(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("simulated sink write failure")

	rep := &engine.Report{
		Run: engine.Run{
			Schema: "thinmint/v1",
			Files:  1,
			Tests:  1,
			Checks: 1,
		},
		Groups: []*engine.Group{
			{
				ID:          "grp1",
				Test:        "test_example",
				Severity:    "medium",
				Declaration: graph.Span{Path: "test_example.py", Line: 1},
				Findings: []engine.Finding{
					{
						ID:       "fnd1",
						Rule:     query.Rule{ID: "T405", Title: "Constant check", Claim: "cannot_fail", Severity: "medium"},
						Evidence: "True",
						Span:     graph.Span{Path: "test_example.py", Line: 2},
					},
				},
			},
		},
	}
	whyNot := &engine.WhyNotReport{
		RuleID: "T405",
		Path:   "test_example.py",
		Test:   "test_example",
		Bindings: []engine.WhyNotBinding{
			{
				SubjectID:      "check#0",
				Span:           graph.Span{Path: "test_example.py", Line: 2},
				Truth:          query.True,
				Emitted:        false,
				WithheldReason: "replay withheld",
			},
		},
	}
	factReport := &engine.FactReport{
		Path:     "test_example.py",
		Test:     "test_example",
		Language: "python",
		Span:     graph.Span{Path: "test_example.py", Line: 1},
		Entities: []engine.EntityFacts{
			{
				Kind:  "check",
				Index: 0,
				Label: "assert True",
				Span:  graph.Span{Path: "test_example.py", Line: 2},
				Facts: []engine.FactEntry{{Name: "positive_constant", Truth: query.True}},
			},
		},
	}
	factDiff := &engine.FactDiff{
		Left:  "test_example.py::test_a",
		Right: "test_example.py::test_b",
		Diffs: []engine.FactDiffRow{
			{
				EntityKind:  "check",
				EntityIndex: 0,
				Fact:        "positive_constant",
				Left:        query.True,
				Right:       query.False,
			},
		},
	}
	gated := map[string]bool{"fnd1": true}
	gatedList := []engine.Finding{rep.Groups[0].Findings[0]}

	renderers := []struct {
		name string
		call func(w interface{ Write([]byte) (int, error) }) error
	}{
		{"text", func(w interface{ Write([]byte) (int, error) }) error { return writeText(w, rep, false, gated) }},
		{"markdown", func(w interface{ Write([]byte) (int, error) }) error {
			return writeMarkdown(w, rep, gated, gatedList, true)
		}},
		{"sarif", func(w interface{ Write([]byte) (int, error) }) error { return writeSARIF(w, rep, gated, true) }},
		{"whynot", func(w interface{ Write([]byte) (int, error) }) error { return writeWhyNot(w, whyNot) }},
		{"fact_report", func(w interface{ Write([]byte) (int, error) }) error { return writeFactReport(w, factReport) }},
		{"fact_diff", func(w interface{ Write([]byte) (int, error) }) error { return writeFactDiff(w, factDiff) }},
	}

	for _, r := range renderers {
		t.Run(r.name, func(t *testing.T) {
			t.Parallel()
			var okBuf bytes.Buffer
			if err := r.call(&okBuf); err != nil {
				t.Fatalf("healthy sink failed: %v", err)
			}
			if okBuf.Len() == 0 {
				t.Fatal("healthy sink produced empty output")
			}

			immediate := &failingWriter{limit: 0, err: sentinel}
			if err := r.call(immediate); !errors.Is(err, sentinel) {
				t.Fatalf("immediate failing writer error = %v, want %v", err, sentinel)
			}

			afterPrefix := &failingWriter{limit: min(16, okBuf.Len()/2), err: sentinel}
			if err := r.call(afterPrefix); !errors.Is(err, sentinel) {
				t.Fatalf("fail-after-prefix writer error = %v, want %v", err, sentinel)
			}
		})
	}
}

func TestWriteFactDiffRendersShiftedZeroIndex(t *testing.T) {
	t.Parallel()
	zero := 0
	shifted := &engine.FactDiff{
		Left:  "a.py::left",
		Right: "a.py::right",
		Diffs: []engine.FactDiffRow{{
			EntityKind:  "Check",
			EntityIndex: 1,
			RightIndex:  &zero,
			Shifted:     true,
			Fact:        "check_kind",
			Arg:         "equality",
			Left:        query.True,
			Right:       query.False,
		}},
	}
	var shiftedBuf bytes.Buffer
	if err := writeFactDiff(&shiftedBuf, shifted); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(shiftedBuf.String(), "Check#1->#0") {
		t.Fatalf("shifted-to-zero diff output missing Check#1->#0:\n%s", shiftedBuf.String())
	}

	unshifted := &engine.FactDiff{
		Left:  "a.py::left",
		Right: "a.py::right",
		Diffs: []engine.FactDiffRow{{
			EntityKind:  "Check",
			EntityIndex: 0,
			Fact:        "check_kind",
			Arg:         "equality",
			Left:        query.True,
			Right:       query.False,
		}},
	}
	var unshiftedBuf bytes.Buffer
	if err := writeFactDiff(&unshiftedBuf, unshifted); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(unshiftedBuf.String(), "Check#0 ") || strings.Contains(unshiftedBuf.String(), "Check#0->#") {
		t.Fatalf("unshifted diff output unexpected:\n%s", unshiftedBuf.String())
	}
}

func TestRunReportWriteErrorsMapToNonGateExit(t *testing.T) {
	dir := initGitFixture(t, map[string]string{
		"test_sample.py": "def test_one():\n    assert True\n\ndef test_two():\n    assert 1 == 2\n",
	})
	t.Chdir(dir)
	testgit.IsolateProcess(t)
	sentinel := errors.New("controlled stdout failure")

	cases := []struct {
		name string
		args []string
	}{
		{"facts_text", []string{"facts", "test_sample.py::test_one"}},
		{"facts_diff_text", []string{"facts", "--diff", "test_sample.py::test_one", "test_sample.py::test_two"}},
		{"explain_rule_text", []string{"explain", "--rule", "T405", "test_sample.py::test_one"}},
		{"scan_text", []string{"scan", "test_sample.py"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var okBuf bytes.Buffer
			if err := runTo(tc.args, &okBuf); err != nil {
				t.Fatalf("healthy writer runTo(%v) = %v, want nil", tc.args, err)
			}
			if exitCode(nil) != 0 || okBuf.Len() == 0 {
				t.Fatalf("healthy writer produced empty output or bad exit code")
			}

			err := runTo(tc.args, &failingWriter{limit: 0, err: sentinel})
			if !errors.Is(err, sentinel) {
				t.Fatalf("failing writer runTo(%v) = %v, want %v", tc.args, err, sentinel)
			}
			if got := exitCode(err); got != 2 {
				t.Fatalf("exitCode(%v) = %d, want 2 (non-gate error)", err, got)
			}
		})
	}

	// Gated text scan with display filter hiding the blocker: primary report
	// succeeds first, then writeHidden writes hidden blockers to stdout.
	rulesPath := filepath.Join(t.TempDir(), "gated_hidden.yaml")
	rulesYAML := `schema: thinmint.rules/v1
rules:
  - id: G_MED
    title: Medium gated constant assertion
    severity: medium
    claim: cannot_fail
    gate: true
    scope: test
    select:
      from: test.checks
      as: item
      where:
        call: [check.positive_constant, item]
    witness: source_span
    risk: Constant assertion never fails.
    advice: Replace constant assertion with a behavioral check.
  - id: G_HIGH
    title: High visible constant assertion
    severity: high
    claim: cannot_fail
    gate: false
    scope: test
    select:
      from: test.checks
      as: item
      where:
        call: [check.positive_constant, item]
    witness: source_span
    risk: Constant assertion never fails.
    advice: Replace constant assertion with a behavioral check.
`
	if err := os.WriteFile(rulesPath, []byte(rulesYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	visibleArgs := []string{"scan", "--rules-file", rulesPath, "--severity", "high", "--format", "text", "test_sample.py"}
	gatedArgs := []string{"scan", "--rules-file", rulesPath, "--gate", "--severity", "high", "--format", "text", "test_sample.py"}

	var primaryBuf, fullGatedBuf bytes.Buffer
	if err := runTo(visibleArgs, &primaryBuf); err != nil {
		t.Fatalf("visible non-gated scan failed: %v", err)
	}
	if err := runTo(gatedArgs, &fullGatedBuf); exitCode(err) != 1 {
		t.Fatalf("healthy gated scan err = %v (exit %d), want gateError (exit 1)", err, exitCode(err))
	}
	if fullGatedBuf.Len() <= primaryBuf.Len() {
		t.Fatalf("expected hidden blockers to extend gated text output: primary=%d gated=%d", primaryBuf.Len(), fullGatedBuf.Len())
	}
	if err := runTo(gatedArgs, &failingWriter{limit: 0, err: sentinel}); !errors.Is(err, sentinel) || exitCode(err) != 2 {
		t.Fatalf("gated primary write failure = %v (exit %d), want sentinel (exit 2)", err, exitCode(err))
	}
	afterPrimary := &failingWriter{limit: primaryBuf.Len() + 4, err: sentinel}
	if err := runTo(gatedArgs, afterPrimary); !errors.Is(err, sentinel) || exitCode(err) != 2 {
		t.Fatalf("gated hidden-blockers write failure = %v (exit %d), want sentinel (exit 2)", err, exitCode(err))
	}
	if got := exitCode(gateError{count: 1}); got != 1 {
		t.Fatalf("exitCode(gateError) = %d, want 1", got)
	}
}

func TestRulesSubcommandFlagParity(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	spec, ok := cli.Lookup("rules")
	if !ok {
		t.Fatal("missing rules command spec")
	}
	specBySub := map[string][]cli.FlagSpec{}
	helpBySub := map[string]map[string]string{}
	for _, sub := range []string{"test", "reference"} {
		key := "rules " + sub
		specBySub[key] = spec.Options([]string{sub})
		out, err := exec.Command(bin, "rules", sub, "--help").CombinedOutput()
		if err != nil {
			t.Fatalf("thinmint rules %s --help failed: %v\n%s", sub, err, string(out))
		}
		helpBySub[key] = cliinterface.ParseHelpFlags(string(out))
	}
	for _, msg := range cliinterface.CheckCommandFlagParity(specBySub, helpBySub) {
		t.Error(msg)
	}
	dir := t.TempDir()
	for _, tc := range []struct {
		args     []string
		wantCode int
	}{
		{[]string{"rules", "reference", "--format", "json"}, 2},
		{[]string{"rules", "--format", "json", "reference"}, 2},
		{[]string{"rules", "reference", "--rule", "NO_SUCH_RULE"}, 2},
		{[]string{"rules", "--rule", "NO_SUCH_RULE", "reference"}, 2},
		{[]string{"rules", "test", "--rule", "NO_SUCH_RULE"}, 2},
		{[]string{"rules", "--rule", "NO_SUCH_RULE", "test"}, 2},
	} {
		if code, out, stderr := runBinary(t, bin, dir, tc.args...); code != tc.wantCode || out != "" || stderr == "" {
			t.Errorf("%v: exit %d (want %d), stdout=%q stderr=%q", tc.args, code, tc.wantCode, out, stderr)
		}
	}
	// Verify --rule selects actual rule-specific facts with exact, non-duplicate registered surface IDs and group identity.
	knownSurfaces := map[string]bool{}
	for _, s := range language.Surfaces() {
		knownSurfaces[s.Name] = true
	}
	type shownFactKey struct {
		Group string
		Fact  string
	}
	parseShownFacts := func(doc string) (map[shownFactKey][]string, error) {
		got := map[shownFactKey][]string{}
		var currentH2, currentGroup string
		for _, line := range strings.Split(doc, "\n") {
			if heading, ok := strings.CutPrefix(line, "## "); ok {
				currentH2 = strings.TrimSpace(heading)
				currentGroup = currentH2
				continue
			}
			if sub, ok := strings.CutPrefix(line, "### "); ok {
				currentGroup = currentH2 + "/" + strings.TrimSpace(sub)
				continue
			}
			rest, ok := strings.CutPrefix(line, "- `")
			if !ok || !strings.HasSuffix(line, "]") {
				continue
			}
			paren := strings.IndexByte(rest, '(')
			if paren <= 0 {
				return nil, fmt.Errorf("malformed fact line %q", line)
			}
			open := strings.LastIndexByte(line, '[')
			if open < 0 {
				return nil, fmt.Errorf("missing surface bracket in %q", line)
			}
			_, rawList, ok := strings.Cut(line[open+1:len(line)-1], ":")
			if !ok {
				return nil, fmt.Errorf("missing surface delimiter in %q", line)
			}
			var surfaces []string
			seenSurface := map[string]bool{}
			for _, tok := range strings.Split(rawList, ",") {
				id := strings.TrimSpace(tok)
				if id == "" {
					return nil, fmt.Errorf("empty surface token in %q", line)
				}
				if !knownSurfaces[id] {
					return nil, fmt.Errorf("unknown surface %q in %q", id, line)
				}
				if seenSurface[id] {
					return nil, fmt.Errorf("duplicate surface %q in %q", id, line)
				}
				seenSurface[id] = true
				surfaces = append(surfaces, id)
			}
			if len(surfaces) == 0 {
				return nil, fmt.Errorf("no surfaces in %q", line)
			}
			key := shownFactKey{Group: currentGroup, Fact: rest[:paren]}
			if _, dup := got[key]; dup {
				return nil, fmt.Errorf("duplicate fact entry %+v", key)
			}
			got[key] = surfaces
		}
		return got, nil
	}
	for _, bad := range []struct {
		name string
		doc  string
	}{
		{"invalid_surface", "## G\n- `f(x)` [s: py, bogus_surface]\n"},
		{"dropped_surface", "## G\n- `f(x)` [s: py, , js]\n"},
		{"empty_surface_list", "## G\n- `f(x)` [s: ]\n"},
		{"duplicate_surface", "## G\n- `f(x)` [s: py, py]\n"},
		{"duplicate_fact_in_group", "## G\n- `f(x)` [s: py]\n- `f(x)` [s: js]\n"},
	} {
		if _, err := parseShownFacts(bad.doc); err == nil {
			t.Errorf("parseShownFacts(%s) unexpectedly succeeded", bad.name)
		}
	}
	groupOf := func(doc, fact string) string {
		var currentH2, currentGroup string
		for _, line := range strings.Split(doc, "\n") {
			if heading, ok := strings.CutPrefix(line, "## "); ok {
				currentH2 = strings.TrimSpace(heading)
				currentGroup = currentH2
				continue
			}
			if sub, ok := strings.CutPrefix(line, "### "); ok {
				currentGroup = currentH2 + "/" + strings.TrimSpace(sub)
				continue
			}
			rest, ok := strings.CutPrefix(line, "- `")
			if !ok {
				continue
			}
			end := strings.IndexByte(rest, '`')
			if end <= 0 {
				continue
			}
			token := rest[:end]
			if paren := strings.IndexByte(token, '('); paren > 0 {
				token = token[:paren]
			}
			if token == fact {
				return currentGroup
			}
		}
		return ""
	}
	shownFacts := func(args ...string) (string, map[shownFactKey][]string) {
		t.Helper()
		code, out, stderr := runBinary(t, bin, dir, args...)
		if code != 0 || stderr != "" || out == "" {
			t.Fatalf("%v: exit %d, stderr=%q", args, code, stderr)
		}
		got, err := parseShownFacts(out)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return out, got
	}
	refA1, setA := shownFacts("rules", "reference", "--rule", "T405")
	refA2, _ := shownFacts("rules", "--rule", "T405", "reference")
	if refA1 != refA2 {
		t.Error("prefix and suffix --rule T405 outputs differ for rules reference")
	}
	emptyGroup, trueGroup, acceptsGroup := groupOf(refA1, "empty_value"), groupOf(refA1, "true_literal"), groupOf(refA1, "accepts")
	if emptyGroup == "" || emptyGroup != trueGroup || acceptsGroup != emptyGroup {
		t.Fatalf("unexpected default reference groups: empty_value=%q true_literal=%q accepts=%q", emptyGroup, trueGroup, acceptsGroup)
	}
	for k := range setA {
		if k.Group != emptyGroup {
			t.Errorf("rules reference --rule T405 emitted shown fact %q outside native group %q (got %q)", k.Fact, emptyGroup, k.Group)
		}
	}
	if len(setA[shownFactKey{emptyGroup, "empty_value"}]) == 0 ||
		len(setA[shownFactKey{trueGroup, "true_literal"}]) == 0 ||
		len(setA[shownFactKey{acceptsGroup, "accepts"}]) != 0 {
		t.Errorf("rules reference --rule T405 shown surfaces mismatch: empty_value=%v true_literal=%v accepts=%v",
			setA[shownFactKey{emptyGroup, "empty_value"}],
			setA[shownFactKey{trueGroup, "true_literal"}],
			setA[shownFactKey{acceptsGroup, "accepts"}])
	}
	refB1, setB := shownFacts("rules", "reference", "--rule", "T306")
	refB2, _ := shownFacts("rules", "--rule", "T306", "reference")
	if refB1 != refB2 {
		t.Error("prefix and suffix --rule T306 outputs differ for rules reference")
	}
	if len(setB[shownFactKey{acceptsGroup, "accepts"}]) == 0 ||
		len(setB[shownFactKey{emptyGroup, "empty_value"}]) != 0 ||
		len(setB[shownFactKey{trueGroup, "true_literal"}]) != 0 {
		t.Errorf("rules reference --rule T306 shown surfaces mismatch: accepts=%v empty_value=%v true_literal=%v",
			setB[shownFactKey{acceptsGroup, "accepts"}],
			setB[shownFactKey{emptyGroup, "empty_value"}],
			setB[shownFactKey{trueGroup, "true_literal"}])
	}
	qRefA, qSetA := shownFacts("rules", "reference", "--by", "question", "--rule", "T405")
	qEmpty, qTrue, qAccepts := groupOf(qRefA, "empty_value"), groupOf(qRefA, "true_literal"), groupOf(qRefA, "accepts")
	if qEmpty == "" || qEmpty != qTrue || qAccepts == "" || qAccepts == qEmpty {
		t.Fatalf("unexpected --by question groups: empty_value=%q true_literal=%q accepts=%q", qEmpty, qTrue, qAccepts)
	}
	if len(qSetA[shownFactKey{qEmpty, "empty_value"}]) == 0 ||
		len(qSetA[shownFactKey{qTrue, "true_literal"}]) == 0 ||
		len(qSetA[shownFactKey{qAccepts, "accepts"}]) != 0 {
		t.Errorf("rules reference --by question --rule T405 shown surfaces mismatch")
	}
}

type referenceGroup struct {
	Key     string
	Entries []string
}

func parseReferenceGroups(doc string) []referenceGroup {
	var groups []referenceGroup
	for _, line := range strings.Split(doc, "\n") {
		if key, ok := strings.CutPrefix(line, "## "); ok {
			groups = append(groups, referenceGroup{Key: strings.TrimSpace(key)})
			continue
		}
		if len(groups) == 0 {
			continue
		}
		rest, ok := strings.CutPrefix(line, "- `")
		if !ok {
			continue
		}
		end := strings.IndexByte(rest, '`')
		if end <= 0 {
			continue
		}
		token := rest[:end]
		if paren := strings.IndexByte(token, '('); paren > 0 {
			token = token[:paren]
		}
		groups[len(groups)-1].Entries = append(groups[len(groups)-1].Entries, token)
	}
	return groups
}

func compareReferenceGroups(got, want []referenceGroup, checkKeys bool) error {
	if len(got) != len(want) {
		return fmt.Errorf("group count = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if checkKeys && got[i].Key != want[i].Key {
			return fmt.Errorf("group %d key = %q, want %q", i, got[i].Key, want[i].Key)
		}
		seen := make(map[string]bool, len(got[i].Entries))
		for _, e := range got[i].Entries {
			if seen[e] {
				return fmt.Errorf("group %d (%q): duplicate entry %q", i, got[i].Key, e)
			}
			seen[e] = true
		}
		if !slices.Equal(got[i].Entries, want[i].Entries) {
			return fmt.Errorf("group %d (%q): entries = %v, want %v", i, got[i].Key, got[i].Entries, want[i].Entries)
		}
	}
	return nil
}

func TestRulesReferenceOrdering(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	dir := t.TempDir()

	runOK := func(args ...string) string {
		t.Helper()
		code, out, stderr := runBinary(t, bin, dir, args...)
		if code != 0 || stderr != "" || out == "" {
			t.Fatalf("%v: exit %d, stderr=%q, stdout len=%d", args, code, stderr, len(out))
		}
		return out
	}

	defOut := runOK("rules", "reference")
	entitySuffix := runOK("rules", "reference", "--by", "entity")
	entityPrefix := runOK("rules", "--by", "entity", "reference")
	questionSuffix := runOK("rules", "reference", "--by", "question")
	questionPrefix := runOK("rules", "--by", "question", "reference")

	if entitySuffix != defOut || entityPrefix != defOut {
		t.Fatalf("explicit --by entity output differs from default rules reference")
	}
	if questionSuffix != questionPrefix {
		t.Fatalf("prefix and suffix --by question outputs differ")
	}
	if questionSuffix == defOut {
		t.Fatalf("--by question output unexpectedly identical to default entity ordering")
	}

	reg := engine.Registry()
	wantEntity := []referenceGroup{
		{Entries: slices.Sorted(maps.Keys(reg.Scopes))},
		{Entries: slices.Sorted(maps.Keys(reg.Fields))},
		{Entries: slices.Sorted(maps.Keys(reg.Choices))},
		{Entries: slices.Sorted(maps.Keys(reg.Facts))},
		{Entries: slices.Sorted(maps.Keys(reg.Witnesses))},
	}
	gotEntity := parseReferenceGroups(defOut)
	if err := compareReferenceGroups(gotEntity, wantEntity, false); err != nil {
		t.Fatalf("entity reference projection mismatch: %v", err)
	}
	seenKeys := map[string]bool{}
	for i, g := range gotEntity {
		if g.Key == "" || seenKeys[g.Key] {
			t.Fatalf("entity group %d has empty or duplicate heading %q", i, g.Key)
		}
		seenKeys[g.Key] = true
	}

	byQ := map[string][]string{}
	for name := range reg.Facts {
		q := "Other facts"
		if meta, ok := reg.FactDocs[name]; ok && meta.Question != "" {
			q = meta.Question
		}
		byQ[q] = append(byQ[q], name)
	}
	var wantQuestion []referenceGroup
	for _, q := range slices.Sorted(maps.Keys(byQ)) {
		entries := byQ[q]
		slices.Sort(entries)
		wantQuestion = append(wantQuestion, referenceGroup{Key: q, Entries: entries})
	}
	gotQuestion := parseReferenceGroups(questionSuffix)
	if err := compareReferenceGroups(gotQuestion, wantQuestion, true); err != nil {
		t.Fatalf("question reference projection mismatch: %v", err)
	}

	// Prove the structural projection distinguishes misgrouped, missing, duplicate, and shuffled entries.
	cloneGroups := func(src []referenceGroup) []referenceGroup {
		out := make([]referenceGroup, len(src))
		for i, g := range src {
			out[i] = referenceGroup{Key: g.Key, Entries: slices.Clone(g.Entries)}
		}
		return out
	}
	if len(gotQuestion) < 2 {
		t.Fatalf("expected at least 2 question groups, got %d", len(gotQuestion))
	}
	misgrouped := cloneGroups(gotQuestion)
	moved := misgrouped[0].Entries[0]
	misgrouped[0].Entries = misgrouped[0].Entries[1:]
	misgrouped[1].Entries = append(misgrouped[1].Entries, moved)
	if err := compareReferenceGroups(misgrouped, wantQuestion, true); err == nil {
		t.Error("projection failed to reject misgrouped fact")
	}

	missing := cloneGroups(gotQuestion)
	missing[0].Entries = missing[0].Entries[1:]
	if err := compareReferenceGroups(missing, wantQuestion, true); err == nil {
		t.Error("projection failed to reject missing fact")
	}

	duplicate := cloneGroups(gotQuestion)
	duplicate[0].Entries = append(duplicate[0].Entries, duplicate[0].Entries[0])
	if err := compareReferenceGroups(duplicate, wantQuestion, true); err == nil {
		t.Error("projection failed to reject duplicate fact")
	}

	swappedKeys := cloneGroups(gotQuestion)
	swappedKeys[0].Key, swappedKeys[1].Key = swappedKeys[1].Key, swappedKeys[0].Key
	if err := compareReferenceGroups(swappedKeys, wantQuestion, true); err == nil {
		t.Error("projection failed to reject swapped group headings")
	}

	shuffled := cloneGroups(gotQuestion)
	swapped := false
	for i := range shuffled {
		if len(shuffled[i].Entries) >= 2 {
			shuffled[i].Entries[0], shuffled[i].Entries[1] = shuffled[i].Entries[1], shuffled[i].Entries[0]
			swapped = true
			break
		}
	}
	if !swapped {
		t.Fatal("expected at least one question group with >= 2 facts")
	}
	if err := compareReferenceGroups(shuffled, wantQuestion, true); err == nil {
		t.Error("projection failed to reject shuffled fact order")
	}

	for _, args := range [][]string{
		{"rules", "reference", "--by", "invalid"},
		{"rules", "--by", "invalid", "reference"},
	} {
		if code, out, stderr := runBinary(t, bin, dir, args...); code != 2 || out != "" || stderr == "" {
			t.Errorf("%v: exit %d, stdout=%q stderr=%q", args, code, out, stderr)
		}
	}
}
