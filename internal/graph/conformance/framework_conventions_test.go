package conformance_test

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func lowerSingleFile(t *testing.T, path, src string) []*graph.Test {
	t.Helper()
	surface, ok := language.ForPath(path)
	if !ok {
		t.Fatalf("no surface for %s", path)
	}
	tree, err := syntax.Parse(path, surface, []byte(src))
	if err != nil || len(tree.Losses()) != 0 {
		t.Fatalf("parse %s: err=%v losses=%d", path, err, len(tree.Losses()))
	}
	set := frameworks.Builtin()
	prog := resolve.New([]*syntax.Tree{tree}, nil, set, nil)
	tests, open, err := lower.New(prog, set, nil).File(tree, graph.FileLimit)
	if err != nil || len(open) != 0 {
		t.Fatalf("lower %s: err=%v open=%v", path, err, open)
	}
	return tests
}

func readTopLevelChecks(t *testing.T, path, src string, known checks.Known) (*syntax.Tree, []checks.Step) {
	t.Helper()
	surface, ok := language.ForPath(path)
	if !ok {
		t.Fatalf("no surface for %s", path)
	}
	tree, err := syntax.Parse(path, surface, []byte(src))
	if err != nil || len(tree.Losses()) != 0 {
		t.Fatalf("parse %s: err=%v losses=%d", path, err, len(tree.Losses()))
	}
	set := frameworks.Builtin()
	prog := resolve.New([]*syntax.Tree{tree}, nil, set, nil)
	ctx := checks.Context{Program: prog, Set: set, Known: known}
	var out []checks.Step
	var walk func(syntax.Node)
	walk = func(n syntax.Node) {
		if n.Kind() == syntax.Call {
			if expr, ok := checks.Read(ctx, n); ok && len(expr.Gaps) == 0 {
				for _, step := range expr.Steps {
					if step.Row.Effect == "check" {
						out = append(out, step)
					}
				}
				return
			}
		}
		for _, c := range n.Children() {
			walk(c)
		}
	}
	walk(tree.Root())
	return tree, out
}

func operandTextByRole(tree *syntax.Tree, step checks.Step, role frameworks.Role) []string {
	var out []string
	for _, op := range step.Operands {
		if op.Role == role && op.Node.Valid() {
			out = append(out, tree.Source(op.Node.Span()))
		}
	}
	return out
}

func TestVitestWaitUntilExclusionVsWaitFor(t *testing.T) {
	t.Parallel()
	waitForTests := lowerSingleFile(t, "wait.test.ts", `import { test, expect, vi } from 'vitest'
test('waits for assertion', async () => {
  await vi.waitFor(() => { expect(1).toBe(1) })
})
`)
	if len(waitForTests) != 1 || len(waitForTests[0].Checks) == 0 {
		t.Fatalf("vi.waitFor should produce modeled checks, got tests=%d", len(waitForTests))
	}

	waitUntilTests := lowerSingleFile(t, "wait.test.ts", `import { test, vi } from 'vitest'
test('polls for truthy value', async () => {
  await vi.waitUntil(() => true)
})
`)
	if len(waitUntilTests) != 1 || len(waitUntilTests[0].Checks) != 0 {
		t.Fatalf("vi.waitUntil must not be misattributed as a check, got tests=%d checks=%d", len(waitUntilTests), len(waitUntilTests[0].Checks))
	}
}

