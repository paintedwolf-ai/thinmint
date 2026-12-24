package architecture_test

import (
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/architecture"
)

func TestValueFactWriters(t *testing.T) {
	rule := snibtest.Rule(t, architecture.Family, "value-fact-writers")
	for _, tc := range []struct {
		name, target string
		want         snibtest.Outcome
	}{
		{"promoted assignment", "v", snibtest.Passes},
		{"unrelated field", "other", snibtest.Violates},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := snibtest.Fixture(t, invariants.Layout, "", map[string]string{
				"internal/graph/model.go": `package graph
type ValueSemantics struct{ Known bool }
type ValueMutation struct{ Live, Saved bool }
type Value struct{ ValueSemantics; ValueMutation; Label string }
`,
				"internal/graph/model_test.go": `package graph
func setForTest(v *Value) { v.Saved = true }
`,
				"internal/lower/value.go": `package lower
import "example.com/fixture/internal/graph"
type local struct{ Saved bool }
func put(other *local) bool {
	v := graph.Value{Label: "id", ValueSemantics: graph.ValueSemantics{Known: true}}
	v.Live, ` + tc.target + `.Saved = true, false
	return v.Saved
}
`,
			})
			defer c.Close()
			result := invariants.Evaluate(c, rule)
			snibtest.Expect(t, result, tc.want, 1)
			if tc.want == snibtest.Violates {
				snibtest.ExpectSite(t, result.Violations, "internal/graph/model.go", 3, "ValueMutation.Saved")
			}
		})
	}
}
