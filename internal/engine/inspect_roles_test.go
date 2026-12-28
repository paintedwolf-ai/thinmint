package engine

import (
	"os"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func trackInspectionFile(t *testing.T, file, src string) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	testgit.IsolateProcess(t)
	if err := os.WriteFile(file, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", file},
		{"commit", "-qm", "base"},
	} {
		testgit.Run(t, dir, args...)
	}
}

func TestInspectFactsLoopParameterRoles(t *testing.T) {
	const file = "pair_test.go"
	const src = `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestPair(t *testing.T) {
	for k, v := range map[int]int{2: 10} {
		t.Run("child", func(t *testing.T) {
			assert.Equal(t, 1, k)
			assert.Equal(t, 1, v)
		})
	}
}
`
	trackInspectionFile(t, file, src)
	rep, err := InspectFacts(Options{
		Frameworks: frameworks.Builtin(),
		Workers:    1,
		Paths:      []string{file},
	}, file+"::TestPair/child[0]", "Value", "")
	if err != nil {
		t.Fatalf("InspectFacts: %v", err)
	}
	type labelRole struct{ label, role string }
	counts := map[labelRole]int{}
	for _, e := range rep.Entities {
		if e.Kind == "Value" {
			counts[labelRole{e.Label, e.Role}]++
		}
	}
	if counts[labelRole{"2", "parameter"}] != 1 {
		t.Errorf("key parameter \"2\" count = %d, want 1 (all=%v)", counts[labelRole{"2", "parameter"}], counts)
	}
	if counts[labelRole{"10", "parameter"}] != 1 {
		t.Errorf("item parameter \"10\" count = %d, want 1 (all=%v)", counts[labelRole{"10", "parameter"}], counts)
	}
	if counts[labelRole{"1", "parameter"}] != 0 {
		t.Errorf("non-parameter expected literal \"1\" classified as parameter %d times (all=%v)", counts[labelRole{"1", "parameter"}], counts)
	}
	if counts[labelRole{"1", "expected"}] != 2 {
		t.Errorf("expected literal \"1\" count = %d, want 2 (all=%v)", counts[labelRole{"1", "expected"}], counts)
	}
}

func TestInspectUnknownSubjectsAndOperations(t *testing.T) {
	const file = "test_calls.py"
	trackInspectionFile(t, file, `def test_calls():
    missing_helper(1)
    missing_other(2)

def test_clean():
    assert 1 == 1
`)
	inspect := func(name string) *FactReport {
		t.Helper()
		rep, err := InspectFacts(Options{Frameworks: frameworks.Builtin(), Workers: 1, Paths: []string{file}}, file+"::"+name, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	rep := inspect("test_calls")
	for _, line := range []int{2, 3} {
		var subject, operation bool
		for _, e := range rep.Entities {
			if e.Span.Line != line {
				continue
			}
			switch e.Kind {
			case "Unknown":
				subject = subject || len(e.Unknowns) == 0 && slices.Contains(e.Facts, FactEntry{Name: "unknown_extent", Arg: "call", Truth: query.True})
			case "Operation":
				operation = operation || slices.ContainsFunc(e.Unknowns, func(u UnknownEntry) bool {
					return u.Span == e.Span && u.Reason != "" && slices.Contains(rep.Unknowns, u)
				})
			}
		}
		if !subject || !operation {
			t.Errorf("line %d: unknown subject %t, attributed operation %t, gaps %+v", line, subject, operation, rep.Unknowns)
		}
	}
	if clean := inspect("test_clean"); len(clean.Unknowns) != 0 || slices.ContainsFunc(clean.Entities, func(e EntityFacts) bool { return e.Kind == "Unknown" }) {
		t.Errorf("unrelated test acquired gaps: %+v", clean.Unknowns)
	}
}
