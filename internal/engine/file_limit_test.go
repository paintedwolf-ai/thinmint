package engine

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	graphlower "github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func TestPerFileLimitBesideFindingFullAndChanged(t *testing.T) {
	const gateRule = `schema: thinmint.rules/v1
rules:
  - id: XAlwaysTrue
    title: Always true assertion
    scope: test
    severity: high
    claim: cannot_fail
    gate: true
    select:
      from: test.checks
      as: item
      where:
        fact: [true_literal, item.subject]
    witness: source_span
    risk: Test risk.
    advice: Test advice.
`
	plan, err := query.Compile([]query.Source{{Name: "gate.yaml", Data: []byte(gateRule)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Chdir(dir)
	testgit.IsolateProcess(t)

	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	bigFile := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "def test_%d(): assert True\n", i)
		}
		return b.String()
	}
	commit := func(msg string) {
		testgit.Run(t, dir, "add", ".")
		testgit.Run(t, dir, "commit", "-qm", msg)
	}

	testgit.Run(t, dir, "init", "-q")
	write("test_good.py", "def test_ok(): assert 1 == 2\n")
	write("test_big.py", bigFile(1))
	commit("base")

	// Current tree: test_big.py exceeds 8 KiB, test_good.py has a proven weak test.
	write("test_good.py", "def test_ok(): assert 1 == 2\ndef test_weak(): assert True\n")
	write("test_big.py", bigFile(24))

	check := func(name string, base string, wantInBase bool) {
		t.Helper()
		var first *Report
		for _, workers := range []int{1, 2} {
			opts := Options{Severity: "low", Workers: workers, Base: base}
			r, err := scan(plan, opts, newScanStorage(), 8<<10)
			if err != nil || r == nil {
				t.Fatalf("%s workers=%d: report=%t err=%v", name, workers, r != nil, err)
			}
			if len(r.Run.Errors) != 0 || len(r.Run.PossibleTests) != 0 {
				t.Fatalf("%s workers=%d: errors=%+v possible=%+v", name, workers, r.Run.Errors, r.Run.PossibleTests)
			}
			idx := slices.IndexFunc(r.Run.UnanalyzedPaths, func(u Unanalyzed) bool {
				body := strings.TrimPrefix(u.Reason, inBase)
				return u.Path == "test_big.py" &&
					!strings.HasPrefix(body, "test_big.py: ") &&
					strings.Contains(body, "8192") &&
					strings.HasPrefix(u.Reason, inBase) == wantInBase &&
					strings.Count(u.Reason, inBase) <= 1
			})
			if idx < 0 {
				t.Fatalf("%s workers=%d: missing test_big.py refusal (inBase=%v) in %+v", name, workers, wantInBase, r.Run.UnanalyzedPaths)
			}
			var sawGood, sawRefusedBase bool
			for _, g := range r.Groups {
				if g.Declaration.Path == "test_big.py" {
					if !wantInBase {
						t.Fatalf("%s workers=%d: refused current file leaked group %+v", name, workers, g)
					}
					if !g.AmbiguousBase || len(g.Findings) == 0 {
						t.Fatalf("%s workers=%d: base-refused file should keep current finding as ambiguous, got %+v", name, workers, g)
					}
					for _, f := range g.Findings {
						if !f.BaseUnknown {
							t.Fatalf("%s workers=%d: base-refused finding must have BaseUnknown=true, got %+v", name, workers, f)
						}
					}
					sawRefusedBase = true
				}
				if g.Declaration.Path == "test_good.py" && len(g.Findings) > 0 {
					sawGood = true
				}
			}
			if !sawGood {
				t.Fatalf("%s workers=%d: missing finding in test_good.py; groups=%+v", name, workers, r.Groups)
			}
			if wantInBase && !sawRefusedBase {
				t.Fatalf("%s workers=%d: expected current finding in base-refused test_big.py; groups=%+v", name, workers, r.Groups)
			}
			if r.Run.Incomplete(false) || !r.Run.Incomplete(true) {
				t.Fatalf("%s workers=%d: incomplete(false)=%v incomplete(true)=%v", name, workers, r.Run.Incomplete(false), r.Run.Incomplete(true))
			}
			gated := r.GateFindings(base != "")
			if len(gated) == 0 {
				t.Fatalf("%s workers=%d: expected proven blocker in test_good.py", name, workers)
			}
			for _, f := range gated {
				if f.Span.Path == "test_big.py" {
					t.Fatalf("%s workers=%d: base-refused finding must not gate as new: %+v", name, workers, f)
				}
			}
			if first == nil {
				first = r
				continue
			}
			if !reflect.DeepEqual(first.Run.UnanalyzedPaths, r.Run.UnanalyzedPaths) ||
				!reflect.DeepEqual(first.Groups, r.Groups) ||
				first.Run.Tests != r.Run.Tests ||
				first.Run.Checks != r.Run.Checks ||
				!reflect.DeepEqual(first.Run.Before, r.Run.Before) ||
				!reflect.DeepEqual(first.Run.After, r.Run.After) {
				t.Fatalf("%s: worker=1 and worker=2 differed\nfirst=%+v\nsecond=%+v", name, first.Run, r.Run)
			}
		}
	}

	check("full", "", false)
	check("changed-current-refused", "HEAD", false)

	// Commit the large test_big.py, then shrink it to a single test with
	// assert True so only the base revision hits the per-file limit while the
	// current readable finding stays visible as unknown against the base.
	commit("large base")
	write("test_big.py", "def test_0(): assert True\n")
	write("test_good.py", "def test_ok(): assert 1 == 2\ndef test_weak(): assert True\ndef test_weak2(): assert True\n")
	check("changed-base-refused", "HEAD", true)

	// Unselected base-only graph refusal is not reported via recordSelection's
	// selected-test loop, leaving the selected file analyzed without errors.
	r, err := scan(plan, Options{Severity: "low", Workers: 1, Base: "HEAD", Paths: []string{"test_good.py"}}, newScanStorage(), 8<<10)
	if err != nil || r == nil {
		t.Fatalf("unselected base refusal: report=%t err=%v", r != nil, err)
	}
	if len(r.Run.Errors) != 0 || len(r.Run.UnanalyzedPaths) != 0 {
		t.Fatalf("unselected base refusal leaked: errors=%+v unanalyzed=%+v", r.Run.Errors, r.Run.UnanalyzedPaths)
	}
}

