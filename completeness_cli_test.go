package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func cliReport(t *testing.T, bin, repo string, args ...string) *engine.Report {
	t.Helper()
	code, out, stderr := runBinary(t, bin, repo, append([]string{"scan", "--format", "json"}, args...)...)
	if code != 0 {
		t.Fatalf("scan %v exited %d: %s", args, code, stderr)
	}
	var rep engine.Report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	return &rep
}

func indentLines(s, by string) string {
	return by + strings.ReplaceAll(strings.TrimSuffix(s, "\n"), "\n", "\n"+by) + "\n"
}

// Every rule meets the same declarations. An unknown that could hide a check
// must leave the rule unknown however the obligation is reached. Scanning,
// explain --rule and rules test must agree.
func TestCompletenessAgreesAcrossCommands(t *testing.T) {
	t.Parallel()
	const production = "package p\n\nfunc compute(n int) int { return n + 1 }\n"
	declarations := []struct{ name, body string }{
		{"TestClosed", ""},
		{"TestHandleOnly", "\tnote(\"ok\")\n"},
		{"TestReachesSubject", "\thelper(got)\n"},
		{"TestReachesOther", "\tother := compute(2)\n\thelper(other)\n"},
		{"TestConstruct", "\tif got == 0 { goto done }\ndone:\n"},
	}
	source := func(name, body string) string {
		return "package p\n\nimport \"testing\"\n\nfunc " + name + "(t *testing.T) {\n\tgot := compute(1)\n" + body + "\tif got != 2 {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n"
	}
	const constant = "{fact: [check_operator, o, constant]}"
	none := "{none: {from: test.checks, as: o, where: " + constant + "}}"
	count := func(cmp string) string {
		return "{compare: [" + cmp + ", {count: {from: test.checks, as: o, where: " + constant + "}}, 1]}"
	}
	// want holds one letter per declaration for the visible bindings: true,
	// false or unknown. An incomplete selection leaves the rule unknown even
	// when each visible binding is false, which partial marks.
	rules := []struct{ about, from, where, want, partial string }{
		{"", "test.checks", "{complete: test}", "ttuuu", "--uuu"},
		{"", "test.checks", "{not: {complete: test}}", "ffuuu", "--uuu"},
		{"", "test.checks", "{not: {call: [p.closed, test]}}", "ffuuu", "--uuu"},
		{"", "test.checks", "{not: {call: [p.nested, test]}}", "ffuuu", "--uuu"},
		{"", "test.operations", "{all: [{complete: test}, {fact: [skipped, test]}]}", "fffff", "----u"},
		{"", "test.operations", "{all: [{call: [p.nested, test]}, {fact: [skipped, test]}]}", "fffff", "----u"},
		{"checks", "test.checks", none, "ttuuu", "--uuu"},
		{"checks", "test.checks", "{every: {from: test.checks, as: o, where: {not: " + constant + "}}}", "ttuuu", "--uuu"},
		{"checks", "test.checks", "{not: {exists: {from: test.checks, as: o, where: " + constant + "}}}", "ttuuu", "--uuu"},
		{"checks", "test.checks", count("lt"), "ttuuu", "--uuu"},
		{"checks", "test.checks", "{not: " + count("ge") + "}", "ttuuu", "--uuu"},
		{"checks", "test.checks", "{exists: {from: x.regions, as: r, where: {none: {from: r.checks, as: o, where: " + constant + "}}}}", "ttuuu", "--uuu"},
		{"checks", "test.paths", "{none: {from: x.checks, as: o, where: " + constant + "}}", "ttuuu", "----u"},
		{"check", "test.checks", "{not: {fact: [check_operator, x, constant]}}", "ttutu", "--uuu"},
		{"check", "test.checks", "{fact: [check_operator, x, constant]}", "fffff", "--uuu"},
	}

	bundle := strings.Builder{}
	bundle.WriteString(`schema: thinmint.rules/v1
predicates:
- {name: p.closed, params: [{t: Test}], where: {complete: t}}
- {name: p.nested, params: [{t: Test}], where: {all: [{call: [p.closed, t]}]}}
rules:
`)
	expect := func(r int, d int) string {
		switch {
		case rules[r].want[d] == 't':
			return "match"
		case rules[r].want[d] == 'u' || rules[r].partial[d] == 'u':
			return "unknown"
		}
		return "clear"
	}
	for i, r := range rules {
		witness := "source_span"
		if r.from == "test.paths" {
			witness = "feasible_path"
		}
		fmt.Fprintf(&bundle, "- id: C%02d\n  title: t\n  scope: test\n", i)
		if r.about != "" {
			fmt.Fprintf(&bundle, "  about: %s\n", r.about)
		}
		fmt.Fprintf(&bundle, "  severity: low\n  claim: %s\n  risk: r\n  advice: a\n  witness: %s\n  select: {from: %s, as: x, where: %s}\n  examples:\n",
			map[string]string{"source_span": "cannot_fail", "feasible_path": "admits"}[witness], witness, r.from, r.where)
		for j, d := range declarations {
			fmt.Fprintf(&bundle, "  - name: %s\n    surface: go\n    expect: %s\n    files:\n      prod.go: |\n%s      case_test.go: |\n%s",
				d.name, expect(i, j), indentLines(production, "        "), indentLines(source(d.name, d.body), "        "))
		}
	}
	rulesFile := filepath.Join(t.TempDir(), "rules.yaml")
	if err := os.WriteFile(rulesFile, []byte(bundle.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"prod.go": production}
	for _, d := range declarations {
		files[strings.ToLower(d.name)+"_test.go"] = source(d.name, d.body)
	}
	repo := initIdentityRepo(t, files)
	bin := buildThinmintBinary(t)

	// Rules that cannot match have no positive example, which the runner also
	// reports. Those entries name no example.
	_, out, stderr := runBinary(t, bin, repo, "rules", "test", "--format", "json", rulesFile)
	var examples engine.ExampleTestReport
	if err := json.Unmarshal([]byte(out), &examples); err != nil || examples.Total < len(rules)*len(declarations) {
		t.Fatalf("rules test: %v %s%s", err, out, stderr)
	}
	for _, f := range examples.Failures {
		if f.Example != "" {
			t.Errorf("rules test %s on %s: got %s, want %s", f.RuleID, f.Example, f.Got, f.Expect)
		}
	}
	found := map[string]bool{}
	for _, g := range cliReport(t, bin, repo, "--rules-file", rulesFile).Groups {
		for _, f := range g.Findings {
			found[f.Rule.ID+" "+g.Test] = true
		}
	}
	truth := map[string]byte{"true": 't', "false": 'f', "unknown": 'u'}
	for i, r := range rules {
		id := fmt.Sprintf("C%02d", i)
		for j, d := range declarations {
			code, out, stderr := runBinary(t, bin, repo, "explain", "--format", "json", "--rules-file", rulesFile, "--rule", id, strings.ToLower(d.name)+"_test.go::"+d.name)
			var why engine.WhyNotReport
			if err := json.Unmarshal([]byte(out), &why); code != 0 || err != nil || len(why.Bindings) == 0 {
				t.Fatalf("explain %s %s exited %d (%v): %s%s", id, d.name, code, err, out, stderr)
			}
			if why.Incomplete != (r.partial[j] == 'u') {
				t.Errorf("%s on %s: selection incomplete is %v, want %c", id, d.name, why.Incomplete, r.partial[j])
			}
			for _, b := range why.Bindings {
				if truth[string(b.Truth)] != r.want[j] {
					t.Errorf("%s %s on %s explained as %s, want %c", id, r.where, d.name, b.Truth, r.want[j])
				}
				if b.Truth == "unknown" && len(b.Blocking) == 0 {
					t.Errorf("%s on %s does not name the unknown that blocks it", id, d.name)
				}
			}
			if found[id+" "+d.name] != (r.want[j] == 't') {
				t.Errorf("%s %s on %s: scan reported %v, want %c", id, r.where, d.name, found[id+" "+d.name], r.want[j])
			}
		}
	}
}

// Each guard depends on its named revision. A claim requiring both must be
// withheld if either is open, and one base must never answer for another.
func TestCompletenessBelongsToOneComparison(t *testing.T) {
	t.Parallel()
	rule := func(id, where string) string {
		return "- {id: " + id + ", title: t, scope: change, severity: low, claim: cannot_fail, risk: r, advice: a, witness: source_span,\n   select: {from: after.checks, as: x, where: " + where + "}}\n"
	}
	rulesFile := filepath.Join(t.TempDir(), "rules.yaml")
	const clean = "{none: {from: before.checks, as: c, where: {fact: [check_operator, c, constant]}}}"
	if err := os.WriteFile(rulesFile, []byte("schema: thinmint.rules/v1\nrules:\n"+
		rule("BEFORE", "{all: [{complete: before}, "+clean+"]}")+rule("AFTER", "{complete: after}")+
		rule("BOTH", "{all: [{complete: before}, {complete: after}]}")), 0o600); err != nil {
		t.Fatal(err)
	}
	source := func(helper, want string) string {
		return "from prod import bump\n\ndef test_case():\n    got = bump(1)\n" + helper + "    assert got == " + want + "\n"
	}
	repo := initIdentityRepo(t, map[string]string{
		"prod.py":      "def bump(n):\n    return n + 1\n",
		"test_case.py": source("    verify(got)\n", "2"),
	})
	revise := func(src string) string {
		if err := os.WriteFile(filepath.Join(repo, "test_case.py"), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		runGit(t, repo, "commit", "-qam", "revise")
		return strings.TrimSpace(runGit(t, repo, "rev-parse", "HEAD"))
	}
	open := strings.TrimSpace(runGit(t, repo, "rev-parse", "HEAD"))
	closed := revise(source("", "2"))
	revise(source("", "3"))

	bin := buildThinmintBinary(t)
	check := func(base string, before, after bool) {
		t.Helper()
		rep := cliReport(t, bin, repo, "--rules-file", rulesFile, "--changed", base)
		for id, want := range map[string]bool{"BEFORE": before, "AFTER": after, "BOTH": before && after} {
			held := false
			for reason := range rep.Run.Unknowns.Open {
				held = held || strings.HasPrefix(reason, id+":")
			}
			if hasRule(rep, id) != want || !want && !held || before && after && held {
				t.Errorf("%s base %s: want match=%t, got %+v gaps=%v", id, base, want, rep.Groups, rep.Run.Unknowns.Open)
			}
		}
	}
	check(open, false, true)
	check(closed, true, true)
	check(open, false, true)
	revise(source("    verify(got)\n", "4"))
	check(closed, true, false)
	check(open, false, false)
}

// A universal conclusion that no owner can discharge is an error at the rule,
// not a silent finding.
func TestUnguardedUniversalsAreRejectedWithLocation(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	const c = ", as: c, where: {fact: [check_operator, c, constant]}}"
	for _, tc := range []struct{ name, scope, from, where, want string }{
		{"test", "test", "test.checks", "{none: {from: test.checks" + c + "}", "none over Test.checks requires about: checks"},
		{"path", "test", "test.paths", "{every: {from: x.checks" + c + "}", "every over Path.checks requires about: checks"},
		{"region", "test", "test.checks", "{exists: {from: x.regions, as: r, where: {none: {from: r.checks" + c + "}}}", "none over Region.checks requires about: checks"},
		{"loop", "test", "test.checks", "{exists: {from: test.loops, as: l, where: {none: {from: l.checks" + c + "}}}", "none over Loop.checks requires about: checks"},
		{"count", "test", "test.checks", "{compare: [gt, {count: {from: test.checks" + c + "}, 1]}", "count over Test.checks requires about: checks"},
		{"change", "change", "after.checks", "{none: {from: before.checks" + c + "}", "none over Test.checks requires complete: before"},
		{"added", "change", "after.checks", "{none: {from: change.added" + c + "}", "none over Change.added requires complete: before"},
		{"bundled predicate", "test", "test.checks", "{call: [oracle.repeated_call, test, x]}", "none over Test.checks in oracle.repeated_call requires about: checks"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			witness, claim := "source_span", "cannot_fail"
			if tc.from == "test.paths" {
				witness, claim = "feasible_path", "admits"
			}
			path := filepath.Join(t.TempDir(), "r.yaml")
			src := "schema: thinmint.rules/v1\nrules:\n- {id: R, title: t, scope: " + tc.scope + ", severity: low, claim: " + claim + ", risk: r, advice: a, witness: " + witness + ",\n   select: {from: " + tc.from + ", as: x, where: " + tc.where + "}}\n"
			if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
				t.Fatal(err)
			}
			code, _, stderr := runBinary(t, bin, t.TempDir(), "rules", "validate", path)
			if code != 2 || !strings.Contains(stderr, tc.want) || !strings.Contains(stderr, path+":4:") {
				t.Fatalf("exited %d: %s\nwant %q at line 4", code, stderr, tc.want)
			}
		})
	}
}

