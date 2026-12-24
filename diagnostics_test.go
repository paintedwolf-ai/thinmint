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
			// containing unresolved calls (not unrecognized declarations).
			if row == nil || row.Unresolved != 1 || row.Unrecognized != 0 {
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
	files := map[string]string{"test_readout.py": "def test_readout():\n    assert len(values()) == 2\n    assert 1 == 1\n"}
	scanRevisions(t, files, files)
	p := bundledPlanForTests(t)
	r, err := engine.Scan(p, engine.Options{Diagnostics: true, Severity: "high"})
	if err != nil {
		t.Fatal(err)
	}
	b := r.Breakdown()
	totals := b.Languages["py"]["pytest"]
	// len(values()) is closed (Complete=true), while unresolved values() stays
	// open (Complete=false), yielding 1 ClosedOperation across 2 Operations.
	if totals == nil || totals.Checks != 2 || totals.TracedChecks != 1 || totals.Independent != 2 || totals.Operations != 2 || totals.ClosedOperations != 1 || len(b.Observations) != 2 {
		t.Fatalf("counts %+v observations %+v", totals, b.Observations)
	}
	completeByKind := map[string]bool{}
	for _, o := range b.Observations {
		if o.Check == nil || o.Check.Line != 2 || o.Check.Path != o.Operation.Path || o.Check.Path != o.Declaration.Path {
			t.Fatalf("inconsistent trace %+v", o)
		}
		completeByKind[o.Kind] = o.Complete
	}
	if len(completeByKind) != 2 || !completeByKind["equality"] || completeByKind["cardinality"] {
		t.Fatalf("expected closed equality on len(...) and open cardinality on unresolved values(), got %v", completeByKind)
	}
}
