package readonly_test

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/readonly"
)

var cleanTree = map[string]string{
	"internal/engine/scan.go": "package engine\n\nfunc Scan() {}\n",
}

func TestNoNetworkImports(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, readonly.Family, "no-network-imports"))

	t.Run("clean tree passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanTree)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("seeded network import fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/fetch.go": "package engine\n\nimport _ \"net/http\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		if !strings.Contains(res.Violations[0], "internal/engine/fetch.go") {
			t.Fatalf("expected violation at internal/engine/fetch.go, got %q", res.Violations[0])
		}
	})
}
