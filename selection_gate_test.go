package main

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

const constantGate = `schema: thinmint.rules/v1
rules:
  - id: GATED
    title: Constant assertion
    severity: high
    claim: cannot_fail
    gate: true
    scope: test
    select:
      from: test.checks
      as: item
      where:
        call: [check.positive_constant, item]
    witness: source_span
    risk: The check never fails.
    advice: Check a computed result.
`

const strongTest = "from calc import add\n\ndef test_add():\n    assert add(1, 2) == 3\n"
const weakTest = "def test_weak():\n    assert True\n"

func writeGateFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func gateRepository(t *testing.T, files map[string]string) (repo, rules string) {
	t.Helper()
	repo, rules = t.TempDir(), filepath.Join(t.TempDir(), "rules.yaml")
	writeGateFiles(t, filepath.Dir(rules), map[string]string{"rules.yaml": constantGate})
	writeGateFiles(t, repo, files)
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "add", "-f", ".")
	runGit(t, repo, "commit", "-q", "-m", "base")
	return repo, rules
}

func decodeGateReport(t *testing.T, out string) engine.Report {
	t.Helper()
	var r engine.Report
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return r
}

func gateFindingPaths(r engine.Report) map[string]string {
	ids := map[string]string{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			ids[f.ID] = f.Span.Path
		}
	}
	return ids
}

