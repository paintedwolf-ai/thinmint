package findings_test

import (
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/findings"
)

func TestFindingsFamilyInvariantsExist(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"renaming-and-formatting-preserve-findings",
		"locality-of-unrelated-tests",
		"workers-one-and-six-agree",
		"changed-is-subset-of-full",
	} {
		_ = snibtest.Rule(t, findings.Family, name)
	}
}

func TestFindingsFailsOnMissingAnchor(t *testing.T) {
	t.Parallel()
	c := snibtest.Fixture(t, invariants.Layout, "", map[string]string{
		"internal/engine/other.go": "package engine\n\nfunc Other() {}\n",
	})
	defer c.Close()
	rule := snibtest.Bare(snibtest.Rule(t, findings.Family, "renaming-and-formatting-preserve-findings"))
	snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.MissesAnchor, 0)
}
