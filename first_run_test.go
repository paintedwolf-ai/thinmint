package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestFirstRunShowsObservationsAndFilters(t *testing.T) {
	files := map[string]string{
		"prod.py":       "import sys\ndef fetch():\n    return sys.argv[1:]\n",
		"test_first.py": "from prod import fetch\ndef test_loop():\n    rows = fetch()\n    for row in rows:\n        assert row.valid()\n\ndef test_vacuous():\n    rows = fetch()\n    assert all(row > 0 for row in rows)\n",
	}
	scanRevisions(t, files, files)
	plan := bundledPlanForTests(t)
	for _, r := range plan.Rules {
		if r.Claim != "cannot_fail" && r.Claim != "admits" {
			t.Fatalf("rule %s missing valid claim class: %q", r.ID, r.Claim)
		}
	}

	// Plain scan shows findings concisely without raw internal claim enums; explain includes them.
	plain, err := engine.Scan(plan, engine.Options{Severity: "low", Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(plain.Groups) == 0 {
		t.Fatalf("expected findings on plain scan: %+v", plain.Run)
	}
	var textBuf, explainBuf bytes.Buffer
	writeText(&textBuf, plain, false, nil)
	if strings.Contains(textBuf.String(), "(cannot_fail)") || strings.Contains(textBuf.String(), "(admits)") {
		t.Fatalf("default text output should omit raw internal claim enum:\n%s", textBuf.String())
	}
	writeText(&explainBuf, plain, true, nil)
	if !strings.Contains(explainBuf.String(), "(cannot_fail)") && !strings.Contains(explainBuf.String(), "(admits)") {
		t.Fatalf("explain text output missing claim class label:\n%s", explainBuf.String())
	}

	// --severity medium filters out low-only groups while preserving medium/high.
	med, err := engine.Scan(plan, engine.Options{Severity: "medium", Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range med.Groups {
		if g.Severity == "low" {
			t.Fatalf("low severity group escaped medium filter: %+v", g)
		}
	}
	if len(med.Groups) >= len(plain.Groups) {
		t.Fatalf("expected medium filter to drop low groups: med=%d plain=%d", len(med.Groups), len(plain.Groups))
	}

	// --rule selection and explain still behave as before.
	only, err := engine.Scan(plan, engine.Options{Severity: "low", Rules: []string{"T621"}, Workers: 1})
	if err != nil || len(only.Groups) != 1 || only.Groups[0].Findings[0].Rule.ID != "T621" {
		t.Fatalf("rule selection failed: err=%v groups=%+v", err, only.Groups)
	}
	fid := only.Groups[0].Findings[0].ID
	exp, err := engine.Scan(plan, engine.Options{Severity: "low", Explain: fid, Workers: 1})
	if err != nil || len(exp.Groups) != 1 || len(exp.Groups[0].Findings) != 1 || exp.Groups[0].Findings[0].ID != fid {
		t.Fatalf("explain failed: err=%v groups=%+v", err, exp.Groups)
	}

	// --all is removed.
	if err := run([]string{"scan", "--all"}); err == nil {
		t.Fatal("expected --all flag to be rejected")
	}
}

func TestValidationErrorsAreDistinct(t *testing.T) {
	plan := bundledPlanForTests(t)
	_, errSev := engine.Scan(plan, engine.Options{Severity: "critical"})
	_, errWorkers := engine.Scan(plan, engine.Options{Severity: "low", Workers: 9})
	_, errLimit := engine.Scan(plan, engine.Options{Severity: "low", Limit: -1})
	if errSev == nil || errWorkers == nil || errLimit == nil {
		t.Fatalf("expected errors: sev=%v workers=%v limit=%v", errSev, errWorkers, errLimit)
	}
	if errSev.Error() == errWorkers.Error() || errSev.Error() == errLimit.Error() || errWorkers.Error() == errLimit.Error() {
		t.Fatalf("expected distinct validation errors: %q / %q / %q", errSev, errWorkers, errLimit)
	}
	if !strings.Contains(errSev.Error(), "severity") {
		t.Fatalf("unexpected severity error: %q", errSev)
	}
	if !strings.Contains(errWorkers.Error(), "worker") {
		t.Fatalf("unexpected worker error: %q", errWorkers)
	}
	if !strings.Contains(errLimit.Error(), "limit") {
		t.Fatalf("unexpected limit error: %q", errLimit)
	}
}

func TestRunUnknownsByWidestExtentAndCause(t *testing.T) {
	files := map[string]string{
		"extents_test.go": `package p
import "testing"
func TestClean(t *testing.T) {
	if 1 != 1 { t.Fatal("bad") }
}
func TestCallOnly(t *testing.T) {
	setup("start")
	if f(1) != 2 { t.Fatal("bad") }
}
func TestConstructGoto(t *testing.T) {
	if flag() { goto done }
done:
	if f(1) != 2 { t.Fatal("bad") }
}
`,
		"test_extents.py": `import pytest

def test_variable_loop():
    for x in rows():
        assert x == 1

@pytest.mark.parametrize("n", make_sizes())
def test_declaration_rows(n):
    assert n == 1
`,
	}
	scanRevisions(t, files, files)
	plan := bundledPlanForTests(t)
	r1, err := engine.Scan(plan, engine.Options{Severity: "low", Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	r6, err := engine.Scan(plan, engine.Options{Severity: "low", Workers: 6})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r1, r6) {
		t.Fatalf("1 vs 6 workers diverged:\n1: %+v\n6: %+v", r1.Run, r6.Run)
	}
	wantExtents := map[string]int{
		"call":        1,
		"variable":    1,
		"construct":   1,
		"declaration": 1,
	}
	if !reflect.DeepEqual(r1.Run.Unknowns.Extents, wantExtents) {
		t.Fatalf("unknown extents = %+v, want %+v (causes=%+v)", r1.Run.Unknowns.Extents, wantExtents, r1.Run.Unknowns.Causes)
	}
	if r1.Run.Unresolved != 4 {
		t.Fatalf("unresolved = %d, want 4", r1.Run.Unresolved)
	}
	if r1.Run.Unknowns.Causes["a jump to a label"] != 1 || r1.Run.Unknowns.Causes["the rows of the test are not known"] != 1 {
		t.Fatalf("unexpected causes: %+v", r1.Run.Unknowns.Causes)
	}

	raw, err := json.Marshal(r1)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Run map[string]any `json:"run"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, hasUnknowns := decoded.Run["unknowns"]; !hasUnknowns {
		t.Fatal("JSON run missing 'unknowns'")
	}
}

func TestAssumedCallReturnInText(t *testing.T) {
	const resolvedFetch = `package p
import "os"
func fetch() []string { return os.Args[1:] }
`

	t.Run("unresolved_iterable_withholds", func(t *testing.T) {
		files := map[string]string{
			"go.mod": "module example.com/p\n",
			"rows_test.go": `package p
import "testing"
func TestRows(t *testing.T) {
	setup("start")
	rows := fetch()
	for _, row := range rows {
		if row == nil { t.Fatal("nil") }
	}
}
`,
		}
		r := lossScan(t, nil, files)
		if _, ok := diagnosticsByTest(r)["TestRows"]; !ok {
			t.Fatalf("expected TestRows to be discovered, diagnostics=%+v", r.Diagnostics)
		}
		facts, err := engine.InspectFacts(engine.Options{Workers: 1}, "rows_test.go::TestRows", "Loop", "")
		if err != nil {
			t.Fatalf("inspect TestRows: %v", err)
		}
		if len(facts.Entities) == 0 {
			t.Fatalf("expected loop in TestRows to be discovered, got %+v", facts.Entities)
		}
		if found := t621Findings(r); len(found) != 0 {
			t.Fatalf("expected unresolved fetch() to withhold T621, got %d findings", len(found))
		}
	})

	t.Run("unresolved_setup_assumed_to_return", func(t *testing.T) {
		files := map[string]string{
			"go.mod":  "module example.com/p\n",
			"prod.go": resolvedFetch,
			"rows_test.go": `package p
import "testing"
func TestRows(t *testing.T) {
	setup("start")
	rows := fetch()
	for _, row := range rows {
		if row != "a" {
			t.Fatal("mismatch")
		}
	}
}
`,
		}
		r := lossScan(t, nil, files)
		found := t621Findings(r)
		if len(found) != 1 {
			t.Fatalf("expected 1 T621 finding after unresolved setup(), got %d", len(found))
		}
		hasSetup := false
		for _, a := range found[0].Assumed {
			if a.Name == "setup" && a.Span.Path == "rows_test.go" && a.Span.Line == 4 && a.Reason != "" {
				hasSetup = true
				break
			}
		}
		if !hasSetup {
			t.Fatalf("expected assumption for setup at rows_test.go:4 with non-empty reason, got %+v", found[0].Assumed)
		}
		var textBuf, explainBuf bytes.Buffer
		writeText(&textBuf, r, false, nil)
		if !strings.Contains(textBuf.String(), "thinmint explain "+found[0].ID) {
			t.Fatalf("default text output missing explain hint for assumption-backed finding:\n%s", textBuf.String())
		}
		writeText(&explainBuf, r, true, nil)
		if !strings.Contains(explainBuf.String(), "setup") || !strings.Contains(explainBuf.String(), "rows_test.go:4") {
			t.Fatalf("explain text output missing assumed call:\n%s", explainBuf.String())
		}
	})

	t.Run("resolved_setup_no_return_assumption", func(t *testing.T) {
		files := map[string]string{
			"go.mod":  "module example.com/p\n",
			"prod.go": resolvedFetch,
			"rows_test.go": `package p
import "testing"
func setup(s string) {}
func TestRows(t *testing.T) {
	setup("start")
	rows := fetch()
	for _, row := range rows {
		if row != "a" {
			t.Fatal("mismatch")
		}
	}
}
`,
		}
		r := lossScan(t, nil, files)
		found := t621Findings(r)
		if len(found) != 1 {
			t.Fatalf("expected 1 T621 finding after resolved setup(), got %d", len(found))
		}
		for _, a := range found[0].Assumed {
			if a.Name == "setup" {
				t.Fatalf("resolved setup() should not appear in Assumed, got %+v", found[0].Assumed)
			}
		}
	})
}

func TestAmbientMutationPreventsT622Bypass(t *testing.T) {
	hasT622 := func(r *engine.Report) bool {
		for _, g := range r.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T622" {
					return true
				}
			}
		}
		return false
	}
	const prod = "def price(n):\n    return n + 1\n"
	for name, tc := range map[string]struct {
		body     string
		wantT622 bool
	}{
		"pop_same_key_withholds": {
			body:     "    os.environ.pop('CI', None)\n    if os.environ.get('CI'):\n        return\n    assert price(1) == 2\n",
			wantT622: false,
		},
		"del_same_key_withholds": {
			body:     "    del os.environ['CI']\n    if os.environ.get('CI'):\n        return\n    assert price(1) == 2\n",
			wantT622: false,
		},
		"alias_pop_withholds": {
			body:     "    env = os.environ\n    env.pop('CI', None)\n    if os.environ.get('CI'):\n        return\n    assert price(1) == 2\n",
			wantT622: false,
		},
		"harmless_print_reports": {
			body:     "    print('CI')\n    if os.environ.get('CI'):\n        return\n    assert price(1) == 2\n",
			wantT622: true,
		},
		// os.unsetenv is unresolved (and does not mutate os.environ in-process):
		// ambient stays True (verified in internal/engine/ambient_test.go), while
		// T622 honestly withholds because checks_nothing_on is unknown for an
		// unresolved call on os.
		"unsetenv_withholds_via_unresolved_call": {
			body:     "    os.unsetenv('CI')\n    if os.environ.get('CI'):\n        return\n    assert price(1) == 2\n",
			wantT622: false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{
				"shop.py":       prod,
				"test_price.py": "import os\nfrom shop import price\ndef test_price():\n" + tc.body,
			}
			r := lossScan(t, nil, files)
			if _, ok := diagnosticsByTest(r)["test_price"]; !ok {
				t.Fatalf("expected test_price to be discovered, diagnostics=%+v", r.Diagnostics)
			}
			if got := hasT622(r); got != tc.wantT622 {
				t.Fatalf("%s: T622=%v, want %v (groups=%+v)", name, got, tc.wantT622, r.Groups)
			}
		})
	}
}