func TestGateReportsNamedPathsWithoutAnalysis(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	repo, rules := gateRepository(t, map[string]string{
		"calc.py":                  "def add(a, b):\n    return a + b\n",
		"test_good.py":             strongTest,
		"weak/test_weak.py":        weakTest,
		"quiet/calc.py":            "def add(a, b):\n    return a + b\n",
		"quiet/testdata/test_x.py": weakTest,
		"vendor/test_v.py":         weakTest,
		"notes/readme.md":          "notes\n",
		"gone/test_gone.py":        strongTest,
		"gone/service.py":          "x = 1\n",
		"vendor/readme.md":         "notes\n",
		"huge/test_huge.py":        strings.Repeat("# padding\n", 450_000),
		"mixed/calc.py":            "def add(a, b):\n    return a + b\n",
		"open/runner.py":           "from elsewhere import *\n\nclass Rates(TestCase):\n    def test_rate(self):\n        self.assertEqual(rate(), 2)\n",
		"open/own.py":              "class TestCase:\n    pass\n\nclass Rates(TestCase):\n    def test_rate(self):\n        return 2\n",
		"swift/CalcTests.swift":    "import XCTest\n",
		"both/CalcTests.swift":     "import XCTest\n",
		"both/test_good.py":        strongTest,
		"broken/test_broken.py":    "def test_a():\n    assert ((True\n",
		"partial/test_partial.py":  strongTest + "\ndef test_broken():\n    assert ((True\n",
	})
	writeGateFiles(t, repo, map[string]string{
		"untracked_test.py":   weakTest,
		"loose/test_loose.py": weakTest,
		"mixed/test_new.py":   weakTest,
		"loose/helper.py":     "x = 1\n",
	})
	if err := os.RemoveAll(filepath.Join(repo, "gone")); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"test_link.py": "test_good.py", "linked": "weak", "NOTES.md": "notes/readme.md", "plain.py": "test_good.py"} {
		if err := os.Symlink(target, filepath.Join(repo, link)); err != nil {
			t.Fatal(err)
		}
	}
	runGit(t, repo, "add", "test_link.py", "NOTES.md")

	for _, tc := range []struct {
		name   string
		paths  []string
		code   int
		reason string // empty when every named path was analyzed
	}{
		{"analyzed file", []string{"test_good.py"}, 0, ""},
		{"directory without tests", []string{"quiet"}, 0, ""},
		{"directory without source", []string{"notes"}, 0, ""},
		{"finding", []string{"weak"}, 1, ""},
		{"parent resolved through a link", []string{"linked/test_weak.py"}, 1, ""},
		{"untracked file", []string{"untracked_test.py"}, 2, "untracked_test.py: not analyzed: not tracked by Git"},
		{"untracked directory", []string{"loose"}, 2, "no file in it is tracked"},
		{"only untracked tests", []string{"mixed"}, 2, "mixed/test_new.py may hold tests and is not tracked by Git"},
		{"tracked link", []string{"test_link.py"}, 2, "symbolic link"},
		{"linked directory", []string{"linked"}, 2, "symbolic link"},
		{"excluded directory", []string{"vendor"}, 2, "excluded directory"},
		{"file in excluded directory", []string{"vendor/test_v.py"}, 2, "excluded directory"},
		{"deleted file", []string{"gone/test_gone.py"}, 2, "missing from the work tree"},
		{"deleted directory", []string{"gone"}, 2, "missing from the work tree"},
		{"oversized file", []string{"huge/test_huge.py"}, 2, "larger than 4 MiB"},
		{"unreadable directory", []string{"huge"}, 2, "none of its 1 test files"},
		{"production file", []string{"calc.py"}, 0, ""},
		{"document", []string{"notes/readme.md"}, 0, ""},
		{"file that may hold tests", []string{"open/runner.py"}, 2, "open/runner.py: not analyzed: may hold tests, line 3"},
		{"file with a class named like a runner's", []string{"open/own.py"}, 0, ""},
		{"file of an unsupported language", []string{"swift/CalcTests.swift"}, 2, "Swift is not supported yet"},
		{"directory of an unsupported language", []string{"swift"}, 2, "1 files of languages that are not supported yet"},
		{"unsupported language beside tests", []string{"both"}, 0, ""},
		{"untracked production file", []string{"loose/helper.py"}, 0, ""},
		{"excluded document", []string{"vendor/readme.md"}, 0, ""},
		{"deleted production file", []string{"gone/service.py"}, 0, ""},
		{"link to a document", []string{"NOTES.md"}, 0, ""},
		{"plain link to a test file", []string{"plain.py"}, 2, "symbolic link"},
		{"broken file", []string{"broken/test_broken.py"}, 2, "syntax errors reach every test"},
		{"directory with only broken tests", []string{"broken"}, 2, "syntax errors reach every test"},
		{"one broken test beside a sound one", []string{"partial/test_partial.py"}, 0, ""},
		{"changed files of every kind", []string{"calc.py", "notes/readme.md", "quiet", "test_good.py"}, 0, ""},
		{"document beside a finding", []string{"notes/readme.md", "weak/test_weak.py"}, 1, ""},
		{"document beside a bad path", []string{"notes/readme.md", "vendor"}, 2, "excluded directory"},
		{"good path beside a bad one", []string{"test_good.py", "untracked_test.py"}, 2, "not tracked by Git"},
		{"bad path beside a good one", []string{"vendor", "test_good.py"}, 2, "excluded directory"},
		{"finding beside a bad path", []string{"weak", "untracked_test.py"}, 1, "not tracked by Git"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"scan", "--rules-file", rules, "--format", "json"}, tc.paths...)
			gated := append([]string{"scan", "--gate"}, args[1:]...)
			code, out, stderr := runBinary(t, bin, repo, gated...)
			if code != tc.code || !strings.Contains(stderr, tc.reason) {
				t.Errorf("gate exit %d, want %d with %q\n%s", code, tc.code, tc.reason, stderr)
			}
			if n := len(decodeGateReport(t, out).Run.UnanalyzedPaths); (n > 0) != (tc.reason != "") {
				t.Errorf("%d unanalyzed paths, reason %q", n, tc.reason)
			}
			// Without the gate the same reason is reported and the scan succeeds.
			code, _, stderr = runBinary(t, bin, repo, args...)
			if code != 0 || !strings.Contains(stderr, tc.reason) {
				t.Errorf("advisory exit %d, want 0 with %q\n%s", code, tc.reason, stderr)
			}
		})
	}

	// Paths known to hold no tests are mentioned but are not warnings.
	_, out, stderr := runBinary(t, bin, repo, "scan", "--rules-file", rules, "--format", "json", "calc.py", "test_good.py", "quiet")
	if !strings.Contains(stderr, "nothing to analyze: calc.py, quiet\n") {
		t.Errorf("paths without tests are not named:\n%s", stderr)
	}
	if warnings := strings.Join(decodeGateReport(t, out).Run.Warnings, "\n"); strings.Contains(warnings, "calc.py") || strings.Contains(warnings, "quiet") {
		t.Errorf("paths without tests must not warn: %s", warnings)
	}

	for _, args := range [][]string{{"absent_test.py"}, {"test_good.py", "absent_test.py"}, {t.TempDir()}, {""}} {
		if code, out, stderr := runBinary(t, bin, repo, append([]string{"scan"}, args...)...); code != 2 || out != "" {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, out, stderr)
		}
	}

	_, out, _ = runBinary(t, bin, repo, "scan", "--gate", "--rules-file", rules, "--format", "markdown", "vendor")
	if !strings.Contains(out, "Gate: **incomplete**") || strings.Contains(out, "**passed**") {
		t.Errorf("markdown must not report a passed gate:\n%s", out)
	}
}

