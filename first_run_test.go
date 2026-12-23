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
		"test_first.py": "def test_loop():\n    rows = fetch()\n    for row in rows:\n        assert row.valid()\n\ndef test_vacuous():\n    rows = fetch()\n    assert all(row > 0 for row in rows)\n",
	}
	scanRevisions(t, files, files)
	plan := bundledPlanForTests(t)
	for _, r := range plan.Rules {
		if r.Claim != "cannot_fail" && r.Claim != "admits" {
			t.Fatalf("rule %s missing valid claim class: %q", r.ID, r.Claim)
		}
	}

	// Plain scan shows findings labeled with their claim class.
	plain, err := engine.Scan(plan, engine.Options{Severity: "low", Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(plain.Groups) == 0 {
		t.Fatalf("expected findings on plain scan: %+v", plain.Run)
	}
	var textBuf bytes.Buffer
	writeText(&textBuf, plain, false, nil)
	if !strings.Contains(textBuf.String(), "(cannot_fail)") && !strings.Contains(textBuf.String(), "(admits)") {
		t.Fatalf("text output missing claim class label:\n%s", textBuf.String())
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
func TestLoss(t *testing.T) {
	p := new(int64(3))
	if *p != 3 { t.Fatal("bad") }
}
`,
		"test_construct.py": `def test_ctx():
    with opened():
        assert f(1) == 2

def test_call_and_ctx():
    print("before")
    with opened():
        assert f(1) == 2
`,
		"var.test.ts": `import { test, expect } from "vitest";
test("closure", () => {
  let seen = 0;
  const done = each(() => { seen = 1; });
  expect(seen).toBe(1);
});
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
		"construct":   2,
		"declaration": 1,
	}
	if !reflect.DeepEqual(r1.Run.Unknowns.Extents, wantExtents) {
		t.Fatalf("unknown extents = %+v, want %+v (causes=%+v)", r1.Run.Unknowns.Extents, wantExtents, r1.Run.Unknowns.Causes)
	}
	if r1.Run.Unresolved != 5 {
		t.Fatalf("unresolved = %d, want 5", r1.Run.Unresolved)
	}
	if r1.Run.Unknowns.Causes["parse loss"] != 1 || r1.Run.Unknowns.Causes["captured assignment"] != 1 {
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
	findingsByRule := func(r *engine.Report, ruleID string) []engine.Finding {
		var out []engine.Finding
		for _, g := range r.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == ruleID {
					out = append(out, f)
				}
			}
		}
		return out
	}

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
		if r.Run.Tests != 1 {
			t.Fatalf("expected TestRows to be discovered (Tests=1), got %d", r.Run.Tests)
		}
		if r.Run.Unknown == 0 {
			t.Fatalf("expected unresolved fetch() to record unknown, got Unknown=0")
		}
		if found := t621Findings(r); len(found) != 0 {
			t.Fatalf("expected unresolved fetch() to withhold T621, got %d findings", len(found))
		}
	})

	t.Run("unresolved_setup_assumed_to_return", func(t *testing.T) {
		files := map[string]string{
			"go.mod": "module example.com/p\n",
			"rows_test.go": `package p
import "testing"
func TestRows(t *testing.T) {
	setup("start")
	if 1 != 1 {
		t.Fatal("never")
	}
}
`,
		}
		r := lossScan(t, nil, files)
		found := findingsByRule(r, "T101")
		if len(found) != 1 {
			t.Fatalf("expected 1 T101 finding after unresolved setup(), got %d (groups=%+v)", len(found), r.Groups)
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
		var textBuf bytes.Buffer
		writeText(&textBuf, r, false, nil)
		if !strings.Contains(textBuf.String(), "setup") || !strings.Contains(textBuf.String(), "rows_test.go:4") {
			t.Fatalf("text output missing assumed call:\n%s", textBuf.String())
		}
	})

	t.Run("resolved_setup_no_return_assumption", func(t *testing.T) {
		files := map[string]string{
			"go.mod": "module example.com/p\n",
			"rows_test.go": `package p
import "testing"
func setup(s string) {}
func TestRows(t *testing.T) {
	setup("start")
	if 1 != 1 {
		t.Fatal("never")
	}
}
`,
		}
		r := lossScan(t, nil, files)
		found := findingsByRule(r, "T101")
		if len(found) != 1 {
			t.Fatalf("expected 1 T101 finding after resolved setup(), got %d (groups=%+v)", len(found), r.Groups)
		}
		for _, a := range found[0].Assumed {
			if a.Name == "setup" {
				t.Fatalf("resolved setup() should not appear in Assumed, got %+v", found[0].Assumed)
			}
		}
	})
}
