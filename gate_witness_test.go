package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/display"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

const mixedGatePolicy = `schema: thinmint.rules/v1
rules:
  - id: ALWAYS
    title: Constant assertion
    severity: high
    claim: cannot_fail
    gate: false
    scope: test
    select:
      from: test.checks
      as: item
      where: {call: [check.positive_constant, item]}
    witness: source_span
    risk: The check never fails.
    advice: Check a computed result.
  - id: UNCALLED
    title: Check in an uncalled function
    severity: high
    claim: cannot_fail
    gate: true
    scope: test
    select:
      from: test.checks
      as: item
      where: {call: [check.in_uninvoked_region, test, item]}
    witness: source_span
    risk: The check never runs.
    advice: Call the function.
`

func TestGateWitnessLimit(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	const path = "test_many.py"
	const many = "def test_many():\n"
	checks := func(n int) string { return many + strings.Repeat("    assert True\n", n) }
	repo, rules := gateRepository(t, map[string]string{path: checks(33)})
	scan := func(want int, args ...string) engine.Report {
		t.Helper()
		code, out, stderr := runBinary(t, bin, repo, append([]string{"scan", "--format", "json"}, args...)...)
		if code != want {
			t.Errorf("scan %v exit %d, want %d: %s", args, code, want, stderr)
		}
		return decodeGateReport(t, out)
	}
	ack := func(r engine.Report) string {
		t.Helper()
		var b strings.Builder
		b.WriteString("schema: thinmint.ack/v1\nacknowledged:\n")
		for id := range gateFindingPaths(r) {
			fmt.Fprintf(&b, "  - id: %s\n    reason: reviewed\n", id)
		}
		dir := t.TempDir()
		writeGateFiles(t, dir, map[string]string{"ack.yaml": b.String()})
		return filepath.Join(dir, "ack.yaml")
	}
	for _, n := range []int{32, 33} {
		writeGateFiles(t, repo, map[string]string{path: checks(n)})
		r := scan(1, "--gate", "--rules-file", rules)
		if len(gateFindingPaths(r)) != 32 || r.Run.Truncated != n-32 {
			t.Fatalf("%d checks yielded %d findings and %d cuts", n, len(gateFindingPaths(r)), r.Run.Truncated)
		}
		want := 0
		if n > 32 {
			want = 2
		}
		args := []string{"--rules-file", rules, "--acknowledged", ack(r)}
		if got := scan(want, append(args, "--gate")...); len(got.Acknowledged) != 32 || len(got.Groups) != 0 {
			t.Fatalf("%d checks yielded %d acknowledgements and %d groups", n, len(got.Acknowledged), len(got.Groups))
		}
		scan(0, args...)
	}
	writeGateFiles(t, filepath.Dir(rules), map[string]string{"mixed.yaml": mixedGatePolicy})
	if r := scan(0, "--gate", "--rules-file", filepath.Join(filepath.Dir(rules), "mixed.yaml")); r.Run.Truncated != 1 || len(gateFindingPaths(r)) != 32 {
		t.Fatal("expected only the advisory rule to reach the witness limit")
	}

	writeGateFiles(t, repo, map[string]string{path: checks(33) + "    external()\n"})
	if r := scan(0, "--gate", "--rules-file", rules); r.Run.Unresolved != 1 || r.Run.Truncated == 0 {
		t.Fatal("expected an incomplete declaration with omitted matches")
	}
	writeGateFiles(t, repo, map[string]string{path: checks(33) + "    assert 1\n"})
	scan(2, "--gate", "--rules-file", rules, "--changed", "HEAD")
	writeGateFiles(t, repo, map[string]string{path: checks(1)})
	scan(0, "--gate", "--rules-file", rules, "--changed", "HEAD")
	writeGateFiles(t, repo, map[string]string{path: many + "    assert 1\n"})
	base := scan(2, "--gate", "--rules-file", rules, "--changed", "HEAD")
	if len(base.Groups) != 1 || len(base.Groups[0].Findings) != 1 || !base.Groups[0].Findings[0].BaseUnknown {
		t.Fatalf("expected a match with uncertain base identity: %+v", base.Groups)
	}
	scan(0, "--gate", "--rules-file", rules, "--changed", "HEAD", "--acknowledged", ack(base))

	writeGateFiles(t, repo, map[string]string{"test_a.py": weakTest, "test_b.py": weakTest})
	runGit(t, repo, "add", "test_a.py", "test_b.py")
	if r := scan(1, "--gate", "--rules-file", rules, "--changed", "HEAD", "--limit", "1"); r.Run.OmittedGroups != 2 || len(r.Groups) != 1 {
		t.Fatalf("display limit omitted %d groups, showed %d", r.Run.OmittedGroups, len(r.Groups))
	}
	known := scan(0, "--rules-file", rules, "test_a.py", "test_b.py")
	accepted := ack(known)
	if r := scan(2, "--gate", "--rules-file", rules, "--changed", "HEAD", "--limit", "1", "--acknowledged", accepted); len(r.Acknowledged) != 2 {
		t.Fatal("expected both new findings acknowledged and the unresolved base comparison retained")
	}
	checkBaseCutReports(t, bin, repo, rules, ack(base), accepted, gateFindingPaths(known))
	checkMixedGateCoverage(t, bin, repo, rules)
}