// A broad slice in otherwise complete code only prevents answers that
// depend on its missing members.
func TestEvidenceCutGate(t *testing.T) {
	bin := buildThinmintBinary(t)
	const same = "{fact: [same, c, c]}"
	const absent = "{none: {from: c.slice.operations, as: op, where: {fact: [same, op, op]}}}"
	const anyOp = "{exists: {from: test.operations, as: op, where: {fact: [same, op, op]}}}"
	list := func(count int, first string) string {
		return "from lib import bump\ndef test_case():\n    xs=[" + first + strings.Repeat(",1", count-1) + "]\n    assert xs == xs\n"
	}
	large, small, hit := list(4096, "1"), list(4095, "1"), list(4096, "bump(1)")
	many := strings.Replace(large, "    xs=", strings.Repeat("    assert bump(1) == 2\n", 70)+"    xs=", 1)
	const policy = "schema: thinmint.rules/v1\nrules:\n- {id: CHECK, title: Examine call, scope: test, severity: high, claim: cannot_fail, gate: true, risk: r, advice: a, witness: source_span, select: {from: test.checks, as: c, where: %s}}\n"
	for _, reversed := range []bool{false, true} {
		t.Run(fmt.Sprintf("mixed subjects reversed=%t", reversed), func(t *testing.T) {
			before, after := large, list(4, "1")+"    assert xs == []\n"
			if reversed {
				before, after = after, before
			}
			repo := identityRepoWithPolicy(t, map[string]string{"test_x.py": before, "lib.py": "def bump(x): return x+1\n"}, fmt.Sprintf(policy, absent))
			repo.replace(map[string]string{"test_x.py": after, "lib.py": "def bump(x): return x+1\n"})
			r := repo.scan(engine.Options{Base: "HEAD"})
			if reversed {
				if len(r.Resolved) != 1 || r.Resolved[0].Span.Line != 5 {
					t.Fatalf("resolved %+v", r.Resolved)
				}
				return
			}
			gates := r.GateFindings(true)
			if len(gates) != 1 || gates[0].Span.Line != 5 || len(r.Run.GateCuts) != 1 || r.Run.GateCuts[0].Line != 4 {
				t.Fatalf("gates %+v cuts %+v", gates, r.Run.GateCuts)
			}
		})
	}
	for _, tc := range []struct {
		name, prior, source, expr string
		exit, cutLine             int
	}{
		{"within bound", "", small, absent, 1, 0},
		{"limited", "", large, absent, 2, 2},
		{"early refutation", "", hit, absent, 0, 0},
		{"unrelated", "", large, same, 1, 0},
		{"union", "", large, "{none: {from: test.checked_operations, as: op, where: {fact: [same, op, op]}}}", 2, 2},
		{"late same subject", many, list(4, "1"), absent, 2, 4},
		{"late different subject", many, strings.Replace(list(4, "1"), "xs == xs", "xs == []", 1), absent, 1, 0},
		{"limited prior", large, list(4, "1"), absent, 2, 4},
		{"refuted prior", hit, list(4, "1"), absent, 1, 0},
		{"unrelated prior", large, list(4, "bump(1)"), anyOp, 1, 0},
		{"different subject", large, strings.Replace(list(4, "1"), "xs == xs", "xs == []", 1), absent, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := tc.prior
			if base == "" {
				base = tc.source
			}
			dir := initIdentityRepo(t, map[string]string{"test_x.py": base, "lib.py": "def bump(x): return x+1\n"})
			path := filepath.Join(t.TempDir(), "policy.yaml")
			if err := os.WriteFile(path, []byte(fmt.Sprintf(policy, tc.expr)), 0600); err != nil {
				t.Fatal(err)
			}
			args := []string{"scan", "--rules-file", path, "--format", "json"}
			if tc.prior != "" {
				writeGateFiles(t, dir, map[string]string{"test_x.py": tc.source})
				args = append(args, "--changed", "HEAD")
			}
			code, out, stderr := runBinary(t, bin, dir, append(args, "--gate")...)
			r := decodeGateReport(t, out)
			if code != tc.exit || r.Run.Checks != 1 || r.Run.Unresolved != 0 || len(r.Run.Errors) != 0 || len(r.Run.UnanalyzedPaths) != 0 {
				t.Fatalf("exit %d, run %+v, stderr %s", code, r.Run, stderr)
			}
			cuts := r.Run.GateCuts
			if tc.cutLine == 0 {
				if len(cuts) != 0 || (tc.exit == 1) != (len(gateFindingPaths(r)) == 1) {
					t.Fatalf("cuts %v groups %v", cuts, r.Groups)
				}
				return
			}
			if len(cuts) != 1 || cuts[0].Path != "test_x.py" || cuts[0].Line != tc.cutLine || cuts[0].Rule != "CHECK" || cuts[0].Reason == "" || r.Run.Truncated != 1 {
				t.Fatalf("cuts %v truncated %d", cuts, r.Run.Truncated)
			}
			if tc.prior == "" {
				if code, _, _ := runBinary(t, bin, dir, args...); code != 0 {
					t.Fatalf("exit without gate %d", code)
				}
				return
			}
			if len(r.Groups) != 1 || len(r.Groups[0].Findings) != 1 || !r.Groups[0].Findings[0].BaseUnknown {
				t.Fatalf("missing open claim %+v", r.Groups)
			}
			ack := filepath.Join(t.TempDir(), "ack.yaml")
			if err := os.WriteFile(ack, []byte("schema: thinmint.ack/v1\nacknowledged:\n  - id: "+r.Groups[0].Findings[0].ID+"\n    reason: reviewed\n"), 0600); err != nil {
				t.Fatal(err)
			}
			code, out, _ = runBinary(t, bin, dir, append(args, "--gate", "--acknowledged", ack)...)
			r = decodeGateReport(t, out)
			if code != 0 || len(r.Acknowledged) != 1 || len(r.Run.GateCuts) != 0 {
				t.Fatalf("acknowledged exit %d run %+v", code, r.Run)
			}
		})
	}
}

