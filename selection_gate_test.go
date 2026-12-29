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
		"go.mod":                   "module example.org/calc\n",
		"gone/test_gone.py":        strongTest,
		"gone/service.py":          "x = 1\n",
		"vendor/readme.md":         "notes\n",
		"huge/test_huge.py":        strings.Repeat("# padding\n", 450_000),
		"mixed/calc.py":            "def add(a, b):\n    return a + b\n",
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
		{"directory without source", []string{"notes"}, 2, "no supported source"},
		{"finding", []string{"weak"}, 1, ""},
		{"parent resolved through a link", []string{"linked/test_weak.py"}, 1, ""},
		{"untracked file", []string{"untracked_test.py"}, 2, "untracked_test.py: not analyzed: not tracked by Git"},
		{"untracked directory", []string{"loose"}, 2, "no file in it is tracked"},
		{"only untracked tests", []string{"mixed"}, 2, "not tracked by Git"},
		{"tracked link", []string{"test_link.py"}, 2, "symbolic link"},
		{"linked directory", []string{"linked"}, 2, "symbolic link"},
		{"excluded directory", []string{"vendor"}, 2, "excluded directory"},
		{"file in excluded directory", []string{"vendor/test_v.py"}, 2, "excluded directory"},
		{"deleted file", []string{"gone/test_gone.py"}, 2, "missing from the work tree"},
		{"deleted directory", []string{"gone"}, 2, "missing from the work tree"},
		{"oversized file", []string{"huge/test_huge.py"}, 2, "larger than 4 MiB"},
		{"unreadable directory", []string{"huge"}, 2, "none of its 1 test files"},
		{"production file", []string{"calc.py"}, 0, ""},
		{"resolver input", []string{"go.mod"}, 0, ""},
		{"document", []string{"notes/readme.md"}, 2, "not a supported input"},
		{"untracked production file", []string{"loose/helper.py"}, 0, ""},
		{"excluded document", []string{"vendor/readme.md"}, 2, "excluded directory"},
		{"deleted production file", []string{"gone/service.py"}, 0, ""},
		{"link to a document", []string{"NOTES.md"}, 2, "symbolic link"},
		{"plain link to a test file", []string{"plain.py"}, 2, "symbolic link"},
		{"one broken test beside a sound one", []string{"partial/test_partial.py"}, 0, ""},
		{"changed files of every kind", []string{"calc.py", "notes/readme.md", "quiet", "test_good.py"}, 2, "not a supported input"},
		{"document beside a finding", []string{"notes/readme.md", "weak/test_weak.py"}, 1, "not a supported input"},
		{"document beside a bad path", []string{"notes/readme.md", "vendor"}, 2, "excluded directory"},
		{"good path beside a bad one", []string{"test_good.py", "untracked_test.py"}, 2, "not tracked by Git"},
		{"bad path beside a good one", []string{"vendor", "test_good.py"}, 2, "excluded directory"},
		{"finding beside a bad path", []string{"weak", "untracked_test.py"}, 1, "not tracked by Git"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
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

	for _, tc := range []struct{ name, path string }{
		{"broken file", "broken/test_broken.py"},
		{"directory with only broken tests", "broken"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			args := []string{"scan", "--rules-file", rules, "--format", "json", tc.path}
			code, out, stderr := runBinary(t, bin, repo, append([]string{"scan", "--gate"}, args[1:]...)...)
			gaps := decodeGateReport(t, out).Run.UnanalyzedPaths
			if code != 2 || len(gaps) == 0 || gaps[0].Path != tc.path || gaps[0].Reason == "" || !strings.Contains(stderr, tc.path) || !strings.Contains(stderr, gaps[0].Reason) {
				t.Fatalf("gate exit %d, gaps %+v, stderr %s", code, gaps, stderr)
			}
			code, out, stderr = runBinary(t, bin, repo, args...)
			if code != 0 || !slices.Equal(decodeGateReport(t, out).Run.UnanalyzedPaths, gaps) || !strings.Contains(stderr, tc.path) || !strings.Contains(stderr, gaps[0].Reason) {
				t.Errorf("advisory exit %d, expected same gaps %+v, stderr %s", code, gaps, stderr)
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
// of operation claims, so those paths need the same root.
func TestLocalHelperClaimsKeepTheirIdentityFromASubdirectory(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	const policy = `schema: thinmint.rules/v1
rules:
- {id: CALL, title: Local call, scope: test, severity: high, claim: cannot_fail, gate: true, select: {from: test.operations, as: op, where: {not: {fact: [production, op]}}}, witness: source_span, risk: r, advice: a}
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
		if len(ids["CALL"]) != 2 {
			t.Fatalf("expected both helper calls from %s, got %v\n%s", dir, ids, stderr)
		}
		slices.Sort(ids["CALL"])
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
			t.Parallel()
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

func TestChangedGateDetectsHelperDrivenDiscoveryLoss(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)

	const baseModule = "import unittest\n\nclass BaseCase(unittest.TestCase):\n    pass\n"
	const shopModule = "def price(x):\n    return x * 2\n"
	// ShopCase does not match pytest Test* naming, so deleting base.py genuinely
	// loses unittest discovery rather than falling back to pytest class naming.
	const totalTestFile = "from tests.base import BaseCase\nfrom shop import price\n\nclass ShopCase(BaseCase):\n    def test_price(self):\n        assert True\n"
	// AlreadyOpen precedes ShopCase so a naive first-open-site reason would mask
	// the newly lost ShopCase gap.
	const partialWithAlreadyOpen = "from tests.base import BaseCase\nfrom outside import UnknownExternal\nfrom shop import price\n\nclass AlreadyOpen(UnknownExternal):\n    def test_other(self):\n        self.check(1)\n\ndef test_standalone():\n    assert price(1) == 2\n\nclass ShopCase(BaseCase):\n    def test_price(self):\n        assert True\n"

	for _, tc := range []struct {
		name           string
		testFile       string
		deleteBase     bool
		commentEdit    bool
		wantBaseTests  int
		wantAfterTests int
		wantExit       int
		wantUnanalyzed bool
		wantReasonSub  string
	}{
		{
			name:           "total_loss_base_module_deleted",
			testFile:       totalTestFile,
			deleteBase:     true,
			wantBaseTests:  1,
			wantAfterTests: 0,
			wantExit:       2,
			wantUnanalyzed: true,
			wantReasonSub:  "BaseCase",
		},
		{
			name:           "partial_loss_beside_recognized_and_already_open",
			testFile:       partialWithAlreadyOpen,
			deleteBase:     true,
			wantBaseTests:  2,
			wantAfterTests: 1,
			wantExit:       2,
			wantUnanalyzed: true,
			wantReasonSub:  "BaseCase",
		},
		{
			name:           "comment_only_edit_control_stays_quiet",
			testFile:       partialWithAlreadyOpen,
			commentEdit:    true,
			wantBaseTests:  2,
			wantAfterTests: 2,
			wantExit:       0,
			wantUnanalyzed: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo, rules := gateRepository(t, map[string]string{
				"tests/__init__.py":  "",
				"tests/base.py":      baseModule,
				"shop.py":            shopModule,
				"tests/test_shop.py": tc.testFile,
			})
			// Prove baseline discovery and finding BEFORE deleting or editing base.py.
			baseCode, baseOut, baseErr := runBinary(t, bin, repo, "scan", "--rules-file", rules, "--format", "json", ".")
			if baseCode != 0 {
				t.Fatalf("baseline scan exit %d\nstderr:\n%s", baseCode, baseErr)
			}
			baseRep := decodeGateReport(t, baseOut)
			if baseRep.Run.Tests != tc.wantBaseTests || len(baseRep.Groups) == 0 {
				t.Fatalf("baseline expected %d tests and >=1 finding group, got Tests=%d Groups=%d", tc.wantBaseTests, baseRep.Run.Tests, len(baseRep.Groups))
			}

			if tc.deleteBase {
				runGit(t, repo, "rm", "-q", "tests/base.py")
			} else if tc.commentEdit {
				writeGateFiles(t, repo, map[string]string{
					"tests/base.py": "# comment only\n" + baseModule,
				})
			}
			code, out, stderr := runBinary(t, bin, repo, "scan", "--gate", "--rules-file", rules, "--changed", "HEAD", "--format", "json", ".")
			if code != tc.wantExit {
				t.Fatalf("exit %d, want %d\nstderr:\n%s\nstdout:\n%s", code, tc.wantExit, stderr, out)
			}
			r := decodeGateReport(t, out)
			var gotReason string
			hasShop := false
			for _, u := range r.Run.UnanalyzedPaths {
				if u.Path == "tests/test_shop.py" {
					hasShop = true
					gotReason = u.Reason
				}
			}
			if hasShop != tc.wantUnanalyzed {
				t.Errorf("tests/test_shop.py in UnanalyzedPaths = %v, want %v (got %+v)", hasShop, tc.wantUnanalyzed, r.Run.UnanalyzedPaths)
			}
			if tc.wantReasonSub != "" && !strings.Contains(gotReason, tc.wantReasonSub) {
				t.Errorf("UnanalyzedPaths reason = %q, want it to name the new gap %q", gotReason, tc.wantReasonSub)
			}
			if len(r.Resolved) != 0 {
				t.Errorf("undiscovered base finding must never be counted as resolved, got %+v", r.Resolved)
			}
			// Verify whole-tree discovery after the change retains surviving sibling tests.
			afterCode, afterOut, afterErr := runBinary(t, bin, repo, "scan", "--rules-file", rules, "--format", "json", ".")
			if afterCode != 0 {
				t.Fatalf("after-change whole scan exit %d\nstderr:\n%s", afterCode, afterErr)
			}
			if afterRep := decodeGateReport(t, afterOut); afterRep.Run.Tests != tc.wantAfterTests {
				t.Errorf("after-change whole-scan Tests = %d, want %d", afterRep.Run.Tests, tc.wantAfterTests)
			}
		})
	}
}

func TestCLIGateSemanticsAndMixedChanges(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)

	const (
		cleanGoTest = `package demo

import "testing"

func add(a, b int) int { return a + b }

func TestClean(t *testing.T) {
	if add(1, 2) != 3 {
		t.Fatal("wrong")
	}
}
`
		cleanGoTestEdited = `package demo

import "testing"

func add(a, b int) int { return a + b }

func TestClean(t *testing.T) {
	if add(2, 3) != 5 {
		t.Fatal("wrong")
	}
}
`
		brokenGoTest = `package demo

import "testing"

func TestBroken(t *testing.T) {
	if add(1 + ) != 3 {
		t.Fatal("wrong")
	}
}
`
		unresolvedGoTest = `package demo

import "testing"

func TestUnresolvedHelper(t *testing.T) {
	got := unknownHelper(1)
	if got != 2 {
		t.Fatal("wrong")
	}
}
`
		opaque       = "sample data"
		opaqueEdited = "changed data"
		tsTest       = "test('sum', () => { expect(1 + 2).toBe(3); });\n"
		tsTestEdited = "test('sum', () => { expect(2 + 3).toBe(5); });\n"
	)

	hasUnanalyzed := func(r engine.Report, wantPath string) bool {
		seenPaths := map[string]bool{}
		for _, u := range r.Run.UnanalyzedPaths {
			if seenPaths[u.Path] {
				t.Errorf("duplicate unanalyzed_paths entry for %q: %+v", u.Path, r.Run.UnanalyzedPaths)
			}
			seenPaths[u.Path] = true
		}
		seenWarnings := map[string]bool{}
		for _, w := range r.Run.Warnings {
			if seenWarnings[w] {
				t.Errorf("duplicate warning line %q: %+v", w, r.Run.Warnings)
			}
			seenWarnings[w] = true
		}
		for _, u := range r.Run.UnanalyzedPaths {
			if u.Path == wantPath && u.Reason != "" {
				return true
			}
		}
		return false
	}

	t.Run("explicit_typescript_file_and_directory", func(t *testing.T) {
		t.Parallel()
		repo, rules := gateRepository(t, map[string]string{
			"ok_test.go":      cleanGoTest,
			"web/app.test.ts": tsTest,
		})
		for _, target := range []string{"web/app.test.ts", "web"} {
			code, out, stderr := runBinary(t, bin, repo, "scan", "--gate", "--rules-file", rules, "--format", "json", target)
			r := decodeGateReport(t, out)
			if code != 0 || r.Run.Tests != 1 || r.Run.Languages["ts"] != 1 || len(r.Run.UnanalyzedPaths) != 0 {
				t.Fatalf("target=%s exit %d, run=%+v stderr=%s", target, code, r.Run, stderr)
			}
		}
	})

	t.Run("changed_last_source_removed", func(t *testing.T) {
		t.Parallel()
		repo, rules := gateRepository(t, map[string]string{
			"pkg/ok_test.go": cleanGoTest,
			"pkg/notes":      "notes",
		})
		runGit(t, repo, "rm", "pkg/ok_test.go")
		for _, target := range []string{"pkg", "."} {
			code, out, stderr := runBinary(t, bin, repo, "scan", "--gate", "--changed", "HEAD", "--rules-file", rules, "--format", "json", target)
			r := decodeGateReport(t, out)
			if code != 0 || len(r.Run.UnanalyzedPaths) != 0 || r.Run.Tests != 0 {
				t.Fatalf("%s exit %d run=%+v stderr=%s", target, code, r.Run, stderr)
			}
		}
	})

	t.Run("changed_last_tracked_file_removed", func(t *testing.T) {
		t.Parallel()
		repo, rules := gateRepository(t, map[string]string{"ok_test.go": cleanGoTest})
		runGit(t, repo, "rm", "ok_test.go")
		code, out, stderr := runBinary(t, bin, repo, "scan", "--gate", "--changed", "HEAD", "--rules-file", rules, "--format", "json")
		r := decodeGateReport(t, out)
		if code != 0 || len(r.Run.UnanalyzedPaths) != 0 || r.Run.Tests != 0 {
			t.Fatalf("exit %d run=%+v stderr=%s", code, r.Run, stderr)
		}
	})

	t.Run("explicit_unsupported_file_blocks_gate", func(t *testing.T) {
		t.Parallel()
		repo, rules := gateRepository(t, map[string]string{
			"ok_test.go":      cleanGoTest,
			"web/app.unknown": opaque,
		})
		code, out, stderr := runBinary(t, bin, repo, "scan", "--gate", "--rules-file", rules, "--format", "json", "web/app.unknown")
		if code != 2 {
			t.Fatalf("exit %d, want 2\nstderr:\n%s\nstdout:\n%s", code, stderr, out)
		}
		r := decodeGateReport(t, out)
		if !hasUnanalyzed(r, "web/app.unknown") {
			t.Fatalf("expected web/app.unknown in unanalyzed_paths, got %+v", r.Run.UnanalyzedPaths)
		}
	})

	t.Run("explicit_supported_file_with_partial_discovery_failure_blocks_gate", func(t *testing.T) {
		t.Parallel()
		const (
			baseMod = "import unittest\n\nclass SharedBase(unittest.TestCase):\n    pass\n"
			testMod = `from tests.shared_base import SharedBase

class CheckShop(SharedBase):
    def test_one(self):
        assert 1 + 1 == 2

def test_clean():
    assert 2 + 2 == 4
`
		)
		// Control: with shared_base present, both tests are discovered and the gate passes.
		ctrlRepo, ctrlRules := gateRepository(t, map[string]string{
			"tests/__init__.py":     "",
			"tests/shared_base.py":  baseMod,
			"tests/test_partial.py": testMod,
		})
		ctrlCode, ctrlOut, ctrlErr := runBinary(t, bin, ctrlRepo, "scan", "--gate", "--rules-file", ctrlRules, "--format", "json", "tests/test_partial.py")
		if ctrlCode != 0 {
			t.Fatalf("control exit %d, want 0\nstderr:\n%s\nstdout:\n%s", ctrlCode, ctrlErr, ctrlOut)
		}
		ctrlRep := decodeGateReport(t, ctrlOut)
		if ctrlRep.Run.Tests != 2 || len(ctrlRep.Run.UnanalyzedPaths) != 0 {
			t.Fatalf("control expected 2 discovered tests and 0 unanalyzed paths, got tests=%d unanalyzed=%+v", ctrlRep.Run.Tests, ctrlRep.Run.UnanalyzedPaths)
		}

		// Missing base: CheckShop cannot be resolved to TestCase, so only test_clean is discovered and the gate exits 2.
		repo, rules := gateRepository(t, map[string]string{
			"tests/__init__.py":     "",
			"tests/test_partial.py": testMod,
		})
		code, out, stderr := runBinary(t, bin, repo, "scan", "--gate", "--rules-file", rules, "--format", "json", "tests/test_partial.py")
		if code != 2 {
			t.Fatalf("exit %d, want 2\nstderr:\n%s\nstdout:\n%s", code, stderr, out)
		}
		r := decodeGateReport(t, out)
		if r.Run.Tests != 1 || !hasUnanalyzed(r, "tests/test_partial.py") {
			t.Fatalf("expected 1 discovered test (missing CheckShop.test_one) and tests/test_partial.py in unanalyzed_paths, got tests=%d unanalyzed=%+v", r.Run.Tests, r.Run.UnanalyzedPaths)
		}
	})

	t.Run("mixed_repo_whole_scan_preserves_useful_default", func(t *testing.T) {
		t.Parallel()
		repo, rules := gateRepository(t, map[string]string{
			"ok_test.go":        cleanGoTest,
			"README.md":         "# demo\n",
			"scripts/helper.sh": "#!/bin/sh\necho ok\n",
			"web/app.test.ts":   tsTest,
			"web/app.unknown":   opaque,
		})
		code, out, stderr := runBinary(t, bin, repo, "scan", "--gate", "--rules-file", rules, "--format", "json", ".")
		if code != 0 {
			t.Fatalf("exit %d, want 0\nstderr:\n%s\nstdout:\n%s", code, stderr, out)
		}
		r := decodeGateReport(t, out)
		if r.Run.Tests != 2 || r.Run.Languages["go"] != 1 || r.Run.Languages["ts"] != 1 || len(r.Run.UnanalyzedPaths) != 0 {
			t.Fatalf("got tests=%d unanalyzed=%+v", r.Run.Tests, r.Run.UnanalyzedPaths)
		}
	})

	t.Run("sibling_concealment_explicit_unsupported_blocks_gate", func(t *testing.T) {
		t.Parallel()
		repo, rules := gateRepository(t, map[string]string{
			"ok_test.go":      cleanGoTest,
			"web/app.unknown": opaque,
		})
		code, out, stderr := runBinary(t, bin, repo, "scan", "--gate", "--rules-file", rules, "--format", "json", "ok_test.go", "web/app.unknown")
		if code != 2 {
			t.Fatalf("exit %d, want 2\nstderr:\n%s\nstdout:\n%s", code, stderr, out)
		}
		r := decodeGateReport(t, out)
		if r.Run.Tests != 1 || !hasUnanalyzed(r, "web/app.unknown") {
			t.Fatalf("expected tests=1 and web/app.unknown unanalyzed, got tests=%d unanalyzed=%+v", r.Run.Tests, r.Run.UnanalyzedPaths)
		}
	})

	t.Run("sibling_concealment_unparsable_supported_file_in_dir_blocks_gate", func(t *testing.T) {
		t.Parallel()
		repo, rules := gateRepository(t, map[string]string{
			"pkg/ok_test.go":     cleanGoTest,
			"pkg/broken_test.go": brokenGoTest,
		})
		code, out, stderr := runBinary(t, bin, repo, "scan", "--gate", "--rules-file", rules, "--format", "json", "pkg")
		if code != 2 {
			t.Fatalf("exit %d, want 2\nstderr:\n%s\nstdout:\n%s", code, stderr, out)
		}
		r := decodeGateReport(t, out)
		if !hasUnanalyzed(r, "pkg/broken_test.go") {
			t.Fatalf("expected pkg/broken_test.go in unanalyzed_paths, got %+v", r.Run.UnanalyzedPaths)
		}
	})

	t.Run("changed_scope_in_mixed_repository", func(t *testing.T) {
		t.Parallel()
		statuses := map[string]string{}
		for _, tc := range []struct {
			name, goFile, tsFile   string
			goTests, tsTests, exit int
		}{
			{"supported_and_unsupported", cleanGoTestEdited, tsTestEdited, 1, 1, 0},
			{"unsupported_only", cleanGoTest, tsTest, 0, 0, 0},
			{"parse_failure_and_unsupported", brokenGoTest, tsTestEdited, 1, 1, 2},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				repo, rules := gateRepository(t, map[string]string{
					"ok_test.go":      cleanGoTest,
					"web/app.test.ts": tsTest,
					"web/app.unknown": opaque,
				})
				writeGateFiles(t, repo, map[string]string{
					"ok_test.go":      tc.goFile,
					"web/app.test.ts": tc.tsFile,
					"web/app.unknown": opaqueEdited,
				})
				for _, paths := range [][]string{{"."}, nil} {
					scan := func(format string) (string, string) {
						t.Helper()
						args := append([]string{"scan", "--changed", "HEAD", "--gate", "--rules-file", rules, "--format", format}, paths...)
						code, out, stderr := runBinary(t, bin, repo, args...)
						if code != tc.exit {
							t.Fatalf("%v exit %d, want %d\n%s\n%s", args, code, tc.exit, stderr, out)
						}
						return out, stderr
					}
					out, _ := scan("json")
					r := decodeGateReport(t, out)
					if r.Run.Tests != tc.goTests+tc.tsTests || r.Run.Languages["go"] != tc.goTests || r.Run.Languages["ts"] != tc.tsTests {
						t.Fatalf("paths=%v tests=%d languages=%v", paths, r.Run.Tests, r.Run.Languages)
					}
					if hasUnanalyzed(r, "ok_test.go") != (tc.exit == 2) || (tc.exit == 0 && len(r.Run.UnanalyzedPaths) != 0) {
						t.Fatalf("paths=%v tests=%d unanalyzed=%+v", paths, r.Run.Tests, r.Run.UnanalyzedPaths)
					}
					md, _ := scan("markdown")
					_, after, _ := strings.Cut(md, "**")
					status, body, ok := strings.Cut(after, "**")
					if !ok || status == "" || statuses[status] != "" && statuses[status] != tc.name {
						t.Fatalf("missing or indistinguishable gate result for %s and %s: %s", tc.name, statuses[status], md)
					}
					statuses[status] = tc.name
					if tc.goTests+tc.tsTests == 0 {
						for line := range strings.Lines(body) {
							if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, "- ") {
								t.Fatalf("unexpected verdict after an empty selection: %s", md)
							}
						}
					}
				}
			})
		}
	})

	t.Run("changed_production_only_plus_typescript_in_mixed_repo_passes_gate", func(t *testing.T) {
		t.Parallel()
		repo, rules := gateRepository(t, map[string]string{
			"ok_test.go":      cleanGoTest,
			"unused.go":       "package demo\n\nfunc unused() int { return 1 }\n",
			"web/app.test.ts": tsTest,
		})
		writeGateFiles(t, repo, map[string]string{
			"unused.go":       "package demo\n\nfunc unused() int { return 2 }\n",
			"web/app.test.ts": tsTestEdited,
		})
		for _, target := range [][]string{{"."}, nil} {
			args := append([]string{"scan", "--changed", "HEAD", "--gate", "--rules-file", rules, "--format", "json"}, target...)
			code, out, stderr := runBinary(t, bin, repo, args...)
			if code != 0 {
				t.Fatalf("target=%v exit %d, want 0\nstderr:\n%s\nstdout:\n%s", target, code, stderr, out)
			}
			r := decodeGateReport(t, out)
			if r.Run.Tests != 1 || r.Run.Languages["ts"] != 1 || len(r.Run.UnanalyzedPaths) != 0 {
				t.Fatalf("target=%v got tests=%d unanalyzed=%+v", target, r.Run.Tests, r.Run.UnanalyzedPaths)
			}
		}
	})

	t.Run("changed_readme_only_in_mixed_repo_passes_gate", func(t *testing.T) {
		t.Parallel()
		repo, rules := gateRepository(t, map[string]string{
			"ok_test.go":      cleanGoTest,
			"README.md":       "# demo\n",
			"web/app.test.ts": tsTest,
		})
		writeGateFiles(t, repo, map[string]string{
			"README.md": "# demo updated\n",
		})
		for _, target := range [][]string{{"."}, nil} {
			args := append([]string{"scan", "--changed", "HEAD", "--gate", "--rules-file", rules, "--format", "json"}, target...)
			code, out, stderr := runBinary(t, bin, repo, args...)
			if code != 0 {
				t.Fatalf("target=%v exit %d, want 0\nstderr:\n%s\nstdout:\n%s", target, code, stderr, out)
			}
			r := decodeGateReport(t, out)
			if r.Run.Tests != 0 || len(r.Run.UnanalyzedPaths) != 0 {
				t.Fatalf("target=%v got tests=%d unanalyzed=%+v", target, r.Run.Tests, r.Run.UnanalyzedPaths)
			}
		}
	})

	t.Run("supported_production_plus_typescript_without_tests_passes_gate", func(t *testing.T) {
		t.Parallel()
		repo, rules := gateRepository(t, map[string]string{
			"prod.go":    "package demo\n\nfunc add(a, b int) int { return a + b }\n",
			"web/app.ts": "export const result = 3\n",
		})
		writeGateFiles(t, repo, map[string]string{
			"web/app.ts": "export const result = 5\n",
		})
		for _, tc := range []struct {
			name string
			args []string
		}{
			{"whole_explicit_dot", []string{"scan", "--gate", "--rules-file", rules, "--format", "json", "."}},
			{"whole_implicit_root", []string{"scan", "--gate", "--rules-file", rules, "--format", "json"}},
			{"changed_explicit_dot", []string{"scan", "--changed", "HEAD", "--gate", "--rules-file", rules, "--format", "json", "."}},
			{"changed_implicit_root", []string{"scan", "--changed", "HEAD", "--gate", "--rules-file", rules, "--format", "json"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				code, out, stderr := runBinary(t, bin, repo, tc.args...)
				if code != 0 {
					t.Fatalf("exit %d, want 0\nstderr:\n%s\nstdout:\n%s", code, stderr, out)
				}
				r := decodeGateReport(t, out)
				if r.Run.Tests != 0 || len(r.Run.UnanalyzedPaths) != 0 {
					t.Fatalf("expected tests=0 and 0 unanalyzed paths, got tests=%d unanalyzed=%+v", r.Run.Tests, r.Run.UnanalyzedPaths)
				}
			})
		}
	})

	t.Run("wholly_unsupported_checkout_and_directory_block_gate", func(t *testing.T) {
		t.Parallel()
		repo, rules := gateRepository(t, map[string]string{
			"web/app.unknown": opaque,
		})
		writeGateFiles(t, repo, map[string]string{
			"web/app.unknown": opaqueEdited,
		})
		for _, tc := range []struct {
			name     string
			args     []string
			wantPath string
		}{
			{"whole_explicit_dot", []string{"scan", "--gate", "--rules-file", rules, "--format", "json", "."}, "."},
			{"whole_implicit_root", []string{"scan", "--gate", "--rules-file", rules, "--format", "json"}, "."},
			{"changed_explicit_dot", []string{"scan", "--changed", "HEAD", "--gate", "--rules-file", rules, "--format", "json", "."}, "."},
			{"changed_implicit_root", []string{"scan", "--changed", "HEAD", "--gate", "--rules-file", rules, "--format", "json"}, "."},
			{"named_unsupported_dir", []string{"scan", "--gate", "--rules-file", rules, "--format", "json", "web"}, "web"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				code, out, stderr := runBinary(t, bin, repo, tc.args...)
				if code != 2 {
					t.Fatalf("exit %d, want 2\nstderr:\n%s\nstdout:\n%s", code, stderr, out)
				}
				r := decodeGateReport(t, out)
				if !hasUnanalyzed(r, tc.wantPath) {
					t.Fatalf("expected %q in unanalyzed_paths, got %+v", tc.wantPath, r.Run.UnanalyzedPaths)
				}
			})
		}
	})

	t.Run("changed_go_with_unchanged_typescript_passes_gate", func(t *testing.T) {
		t.Parallel()
		repo, rules := gateRepository(t, map[string]string{
			"ok_test.go":      cleanGoTest,
			"web/app.test.ts": tsTest,
		})
		writeGateFiles(t, repo, map[string]string{
			"ok_test.go": cleanGoTestEdited,
		})
		code, out, stderr := runBinary(t, bin, repo, "scan", "--changed", "HEAD", "--gate", "--rules-file", rules, "--format", "json", ".")
		if code != 0 {
			t.Fatalf("exit %d, want 0\nstderr:\n%s\nstdout:\n%s", code, stderr, out)
		}
		r := decodeGateReport(t, out)
		if r.Run.Tests != 1 || r.Run.Languages["go"] != 1 || len(r.Run.UnanalyzedPaths) != 0 {
			t.Fatalf("unchanged ts file must not block gate, got unanalyzed=%+v", r.Run.UnanalyzedPaths)
		}
	})

	t.Run("changed_sibling_unparsable_go_test_blocks_gate", func(t *testing.T) {
		t.Parallel()
		repo, rules := gateRepository(t, map[string]string{
			"ok_test.go":     cleanGoTest,
			"broken_test.go": strings.Replace(cleanGoTest, "TestClean", "TestOther", 1),
		})
		writeGateFiles(t, repo, map[string]string{
			"ok_test.go":     cleanGoTestEdited,
			"broken_test.go": brokenGoTest,
		})
		code, out, stderr := runBinary(t, bin, repo, "scan", "--changed", "HEAD", "--gate", "--rules-file", rules, "--format", "json", ".")
		if code != 2 {
			t.Fatalf("exit %d, want 2\nstderr:\n%s\nstdout:\n%s", code, stderr, out)
		}
		r := decodeGateReport(t, out)
		if !hasUnanalyzed(r, "broken_test.go") {
			t.Fatalf("expected broken_test.go in unanalyzed_paths, got %+v", r.Run.UnanalyzedPaths)
		}
	})

	t.Run("local_value_uncertainty_does_not_invalidate_gate", func(t *testing.T) {
		t.Parallel()
		repo, rules := gateRepository(t, map[string]string{
			"unresolved_test.go": unresolvedGoTest,
		})
		code, out, stderr := runBinary(t, bin, repo, "scan", "--gate", "--rules-file", rules, "--format", "json", ".")
		if code != 0 {
			t.Fatalf("exit %d, want 0\nstderr:\n%s\nstdout:\n%s", code, stderr, out)
		}
		r := decodeGateReport(t, out)
		if r.Run.Tests != 1 || len(r.Run.UnanalyzedPaths) != 0 {
			t.Fatalf("local value uncertainty must not invalidate run: tests=%d unanalyzed=%+v", r.Run.Tests, r.Run.UnanalyzedPaths)
		}
	})
}

func TestGatePolicyAndTrackedAdditions(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	repo, rules := gateRepository(t, map[string]string{"calc.py": "def add(a, b):\n    return a + b\n", "test_good.py": strongTest})
	writeGateFiles(t, repo, map[string]string{"test_new.py": weakTest})
	scan := func(want int, policy ...string) engine.Report {
		t.Helper()
		args := []string{"scan", "--gate", "--changed", "HEAD", "--direct", "--format", "json"}
		code, out, stderr := runBinary(t, bin, repo, append(args, policy...)...)
		if code != want {
			t.Fatalf("gate exit %d, want %d: %s\n%s", code, want, stderr, out)
		}
		return decodeGateReport(t, out)
	}
	if r := scan(0, "--rules-file", rules); r.Run.Tests != 0 || len(r.Groups) != 0 {
		t.Fatalf("untracked addition selected: %+v", r)
	}
	runGit(t, repo, "add", "test_new.py")
	for _, r := range []engine.Report{scan(0), scan(1, "--rules-file", rules)} {
		if r.Run.Tests != 1 || len(r.Groups) != 1 || len(r.Groups[0].Findings) != 1 {
			t.Fatalf("missing staged check: %+v", r)
		}
		if f := r.Groups[0].Findings[0]; f.Rule.Claim != "cannot_fail" || f.Span.Path != "test_new.py" {
			t.Fatalf("wrong finding on addition: %+v", f)
		}
	}
}

// A helper can expose an unresolved subtest to several different tests.
// A changed gate must account for newly exposed sites even in direct mode.
func TestChangedGateTracksOpenRegistrations(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	const header = "package shop\nimport \"testing\"\n"
	const shop = header + "func TestA(t *testing.T) { stepA(t) }\nfunc TestB(t *testing.T) { stepB(t) }\n"
	const rates = header + "func rates(t *testing.T) { s:=map[int]*testing.T{1:t}[1]; s.Run(\"rate\", func(t *testing.T) { t.Log(1) }) }\n"
	steps := func(a, b string) string {
		return header + "func stepA(t *testing.T) { " + a + " }\nfunc stepB(t *testing.T) { " + b + " }\nfunc plain(t *testing.T) {}\n"
	}
	const call, skip = "rates(t)", "plain(t)"
	one := steps(call, skip)
	shifted := "// rates helper\n" + rates
	edited := strings.Replace(rates, `"rate"`, `"cost"`, 1)
	resolved := strings.Replace(rates, "s:=map[int]*testing.T{1:t}[1]; s.Run", "t.Run", 1)
	for _, tc := range []struct {
		name, before, after, helper string
		gap                         bool
	}{
		{"first owner", steps(skip, skip), one, rates, true},
		{"second owner", one, steps(call, call), rates, true},
		{"different owner", one, steps(skip, call), rates, true},
		{"second call from one owner", one, steps(call+"; "+call, skip), rates, true},
		{"intermediate layout", one, "// local helpers\n" + one, rates, false},
		{"site layout", one, one, shifted, false},
		{"site layout and different owner", one, steps(skip, call), shifted, true},
		{"site changed in place", one, one, edited, true},
		{"resolved receiver", one, steps(call, call), resolved, false},
		{"unrelated edit", one, steps(call, ""), rates, false},
		{"same call in edited helper", one, steps("t.Helper(); "+call, skip), rates, true},
		{"resolved sibling removed", steps(call, `t.Run("tax",func(t *testing.T){t.Log(1)})`), one, rates, false},
		{"resolved sibling becomes open", steps(call, `t.Run("tax",func(t *testing.T){t.Log(1)})`), steps(call, call), rates, true},
		{"removed route", steps(call, call), one, rates, false},
		{"helper move", one, one, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo, rules := gateRepository(t, map[string]string{"go.mod": "module example.org/shop\n", "shop_test.go": shop, "rates_test.go": rates, "steps_test.go": tc.before})
			writeGateFiles(t, repo, map[string]string{"steps_test.go": tc.after})
			if tc.helper == "" {
				runGit(t, repo, "mv", "rates_test.go", "tariffs_test.go")
			} else {
				writeGateFiles(t, repo, map[string]string{"rates_test.go": tc.helper})
			}
			for _, direct := range []bool{false, true} {
				args := []string{"scan", "--gate", "--rules-file", rules, "--changed", "HEAD", "--format", "json"}
				if direct {
					args = append(args, "--direct")
				}
				code, out, stderr := runBinary(t, bin, repo, append(args, "shop_test.go")...)
				r := decodeGateReport(t, out)
				gaps := r.Run.UnanalyzedPaths
				if tc.gap {
					if code != 2 || len(gaps) != 1 || gaps[0].Path != "shop_test.go" || !strings.Contains(gaps[0].Reason, "rates_test.go") {
						t.Errorf("direct=%v: expected incomplete coverage of rates called by shop, exit %d, gaps %v, %s", direct, code, gaps, stderr)
					}
				} else if code != 0 || len(gaps) != 0 {
					t.Errorf("direct=%v: no new route, exit %d, gaps %v, %s", direct, code, gaps, stderr)
				}
			}
		})
	}
}

// A damaged source that loses its last registration can still hold tests.
// A readable sibling keeps directory selection independent of that decision.
func TestChangedGateLosesTestClassification(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	const bridge = "export { test as enroll } from 'vitest';\n"
	const quiet = "export function enroll(title, body) {}\n"
	const src = "import {enroll} from './bridge'; enroll('extra', () => {});\n"
	const open = "declare const runner: any;\nrunner.test('old',()=>{});\n"
	const broken = "const bad = ;\n"
	for _, tc := range []struct {
		name, tail, next string
		gap              bool
	}{
		{"intact", "", quiet, false},
		{"unread declaration", broken, quiet, true},
		{"prior open site", open, quiet, false},
		{"prior open site beside damage", open + broken, quiet, true},
		{"stable discovery", broken, "// layout\n" + bridge, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo, rules := gateRepository(t, map[string]string{
				"bridge.ts": bridge, "item.ts": src + tc.tail,
				"sibling.ts": "import {test} from 'vitest'; test('peer', () => {});\n",
			})
			code, out, err := runBinary(t, bin, repo, "scan", "--rules-file", rules, "--format", "json", ".")
			if code != 0 || decodeGateReport(t, out).Run.Tests != 2 {
				t.Fatalf("expected two registrations before the edit, exit %d %s", code, err)
			}
			writeGateFiles(t, repo, map[string]string{"bridge.ts": tc.next})
			for _, direct := range []bool{true, false} {
				args := []string{"scan", "--gate", "--rules-file", rules, "--changed", "HEAD", "--format", "json"}
				if direct {
					args = append(args, "--direct")
				}
				code, out, err = runBinary(t, bin, repo, append(args, ".")...)
				gaps := decodeGateReport(t, out).Run.UnanalyzedPaths
				if tc.gap {
					if code != 2 || len(gaps) != 1 || gaps[0].Path != "item.ts" || strings.Contains(gaps[0].Reason, "runner.test") {
						t.Errorf("direct=%t: expected missing coverage of item.ts, exit %d %v %s", direct, code, gaps, err)
					}
				} else if code != 0 || len(gaps) != 0 {
					t.Errorf("direct=%t: no new gaps, exit %d %v %s", direct, code, gaps, err)
				}
			}
		})
	}
}

// The runner can exclude a function while a different framework's
// registration becomes uncertain in the same unchanged file.
func TestExcludedFileWithIndependentRegistration(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	const test = "def test_ready(): pass\n"
	const config = "[pytest]\npython_files = "
	for _, lost := range []bool{false, true} {
		repo, rules := gateRepository(t, map[string]string{
			"pytest.ini":   config + "test_*.py\n",
			"test_keep.py": test,
			"base.py":      "import unittest\nclass Parent(unittest.TestCase): pass\n",
			"test_shop.py": test + "from base import Parent\nclass ShopCase(Parent):\n    def test_price(self): pass\n",
		})
		writeGateFiles(t, repo, map[string]string{"pytest.ini": config + "test_keep.py\n"})
		if lost {
			runGit(t, repo, "rm", "-q", "base.py")
		}
		for _, direct := range []bool{false, true} {
			args := []string{"scan", "--gate", "--rules-file", rules, "--changed", "HEAD", "--format", "json"}
			if direct {
				args = append(args, "--direct")
			}
			code, out, err := runBinary(t, bin, repo, append(args, ".")...)
			run := decodeGateReport(t, out).Run
			gaps := run.UnanalyzedPaths
			if len(run.Warnings) != 1 {
				t.Errorf("lost=%t direct=%t: expected one file exclusion, got %v", lost, direct, run.Warnings)
			}
			if lost {
				if code != 2 || len(gaps) != 1 || gaps[0].Path != "test_shop.py" || !strings.Contains(gaps[0].Reason, "Parent") {
					t.Errorf("direct=%t: expected gap for the missing base, exit %d %v %s", direct, code, gaps, err)
				}
			} else if code != 0 || len(gaps) != 0 {
				t.Errorf("direct=%t: exclusion only, exit %d %v %s", direct, code, gaps, err)
			}
		}
	}
}