// The base omitted matches. Two other tests independently block the change.
// Acknowledging either side must affect only that side of the decision.
func checkBaseCutReports(t *testing.T, bin, repo, rules, acceptBase, acceptNew string, blockers map[string]string) {
	t.Helper()
	for _, tc := range []struct {
		ack        string
		exit       int
		incomplete bool
	}{
		{"", 1, true},
		{acceptBase, 1, false},
		{acceptNew, 2, true},
	} {
		args := []string{"--gate", "--rules-file", rules, "--changed", "HEAD", "--limit", "1"}
		if tc.ack != "" {
			args = append(args, "--acknowledged", tc.ack)
		}
		code, md, errOut := runBinary(t, bin, repo, append([]string{"scan", "--format", "markdown"}, args...)...)
		failed := strings.Contains(md, "**failed**")
		short := strings.Contains(md, "**incomplete**")
		if code != tc.exit || failed != (tc.exit == 1) || short != tc.incomplete || strings.Contains(md, "**passed**") {
			t.Errorf("want exit %d and incomplete=%t, got exit %d: %s\n%s", tc.exit, tc.incomplete, code, errOut, md)
		}
		results, stderr := checkSARIF(t, bin, repo, tc.exit, !tc.incomplete, args...)
		if tc.ack != "" {
			continue
		}
		if len(results) != 1 || len(blockers) != 2 {
			t.Fatalf("expected one displayed result and two blockers, got %d and %d", len(results), len(blockers))
		}
		for id, path := range blockers {
			if !strings.Contains(md, id) || !strings.Contains(md, path+":2") {
				t.Errorf("Markdown omitted blocker %s at %s", id, path)
			}
			if id != results[0].PartialFingerprints["thinmint/v1"] && (!strings.Contains(stderr, id) || !strings.Contains(stderr, path+":2")) {
				t.Errorf("missing filtered SARIF blocker %s at %s on stderr: %s", id, path, stderr)
			}
		}
	}
}

func TestGateRequiresCompletedRuleSearch(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	const policy = `schema: thinmint.rules/v1
rules:
  - id: CHECKS
    about: checks
    title: Constant assertion without paired equality and presence checks
    severity: high
    claim: cannot_fail
    gate: true
    scope: test
    select:
      from: test.checks
      as: item
      where:
        all:
          - not:
              exists:
                from: test.checks
                as: a
                where:
                  exists:
                    from: test.checks
                    as: b
                    where:
                      all:
                        - fact: [check_operator, b, equal]
                        - fact: [check_operator, a, present]
          - call: [check.positive_constant, item]
    witness: source_span
    risk: The check never fails.
    advice: Check a computed result.
`
	repo, rules := gateRepository(t, map[string]string{"test_many.py": weakTest})
	writeGateFiles(t, filepath.Dir(rules), map[string]string{"rules.yaml": policy})
	for _, tc := range []struct{ n, exit, groups, cuts int }{{1, 1, 1, 0}, {120, 2, 0, 1}} {
		writeGateFiles(t, repo, map[string]string{"test_many.py": "def test_many():\n" + strings.Repeat("    assert True\n", tc.n)})
		code, out, stderr := runBinary(t, bin, repo, "scan", "--rules-file", rules, "--gate", "--format", "json")
		if out == "" {
			t.Fatalf("missing report on exit %d: %s", code, stderr)
		}
		r := decodeGateReport(t, out)
		if code != tc.exit || r.Run.Unresolved != 0 || r.Run.Truncated != tc.cuts || len(r.Groups) != tc.groups {
			t.Fatalf("%d checks: exit %d, %d incomplete, %d cuts, %d groups: %s", tc.n, code, r.Run.Unresolved, r.Run.Truncated, len(r.Groups), stderr)
		}
		checkSARIF(t, bin, repo, tc.exit, tc.cuts == 0, "--rules-file", rules, "--gate")
	}
}