func TestTapeThrowsOverloadOperandPositions(t *testing.T) {
	t.Parallel()
	src := `import test from 'tape'
test('throws overloads', (t) => {
  t.throws(fn, 'two arg msg')
  t.doesNotThrow(fn, 'two arg ok')
  t.throws(fn, 'four arg msg', ignoredArg, { realExtra: 1 })
  t.doesNotThrow(fn, 'four arg ok', ignoredOkArg, { realExtra: 2 })
  t.throws(fn, TypeError, 'type msg', { extra: 2 })
  t.throws(fn, /boom/, 're msg', { extra: 3 })
})
`
	known := func(n syntax.Node) (checks.Held, bool) {
		if n.Kind() == syntax.Name && n.Tree().Source(n.Span()) == "t" {
			return checks.Held{Identity: *resolve.Provided("tape.Test")}, true
		}
		return checks.Held{}, false
	}
	tree, found := readTopLevelChecks(t, "throws.test.js", src, known)
	if len(found) != 6 {
		t.Fatalf("got %d tape checks, want 6", len(found))
	}
	nodeText := func(n syntax.Node) string {
		if !n.Valid() {
			return ""
		}
		return tree.Source(n.Span())
	}

	// 1-2. Ordinary 2-arg text overloads: message at arg 1, no extra arguments, no gaps.
	for i, wantMsg := range []string{"'two arg msg'", "'two arg ok'"} {
		c := found[i]
		if nodeText(c.Subject.Node) != "fn" || !slices.Equal(operandTextByRole(tree, c, frameworks.AsMessage), []string{wantMsg}) ||
			len(operandTextByRole(tree, c, frameworks.AsFailure)) != 0 || len(operandTextByRole(tree, c, frameworks.AsExpected)) != 0 ||
			len(operandTextByRole(tree, c, frameworks.AsArguments)) != 0 || len(c.Gaps) != 0 {
			t.Errorf("2-arg text[%d] mismatch: subject=%q msg=%v args=%v gaps=%+v", i, nodeText(c.Subject.Node),
				operandTextByRole(tree, c, frameworks.AsMessage), operandTextByRole(tree, c, frameworks.AsArguments), c.Gaps)
		}
	}

	// 3-4. 4-arg text overloads: message at arg 1, ignored arg 2 excluded from AsArguments,
	// real extra at arg 3 (matching tape 5.11.0 lib/test.js).
	for i, want := range []struct{ msg, ignored, extra string }{
		{"'four arg msg'", "ignoredArg", "{ realExtra: 1 }"},
		{"'four arg ok'", "ignoredOkArg", "{ realExtra: 2 }"},
	} {
		c := found[2+i]
		if nodeText(c.Subject.Node) != "fn" || !slices.Equal(operandTextByRole(tree, c, frameworks.AsMessage), []string{want.msg}) ||
			len(operandTextByRole(tree, c, frameworks.AsFailure)) != 0 || len(operandTextByRole(tree, c, frameworks.AsExpected)) != 0 ||
			!slices.Equal(operandTextByRole(tree, c, frameworks.AsArguments), []string{want.extra}) {
			t.Errorf("4-arg text[%d] mismatch: subject=%q msg=%v args=%v", i, nodeText(c.Subject.Node),
				operandTextByRole(tree, c, frameworks.AsMessage), operandTextByRole(tree, c, frameworks.AsArguments))
		}
		if len(c.Gaps) != 1 || nodeText(c.Gaps[0].At) != want.ignored {
			t.Errorf("4-arg text[%d] gaps = %+v, want 1 gap at %q", i, c.Gaps, want.ignored)
		}
	}

	// 5-6. Class and regex contrasts: failure/expected at arg 1, message at arg 2, extra at arg 3, 0 gaps.
	cClass := found[4]
	if nodeText(cClass.Subject.Node) != "fn" || !slices.Equal(operandTextByRole(tree, cClass, frameworks.AsFailure), []string{"TypeError"}) ||
		!slices.Equal(operandTextByRole(tree, cClass, frameworks.AsMessage), []string{"'type msg'"}) ||
		!slices.Equal(operandTextByRole(tree, cClass, frameworks.AsArguments), []string{"{ extra: 2 }"}) || len(cClass.Gaps) != 0 {
		t.Errorf("class overload mismatch: fail=%v msg=%v args=%v gaps=%+v",
			operandTextByRole(tree, cClass, frameworks.AsFailure), operandTextByRole(tree, cClass, frameworks.AsMessage),
			operandTextByRole(tree, cClass, frameworks.AsArguments), cClass.Gaps)
	}
	cRegex := found[5]
	if cRegex.Kind != frameworks.Pattern || nodeText(cRegex.Subject.Node) != "fn" ||
		!slices.Equal(operandTextByRole(tree, cRegex, frameworks.AsExpected), []string{"/boom/"}) ||
		!slices.Equal(operandTextByRole(tree, cRegex, frameworks.AsMessage), []string{"'re msg'"}) ||
		!slices.Equal(operandTextByRole(tree, cRegex, frameworks.AsArguments), []string{"{ extra: 3 }"}) || len(cRegex.Gaps) != 0 {
		t.Errorf("regex overload mismatch: kind=%v exp=%v msg=%v args=%v gaps=%+v", cRegex.Kind,
			operandTextByRole(tree, cRegex, frameworks.AsExpected), operandTextByRole(tree, cRegex, frameworks.AsMessage),
			operandTextByRole(tree, cRegex, frameworks.AsArguments), cRegex.Gaps)
	}

	// Source-order evaluation, single-evaluation, actual gap anchor, and abrupt
	// argument completion for both t.throws and t.doesNotThrow.
	for _, tc := range []struct {
		name   string
		method string
		cbBody string
	}{
		{"throws", "throws", "cbOp(); throw new Error('e')"},
		{"doesNotThrow", "doesNotThrow", "cbOp()"},
	} {
		t.Run(tc.name+"_source_order_and_gap_anchor", func(t *testing.T) {
			t.Parallel()
			src := `import test from 'tape'
import { ignoredOp, extraOp, cbOp } from './prod'
test('source order', (t) => {
  t.` + tc.method + `(
    () => { ` + tc.cbBody + ` },
    'msg',
    ignoredOp(),
    extraOp(),
  )
})
`
			tests := lowerSingleFile(t, "throws_order_"+tc.name+".test.js", src)
			if len(tests) != 1 || len(tests[0].Checks) == 0 {
				t.Fatalf("expected lowered tape check, got tests=%d", len(tests))
			}
			wantOps := []string{"ignoredOp", "extraOp", "cbOp"}
			var testOps []string
			for _, op := range tests[0].Operations {
				switch op.Name {
				case "ignoredOp", "extraOp", "cbOp":
					testOps = append(testOps, op.Name)
				}
			}
			if !slices.Equal(testOps, wantOps) {
				t.Errorf("%s test-wide operation order = %v, want %v", tc.method, testOps, wantOps)
			}
			if len(tests[0].Paths) == 0 {
				t.Fatalf("%s expected at least one lowered path", tc.method)
			}
			for pi, p := range tests[0].Paths {
				var pathOps []string
				for _, op := range p.Operations {
					switch op.Name {
					case "ignoredOp", "extraOp", "cbOp":
						pathOps = append(pathOps, op.Name)
					}
				}
				if !slices.Equal(pathOps, wantOps) {
					t.Errorf("%s path[%d] operation order = %v, want %v", tc.method, pi, pathOps, wantOps)
				}
			}
			// Verify the actual lowered gap consequence (distinct from external-call
			// unknowns for ignoredOp/extraOp/cbOp):
			// - throws: fits() returns perhaps on len(s.Gaps) > 0, emitting a call-site
			//   uncertainty at line 4 with Call == nil.
			// - doesNotThrow: extent sets the check's Kind to "condition".
			if tc.method == "throws" {
				sawGapUnknown := false
				for _, u := range tests[0].Unknowns {
					if u.Site.Line == 4 && u.Call == nil {
						sawGapUnknown = true
					}
				}
				if !sawGapUnknown {
					t.Errorf("throws with unclaimed ignored arg: expected call-site gap unknown at line 4 (Call==nil), got %+v", tests[0].Unknowns)
				}
			}
			if tc.method == "doesNotThrow" && tests[0].Checks[0].Kind != "condition" {
				t.Errorf("doesNotThrow with unclaimed ignored arg: Kind=%q, want \"condition\"", tests[0].Checks[0].Kind)
			}
		})

		t.Run(tc.name+"_abrupt_ignored_arg_prevents_extra_and_callback", func(t *testing.T) {
			t.Parallel()
			src := `import test from 'tape'
import { beforeAbortOp, extraOp, cbOp } from './prod'
function abortArg() { beforeAbortOp(); throw new Error('arg2') }
test('abrupt arg', (t) => {
  t.` + tc.method + `(
    () => { ` + tc.cbBody + ` },
    'msg',
    abortArg(),
    extraOp(),
  )
})
`
			tests := lowerSingleFile(t, "throws_abrupt_"+tc.name+".test.js", src)
			if len(tests) != 1 || len(tests[0].Paths) == 0 {
				t.Fatalf("expected 1 test with reachable paths, got tests=%d paths=%d", len(tests), len(tests[0].Paths))
			}
			sawAbrupt := false
			for pi, p := range tests[0].Paths {
				beforeCount := 0
				for _, op := range p.Operations {
					if op.Name == "beforeAbortOp" {
						beforeCount++
					}
					if op.Name == "extraOp" || op.Name == "cbOp" {
						t.Errorf("%s abrupt arg 2 must prevent %s from running on path[%d]", tc.method, op.Name, pi)
					}
				}
				if beforeCount != 1 {
					t.Errorf("%s path[%d] beforeAbortOp count = %d, want 1", tc.method, pi, beforeCount)
				}
				if len(p.Checks) != 0 {
					t.Errorf("%s abrupt arg 2 must not emit on-path check on path[%d], got %d", tc.method, pi, len(p.Checks))
				}
				if !tests[0].IsPathSuccessful(p) {
					for _, e := range p.Exits {
						if (e.Kind == "throw" || e.Kind == "fail") && !e.Caught {
							sawAbrupt = true
						}
					}
				}
			}
			if !sawAbrupt {
				t.Errorf("%s expected at least one reachable path with an uncaught abrupt exit", tc.method)
			}
		})
	}
}