func TestPathsAreRepositoryRelative(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	repo, rules := gateRepository(t, map[string]string{
		"test_top.py":              weakTest,
		"pkg/helpers.py":           "def nothing():\n    pass\n",
		"pkg/sub/test_weak.py":     weakTest,
		"pkg/sub/deep/test_two.py": weakTest,
	})
	sub := filepath.Join(repo, "pkg", "sub")
	scan := func(dir string, args ...string) engine.Report {
		t.Helper()
		code, out, stderr := runBinary(t, bin, dir, append([]string{"scan", "--rules-file", rules, "--format", "json"}, args...)...)
		if code != 0 {
			t.Fatalf("scan from %s: exit %d\n%s", dir, code, stderr)
		}
		return decodeGateReport(t, out)
	}
	want := gateFindingPaths(scan(repo, "pkg/sub"))
	if len(want) != 2 {
		t.Fatalf("expected two findings, got %v", want)
	}
	same := func(name string, got engine.Report) {
		t.Helper()
		ids := gateFindingPaths(got)
		if len(ids) != len(want) {
			t.Errorf("%s: findings %v, want %v", name, ids, want)
		}
		for id, path := range want {
			if ids[id] != path {
				t.Errorf("%s: finding %s at %q, want %q", name, id, ids[id], path)
			}
		}
		if len(got.Run.Request.Paths) != 1 || got.Run.Request.Paths[0] != "pkg/sub" {
			t.Errorf("%s: recorded paths %q", name, got.Run.Request.Paths)
		}
	}
	same("no argument", scan(sub))
	same("dot", scan(sub, "."))
	same("parent", scan(filepath.Join(sub, "deep"), ".."))
	same("absolute", scan(repo, sub))
	if got := gateFindingPaths(scan(sub, "../..")); len(got) != 3 {
		t.Errorf("repository root from a subdirectory: %v", got)
	}

	// Acknowledge one of the two findings from the root and gate from below.
	var acked, open string
	for id, path := range want {
		if path == "pkg/sub/test_weak.py" {
			acked = id
		} else {
			open = id
		}
	}
	ack := func(ids ...string) string {
		text := "schema: thinmint.ack/v1\nacknowledged:\n"
		for _, id := range ids {
			text += "  - id: " + id + "\n    reason: intended\n"
		}
		return text
	}
	writeGateFiles(t, repo, map[string]string{"pkg/acks.yaml": ack(acked)})
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "acknowledge")
	if code, _, stderr := runBinary(t, bin, sub, "scan", "--gate", "--rules-file", rules, "--acknowledged", "../acks.yaml", "test_weak.py"); code != 0 {
		t.Errorf("acknowledged finding failed the gate from a subdirectory: %d\n%s", code, stderr)
	}
	if code, _, _ := runBinary(t, bin, sub, "scan", "--gate", "--rules-file", rules, "--acknowledged", "../acks.yaml"); code != 1 {
		t.Errorf("unacknowledged neighbor passed the gate: %d", code)
	}

	// The base lookup finds the committed entry from every directory.
	writeGateFiles(t, repo, map[string]string{"pkg/acks.yaml": ack(acked, open)})
	for dir, path := range map[string]string{repo: "pkg/acks.yaml", sub: "../acks.yaml", filepath.Join(repo, "pkg"): "acks.yaml"} {
		got := scan(dir, "--changed", "HEAD", "--acknowledged", path).AddedAcknowledgements
		if len(got) != 1 || got[0].ID != open {
			t.Errorf("added acknowledgements from %s: %+v, want only %s", dir, got, open)
		}
	}

	if code, out, stderr := runBinary(t, bin, filepath.Join(sub, "deep"), "explain", "--rules-file", rules, acked); code != 0 || !strings.Contains(out, "pkg/sub/test_weak.py") {
		t.Errorf("explain from a sibling directory: %d %s%s", code, out, stderr)
	}
	for _, args := range [][]string{{"facts", "test_weak.py::test_weak"}, {"explain", "--rules-file", rules, "--rule", "GATED", "test_weak.py::test_weak"}} {
		if code, out, stderr := runBinary(t, bin, sub, args...); code != 0 || !strings.Contains(out, "pkg/sub/test_weak.py::test_weak") {
			t.Errorf("%v from a subdirectory: %d %s%s", args, code, out, stderr)
		}
	}

	if code, out, stderr := runBinary(t, bin, t.TempDir(), "scan", "--gate"); code != 2 || out != "" || !strings.Contains(stderr, "Git work tree is required") {
		t.Errorf("outside a repository: %d %q %q", code, out, stderr)
	}
}