func TestSARIFInvocation(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	repo, rules := gateRepository(t, map[string]string{
		"test_weak.py":   weakTest,
		"test_broken.py": "def test_bad():\n    assert ((True\n",
		"test_open.py":   "def test_open():\n    assert opaque()\n",
	})
	checkSARIF(t, bin, repo, 0, true, "test_broken.py")
	checkSARIF(t, bin, repo, 0, true, "--gate", "test_open.py")
	checkSARIF(t, bin, repo, 2, false, "--gate", "test_broken.py")
	checkSARIF(t, bin, repo, 1, false, "--gate", "--rules-file", rules, "test_weak.py", "test_broken.py")
}

type gateInvocation struct {
	ExecutionSuccessful        *bool
	ToolExecutionNotifications []struct {
		Level   string
		Message struct{ Text string }
	}
}

func readGateSARIF(t *testing.T, out string) ([]SARIFResult, gateInvocation) {
	t.Helper()
	var report struct {
		Runs []struct {
			Results     []SARIFResult
			Invocations []gateInvocation
		}
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil || len(report.Runs) != 1 || len(report.Runs[0].Invocations) != 1 || report.Runs[0].Invocations[0].ExecutionSuccessful == nil {
		t.Fatalf("missing SARIF execution status: %v %s", err, out)
	}
	return report.Runs[0].Results, report.Runs[0].Invocations[0]
}

func checkSARIF(t *testing.T, bin, repo string, exit int, success bool, args ...string) ([]SARIFResult, string) {
	t.Helper()
	code, out, stderr := runBinary(t, bin, repo, append([]string{"scan", "--format", "sarif"}, args...)...)
	results, inv := readGateSARIF(t, out)
	failure := false
	for _, n := range inv.ToolExecutionNotifications {
		failure = failure || n.Level == "error"
	}
	if code != exit || *inv.ExecutionSuccessful != success || failure == success {
		t.Errorf("%v: exit %d, successful %v, error notice %t, want exit %d and success %t: %s", args, code, *inv.ExecutionSuccessful, failure, exit, success, stderr)
	}
	return results, stderr
}

func TestFilteredGateLocations(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	repo, rules := gateRepository(t, map[string]string{
		"test_a\nb.py":      weakTest,
		"test_a\\u000ab.py": weakTest,
	})
	medium := strings.Replace(constantGate, "severity: high", "severity: medium", 1)
	writeGateFiles(t, filepath.Dir(rules), map[string]string{"rules.yaml": medium})
	for _, tc := range []struct {
		filter, value string
		shown         int
	}{
		{"--severity", "high", 0},
		{"--limit", "1", 1},
	} {
		for _, format := range []string{"markdown", "text", "json", "sarif"} {
			code, out, stderr := runBinary(t, bin, repo, "scan", "--gate", "--rules-file", rules, "--format", format, tc.filter, tc.value)
			if code != 1 {
				t.Fatalf("%s %s: expected blockers, exit %d: %s", tc.filter, format, code, stderr)
			}
			locations := out
			want := 2
			switch format {
			case "markdown":
				rows := 0
				for line := range strings.SplitSeq(out, "\n") {
					if strings.HasPrefix(line, "| ") && strings.Contains(line, ":2") {
						rows++
					}
				}
				if rows != tc.shown {
					t.Errorf("expected %d finding rows: %s", tc.shown, out)
				}
			case "json", "sarif":
				// Hidden locations belong to the log. The machine report
				// still honors the display filter.
				locations, want = stderr, 2-tc.shown
			}
			found := 0
			for _, loc := range []string{"\"test_a\\nb.py\":2", "\"test_a\\\\u000ab.py\":2"} {
				if format == "markdown" {
					loc = mdCode(loc)
				}
				if strings.Contains(locations, loc) {
					found++
				}
			}
			if found != want {
				t.Errorf("%s %s: want %d distinct blocker locations, got %d: %s", format, tc.filter, want, found, locations)
			}
		}
	}
}

func TestGatePresentation(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	t.Run("untouched context after filtering", func(t *testing.T) {
		t.Parallel()
		const path = "test_change.py"
		const src = `def helper():
    return 1

def test_untouched():
    _ = helper()
    assert True

def test_edited():
`
		repo, rules := gateRepository(t, map[string]string{path: src + "    assert True\n"})
		writeGateFiles(t, filepath.Dir(rules), map[string]string{"rules.yaml": mixedGatePolicy})
		edit := strings.Replace(src, "return 1", "return 2", 1) + "    def never():\n        assert False\n"
		writeGateFiles(t, repo, map[string]string{path: edit})
		args := []string{"scan", "--changed", "HEAD", "--gate", "--rules-file", rules}
		only := append(args[:len(args):len(args)], "--rule", "ALWAYS")
		code, raw, stderr := runBinary(t, bin, repo, append(only, "--format", "json")...)
		r := decodeGateReport(t, raw)
		if code != 1 || len(r.Groups) != 1 || r.Groups[0].Test != "test_untouched" {
			t.Fatalf("expected a hidden blocker and retained context: exit %d, %+v, %s", code, r.Groups, stderr)
		}
		for _, view := range [][]string{args, only} {
			code, md, errOut := runBinary(t, bin, repo, append(view, "--format", "markdown")...)
			newRow := false
			for line := range strings.SplitSeq(md, "\n") {
				if strings.HasPrefix(line, "| ") && strings.Contains(line, "UNCALLED") {
					newRow = true
				}
			}
			if code != 1 || !strings.Contains(md, "UNCALLED") || !strings.Contains(md, "**failed**") || newRow != (len(view) == len(args)) {
				t.Errorf("expected blocker and scoped change rows for %v: exit %d %s\n%s", view, code, errOut, md)
			}
		}
	})
	t.Run("grouped gates and diagnostics", func(t *testing.T) {
		t.Parallel()
		const a, b = "test_a\nb.py", "test_a\\u000ab.py"
		const broken = "def test_bad():\n    assert ((True\n"
		repo, rules := gateRepository(t, map[string]string{a: weakTest, b: broken})
		_, second, _ := strings.Cut(constantGate, "rules:\n")
		first := strings.NewReplacer("GATED", "ADVISORY", "gate: true", "gate: false").Replace(constantGate)
		writeGateFiles(t, filepath.Dir(rules), map[string]string{"rules.yaml": first + second})
		for _, pair := range [][2]string{{a, b}, {b, a}} {
			good, bad := pair[0], pair[1]
			writeGateFiles(t, repo, map[string]string{good: weakTest, bad: broken})
			for _, format := range []string{"text", "markdown", "json"} {
				code, out, stderr := runBinary(t, bin, repo, "scan", "--gate", "--rules-file", rules, "--format", format, good, bad)
				if code != 1 || strings.Contains(stderr, display.Path(bad)) != (format != "markdown") || strings.Contains(stderr, display.Path(good)) {
					t.Fatalf("%s: exit %d, wrong diagnostic: %s\n%s", format, code, stderr, out)
				}
				switch format {
				case "json":
					r := decodeGateReport(t, out)
					if len(r.Run.UnanalyzedPaths) != 1 || r.Run.UnanalyzedPaths[0].Path != bad || len(r.Groups) != 1 || r.Groups[0].Declaration.Path != good || len(r.Groups[0].Findings) != 2 {
						t.Errorf("missing raw paths or findings: %s", out)
					}
				case "markdown":
					if !strings.Contains(out, mdCode(display.Path(bad))) || !strings.Contains(out, mdCode(display.Path(good)+":2")) {
						t.Errorf("missing distinct locations: %s", out)
					}
				case "text":
					rows := 0
					for line := range strings.SplitSeq(out, "\n") {
						if !strings.Contains(line, display.Path(good)+":2") {
							continue
						}
						rows++
						if strings.Contains(line, "(gate)") != strings.Contains(line, "GATED") {
							t.Errorf("misattributed gate: %s", line)
						}
					}
					if rows != 2 || strings.Count(out, "(gate)") != 1 {
						t.Errorf("missing grouped blocker: %s", out)
					}
				}
			}
		}
	})
}

// A filtered comparison, a broken addition and a proven blocker are
// independent outcomes. Only the blocker wins the exit code.
func checkMixedGateCoverage(t *testing.T, bin, repo, rules string) {
	t.Helper()
	const broken = "test_broken.py"
	writeGateFiles(t, repo, map[string]string{broken: "def test_bad():\n    assert ((True\n"})
	runGit(t, repo, "add", broken)
	run := func(format string) (string, string) {
		t.Helper()
		code, out, stderr := runBinary(t, bin, repo, "scan", "--gate", "--format", format, "--rules-file", rules, "--changed", "HEAD", "--limit", "1")
		if code != 1 {
			t.Fatalf("%s: exit %d, %s", format, code, stderr)
		}
		return out, stderr
	}
	data, _ := run("json")
	r := decodeGateReport(t, data)
	if len(r.Run.UnanalyzedPaths) != 1 || r.Run.UnanalyzedPaths[0].Path != broken || r.Run.UnanalyzedPaths[0].Reason == "" || len(r.Run.GateCuts) != 1 {
		t.Fatalf("missing independent coverage gaps: %+v", r.Run)
	}
	c := r.Run.GateCuts[0]
	if c.Path != "test_many.py" || c.Line != 2 || c.Rule != "GATED" || c.Reason == "" {
		t.Fatalf("wrong comparison: %+v", c)
	}
	md, mdErr := run("markdown")
	text, textErr := run("text")
	data, _ = run("sarif")
	_, inv := readGateSARIF(t, data)
	for n := range r.Run.Coverage(true) {
		if strings.Count(text+textErr, n.String()) != 1 || strings.Count(md, mdCode(n.Location())+": "+mdEscape(n.Detail())) != 1 || strings.Contains(mdErr, n.String()) {
			t.Errorf("expected one notice for %v in each human report: %s%s\n%s%s", n, text, textErr, md, mdErr)
		}
		count := 0
		for _, msg := range inv.ToolExecutionNotifications {
			if msg.Message.Text == n.String() && msg.Level == "error" {
				count++
			}
		}
		if count != 1 || *inv.ExecutionSuccessful {
			t.Errorf("SARIF missing %v in %+v", n, inv)
		}
	}
}

func TestDirectoryNoticeIdentifiesUntrackedChild(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	for _, child := range []string{"mixed/test_a\nb.py", `mixed/test_a\u000ab.py`} {
		repo, rules := gateRepository(t, map[string]string{"mixed/calc.py": "x = 1\n", "weak/test_weak.py": weakTest})
		writeGateFiles(t, repo, map[string]string{child: weakTest})
		scan := func(format string) (string, string) {
			t.Helper()
			code, out, stderr := runBinary(t, bin, repo, "scan", "--format", format, "--gate", "--rules-file", rules, "--limit", "1", "mixed", "weak")
			if code != 1 {
				t.Fatalf("%s: exit %d: %s\n%s", format, code, stderr, out)
			}
			return out, stderr
		}
		data, _ := scan("json")
		unread := decodeGateReport(t, data).Run.UnanalyzedPaths
		name := display.Path(child)
		if len(unread) != 1 || unread[0].Path != "mixed" || !strings.Contains(unread[0].Reason, name) {
			t.Fatalf("missing %q in directory notice: %+v", child, unread)
		}
		md, _ := scan("markdown")
		_, text := scan("text")
		if !strings.Contains(md, mdEscape(name)) || !strings.Contains(text, name) {
			t.Errorf("missing %q in %s or %s", child, md, text)
		}
		data, _ = scan("sarif")
		_, inv := readGateSARIF(t, data)
		found := false
		for _, n := range inv.ToolExecutionNotifications {
			found = found || n.Level == "error" && strings.Contains(n.Message.Text, name)
		}
		if !found || *inv.ExecutionSuccessful {
			t.Errorf("missing %q in SARIF: %+v", child, inv)
		}
	}
}
