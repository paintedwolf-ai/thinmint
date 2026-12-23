package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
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

// A table that the user names makes its calls known. The same name from another
// module stays as it was.
func TestAddedTableMakesItsChecksKnown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "soup.yaml")
	table := "framework: soup\nsurfaces: [py]\nbind: [{import: soup}]\nnames:\n  assert_soup: {effect: check, kind: equal, subject: {argument: 0}, operands: [{expected: 1}]}\n"
	if err := os.WriteFile(path, []byte(table), 0o600); err != nil {
		t.Fatal(err)
	}
	added, err := frameworks.Extended(path)
	if err != nil {
		t.Fatal(err)
	}
	scanRevisions(t, map[string]string{"README.md": "x\n"}, map[string]string{
		"kitchen.py":    "def bowl(n):\n    return n + 1\n",
		"test_bowl.py":  "from kitchen import bowl\nfrom soup import assert_soup\n\ndef test_bowl():\n    assert_soup(bowl(1), 3)\n",
		"test_other.py": "from kitchen import bowl\nfrom stew import assert_soup\n\ndef test_other():\n    assert_soup(bowl(1), 3)\n",
	})
	checks := func(set *frameworks.Set) map[string]int {
		r, err := engine.Scan(bundledPlanForTests(t), engine.Options{Diagnostics: true, Severity: "low", Frameworks: set})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]int{}
		for _, d := range r.Diagnostics {
			out[d.Test] = d.Checks
		}
		return out
	}
	if got := checks(added); got["test_bowl"] != 1 || got["test_other"] != 0 {
		t.Errorf("with the table the tests have these checks: %v", got)
	}
	if got := checks(nil); got["test_bowl"] != 0 {
		t.Errorf("without the table test_bowl has %d checks", got["test_bowl"])
	}
}

// The table says whether a failed check throws. Only then can a handler lose
// the failure.
func TestTableSaysWhetherAFailureCanBeCaught(t *testing.T) {
	scanRevisions(t, map[string]string{"README.md": "x\n"}, map[string]string{
		"kitchen.py":   "def bowl(n):\n    return n + 1\n",
		"test_bowl.py": "from kitchen import bowl\nfrom soup import assert_soup\n\ndef test_bowl():\n    try:\n        assert_soup(bowl(1), 3)\n    except AssertionError:\n        pass\n",
	})
	for failure, caught := range map[string]bool{"failure: throw\nthrows: builtins.AssertionError": true, "failure: record": false} {
		path := filepath.Join(t.TempDir(), "soup.yaml")
		table := "framework: soup\nsurfaces: [py]\nbind: [{import: soup}]\n" + failure + "\nnames:\n  assert_soup: {effect: check, kind: equal, subject: {argument: 0}, operands: [{expected: 1}]}\n"
		if err := os.WriteFile(path, []byte(table), 0o600); err != nil {
			t.Fatal(err)
		}
		set, err := frameworks.Extended(path)
		if err != nil {
			t.Fatal(err)
		}
		r, err := engine.Scan(bundledPlanForTests(t), engine.Options{Diagnostics: true, Severity: "low", Frameworks: set, Rules: []string{"T624"}})
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Diagnostics) != 1 || r.Diagnostics[0].Checks != 1 {
			t.Fatalf("%s: want one test with one check, got %+v", failure, r.Diagnostics)
		}
		found := false
		for _, g := range r.Groups {
			for _, f := range g.Findings {
				found = found || f.Rule.ID == "T624"
			}
		}
		if found != caught {
			t.Errorf("%s: T624 is reported: %v, want %v", failure, found, caught)
		}
	}
}
