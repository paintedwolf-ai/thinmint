package main

import (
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
