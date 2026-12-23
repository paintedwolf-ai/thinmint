package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// A finding that relies on something without evidence never fails the gate,
// whatever its rule asks about. Each kind of subject has a rule here that would
// gate, once in a test that assumes something and once in one that does not.
func TestWhatTheEvidenceAssumesKeepsAFindingOutOfTheGate(t *testing.T) {
	rules := filepath.Join(t.TempDir(), "rules.yaml")
	if err := os.WriteFile(rules, []byte(`schema: thinmint.rules/v1
rules:
  - id: P901
    title: Any path
    scope: test
    severity: high
    claim: cannot_fail
    gate: true
    select: {from: test.paths, as: item, where: {fact: [same, item, item]}}
    witness: feasible_path
    risk: Probe.
    advice: Probe.
  - id: P902
    title: Any check
    scope: test
    severity: high
    claim: cannot_fail
    gate: true
    select: {from: test.checks, as: item, where: {fact: [same, item, item]}}
    witness: source_span
    risk: Probe.
    advice: Probe.
  - id: P903
    title: A check on some path
    scope: test
    severity: high
    claim: cannot_fail
    gate: true
    select:
      from: test.checks
      as: item
      where:
        exists: {from: test.paths, as: route, where: {fact: [contains, route.checks, item]}}
    witness: source_span
    risk: Probe.
    advice: Probe.
`), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := compile(rules, false)
	if err != nil {
		t.Fatal(err)
	}
	const goTest = "package shop\n\nimport \"testing\"\n\nfunc TestTotal(t *testing.T) {\n%s\tif total(1) != 2 {\n\t\tt.Fatal()\n\t}\n}\n"
	const goCode = "package shop\n\nfunc total(n int) int { return n + 1 }\n"
	const pyCode = "def total(n):\n    return n + 1\n"
	for _, c := range []struct {
		name, rule, reason, assumed string
		files                       map[string]string
	}{
		{"go path past an unknown call", "P901", "the call returns", "prepare",
			map[string]string{"shop.go": goCode, "shop_test.go": strings.Replace(goTest, "%s", "\tprepare()\n", 1)}},
		{"go path", "P901", "", "", map[string]string{"shop.go": goCode, "shop_test.go": strings.Replace(goTest, "%s", "", 1)}},
		{"python path past an unknown call", "P901", "the call returns", "prepare",
			map[string]string{"shop.py": pyCode, "test_shop.py": "from shop import total\n\ndef test_total():\n    prepare()\n    assert total(1) == 2\n"}},
		{"python path", "P901", "", "", map[string]string{"shop.py": pyCode, "test_shop.py": "from shop import total\n\ndef test_total():\n    assert total(1) == 2\n"}},
		{"python check under a mark", "P902", "no installed plugin acts on this mark", "slow",
			map[string]string{"shop.py": pyCode, "test_shop.py": "import pytest\nfrom shop import total\n\n@pytest.mark.slow\ndef test_total():\n    assert total(1) == 2\n"}},
		{"python check on a path past an unknown call", "P903", "the call returns", "prepare",
			map[string]string{"shop.py": pyCode, "test_shop.py": "from shop import total\n\ndef test_total():\n    prepare()\n    assert total(1) == 2\n"}},
		{"python check on a path", "P903", "", "", map[string]string{"shop.py": pyCode, "test_shop.py": "from shop import total\n\ndef test_total():\n    assert total(1) == 2\n"}},
		{"go check on a path past an unknown call", "P903", "the call returns", "prepare",
			map[string]string{"shop.go": goCode, "shop_test.go": strings.Replace(goTest, "%s", "\tprepare()\n", 1)}},
		{"go check on a path", "P903", "", "", map[string]string{"shop.go": goCode, "shop_test.go": strings.Replace(goTest, "%s", "", 1)}},
		{"python check", "P902", "", "", map[string]string{"shop.py": pyCode, "test_shop.py": "import pytest\nfrom shop import total\n\ndef test_total():\n    assert total(1) == 2\n"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			scanRevisions(t, map[string]string{"README": "fixture\n"}, c.files)
			r, err := engine.Scan(plan, engine.Options{Severity: "low", Rules: []string{c.rule}})
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Groups) != 1 || len(r.Groups[0].Findings) == 0 {
				t.Fatalf("no finding: %+v", r.Run)
			}
			// An unknown call also makes the test incomplete, which is a
			// reason of its own not to gate. Here only the assumption counts.
			g := *r.Groups[0]
			g.Incomplete = false
			gated := (&engine.Report{Groups: []*engine.Group{&g}}).GateFindings(false)
			if want := c.reason == ""; (len(gated) == len(g.Findings)) != want || !want && len(gated) != 0 {
				t.Errorf("%d of %d findings gate, though they assume %q", len(gated), len(g.Findings), c.reason)
			}
			for _, f := range g.Findings {
				states := strings.Contains(f.Evidence, "assuming ")
				if c.reason == "" {
					if states || len(f.Assumed) != 0 {
						t.Errorf("assumes %+v with evidence %q", f.Assumed, f.Evidence)
					}
					continue
				}
				if len(f.Assumed) != 1 || f.Assumed[0].Reason != c.reason || f.Assumed[0].Name != c.assumed || f.Assumed[0].Span.Line == 0 {
					t.Errorf("assumes %+v, want %q about %s", f.Assumed, c.reason, c.assumed)
				}
				if c.rule == "P901" && !states {
					t.Errorf("evidence %q does not state the assumption", f.Evidence)
				}
			}
		})
	}
}