// Resolved helper names contain the path of the test file. They enter the IDs
// of operation and family claims, so those paths need the same root.
func TestLocalHelperClaimsKeepTheirIdentityFromASubdirectory(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	const policy = `schema: thinmint.rules/v1
rules:
- {id: CALL, title: Local call, scope: test, severity: high, claim: cannot_fail, gate: true, select: {from: test.operations, as: op, where: {not: {fact: [production, op]}}}, witness: source_span, risk: r, advice: a}
- {id: GROUP, title: Family, scope: family, severity: high, claim: cannot_fail, gate: true, select: {from: families, as: group, where: {exists: {from: group.pairs, as: item, where: {fact: [nonexact, item.left]}}}}, witness: case_matrix, risk: r, advice: a}
- {id: PAIR, title: Pair, scope: family, severity: high, claim: cannot_fail, gate: true, select: {from: family.pairs, as: item, where: {fact: [nonexact, item.left]}}, witness: case_matrix, risk: r, advice: a}
`
	const helper = "def bump(n):\n    return n + 1\n\ndef test_a():\n    assert bump(97) > 0\n\ndef test_b():\n    assert bump(98) > 0\n"
	repo, rules := gateRepository(t, map[string]string{"pkg/sub/test_bump.py": helper})
	writeGateFiles(t, filepath.Dir(rules), map[string]string{"rules.yaml": policy})
	sub := filepath.Join(repo, "pkg", "sub")

	byRule := func(dir string, args ...string) map[string][]string {
		t.Helper()
		_, out, stderr := runBinary(t, bin, dir, append([]string{"scan", "--rules-file", rules, "--format", "json"}, args...)...)
		ids := map[string][]string{}
		for _, g := range decodeGateReport(t, out).Groups {
			for _, f := range g.Findings {
				ids[f.Rule.ID] = append(ids[f.Rule.ID], f.ID)
			}
		}
		for _, id := range []string{"CALL", "GROUP", "PAIR"} {
			if len(ids[id]) == 0 {
				t.Fatalf("no %s finding from %s\n%s", id, dir, stderr)
			}
			slices.Sort(ids[id])
		}
		return ids
	}
	root := byRule(repo, "pkg/sub/test_bump.py")
	for _, args := range [][]string{{"test_bump.py"}, {"."}, nil} {
		if got := byRule(sub, args...); !maps.EqualFunc(root, got, slices.Equal[[]string]) {
			t.Errorf("IDs from the subdirectory with %q: %v, want %v", args, got, root)
		}
	}

	acks := "schema: thinmint.ack/v1\nacknowledged:\n"
	for _, ids := range root {
		for _, id := range ids {
			acks += "- {id: " + id + ", reason: intended}\n"
		}
	}
	writeGateFiles(t, filepath.Dir(rules), map[string]string{"acks.yaml": acks})
	for code, args := range map[int][]string{0: {"--acknowledged", filepath.Join(filepath.Dir(rules), "acks.yaml")}, 1: nil} {
		if got, _, stderr := runBinary(t, bin, sub, append([]string{"scan", "--gate", "--rules-file", rules}, args...)...); got != code {
			t.Errorf("gate from the subdirectory with %q: exit %d, want %d\n%s", args, got, code, stderr)
		}
	}
}

