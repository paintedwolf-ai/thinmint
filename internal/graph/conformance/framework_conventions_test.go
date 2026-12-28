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
  t.throws(fn, 'boom msg', { extra: 1 })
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
	if len(found) != 3 {
		t.Fatalf("got %d tape.throws checks, want 3", len(found))
	}
	nodeText := func(n syntax.Node) string {
		if !n.Valid() {
			return ""
		}
		return tree.Source(n.Span())
	}

	// 1. Text overload: (fn, message, extra) -> message at arg 1, extra at arg 2, no failure/expected.
	cText := found[0]
	if nodeText(cText.Subject.Node) != "fn" ||
		!slices.Equal(operandTextByRole(tree, cText, frameworks.AsMessage), []string{"'boom msg'"}) ||
		len(operandTextByRole(tree, cText, frameworks.AsFailure)) != 0 ||
		len(operandTextByRole(tree, cText, frameworks.AsExpected)) != 0 ||
		!slices.Equal(operandTextByRole(tree, cText, frameworks.AsArguments), []string{"{ extra: 1 }"}) {
		t.Errorf("text overload mismatch: subject=%q msg=%v fail=%v exp=%v args=%v",
			nodeText(cText.Subject.Node),
			operandTextByRole(tree, cText, frameworks.AsMessage),
			operandTextByRole(tree, cText, frameworks.AsFailure),
			operandTextByRole(tree, cText, frameworks.AsExpected),
			operandTextByRole(tree, cText, frameworks.AsArguments))
	}

	// 2. Class overload: (fn, TypeError, message, extra) -> failure at arg 1, message at arg 2, extra at arg 3.
	cClass := found[1]
	if nodeText(cClass.Subject.Node) != "fn" ||
		!slices.Equal(operandTextByRole(tree, cClass, frameworks.AsFailure), []string{"TypeError"}) ||
		!slices.Equal(operandTextByRole(tree, cClass, frameworks.AsMessage), []string{"'type msg'"}) ||
		!slices.Equal(operandTextByRole(tree, cClass, frameworks.AsArguments), []string{"{ extra: 2 }"}) {
		t.Errorf("class overload mismatch: subject=%q fail=%v msg=%v args=%v",
			nodeText(cClass.Subject.Node),
			operandTextByRole(tree, cClass, frameworks.AsFailure),
			operandTextByRole(tree, cClass, frameworks.AsMessage),
			operandTextByRole(tree, cClass, frameworks.AsArguments))
	}

	// 3. Regex/pattern overload: (fn, /boom/, message, extra) -> expected at arg 1, message at arg 2, extra at arg 3.
	cRegex := found[2]
	if cRegex.Kind != frameworks.Pattern ||
		nodeText(cRegex.Subject.Node) != "fn" ||
		!slices.Equal(operandTextByRole(tree, cRegex, frameworks.AsExpected), []string{"/boom/"}) ||
		!slices.Equal(operandTextByRole(tree, cRegex, frameworks.AsMessage), []string{"'re msg'"}) ||
		!slices.Equal(operandTextByRole(tree, cRegex, frameworks.AsArguments), []string{"{ extra: 3 }"}) {
		t.Errorf("regex overload mismatch: kind=%v subject=%q exp=%v msg=%v args=%v",
			cRegex.Kind,
			nodeText(cRegex.Subject.Node),
			operandTextByRole(tree, cRegex, frameworks.AsExpected),
			operandTextByRole(tree, cRegex, frameworks.AsMessage),
			operandTextByRole(tree, cRegex, frameworks.AsArguments))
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