func TestUndecidedBaseGate(t *testing.T) {
	bin := buildThinmintBinary(t)
	ackFile := func(t *testing.T, id string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "ack.yaml")
		if err := os.WriteFile(path, []byte("schema: thinmint.ack/v1\nacknowledged:\n  - id: "+id+"\n    reason: reviewed\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	t.Run("python", func(t *testing.T) {
		const (
			pyUnknown = "def test_x():\n    x = [1]\n    unknown(x)\n"
			pyKnown   = "def test_x():\n    assert len([1]) == 1\n"
			pyWeak    = "def test_x():\n    assert True\n"
		)

		t.Run("unknown base to weak head exits 2", func(t *testing.T) {
			repo, rules := gateRepository(t, map[string]string{"test_x.py": pyUnknown})
			writeGateFiles(t, repo, map[string]string{"test_x.py": pyWeak})
			code, out, stderr := runBinary(t, bin, repo, "scan", "--changed", "HEAD", "--rules-file", rules, "--gate")
			if code != 2 || !strings.Contains(stderr, "base comparison incomplete") {
				t.Fatalf("exit %d, want 2 with reason; stderr=%q stdout=%q", code, stderr, out)
			}
		})

		t.Run("known base to weak head exits 1", func(t *testing.T) {
			repo, rules := gateRepository(t, map[string]string{"test_x.py": pyKnown})
			writeGateFiles(t, repo, map[string]string{"test_x.py": pyWeak})
			code, out, stderr := runBinary(t, bin, repo, "scan", "--changed", "HEAD", "--rules-file", rules, "--gate")
			if code != 1 {
				t.Fatalf("exit %d, want 1; stderr=%q stdout=%q", code, stderr, out)
			}
		})

		t.Run("unknown base untouched test with edited helper exits 0", func(t *testing.T) {
			repo, rules := gateRepository(t, map[string]string{
				"test_x.py": "from helper import helper\n\ndef test_x():\n    x = [1]\n    unknown(x)\n    helper()\n",
				"helper.py": "def helper():\n    return 1\n",
			})
			writeGateFiles(t, repo, map[string]string{
				"helper.py": "def helper():\n    assert True\n",
			})
			code, out, stderr := runBinary(t, bin, repo, "scan", "--changed", "HEAD", "--rules-file", rules, "--gate", "--format", "json")
			r := decodeGateReport(t, out)
			if code != 0 || len(r.Run.GateCuts) != 0 {
				t.Fatalf("exit %d cuts=%+v stderr=%q", code, r.Run.GateCuts, stderr)
			}
		})

		t.Run("unknown base to weak head acknowledged exits 0", func(t *testing.T) {
			repo, rules := gateRepository(t, map[string]string{"test_x.py": pyUnknown})
			writeGateFiles(t, repo, map[string]string{"test_x.py": pyWeak})
			code, out, stderr := runBinary(t, bin, repo, "scan", "--changed", "HEAD", "--rules-file", rules, "--gate", "--format", "json")
			r := decodeGateReport(t, out)
			if code != 2 || len(r.Groups) != 1 || len(r.Groups[0].Findings) != 1 || len(r.Run.GateCuts) != 1 || r.Run.GateCuts[0].Reason != "base comparison incomplete" {
				t.Fatalf("exit %d groups=%+v cuts=%+v stderr=%q", code, r.Groups, r.Run.GateCuts, stderr)
			}
			ack := ackFile(t, r.Groups[0].Findings[0].ID)
			code, out, stderr = runBinary(t, bin, repo, "scan", "--changed", "HEAD", "--rules-file", rules, "--gate", "--acknowledged", ack, "--format", "json")
			r = decodeGateReport(t, out)
			if code != 0 || len(r.Acknowledged) != 1 || len(r.Run.GateCuts) != 0 {
				t.Fatalf("acknowledged exit %d ack=%+v cuts=%+v stderr=%q", code, r.Acknowledged, r.Run.GateCuts, stderr)
			}
		})

		t.Run("unknown base plus proven blocker in another test exits 1", func(t *testing.T) {
			repo, rules := gateRepository(t, map[string]string{
				"test_x.py": pyUnknown,
				"test_y.py": pyKnown,
			})
			writeGateFiles(t, repo, map[string]string{
				"test_x.py": pyWeak,
				"test_y.py": pyWeak,
			})
			code, out, stderr := runBinary(t, bin, repo, "scan", "--changed", "HEAD", "--rules-file", rules, "--gate")
			if code != 1 {
				t.Fatalf("exit %d, want 1; stderr=%q stdout=%q", code, stderr, out)
			}
		})

		t.Run("renamed file with equal bytes and undecided finding exits 0 with warning", func(t *testing.T) {
			repo, rules := gateRepository(t, map[string]string{
				"test_x.py": "from helper import helper\n\ndef test_x():\n    helper()\n",
				"helper.py": "def helper():\n    x = [1]\n    unknown(x)\n",
			})
			runGit(t, repo, "mv", "test_x.py", "test_y.py")
			writeGateFiles(t, repo, map[string]string{
				"helper.py": "def helper():\n    assert True\n",
			})
			code, out, stderr := runBinary(t, bin, repo, "scan", "--changed", "HEAD", "--rules-file", rules, "--gate", "--format", "json")
			r := decodeGateReport(t, out)
			if code != 0 || len(r.Run.GateCuts) != 0 || !strings.Contains(strings.Join(r.Run.Warnings, "\n"), "base comparison incomplete") {
				t.Fatalf("exit %d cuts=%+v warnings=%v stderr=%q", code, r.Run.GateCuts, r.Run.Warnings, stderr)
			}
		})

		t.Run("renamed file with edit and undecided finding exits 2", func(t *testing.T) {
			repo, rules := gateRepository(t, map[string]string{
				"test_x.py": "from helper import helper\n\ndef test_x():\n    helper()\n",
				"helper.py": "def helper():\n    x = [1]\n    unknown(x)\n",
			})
			runGit(t, repo, "mv", "test_x.py", "test_y.py")
			writeGateFiles(t, repo, map[string]string{
				"test_y.py": "from helper import helper\n\ndef test_x():\n    helper()\n    assert True\n",
				"helper.py": "def helper():\n    assert True\n",
			})
			code, out, stderr := runBinary(t, bin, repo, "scan", "--changed", "HEAD", "--rules-file", rules, "--gate")
			if code != 2 || !strings.Contains(stderr, "base comparison incomplete") {
				t.Fatalf("exit %d, want 2 with reason; stderr=%q stdout=%q", code, stderr, out)
			}
		})
	})

	for _, tc := range []struct {
		name  string
		files func(body string) map[string]string
		unk   string
		known string
		weak  string
	}{
		{
			name: "go",
			files: func(body string) map[string]string {
				return map[string]string{
					"go.mod":    "module example.test/m\n",
					"m_test.go": "package m\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) {\n\t" + body + "\n}\n",
				}
			},
			unk:   "x := []int{1}\n\tunknown(x)",
			known: "if len([]int{1}) != 1 { t.Fatal(\"bad\") }",
			weak:  "if false { t.Fatal(\"bad\") }",
		},
		{
			name: "typescript",
			files: func(body string) map[string]string {
				return map[string]string{
					"m.test.ts": "import { test, expect } from 'vitest';\n\ntest('x', () => {\n  " + body + "\n});\n",
				}
			},
			unk:   "const x = [1];\n  unknown(x);",
			known: "expect([1].length).toBe(1);",
			weak:  "expect(true).toBeTruthy();",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("unknown base to weak head exits 2", func(t *testing.T) {
				repo, rules := gateRepository(t, tc.files(tc.unk))
				writeGateFiles(t, repo, tc.files(tc.weak))
				code, out, stderr := runBinary(t, bin, repo, "scan", "--changed", "HEAD", "--rules-file", rules, "--gate")
				if code != 2 || !strings.Contains(stderr, "base comparison incomplete") {
					t.Fatalf("exit %d, want 2 with reason; stderr=%q stdout=%q", code, stderr, out)
				}
			})

			t.Run("known base to weak head exits 1", func(t *testing.T) {
				repo, rules := gateRepository(t, tc.files(tc.known))
				writeGateFiles(t, repo, tc.files(tc.weak))
				code, out, stderr := runBinary(t, bin, repo, "scan", "--changed", "HEAD", "--rules-file", rules, "--gate")
				if code != 1 {
					t.Fatalf("exit %d, want 1; stderr=%q stdout=%q", code, stderr, out)
				}
			})
		})
	}

	t.Run("open row ignored acknowledgement still exits 2", func(t *testing.T) {
		rowFile := func(row, body string) map[string]string {
			return map[string]string{
				"go.mod": "module example.test/m\n",
				"cases_test.go": fmt.Sprintf(
					"package m\nimport \"testing\"\nconst prefix = \"tag\"\nfunc TestRows(t *testing.T) {\n\tcases := []struct{title string;items []string}{%s}\n\tfor _, tc := range cases {\n\t\tt.Run(tc.title, func(t *testing.T) {\n\t\t\t%s\n\t\t})\n\t}\n}\n",
					row, body,
				),
			}
		}
		for _, tc := range []struct {
			name, baseRow, headRow string
			wantExit, wantAck      int
		}{
			{"open row", `{title:"a",items:[]string{prefix+"x"}}`, `{title:"a",items:[]string{prefix+"j"}}`, 2, 0},
			{"literal row", `{title:"a",items:[]string{"x"}}`, `{title:"a",items:[]string{"x"}}`, 0, 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				repo, rules := gateRepository(t, rowFile(tc.baseRow, "x := []int{1}\n\t\t\tunknown(x)"))
				writeGateFiles(t, repo, rowFile(tc.headRow, "if false { t.Fatal(\"bad\") }"))
				code, out, stderr := runBinary(t, bin, repo, "scan", "--rules-file", rules, "--format", "json")
				head := decodeGateReport(t, out)
				if code != 0 || len(head.Groups) != 1 || len(head.Groups[0].Findings) != 1 {
					t.Fatalf("head scan exit %d groups=%+v stderr=%q", code, head.Groups, stderr)
				}
				ack := ackFile(t, head.Groups[0].Findings[0].ID)
				code, out, stderr = runBinary(t, bin, repo, "scan", "--changed", "HEAD", "--rules-file", rules, "--gate", "--acknowledged", ack, "--format", "json")
				r := decodeGateReport(t, out)
				if code != tc.wantExit || len(r.Acknowledged) != tc.wantAck {
					t.Fatalf("exit %d want %d, ack=%d want %d, cuts=%+v stderr=%q", code, tc.wantExit, len(r.Acknowledged), tc.wantAck, r.Run.GateCuts, stderr)
				}
				if tc.wantExit == 2 && (len(r.Run.GateCuts) != 1 || r.Run.GateCuts[0].Reason != "base comparison incomplete") {
					t.Fatalf("cuts=%+v, want single 'base comparison incomplete'", r.Run.GateCuts)
				}
				if tc.wantExit == 0 && len(r.Run.GateCuts) != 0 {
					t.Fatalf("unexpected cuts=%+v", r.Run.GateCuts)
				}
			})
		}
	})
}
