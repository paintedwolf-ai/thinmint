package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// TestExpectedFailureClosureReachabilityControls verifies that expected-failure
// single-call-expression arrow closures track their actual call dependencies
// without spurious coupling to genuinely independent calls or teardowns, while
// still withholding when an unknown shares a dependency, aliases an unknown
// value, or mutates a captured binding.
func TestExpectedFailureClosureReachabilityControls(t *testing.T) {
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}

	// Both calls can fail, so only what the case is about can withhold the rule.
	const failing = `
function load(x) { if (broken) { throw new Error("load"); } return x; }
function parse(x) { if (x < 0) { throw new Error("parse"); } return x; }
`
	cases := []struct {
		name     string
		file     string
		testName string
		src      string
		want     query.Truth
	}{
		{
			name:     "independent_call_does_not_block",
			file:     "ef_indep.test.ts",
			testName: "independent call",
			src: `test("independent call", () => {
  const other = makeOther();
  unrelatedHelper(other);
  expect(() => parse(load(1))).toThrow();
});
`,
			want: query.True,
		},
		{
			name:     "independent_afterEach_teardown_does_not_block",
			file:     "ef_teardown.test.ts",
			testName: "independent teardown",
			src: `afterEach(() => {
  const tmp = getScratch();
  cleanupScratch(tmp);
});
test("independent teardown", () => {
  expect(() => parse(load(1))).toThrow();
});
`,
			want: query.True,
		},
		{
			name:     "shared_dependency_withholds",
			file:     "ef_shared.test.ts",
			testName: "shared schema",
			src: `test("shared schema", () => {
  const schema = makeSchema();
  touch(schema);
  expect(() => parse(load(schema))).toThrow();
});
`,
			want: query.Unknown,
		},
		{
			name:     "unresolved_alias_mutation_withholds",
			file:     "ef_alias.test.ts",
			testName: "unresolved alias",
			src: `test("unresolved alias", (flag: boolean) => {
  const box = makeBox();
  const other = makeOther();
  const alias = flag ? box : other;
  touch(alias);
  expect(() => parse(load(box))).toThrow();
});
`,
			want: query.Unknown,
		},
		{
			name:     "captured_mutation_withholds",
			file:     "ef_capture.test.ts",
			testName: "captured mutation",
			src: `test("captured mutation", () => {
  let target = load();
  runHook(() => { target = other(); });
  expect(() => parse(load(target))).toThrow();
});
`,
			want: query.Unknown,
		},
		{
			name:     "specific_error_matcher_clears",
			file:     "ef_specific.test.ts",
			testName: "specific matcher",
			src: `test("specific matcher", () => {
  const other = makeOther();
  unrelatedHelper(other);
  expect(() => parse(load(1))).toThrow(SyntaxError);
});
`,
			want: query.False,
		},
		{
			name:     "shared_receiver_and_nested_arg_withholds",
			file:     "ef_nested_shared.test.ts",
			testName: "shared receiver and nested arg",
			src: `test("shared receiver and nested arg", () => {
  const receiver = makeReceiver();
  const seed = makeSeed();
  unrelatedHelper(seed);
  expect(() => parse(load(receiver(seed)))).toThrow();
});
`,
			want: query.Unknown,
		},
		{
			name:     "unresolved_nested_arg_expression_withholds",
			file:     "ef_nested_unmodeled.test.ts",
			testName: "unresolved nested arg",
			src: `test("unresolved nested arg", (flag: boolean) => {
  const other = makeOther();
  unrelatedHelper(other);
  const a = loadA();
  const b = loadB();
  expect(() => parse(load(flag ? a : b))).toThrow();
});
`,
			want: query.Unknown,
		},
		{
			name:     "opaque_block_closure_withholds",
			file:     "ef_opaque_block.test.ts",
			testName: "opaque block closure",
			src: `test("opaque block closure", () => {
  const other = makeOther();
  unrelatedHelper(other);
  expect(() => { parse(load(1)); }).toThrow();
});
`,
			want: query.Unknown,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			initFactTestRepo(t, map[string]string{tc.file: tc.src + failing})
			why, err := engine.ExplainRule(plan, engine.Options{}, "T626", tc.file+"::"+tc.testName)
			if err != nil {
				t.Fatalf("ExplainRule(T626, %s): %v", tc.name, err)
			}
			if len(why.Bindings) != 1 {
				t.Fatalf("%s: expected 1 check binding, got %+v", tc.name, why.Bindings)
			}
			if got := why.Bindings[0].Truth; got != tc.want {
				t.Fatalf("%s: T626 truth = %s, want %s (bindings=%+v)", tc.name, got, tc.want, why.Bindings)
			}
		})
	}
}