func TestChaiOrderedDeepAndIncludeSemantics(t *testing.T) {
	t.Parallel()
	const (
		cmpDeep    frameworks.Comparison = "deep"
		cmpInOrder frameworks.Comparison = "in_order"
	)
	findChaiChecks := func(t *testing.T, expr string) []checks.Step {
		t.Helper()
		src := "import { expect } from 'chai'\nfunction f(xs) {\n  " + expr + "\n}\n"
		_, found := readTopLevelChecks(t, "ordered.test.js", src, nil)
		return found
	}

	// Shallow ordered.members preserves shallow equality + in_order (not deep).
	shallow := findChaiChecks(t, "expect(xs).to.have.ordered.members([1, 2])")
	if len(shallow) != 1 || shallow[0].Kind != frameworks.Equal ||
		!slices.Contains(shallow[0].Compares, cmpInOrder) ||
		slices.Contains(shallow[0].Compares, cmpDeep) {
		t.Fatalf("ordered.members: got %+v, want shallow equal+in_order", shallow)
	}

	// Both ordered.deep.members and deep.ordered.members preserve deep + in_order equality.
	for _, expr := range []string{
		"expect(xs).to.have.ordered.deep.members([{ a: 1 }])",
		"expect(xs).to.have.deep.ordered.members([{ a: 1 }])",
	} {
		deepOrdered := findChaiChecks(t, expr)
		if len(deepOrdered) != 1 || deepOrdered[0].Kind != frameworks.Equal ||
			!slices.Contains(deepOrdered[0].Compares, cmpDeep) ||
			!slices.Contains(deepOrdered[0].Compares, cmpInOrder) {
			t.Fatalf("%s: got %+v, want deep+in_order equal", expr, deepOrdered)
		}
	}

	// Ordered prefix inclusion is explicitly excluded (must not be conflated with unordered superset or exact equal).
	for _, expr := range []string{
		"expect(xs).to.include.ordered.members([1, 2])",
		"expect(xs).to.have.ordered.include.members([1, 2])",
	} {
		if got := findChaiChecks(t, expr); len(got) != 0 {
			t.Fatalf("%s must stay excluded, got %+v", expr, got)
		}
	}

	// Unordered include.members control remains superset without in_order.
	inc := findChaiChecks(t, "expect(xs).to.include.members([1, 2])")
	if len(inc) != 1 || inc[0].Kind != frameworks.Superset || slices.Contains(inc[0].Compares, cmpInOrder) {
		t.Fatalf("include.members control: got %+v, want unordered superset", inc)
	}
}

