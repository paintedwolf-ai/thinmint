package invariants_test

import (
	"errors"
	"os"
	"regexp"
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/architecture"
	"github.com/paintedwolf-ai/thinmint/test/invariants/catalog"
	"github.com/paintedwolf-ai/thinmint/test/invariants/cliinterface"
	"github.com/paintedwolf-ai/thinmint/test/invariants/findings"
	"github.com/paintedwolf-ai/thinmint/test/invariants/logic"
	"github.com/paintedwolf-ai/thinmint/test/invariants/readonly"
	"github.com/paintedwolf-ai/thinmint/test/invariants/surfaces"
)

var families = []invariants.Family{
	readonly.Family,
	architecture.Family,
	catalog.Family,
	surfaces.Family,
	logic.Family,
	findings.Family,
	cliinterface.Family,
}

func TestMain(m *testing.M) {
	code := m.Run()
	if corpus, err := invariants.Shared(); err == nil {
		if stats := corpus.Stats(); stats.GoParses > 1 || stats.TypeChecks > 1 {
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
	for _, family := range families {
		t.Run(family.Name, func(t *testing.T) {
			if len(family.Invariants) == 0 {
				t.Fatal("family has no invariants")
			}
			seen := map[string]bool{}
			for _, rule := range family.Invariants {
				if seen[rule.Name] {
					t.Errorf("invariant %s is declared twice", rule.Name)
					continue
				}
				seen[rule.Name] = true
				t.Run(rule.Name, func(t *testing.T) {
					if res := invariants.Evaluate(corpus, rule); res.Failed() {
						t.Error(res.String())
					}
				})
			}
		})
	}
}

func TestCorpusPartsLoadAndMemoize(t *testing.T) {
	corpus, err := invariants.Shared()
	if err != nil {
		t.Fatalf("invariants.Shared failed: %v", err)
	}
	if plan := invariants.Catalog(corpus); len(plan.Rules) == 0 {
		t.Fatal("expected bundled rules in catalog")
	}
	if reg := invariants.Registry(corpus); len(reg.Facts) == 0 {
		t.Fatal("expected facts in registry")
	}
	if mat := invariants.Capabilities(corpus); len(mat.Surfaces) == 0 || len(mat.Capabilities) == 0 {
		t.Fatalf("expected non-empty matrix, got %d surfaces and %d capabilities", len(mat.Surfaces), len(mat.Capabilities))
	}
	if fw := invariants.Frameworks(corpus); len(fw.Tables) == 0 {
		t.Fatal("expected framework tables")
	}
	if cmds := invariants.Commands(corpus); len(cmds) == 0 {
		t.Fatal("expected CLI command table")
	}
	if bin := invariants.Binary(corpus); bin == "" {
		t.Fatal("expected built binary path")
	}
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
		Anchors: []invariants.Anchor{invariants.Package("internal/a")},
		Check: func(r *invariants.Run) {
			_ = loadBroken(r.Corpus)
		},
	}
	unrelated := invariants.Invariant{
		Name:    "ignores-broken",
		Anchors: []invariants.Anchor{invariants.Package("internal/a")},
		Check: func(r *invariants.Run) {
			r.Expect(len(r.GoFiles(invariants.Production, "internal/a")), "a files")
		},
	}

	snibtest.Expect(t, invariants.Evaluate(c, consumer), snibtest.Fails, 0)
	snibtest.Expect(t, invariants.Evaluate(c, unrelated), snibtest.Passes, 0)
}

var cardOwnerPattern = regexp.MustCompile(`^(permanent|(FC|SI|RC|RM|WB|FM|RL|DR|WE|YP)[0-9]{2}):\s+\S`)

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