func TestUnusableBaseAcknowledgementsAreReported(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	valid := "schema: thinmint.ack/v1\nacknowledged:\n  - id: current\n    reason: intended\n"
	for _, tc := range []struct {
		name, base string
		problem    bool
		added      int
	}{
		{"malformed", "schema: thinmint.ack/v1\nacknowledged: nothing\n", true, 0},
		{"valid", "schema: thinmint.ack/v1\nacknowledged: []\n", false, 1},
		{"absent", "", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"test_a.py": strongTest}
			if tc.base != "" {
				files["acks/list.yaml"] = tc.base
			}
			repo, rules := gateRepository(t, files)
			writeGateFiles(t, repo, map[string]string{"acks/list.yaml": valid})
			for _, path := range []string{"acks/list.yaml", "acks"} {
				code, out, stderr := runBinary(t, bin, repo, "scan", "--gate", "--rules-file", rules, "--changed", "HEAD", "--acknowledged", path, "--format", "json")
				r := decodeGateReport(t, out)
				reported := strings.Contains(stderr, "base acknowledgements unusable") && strings.Contains(strings.Join(r.Run.Warnings, "\n"), "base acknowledgements unusable")
				if code != 0 || reported != tc.problem || len(r.AddedAcknowledgements) != tc.added {
					t.Errorf("%s: exit %d, reported %t, added %d\n%s", path, code, reported, len(r.AddedAcknowledgements), stderr)
				}
			}
		})
	}
}

// A file in a language that is not supported yet is always named, and it is no
// clean pass when nothing else could hold a test.
func TestUnsupportedLanguages(t *testing.T) {
	bin := buildThinmintBinary(t)
	const swift = "import XCTest\n"
	for _, tc := range []struct {
		name          string
		base, working map[string]string
		changed       bool
		code          int
		line          string
	}{
		{"whole repository", map[string]string{"CalcTests.swift": swift, "calc.py": "x = 1\n"}, nil, false, 2, "1 Swift file was not analyzed: not supported yet"},
		{"whole repository with tests", map[string]string{"CalcTests.swift": swift, "test_good.py": strongTest}, nil, false, 0, "1 Swift file was not analyzed: not supported yet"},
		{"changed beside a changed test", map[string]string{"CalcTests.swift": swift, "Other.swift": swift, "test_good.py": strongTest},
			map[string]string{"CalcTests.swift": swift + "\n", "test_good.py": strongTest + "\ndef test_more():\n    assert 1 + 1 == 2\n"}, true, 0, "1 changed Swift file was not analyzed: not supported yet"},
		{"only such files changed", map[string]string{"CalcTests.swift": swift, "Other.swift": swift, "test_good.py": strongTest},
			map[string]string{"CalcTests.swift": swift + "\n", "Other.swift": swift + "\n"}, true, 2, "2 changed Swift files were not analyzed: not supported yet"},
		{"only a document changed", map[string]string{"CalcTests.swift": swift, "test_good.py": strongTest, "notes.md": "a\n"},
			map[string]string{"notes.md": "b\n"}, true, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, rules := gateRepository(t, tc.base)
			writeGateFiles(t, repo, tc.working)
			for _, format := range []string{"text", "markdown", "sarif", "json"} {
				args := []string{"scan", "--gate", "--rules-file", rules, "--format", format}
				if tc.changed {
					args = append(args, "--changed", "HEAD")
				}
				code, out, stderr := runBinary(t, bin, repo, args...)
				if code != tc.code {
					t.Errorf("%s: exit %d, want %d\n%s", format, code, tc.code, stderr)
				}
				if tc.line == "" && strings.Contains(out+stderr, "Swift") || !strings.Contains(out, tc.line) || !strings.Contains(stderr, tc.line) {
					t.Errorf("%s: want %q\n%s\n%s", format, tc.line, out, stderr)
				}
				if format == "json" && (len(decodeGateReport(t, out).Run.Unsupported) > 0) != (tc.line != "") {
					t.Errorf("the data does not say %q", tc.line)
				}
			}
		})
	}
}

// A failure of thinmint is an error of every scan, a path that was left out only
// one of a gate.
func TestIncompleteScan(t *testing.T) {
	left := []engine.Unanalyzed{{Path: "a.py", Reason: "r"}}
	for _, tc := range []struct {
		name string
		run  engine.Run
		gate bool
		want error
	}{
		{"complete", engine.Run{}, true, nil},
		{"failed", engine.Run{Errors: left}, false, scannerError{1}},
		{"failed under a gate", engine.Run{Errors: left, UnanalyzedPaths: left}, true, scannerError{1}},
		{"left out", engine.Run{UnanalyzedPaths: left}, false, nil},
		{"left out under a gate", engine.Run{UnanalyzedPaths: left}, true, unanalyzedError{1}},
	} {
		if got := incomplete(&tc.run, tc.gate); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