func TestPerFileBaseRefusalRecordsOnOldSnapshot(t *testing.T) {
	rules := fmt.Sprintf(callsTemplate, "fact: [pure, op]")
	plan, err := query.Compile([]query.Source{{Name: "calls.yaml", Data: []byte(rules)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	tests := revision(1, "")[:1]
	tests[0].Path, tests[0].Span.Path = "test_moved.py", "test_moved.py"
	current := &snapshot{
		selected: map[string]bool{"test_moved.py": true},
		code:     map[string]index.Code{"test_moved.py": {Known: true, Tests: true}},
		read: func(string, graphlower.Consumer) ([]*graph.Test, error) {
			return tests, nil
		},
	}
	old := &snapshot{
		bad:    map[string]bool{},
		unread: map[string]string{},
		read: func(path string, _ graphlower.Consumer) ([]*graph.Test, error) {
			live := &graphlower.Retention{Path: path, Limit: graph.FileLimit}
			return nil, live.Refuse("graph storage", "bytes", graph.FileLimit)
		},
	}
	moves := fileMoves{"test_moved.py": {from: "test_big.py"}}
	r := newReport(plan.Digest)
	if err := r.analyzeFiles(plan, Options{Severity: "low", Workers: 1}, current, old, moves); err != nil {
		t.Fatal(err)
	}
	// analyzeFiles records the refusal on old without adding a duplicate inBase entry,
	// while keeping the current readable test marked ambiguous against the base.
	if len(r.Run.UnanalyzedPaths) != 0 || len(r.Run.Errors) != 0 {
		t.Fatalf("unexpected direct output: unanalyzed=%+v errors=%+v", r.Run.UnanalyzedPaths, r.Run.Errors)
	}
	if len(r.Groups) != 1 || r.Groups[0].Declaration.Path != "test_moved.py" || !r.Groups[0].AmbiguousBase {
		t.Fatalf("expected ambiguous group for current readable test_moved.py, got %+v", r.Groups)
	}
	if !old.bad["test_big.py"] || !strings.Contains(old.unread["test_big.py"], "test_big.py") || strings.HasPrefix(old.unread["test_big.py"], inBase) {
		t.Fatalf("unexpected old refusal state: bad=%v unread=%q", old.bad["test_big.py"], old.unread["test_big.py"])
	}
	// recordSelection's single loop emits the working path with inBase prefix.
	dir := t.TempDir()
	t.Chdir(dir)
	testgit.IsolateProcess(t)
	if err := os.WriteFile("test_moved.py", []byte("def test_a(): pass\n"), 0600); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, dir, "init", "-q")
	testgit.Run(t, dir, "add", "test_moved.py")
	current.named = newSelection(nil, nil, newScanStorage())
	current.named.track("test_moved.py", "100644", "0000000000000000000000000000000000000000")
	current.named.read("test_moved.py", current.code["test_moved.py"], true)
	current.root = checkout{root: dir}
	if err := current.recordSelection(&r.Run, Options{Severity: "low"}, old, moves); err != nil {
		t.Fatal(err)
	}
	if len(r.Run.UnanalyzedPaths) != 1 ||
		r.Run.UnanalyzedPaths[0].Path != "test_moved.py" ||
		!strings.HasPrefix(r.Run.UnanalyzedPaths[0].Reason, inBase) ||
		strings.Count(r.Run.UnanalyzedPaths[0].Reason, inBase) != 1 {
		t.Fatalf("unexpected unanalyzed_paths: %+v", r.Run.UnanalyzedPaths)
	}
}

func TestPriorCandidatesRefusedDeletedBaseFile(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	testgit.IsolateProcess(t)

	var big strings.Builder
	for i := range 24 {
		fmt.Fprintf(&big, "def test_%d(): assert True\n", i)
	}
	if err := os.WriteFile("test_deleted.py", []byte(big.String()), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("suite.test.js", []byte("test('a', () => { expect(true).toBe(true); });\n"), 0600); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, dir, "init", "-q")
	testgit.Run(t, dir, "add", ".")
	testgit.Run(t, dir, "commit", "-qm", "base")

	// Delete the oversized Python base file and edit the JS file to hold two
	// equal tests so prior.pair invokes priorCandidates.
	testgit.Run(t, dir, "rm", "-fq", "test_deleted.py")
	if err := os.WriteFile("suite.test.js", []byte("test('a', () => { expect(true).toBe(true); });\ntest('b', () => { expect(true).toBe(true); });\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := scan(&query.Plan{}, Options{Severity: "low", Workers: 1, Base: "HEAD"}, newScanStorage(), 8<<10)
	if err != nil || r == nil {
		t.Fatalf("scan aborted on deleted base refusal: report=%t err=%v", r != nil, err)
	}
	if len(r.Run.Errors) != 0 {
		t.Fatalf("unexpected errors: %+v", r.Run.Errors)
	}
	if r.Run.Tests == 0 {
		t.Fatalf("expected JS tests in suite.test.js to remain analyzed, got run=%+v", r.Run)
	}
	if len(r.Run.UnanalyzedPaths) != 0 {
		t.Fatalf("deleted unselected base file should not leak into UnanalyzedPaths: %+v", r.Run.UnanalyzedPaths)
	}
}

func TestPerFileRefusalInLaterBlockDiscardsEarlyBlock(t *testing.T) {
	rules := fmt.Sprintf(callsTemplate, "fact: [pure, op]")
	plan, err := query.Compile([]query.Source{{Name: "calls.yaml", Data: []byte(rules)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}

	makeTests := func(path string) []*graph.Test {
		tests := revision(1, "")
		for _, test := range tests {
			test.Path = path
			test.Span.Path = path
		}
		return tests
	}

	// Capture an early finding ID from test_refused.py to verify its ack is also dropped.
	probe := &snapshot{
		selected: map[string]bool{"test_refused.py": true},
		read: func(path string, consume graphlower.Consumer) ([]*graph.Test, error) {
			live := &graphlower.Retention{Path: path, Limit: graph.FileLimit}
			rows := makeTests(path)[:1]
			return nil, consume([]graphlower.DeclarationRows{{Index: 0, Tests: rows}}, live)
		},
	}
	probeReport := newReport(plan.Digest)
	if err := probeReport.analyzeFiles(plan, Options{Severity: "low", Workers: 1}, probe, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(probeReport.Groups) != 1 || len(probeReport.Groups[0].Findings) != 1 {
		t.Fatalf("expected one early finding, got %+v", probeReport.Groups)
	}
	earlyID := probeReport.Groups[0].Findings[0].ID

	var first *Report
	for _, workers := range []int{1, 2} {
		s := &snapshot{
			selected: map[string]bool{"test_good.py": true, "test_refused.py": true},
			read: func(path string, consume graphlower.Consumer) ([]*graph.Test, error) {
				live := &graphlower.Retention{Path: path, Limit: graph.FileLimit}
				tests := makeTests(path)
				if path == "test_good.py" {
					return nil, consume([]graphlower.DeclarationRows{{Index: 0, Tests: tests[:1]}}, live)
				}
				// Block 0 produces a finding; block 1 exceeds graph and evidence storage.
				if err := consume([]graphlower.DeclarationRows{{Index: 0, Tests: tests[:1]}}, live); err != nil {
					return nil, err
				}
				return nil, live.Keep(graph.FileLimit)
			},
		}
		r := newReport(plan.Digest)
		opts := Options{Severity: "low", Workers: workers}
		if err := r.analyzeFiles(plan, opts, s, nil, nil); err != nil {
			t.Fatalf("workers=%d: %v", workers, err)
		}
		r.ApplyAcknowledgements(map[string]string{earlyID: "should be discarded"}, nil, false)
		r.sortGroups(opts)

		if len(r.Run.Errors) != 0 || len(r.Run.PossibleTests) != 0 {
			t.Fatalf("workers=%d: errors=%+v possible=%+v", workers, r.Run.Errors, r.Run.PossibleTests)
		}
		if len(r.Run.UnanalyzedPaths) != 1 || r.Run.UnanalyzedPaths[0].Path != "test_refused.py" || !strings.Contains(r.Run.UnanalyzedPaths[0].Reason, "bytes") {
			t.Fatalf("workers=%d: unexpected unanalyzed_paths=%+v", workers, r.Run.UnanalyzedPaths)
		}
		if r.Run.Tests != 1 {
			t.Fatalf("workers=%d: expected only test_good.py counted, got tests=%d", workers, r.Run.Tests)
		}
		if len(r.Groups) != 1 || r.Groups[0].Declaration.Path != "test_good.py" {
			t.Fatalf("workers=%d: unexpected groups=%+v", workers, r.Groups)
		}
		if len(r.Acknowledged) != 0 || r.Run.Acknowledged != 0 {
			t.Fatalf("workers=%d: early-block ack survived: ack=%+v count=%d", workers, r.Acknowledged, r.Run.Acknowledged)
		}
		if r.Run.Incomplete(false) || !r.Run.Incomplete(true) {
			t.Fatalf("workers=%d: incomplete(false)=%v incomplete(true)=%v", workers, r.Run.Incomplete(false), r.Run.Incomplete(true))
		}
		if first == nil {
			first = r
			continue
		}
		if !reflect.DeepEqual(first.Run.UnanalyzedPaths, r.Run.UnanalyzedPaths) ||
			!reflect.DeepEqual(first.Groups, r.Groups) ||
			first.Run.Tests != r.Run.Tests ||
			first.Run.Checks != r.Run.Checks {
			t.Fatalf("worker=1 and worker=2 differed")
		}
	}
}
