package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestChangeScopeExamplesMatchScanPositionalRowOrder(t *testing.T) {
	const beforeSrc = "import {test,expect} from 'vitest';\ntest.each([[1,2],[2,1]])('rate', (a,b) => { expect(a).toBe(1); expect(b).toBe(2); });\n"
	const afterSwappedRemoved = "import {test,expect} from 'vitest';\ntest.each([[1,2],[2,1]])('rate', (b,a) => { expect(a).toBe(1); });\n"
	const afterSameOrderRemoved = "import {test,expect} from 'vitest';\ntest.each([[1,2],[2,1]])('rate', (a,b) => { expect(a).toBe(1); });\n"
	const afterSameOrderNoChange = "import {test,expect} from 'vitest';\ntest.each([[1,2],[2,1]])('rate', (a,b) => { expect(a).toBe(1); expect(b).toBe(2); });\n"

	makePolicy := func(beforeBody, afterBody, expect string) string {
		indent := func(s string) string {
			var lines []string
			for _, l := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
				lines = append(lines, "          "+l)
			}
			return strings.Join(lines, "\n")
		}
		return fmt.Sprintf(`schema: thinmint.rules/v1
rules:
- id: GDROP
  title: Removed check
  scope: change
  severity: high
  claim: cannot_fail
  gate: true
  select:
    from: change.removed
    as: prior
    where: {fact: [same, prior, prior]}
  witness: source_span
  risk: r
  advice: a
  examples:
    - name: positional_order
      surface: js
      expect: %s
      before:
        shop.test.js: |
%s
      files:
        shop.test.js: |
%s
`, expect, indent(beforeBody), indent(afterBody))
	}

	runExample := func(t *testing.T, pol string) *engine.ExampleTestReport {
		t.Helper()
		polPath := filepath.Join(t.TempDir(), "policy.yaml")
		if err := os.WriteFile(polPath, []byte(pol), 0o600); err != nil {
			t.Fatal(err)
		}
		plan, err := compile(polPath, false)
		if err != nil {
			t.Fatalf("compile policy: %v", err)
		}
		rep, err := engine.TestRuleExamples(plan, engine.Options{})
		if err != nil {
			t.Fatalf("TestRuleExamples: %v", err)
		}
		return rep
	}

	t.Run("ambiguous swapped callback cannot certify match", func(t *testing.T) {
		pol := makePolicy(beforeSrc, afterSwappedRemoved, "match")
		exRep := runExample(t, pol)
		if exRep.Passed != 0 || len(exRep.Failures) != 1 || exRep.Failures[0].Got != "unpaired_before" {
			t.Fatalf("ambiguous swapped example should fail unpaired_before, got passed=%d failures=%+v", exRep.Passed, exRep.Failures)
		}
		repo := identityRepoWithPolicy(t, map[string]string{"shop.test.js": beforeSrc}, pol)
		repo.replace(map[string]string{"shop.test.js": afterSwappedRemoved})
		scanRep := repo.scan(engine.Options{Base: "HEAD"})
		if len(scanRep.Groups) != 0 || len(scanRep.GateFindings(true)) != 0 || !warned(scanRep, "shop.test.js") {
			t.Fatalf("scan should withhold ambiguous swapped rows with warning, got groups=%+v gated=%+v warnings=%v", scanRep.Groups, scanRep.GateFindings(true), scanRep.Run.Warnings)
		}
	})

	t.Run("same order removed check matches in both example and scan", func(t *testing.T) {
		pol := makePolicy(beforeSrc, afterSameOrderRemoved, "match")
		exRep := runExample(t, pol)
		if exRep.Total != 1 || exRep.Passed != 1 || len(exRep.Failures) != 0 {
			t.Fatalf("same-order match example failed: passed=%d/%d failures=%+v", exRep.Passed, exRep.Total, exRep.Failures)
		}
		repo := identityRepoWithPolicy(t, map[string]string{"shop.test.js": beforeSrc}, pol)
		repo.replace(map[string]string{"shop.test.js": afterSameOrderRemoved})
		scanRep := repo.scan(engine.Options{Base: "HEAD"})
		if len(scanRep.Groups) != 2 || len(scanRep.GateFindings(true)) != 2 || len(scanRep.Run.Warnings) != 0 {
			t.Fatalf("same-order scan expected 2 gated groups without warnings, got groups=%+v gated=%+v warnings=%v", scanRep.Groups, scanRep.GateFindings(true), scanRep.Run.Warnings)
		}
	})

	t.Run("same order unchanged check stays clear in both example and scan", func(t *testing.T) {
		pol := makePolicy(beforeSrc, afterSameOrderNoChange, "clear")
		exRep := runExample(t, pol)
		if exRep.Total != 1 || exRep.Passed != 1 || len(exRep.Failures) != 0 {
			t.Fatalf("same-order clear example failed: passed=%d/%d failures=%+v", exRep.Passed, exRep.Total, exRep.Failures)
		}
		repo := identityRepoWithPolicy(t, map[string]string{"shop.test.js": beforeSrc}, pol)
		repo.replace(map[string]string{"shop.test.js": afterSameOrderNoChange})
		scanRep := repo.scan(engine.Options{Base: "HEAD"})
		if len(scanRep.Groups) != 0 || len(scanRep.GateFindings(true)) != 0 {
			t.Fatalf("unchanged scan expected 0 groups/gates, got groups=%+v gated=%+v", scanRep.Groups, scanRep.GateFindings(true))
		}
	})
}
