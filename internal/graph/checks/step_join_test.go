package checks

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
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
bind: [{import: chainjoin}, {chain: chainjoin}]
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
		// chainjoin.expect(x).eq(a).<joinWord>().eq(b).eq(c)
		root := on("chainjoin.expect", st.Name("x"))
		s1 := st.N(syntax.Call, st.P(syntax.PartCallee, st.N(syntax.Member, st.P(syntax.PartObject, root), st.P(syntax.PartName, st.Name("eq")))), st.P(syntax.PartArguments, st.N(syntax.Argument, st.P(syntax.PartValue, st.Name("a")))))
		mid := st.N(syntax.Call, st.P(syntax.PartCallee, st.N(syntax.Member, st.P(syntax.PartObject, s1), st.P(syntax.PartName, st.Name(joinWord)))))
		s2 := st.N(syntax.Call, st.P(syntax.PartCallee, st.N(syntax.Member, st.P(syntax.PartObject, mid), st.P(syntax.PartName, st.Name("eq")))), st.P(syntax.PartArguments, st.N(syntax.Argument, st.P(syntax.PartValue, st.Name("b")))))
		return st.N(syntax.Call, st.P(syntax.PartCallee, st.N(syntax.Member, st.P(syntax.PartObject, s2), st.P(syntax.PartName, st.Name("eq")))), st.P(syntax.PartArguments, st.N(syntax.Argument, st.P(syntax.PartValue, st.Name("c")))))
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
