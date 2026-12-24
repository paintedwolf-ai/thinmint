package main

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func TestRevisionProofSelection(t *testing.T) {
	files := func(checks ...string) map[string]string {
		goBody := "package p\nimport \"testing\"\nfunc TestAmount(t *testing.T){\nx := amount(3)\n"
		py := "from lib import amount\ndef test_amount():\n    x = amount(3)\n"
		for _, check := range checks {
			goBody += "if !(" + check + ") { t.Fatal() }\n"
			py += "    assert " + check + "\n"
		}
		return map[string]string{
			"lib.go":      "package p\nfunc amount(k int) int { return k+2 }\n",
			"lib_test.go": goBody + "}\n",
			"lib.py":      "def amount(k):\n    return k+2\n",
			"test_lib.py": py,
		}
	}
	for _, tc := range []struct {
		rule, other string
		now         []string
	}{
		{"T501", "x != 7", []string{"x > 0"}},
		{"T651", "x > 0", []string{"x >= 1", "x == x"}},
	} {
		ids := map[string]string{}
		for i, old := range [][]string{{tc.other, "x == 5"}, {"x == 5", tc.other}} {
			t.Run(fmt.Sprintf("%s/%d", tc.rule, i), func(t *testing.T) {
				r := scanRevisions(t, files(old...), files(tc.now...), tc.rule)
				want := map[string]bool{"TestAmount": true, "test_amount": true}
				for _, g := range r.Groups {
					for _, f := range g.Findings {
						if !want[g.Test] || f.Rule.ID != tc.rule || f.ID == "" || f.Witness == nil {
							t.Fatalf("%s unexpected finding %+v", g.Test, f)
						}
						delete(want, g.Test)
						if i > 0 && f.ID != ids[g.Test] {
							t.Errorf("%s changed ID after reorder: %s vs %s", g.Test, f.ID, ids[g.Test])
						}
						ids[g.Test] = f.ID
						if !strings.Contains(f.Evidence, "x == 5") || strings.Contains(f.Evidence, tc.other) {
							t.Errorf("%s wrong prior check in %q", g.Test, f.Evidence)
						}
						if tc.rule == "T651" {
							if !strings.Contains(f.Evidence, "x == x") || strings.Contains(f.Evidence, "x >= 1") {
								t.Errorf("wrong replacement in %q", f.Evidence)
							}
						} else if n, err := strconv.Atoi(f.Witness.Value); !f.Witness.Validated || err != nil || n <= 0 || n == 5 || n == 7 {
							t.Errorf("expected a result rejected only by equality, got %+v", f.Witness)
						}
					}
				}
				if len(want) > 0 {
					t.Errorf("missing %v", want)
				}
			})
		}
	}
}

func TestRevisionAcknowledgement(t *testing.T) {
	const policy = `schema: thinmint.rules/v1
rules:
- id: LOST
  title: Removed check
  scope: change
  severity: high
  claim: cannot_fail
  gate: true
  select:
    from: change.pairs
    as: pair
    where:
      all:
      - complete: before
      - complete: after
      - exists:
          from: change.removed
          as: prior
          where: {fact: [same, prior, prior]}
  witness: revision_pair
  risk: This check no longer runs.
  advice: Verify the omitted behavior.
`
	const header = "from lib import tag, grade\n\ndef test_record():\n"
	const keep = "    assert tag(2) == 4\n"
	const a = "    assert tag(3) == 5\n"
	const b = "    assert grade(4) == 8\n"
	const path = "test_record.py"
	bin := buildThinmintBinary(t)
	dir := initGitFixture(t, map[string]string{
		path:          header + keep + a + b,
		"lib.py":      "def tag(k):\n    return k + 2\ndef grade(x):\n    return 2*x\n",
		"policy.yaml": policy,
	})
	scan := func(current string, useAck bool, wantExit int) string {
		t.Helper()
		writeGateFiles(t, dir, map[string]string{path: header + current})
		args := []string{"scan", "--changed", "HEAD", "--format", "json", "--gate", "--rules-file", "policy.yaml"}
		if useAck {
			args = append(args, "--acknowledged", "ack.yaml")
		}
		code, out, err := runBinary(t, bin, dir, args...)
		if code != wantExit {
			t.Fatalf("exit %d: %s", code, err)
		}
		r := decodeGateReport(t, out)
		ids := findingIDs(&r, "LOST")
		if code == 0 && len(ids) == 0 && len(r.Acknowledged) == 1 {
			return r.Acknowledged[0].ID
		}
		if code != 1 || len(ids) != 1 || ids[0] == "" || len(r.Acknowledged) != 0 {
			t.Fatalf("exit %d findings %v acknowledged %v", code, ids, r.Acknowledged)
		}
		return ids[0]
	}
	first := scan(keep+b, false, 1)
	writeGateFiles(t, dir, map[string]string{"ack.yaml": fmt.Sprintf("schema: thinmint.ack/v1\nacknowledged:\n  - id: %s\n    reason: tag covered independently\n", first)})
	if got := scan(b+keep, true, 0); got != first {
		t.Fatalf("retained checks reordered: %s vs %s", first, got)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-qm", "remove tag check")
	removeB := scan(keep, true, 1)
	if removeB == first {
		t.Fatal("tag acknowledgement suppressed grade deletion")
	}
	swap := scan(keep+a, false, 1)
	runGit(t, dir, "commit", "-qam", "replace grade with tag")
	if got := scan(keep+b, false, 1); got == swap {
		t.Fatal("opposite edits shared one ID")
	}
	if got := scan(keep, false, 1); got != first {
		t.Fatal("unchanged grade check affected removal ID")
	}
	writeGateFiles(t, dir, map[string]string{path: header + keep + b + b})
	runGit(t, dir, "commit", "-qam", "check grade twice")
	if got := scan(keep, false, 1); got == removeB {
		t.Fatal("one and two removals shared one ID")
	}
}
