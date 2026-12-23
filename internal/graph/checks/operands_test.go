package checks

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// TestEveryOperandIsFoundOrMissed reads calls that lack what a row states, for each
// role and each place but the receiver, which every call here has. A check without the
// operand says so with a gap, unless the call plainly has none and means the same
// without it.
func TestEveryOperandIsFoundOrMissed(t *testing.T) {
	t.Parallel()
	means := []string{"message", "tolerance", "limit", "failure", "arguments", "count", "member"} // the same without it
	places := map[string]bool{                                                                    // whether a call plainly has none
		"{argument: 5}": true, "{argument: late}": true, "{argument: 5, member: m}": true, "{rest: 5}": true, "labeled": true, "{link: late}": true,
		"block": false, "stream": false, "assigned": false, "replaced": false, "{type_argument: 0}": false,
	}
	for _, role := range frameworks.Role("").Values() {
		read := 0
		for place, plain := range places {
			set := oneRow(t, role, place)
			if set == nil {
				continue
			}
			read++
			for call, source := range map[string]draft{
				"nothing there":     on("call.w", st.Name("x")),
				"a spread there":    on("call.w", st.Name("x"), st.N(syntax.Argument, st.A(syntax.AttrSpread, "list"), st.P(syntax.PartValue, st.Name("xs")))),
				"a spread of names": on("call.w", st.Name("x"), st.N(syntax.Argument, st.A(syntax.AttrSpread, "map"), st.P(syntax.PartValue, st.Name("xs")))),
			} {
				e, ok := Read(Context{Program: fake{}, Set: set}, st.File(t, st.Surface(t, "js"), "x", source).Root().One(syntax.PartItems))
				if !ok || len(e.Steps) != 1 {
					t.Errorf("%s at %s, %s: not read: %v %+v", role, place, call, ok, e)
					continue
				}
				want := role != "message" && (!plain || !slices.Contains(means, role)) || call != "nothing there"
				if gap := len(e.Steps[0].Gaps) > 0; gap != want {
					t.Errorf("%s at %s, %s: gaps %v, want %v", role, place, call, e.Steps[0].Gaps, want)
				}
			}
		}
		if read < 5 && role != "member" { // only a label names a member
			t.Errorf("the tables take a %s at only %d places", role, read)
		}
	}
}

// oneRow gives the row w with one operand, or nil if a table cannot say it.
func oneRow(t *testing.T, role, place string) *frameworks.Set {
	t.Helper()
	states, first := "effect: check, kind: equal, subject: {argument: 0}", ""
	switch role {
	case "result":
		states = "effect: step, sets: value, subject: {argument: 0}"
	case "member":
		states, first = "effect: double", "{message: 0}, "
	case "count", "position":
		states = "effect: check, kind: interaction, subject: {argument: 0}"
	case "condition":
		states, first = "effect: skip, failure: end_test, skip_when: \"true\"", "{message: 0}, "
	case "handler":
		states, first = "effect: protects", "{message: 0}, "
	}
	dir := t.TempDir()
	for _, d := range []string{"checks", "lifecycle"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	text := fmt.Sprintf("framework: word\nsurfaces: [js]\nbind: [{import: call}]\nnames:\n  w: {%s, operands: [%s{%s: %s}]}\n", states, first, role, place)
	if err := os.WriteFile(filepath.Join(dir, "checks", "word.yaml"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	set, err := frameworks.Load(dir)
	if err != nil {
		t.Logf("%s at %s: %v", role, place, err)
		return nil
	}
	return set
}
