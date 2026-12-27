package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
)

// A framework table committed in the scanned checkout is inert data. Only a
// path the user names on the command line adds tables.
func TestCheckoutTablesAreNotLoaded(t *testing.T) {
	table := "framework: soup\nsurfaces: [py]\nbind:\n  - import: soup\nnames:\n  assertSoup: {effect: check, kind: equal, subject: {argument: 0}, operands: [{expected: 1}]}\n"
	test := "from soup import assertSoup\n\ndef test_bowl():\n    assertSoup(bowl(1), 3)\n"
	with := scanRevisions(t, map[string]string{"README.md": "x\n"}, map[string]string{"frameworks/soup.yaml": table, ".thinmint/frameworks.yaml": table, "test_bowl.py": test})
	without := scanRevisions(t, map[string]string{"README.md": "x\n"}, map[string]string{"test_bowl.py": test})
	if with.Run.Frameworks != frameworks.Builtin().Digest() {
		t.Fatalf("digest %s, builtin %s", with.Run.Frameworks, frameworks.Builtin().Digest())
	}
	if with.Run.Checks != without.Run.Checks || with.Run.Tests != 1 {
		t.Fatalf("checkout table changed analysis: %d checks against %d", with.Run.Checks, without.Run.Checks)
	}
}

// An explicit table applies both to tests that can be scanned and to the
// decision whether a named file outside the scan could hold tests.
func TestNamedPathsUseSelectedFramework(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	const source = "def verify_total(): assert True\n"
	const helper = "def compute_total(): assert True\n"
	repo, rules := gateRepository(t, map[string]string{
		"spec_cart.py":    source,
		"spec_tools.py":   helper,
		"spec_missing.py": source,
	})
	if err := os.Remove(filepath.Join(repo, "spec_missing.py")); err != nil {
		t.Fatal(err)
	}
	writeGateFiles(t, repo, map[string]string{
		"spec_new.py":    source,
		"spec_helper.py": helper,
		"cart.py":        source,
	})
	table := filepath.Join(filepath.Dir(rules), "runner.yaml")
	const runner = `framework: cart
surfaces: [py]
bind: [{ambient: true}]
names:
  verify_total:
    registers: test
    by: convention
    convention: {kind: function, files: ['spec_*.py']}
`
	if err := os.WriteFile(table, []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		path        string
		custom      bool
		tests, gate int
	}{
		{"spec_cart.py", true, 1, 1},
		{"spec_missing.py", true, 0, 2},
		{"spec_new.py", true, 0, 2},
		// The runner reads the file by name even if no function registers.
		{"spec_tools.py", true, 0, 0},
		{"spec_helper.py", true, 0, 2},
		{"cart.py", true, 0, 0},
		{"spec_new.py", false, 0, 0},
	} {
		for _, gated := range []bool{true, false} {
			args := []string{"scan", "--rules-file", rules, "--format", "json"}
			if tc.custom {
				args = append(args, "--frameworks-file", table)
			}
			want := 0
			if gated {
				args = append(args, "--gate")
				want = tc.gate
			}
			code, out, stderr := runBinary(t, bin, repo, append(args, tc.path)...)
			if code != want {
				t.Fatalf("%+v gated %t: exit %d, want %d, %s", tc, gated, code, want, stderr)
			}
			run := decodeGateReport(t, out).Run
			lost := run.UnanalyzedPaths
			wantLost := 0
			if tc.gate == 2 {
				wantLost = 1
			}
			if run.Tests != tc.tests || len(run.Errors) != 0 || len(lost) != wantLost || (wantLost == 1 && lost[0].Path != tc.path) {
				t.Errorf("%+v gated %t: %d tests, unanalyzed %v, errors %v", tc, gated, run.Tests, lost, run.Errors)
			}
		}
	}
}
