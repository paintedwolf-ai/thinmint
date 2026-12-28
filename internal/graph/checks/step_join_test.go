package checks

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func TestStepJoinOrAndControls(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, sub := range []string{"checks", "lifecycle"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	table := `
framework: chainjoin
surfaces: [js]
bind: [{import: chain}, {chain: chainjoin}]
names:
  expect: {effect: step, subject: {argument: 0}, yields: chainjoin}
  eq: {effect: check, kind: equal, operands: [{expected: 0}], yields: chainjoin}
  either: {effect: step, joins: or, yields: chainjoin}
  both: {effect: step, joins: and, yields: chainjoin}
`
	if err := os.WriteFile(filepath.Join(dir, "checks", "chainjoin.yaml"), []byte(table), 0o644); err != nil {
		t.Fatal(err)
	}
	set, err := frameworks.Load(dir)
	if err != nil {
		t.Fatalf("frameworks.Load: %v", err)
	}

	buildChain := func(joinWord string) draft {
		// chain.expect(x).eq(1).<joinWord>().eq(2).eq(3)
		return then(then(then(then(on("chain.expect", st.Name("x")), "eq", num("1")), joinWord), "eq", num("2")), "eq", num("3"))
	}

	for _, tc := range []struct {
		name     string
		word     string
		wantJoin Join
	}{
		{"step_or", "either", JoinOr},
		{"step_and", "both", JoinAnd},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			file := st.File(t, st.Surface(t, "js"), "x", buildChain(tc.word))
			expr, ok := Read(Context{Program: fake{}, Set: set}, file.Root().One(syntax.PartItems))
			if !ok {
				t.Fatalf("checks.Read failed for %s chain", tc.word)
			}
			var checkSteps []Step
			for _, step := range expr.Steps {
				if step.Row != nil && step.Row.Effect == "check" {
					checkSteps = append(checkSteps, step)
				}
			}
			if len(checkSteps) != 3 {
				t.Fatalf("got %d check steps, want 3: %+v", len(checkSteps), expr.Steps)
			}
			if checkSteps[0].Joined != "" {
				t.Errorf("first check join = %q, want empty", checkSteps[0].Joined)
			}
			if checkSteps[1].Joined != tc.wantJoin {
				t.Errorf("joined check join = %q, want %q", checkSteps[1].Joined, tc.wantJoin)
			}
			if checkSteps[2].Joined != "" {
				t.Errorf("following check join = %q, want empty (independent)", checkSteps[2].Joined)
			}
		})
	}
}

func TestChaiDeepEqualComparesStructuredDeep(t *testing.T) {
	t.Parallel()
	surface, ok := language.ForPath("x.test.js")
	if !ok {
		t.Fatal("missing js surface")
	}
	src := `import { expect } from "chai";
test("x", () => {
  const got = [1, 2];
  expect(got).to.equal([1, 2]);
  expect(got).to.deep.equal([1, 2]);
});
`
	tree, err := syntax.Parse("x.test.js", surface, []byte(src))
	if err != nil {
		t.Fatalf("syntax.Parse: %v", err)
	}
	set := frameworks.Builtin()
	prog := resolve.New([]*syntax.Tree{tree}, nil, set, nil)
	ctx := Context{Program: prog, Set: set}

	var checkSteps []Step
	var walk func(syntax.Node)
	walk = func(n syntax.Node) {
		if !n.Valid() {
			return
		}
		if n.Kind() == syntax.Call {
			if expr, ok := Read(ctx, n); ok {
				found := false
				for _, step := range expr.Steps {
					if step.Row != nil && step.Row.Effect == "check" {
						checkSteps = append(checkSteps, step)
						found = true
					}
				}
				if found {
					return
				}
			}
		}
		for _, c := range n.Children() {
			walk(c)
		}
	}
	walk(tree.Root())

	if len(checkSteps) != 2 {
		t.Fatalf("got %d resolved chai check steps, want 2: %+v", len(checkSteps), checkSteps)
	}
	plain, deep := checkSteps[0], checkSteps[1]
	if plain.Kind != frameworks.Equal || deep.Kind != frameworks.Equal {
		t.Fatalf("expected equal checks, got plain=%q deep=%q", plain.Kind, deep.Kind)
	}
	if slices.Contains(plain.Compares, frameworks.Comparison("deep")) || slices.Contains(plain.Compares, frameworks.Comparison("same_type")) {
		t.Errorf("plain equal unexpectedly carried deep/same_type compares: %v", plain.Compares)
	}
	if !slices.Contains(deep.Compares, frameworks.Comparison("deep")) {
		t.Errorf("deep.equal missing structured deep comparison: %v", deep.Compares)
	}
	if !slices.Contains(deep.Compares, frameworks.Comparison("same_type")) {
		t.Errorf("deep.equal missing structured same_type comparison: %v", deep.Compares)
	}
}
