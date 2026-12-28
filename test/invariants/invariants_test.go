package invariants_test

import (
	"errors"
	"os"
	"regexp"
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/architecture"
	"github.com/paintedwolf-ai/thinmint/test/invariants/cliinterface"
	"github.com/paintedwolf-ai/thinmint/test/invariants/frontend"
	"github.com/paintedwolf-ai/thinmint/test/invariants/readonly"
	"github.com/paintedwolf-ai/thinmint/test/invariants/surfaces"
)

var families = []invariants.Family{
	readonly.Family,
	architecture.Family,
	surfaces.Family,
	cliinterface.Family,
	frontend.Family,
}

func TestMain(m *testing.M) {
	code := m.Run()
	if corpus, err := invariants.Shared(); err == nil {
		maxTypeChecks := int64(max(1, len(invariants.Layout.Contexts)))
		if stats := corpus.Stats(); stats.GoParses > 1 || stats.TypeChecks > maxTypeChecks {
			println("invariants: Go corpus loaded more than once:", stats.GoParses, "parses,", stats.TypeChecks, "type-checks")
			code = 1
		}
		if err := corpus.Close(); err != nil {
			println("invariants:", err.Error())
			code = 1
		}
	}
	os.Exit(code)
}

func TestInvariants(t *testing.T) {
	corpus, err := invariants.Shared()
	if err != nil {
		t.Fatalf("invariants.Shared failed: %v", err)
	}
	snibtest.Check(t, corpus, families...)
}

func TestFailingPartFailsOnlyConsumers(t *testing.T) {
	t.Parallel()
	c := snibtest.Fixture(t, invariants.Layout, "", map[string]string{
		"internal/a/a.go": "package a\n\nfunc Ok() {}\n",
	})
	defer c.Close()

	loadBroken := func(corpus *invariants.Corpus) string {
		return invariants.Part(corpus, "broken-part", func() (string, error) {
			return "", errors.New("boom")
		})
	}

	consumer := invariants.Invariant{
		Name:    "uses-broken",
		Claim:   "A rule must load every input it consumes so invalid data cannot make it pass.",
		Anchors: []invariants.Anchor{invariants.Package("internal/a")},
		Check: func(r *invariants.Run) {
			_ = loadBroken(r.Corpus)
		},
	}
	unrelated := invariants.Invariant{
		Name:    "ignores-broken",
		Claim:   "Independent rules must run even when an unrelated input fails so failures stay local.",
		Anchors: []invariants.Anchor{invariants.Package("internal/a")},
		Check: func(r *invariants.Run) {
			r.Expect(len(r.GoFiles(invariants.Production, "internal/a")), "a files")
		},
	}

	snibtest.Expect(t, invariants.Evaluate(c, consumer), snibtest.Fails, 0)
	snibtest.Expect(t, invariants.Evaluate(c, unrelated), snibtest.Passes, 0)
}

var cardOwnerPattern = regexp.MustCompile(`^(permanent|(FC|LC|SI|RC|RM|WB|FM|RL|DR|WE|YP)[0-9]{2}):\s+\S`)

func TestEveryExemptionHasCardOwner(t *testing.T) {
	for _, family := range families {
		for _, rule := range family.Invariants {
			for _, ex := range rule.Exempt {
				if !cardOwnerPattern.MatchString(ex.Reason) {
					t.Errorf("%s/%s exemption %q reason %q must start with '<CARD>:' or 'permanent:'", family.Name, rule.Name, ex.Key, ex.Reason)
				}
			}
		}
	}
}
