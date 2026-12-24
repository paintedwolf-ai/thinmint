package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// A closure defined before a result can read it when a later check calls it.
// Replaying the input is settled only when no such reader remains.
func TestInputReplayAccountsForEarlierClosures(t *testing.T) {
	plan, err := query.Compile([]query.Source{{Name: "replay.yaml", Data: []byte(`schema: thinmint.rules/v1
rules:
- id: XReplay
  title: Input replay probe
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: item
    where:
      all:
      - fact: [check_operator, item, contains]
      - fact: [consistent, test, item.subject, item.expected]
  witness: typed_value
  risk: Probe only.
  advice: Probe only.
`)}}, engine.Registry())
	if err != nil {
		t.Fatal(err)
	}
	py := func(body string) map[string]string {
		return map[string]string{"test_case.py": "def test_case():\n" + body}
	}
	ts := func(body string) map[string]string {
		return map[string]string{"case.test.ts": "test('case', () => {\n" + body + "});\n"}
	}
	cases := []struct {
		name  string
		files map[string]string
		want  query.Truth
	}{
		{"py no other reader", py(`    out = emit("alpha")
    assert "alpha" in out
    assert parse(2) == 4
`), query.True},
		{"py uncalled nested function", py(`    def unrelated():
        return 1
    out = emit("alpha")
    assert "alpha" in out
    assert parse(2) == 4
`), query.True},
		{"py direct check rejects the input", py(`    out = emit("alpha")
    assert "alpha" in out
    assert out == "alpha!"
`), query.False},
		{"py nested function reads the result", py(`    def read_out():
        return out
    out = emit("alpha")
    assert "alpha" in out
    assert read_out() == "alpha!"
`), query.False},
		{"ts no other reader", ts(`  const out = emit("alpha");
  expect(out).toContain("alpha");
  expect(parse(2)).toBe(4);
`), query.True},
		{"ts direct check rejects the input", ts(`  const out = emit("alpha");
  expect(out).toContain("alpha");
  expect(out).toBe("alpha!");
`), query.False},
		{"ts arrow function reads the result", ts(`  let out = "";
  const read = () => out;
  out = emit("alpha");
  expect(out).toContain("alpha");
  expect(read()).toBe("alpha!");
`), query.Unknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scanRevisions(t, tc.files, tc.files)
			o := engine.Options{Severity: "low", Workers: 1}
			rep, err := engine.Scan(plan, o)
			if err != nil {
				t.Fatal(err)
			}
			if _, isTS := tc.files["case.test.ts"]; isTS {
				if rep.Run.Tests != 0 || hasRule(rep, "XReplay") {
					t.Errorf("expected 0 tests and 0 findings for TypeScript, got tests=%d groups=%d", rep.Run.Tests, len(rep.Groups))
				}
				requireUnsupportedSurfaces(t, rep.Run.Unsupported, "ts")
				return
			}
			requireUnsupportedSurfaces(t, rep.Run.Unsupported)
			if got := hasRule(rep, "XReplay"); got != (tc.want == query.True) {
				t.Errorf("finding reported = %v for a replay that should be %s", got, tc.want)
			}
			target := "test_case.py::test_case"
			if _, ok := tc.files["case.test.ts"]; ok {
				target = "case.test.ts::case"
			}
			exp, err := engine.ExplainRule(plan, o, "XReplay", target)
			if err != nil {
				t.Fatal(err)
			}
			var got []query.Truth
			for _, b := range exp.Bindings {
				got = append(got, b.Truth)
			}
			if !slices.Contains(got, tc.want) {
				t.Errorf("binding truths = %v, want one %s", got, tc.want)
			}
		})
	}
}