func TestTestifySuiteHookPhaseOrderingAndPermutations(t *testing.T) {
	t.Parallel()
	suiteHead := `package sample

import "github.com/stretchr/testify/suite"

type SampleSuite struct {
	suite.Suite
	v int
}
`
	setupMethod := `func (s *SampleSuite) SetupTest() { s.v = 1 }`
	beforeMethod := `func (s *SampleSuite) BeforeTest(suiteName, testName string) { s.v = 2 }`
	afterMethod := `func (s *SampleSuite) AfterTest(suiteName, testName string) { s.v = 3 }`
	teardownMethod := `func (s *SampleSuite) TearDownTest() { s.v = 4 }`
	testMethod := `func (s *SampleSuite) TestValue() { s.Equal(2, s.v) }`

	for name, body := range map[string]string{
		"BeforeTest_before_SetupTest_and_TearDownTest_before_AfterTest": suiteHead + "\n" +
			beforeMethod + "\n" + setupMethod + "\n" + teardownMethod + "\n" + afterMethod + "\n" + testMethod + "\n",
		"canonical_declaration_order": suiteHead + "\n" +
			setupMethod + "\n" + beforeMethod + "\n" + afterMethod + "\n" + teardownMethod + "\n" + testMethod + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			surface, _ := language.ForPath("sample_test.go")
			tree, err := syntax.Parse("sample_test.go", surface, []byte(body))
			if err != nil || len(tree.Losses()) != 0 {
				t.Fatalf("parse: err=%v losses=%d", err, len(tree.Losses()))
			}
			set := frameworks.Builtin()
			prog := resolve.New([]*syntax.Tree{tree}, nil, set, nil)
			discovered, open, err := lifecycle.New(prog, set, nil).Discover(tree)
			if err != nil || len(open) != 0 || len(discovered) != 1 {
				t.Fatalf("Discover: err=%v open=%v tests=%d", err, open, len(discovered))
			}
			beforeNames := hookNames(discovered[0].Before)
			if !slices.Equal(beforeNames, []string{"SetupTest", "BeforeTest"}) {
				t.Errorf("Before hooks = %v, want [SetupTest BeforeTest]", beforeNames)
			}
			afterNames := hookNames(discovered[0].After)
			if !slices.Equal(afterNames, []string{"AfterTest", "TearDownTest"}) {
				t.Errorf("After hooks = %v, want [AfterTest TearDownTest]", afterNames)
			}

			tests := lowerSingleFile(t, "sample_test.go", body)
			if len(tests) != 1 || len(tests[0].Checks) != 1 || len(tests[0].Checks[0].Operands) != 2 {
				t.Fatalf("unexpected lowered tests=%d checks=%d operands=%v",
					len(tests), len(tests[0].Checks), func() int {
						if len(tests) == 1 && len(tests[0].Checks) > 0 {
							return len(tests[0].Checks[0].Operands)
						}
						return -1
					}())
			}
			if got := tests[0].Checks[0].Operands[0].Raw; got != "2" {
				t.Errorf("lowered s.v in TestValue = %q (op1=%q), want \"2\" (BeforeTest after SetupTest)", got, tests[0].Checks[0].Operands[1].Raw)
			}
		})
	}

	// Equal-order control: two order: written beforeEach hooks preserve declaration order.
	t.Run("equal_order_written_hooks_preserve_declaration_order", func(t *testing.T) {
		t.Parallel()
		src := `import { test, expect, beforeEach } from 'vitest'
let v = 0
beforeEach(() => { v = 1 })
beforeEach(() => { v = 2 })
test('sees second beforeEach', () => {
  expect(v).toBe(2)
})
`
		tests := lowerSingleFile(t, "order.test.ts", src)
		if len(tests) != 1 || len(tests[0].Checks) != 1 || len(tests[0].Checks[0].Operands) != 2 {
			t.Fatalf("unexpected lowered checks: %+v", tests)
		}
		if got := tests[0].Checks[0].Operands[0].Raw; got != "2" {
			t.Errorf("lowered v after two written beforeEach hooks = %q, want \"2\"", got)
		}
	})
}

func hookNames(hooks []lifecycle.Hook) []string {
	out := make([]string, 0, len(hooks))
	for _, h := range hooks {
		name := h.Body.Attr(syntax.AttrName)
		if name == "" && h.Body.Parent().Valid() {
			name = h.Body.Parent().Attr(syntax.AttrName)
		}
		out = append(out, name)
	}
	return out
}
