package main

import (
	"testing"
)

func TestTF15SnapshotExpectations(t *testing.T) {
	t.Run("untracked snapshot reports T655", func(t *testing.T) {
		r := lossScan(t, nil, map[string]string{
			"ui.test.ts": "test('snap', () => {\n  expect(render()).toMatchSnapshot();\n});\n",
		})
		if !hasRule(r, "T655") {
			t.Fatalf("expected T655 for untracked snapshot, got groups=%d", len(r.Groups))
		}
	})

	t.Run("tracked snapshot clears T655", func(t *testing.T) {
		r := lossScan(t, nil, map[string]string{
			"ui.test.ts":                    "test('snap', () => {\n  expect(render()).toMatchSnapshot();\n});\n",
			"__snapshots__/ui.test.ts.snap": "exports[`snap 1`] = `\"ok\"`;\n",
		})
		if hasRule(r, "T655") {
			t.Fatalf("tracked snapshot must not report T655, got groups=%+v", r.Groups)
		}
	})

	t.Run("inline snapshot clears T655", func(t *testing.T) {
		r := lossScan(t, nil, map[string]string{
			"ui.test.ts": "test('inline', () => {\n  expect(render()).toMatchInlineSnapshot(`\"ok\"`);\n});\n",
		})
		if hasRule(r, "T655") {
			t.Fatalf("inline snapshot must not report T655, got groups=%+v", r.Groups)
		}
	})

	t.Run("rewritten snapshot under --changed sets expectation rewritten", func(t *testing.T) {
		base := map[string]string{
			"ui.test.ts":                    "test('snap', () => {\n  expect(render()).toMatchSnapshot();\n});\n",
			"__snapshots__/ui.test.ts.snap": "exports[`snap 1`] = `\"v1\"`;\n",
		}
		working := map[string]string{
			"ui.test.ts":                    "test('snap', () => {\n  expect(render()).toMatchSnapshot();\n});\n",
			"__snapshots__/ui.test.ts.snap": "exports[`snap 1`] = `\"v2\"`;\n",
		}
		r := scanRevisions(t, base, working)
		found := false
		for _, u := range r.Breakdown().Affected {
			if u.Change == "expectation rewritten" {
				found = true
			}
		}
		for _, g := range r.Groups {
			if g.Change == "expectation rewritten" {
				found = true
			}
		}
		for _, u := range r.Inventory {
			if u.Change == "expectation rewritten" {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected 'expectation rewritten' change reason on rewritten snapshot (inventory=%+v)", r.Inventory)
		}
	})
}
