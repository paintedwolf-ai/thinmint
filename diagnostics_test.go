package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestDiagnosticsTrackDeclarationsRegardlessOfFindings(t *testing.T) {
	src := map[string]string{
		"go.mod": "module example.test/fixture\n",
		"private_test.go": `package fixture
import "testing"
func TestPrivate(t *testing.T) {
 outside.Unknown()
 outside.Another()
}
func value() int { return 4 }
func TestClean(t *testing.T) { if value() != 4 { t.Fail() } }
`,
		"test_private.py": "from pytest import mark\ndef test_private():\n    unknown()\n",
	}
	scanRevisions(t, src, src)
	p := bundledPlanForTests(t)
	var prev engine.Breakdown
	for _, workers := range []int{1, 4} {
		r, err := engine.Scan(p, engine.Options{Diagnostics: true, Severity: "high", Limit: 1, Workers: workers})
		if err != nil {
			t.Fatal(err)
		}
		b := r.Breakdown()
		if workers != 1 && !reflect.DeepEqual(b, prev) {
			t.Fatal("diagnostics changed with worker scheduling")
		}
		prev = b
		for lang, fw := range map[string]string{"go": "testing", "py": "pytest"} {
			row := b.Languages[lang][fw]
			// TestPrivate and test_private are recognized test declarations
			// with unresolved calls and no recognized checks.
			if row == nil || row.Unresolved != 1 || row.Unrecognized != 1 {
				t.Fatalf("%s: %+v", lang, row)
			}
		}
		row := b.Languages["go"]["testing"]
		if row.Stages["modeled"] != 1 || row.Stages["no_checks"] != 1 || row.Tests != 2 || row.Reasons["unresolved call"] != 1 || len(b.Affected) != 2 {
			t.Fatalf("counts %+v affected %d", row, len(b.Affected))
		}
		for _, d := range b.Affected {
			if d.Language == "go" && d.Causes[0].Site.Line != 4 {
				t.Fatalf("expected first call: %+v", d)
			}
		}
	}
}

func TestDiagnosticsSeparateUnknownRolesAndEffects(t *testing.T) {
	files := map[string]string{"test_roles.py": `import unittest

def test_effect():
    prepare()
    assert compute() == 3
def test_parent():
    pass
class Roles(unittest.TestCase):
    def test_role(self):
        self.assertIsSubclass(bool, int)
`}
	scanRevisions(t, files, files)
	p := bundledPlanForTests(t)
	r, err := engine.Scan(p, engine.Options{Diagnostics: true, Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, d := range r.Breakdown().Affected {
		got[d.Test[strings.LastIndex(d.Test, ".")+1:]] = d.Stage
	}
	if !reflect.DeepEqual(got, map[string]string{"test_effect": "incomplete_graph", "test_role": "assertion_roles", "test_parent": "no_checks"}) {
		t.Fatalf("%v", got)
	}
}

func TestDiagnosticTracingCountsChecksOnceAcrossOperations(t *testing.T) {
	for _, tc := range []struct {
		operand, inner string
		closed         int
	}{
		{"values()", "cardinality", 0},
		{"[i for i in values()]", "relationship", 1},
	} {
		t.Run(tc.operand, func(t *testing.T) {
			files := map[string]string{"test_readout.py": "def test_readout():\n    assert len(" + tc.operand + ") == 2\n    assert 1 == 1\n"}
			scanRevisions(t, files, files)
			p := bundledPlanForTests(t)
			r, err := engine.Scan(p, engine.Options{Diagnostics: true, Severity: "high"})
			if err != nil {
				t.Fatal(err)
			}
			b := r.Breakdown()
			totals := b.Languages["py"]["pytest"]
			// Only the comprehension guarantees a built-in list. Both calls to values remain open.
			if totals == nil || totals.Checks != 2 || totals.TracedChecks != 1 || totals.Independent != 2 || totals.Operations != 2 || totals.ClosedOperations != tc.closed || len(b.Observations) != 2 {
				t.Fatalf("counts %+v observations %+v", totals, b.Observations)
			}
			completeByKind := map[string]bool{}
			for _, o := range b.Observations {
				if o.Check == nil || o.Check.Line != 2 || o.Check.Path != o.Operation.Path || o.Check.Path != o.Declaration.Path {
					t.Fatalf("inconsistent trace %+v", o)
				}
				completeByKind[o.Kind] = o.Complete
			}
			want := map[string]bool{"equality": tc.closed == 1, tc.inner: false}
			if !reflect.DeepEqual(completeByKind, want) {
				t.Fatalf("got %v, want %v", completeByKind, want)
			}
		})
	}
}

func TestDiagnosticsAttributeSharedObservationsToCheckingSubtest(t *testing.T) {
	// Both subtests check the parent's result at the same helper span.
	report := scanAllRules(t, map[string]string{
		"score.go": "package score\nfunc Score(n int) int { return n + 1 }",
		"score_test.go": `package score
import "testing"
func verify(t *testing.T, got int) {
 if got != 3 { t.Error(got) }
}
func TestScore(t *testing.T) {
 got := Score(2)
 t.Run("first", func(t *testing.T) { verify(t, got) })
 t.Run("second", func(t *testing.T) { verify(t, got) })
}`,
	})
	b := report.Breakdown()
	row := b.Languages["go"]["testing"]
	if row == nil || row.Checks != 2 || row.TracedChecks != 2 {
		t.Fatalf("shared result counts %+v, observations %+v", row, b.Observations)
	}
	owners := map[string]int{}
	for _, link := range b.Observations {
		if link.Check == nil {
			continue
		}
		if link.Operation.Line != 7 || link.Check.Line != 4 || link.Kind != "equality" {
			t.Fatalf("unexpected observation %+v", link)
		}
		owners[link.Test]++
	}
	if len(owners) != 2 || owners["TestScore/first"] != 1 || owners["TestScore/second"] != 1 {
		t.Fatalf("checks attributed to %v", owners)
	}
}
