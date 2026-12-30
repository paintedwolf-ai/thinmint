package invariants_test

import (
	"os"
	"regexp"
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/architecture"
	"github.com/paintedwolf-ai/thinmint/test/invariants/readonly"
)

var families = []invariants.Family{
	readonly.Family,
	architecture.Family,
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
