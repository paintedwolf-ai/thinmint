package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestTF15SnapshotExpectations(t *testing.T) {
	t.Run("rewritten snapshot under --changed sets expectation rewritten", func(t *testing.T) {
		base := map[string]string{
			"ui.test.ts":                    "test('snap', () => {\n  expect(render()).toMatchSnapshot();\n});\n",
			"__snapshots__/ui.test.ts.snap": "exports[`snap 1`] = `\"v1\"`;\n",
		}
		working := map[string]string{
			"ui.test.ts":                    "test('snap', () => {\n  expect(render()).toMatchSnapshot();\n});\n",
			"__snapshots__/ui.test.ts.snap": "exports[`snap 1`] = `\"v2\"`;\n",
		}
		r := scanRevisionExact(t, base, working, engine.Options{Base: "HEAD", Severity: "low", Diagnostics: true})
		if len(r.Diagnostics) != 1 || r.Diagnostics[0].Test != "snap" || r.Diagnostics[0].Change != "expectation rewritten" {
			t.Fatalf("unexpected snapshot attribution: %+v", r.Diagnostics)
		}
	})
}
