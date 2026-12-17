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
		"test_first.py": "def test_loop():\n    rows = fetch()\n    for row in rows:\n        assert row.valid()\n\ndef test_search():\n    assert \"ok\" in fetch()\n",
	}
	scanRevisions(t, files, files)
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range plan.Rules {
		if !r.Observation {
			t.Fatalf("rule %s lost its observation flag", r.ID)
		}
	}

	// Plain scan shows observations labeled as observations.
	plain, err := engine.Scan(plan, engine.Options{Severity: "low", Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(plain.Groups) == 0 || plain.Run.Observations == 0 {
		t.Fatalf("expected observations on plain scan: %+v", plain.Run)
	}
	var textBuf, htmlBuf bytes.Buffer
	writeText(&textBuf, plain, false)
	if err := writeHTML(&htmlBuf, plain); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(textBuf.String(), "(observation)") {
		t.Fatalf("text output missing observation label:\n%s", textBuf.String())
	}
	if !strings.Contains(htmlBuf.String(), "· observation") {
		t.Fatalf("HTML output missing observation label:\n%s", htmlBuf.String())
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
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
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
	t.Logf("start")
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
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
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
	if _, hasComplete := decoded.Run["complete"]; hasComplete {
		t.Fatal("JSON run still contains removed field 'complete'")
	}
	if _, hasUnknowns := decoded.Run["unknowns"]; !hasUnknowns {
		t.Fatal("JSON run missing 'unknowns'")
	}
}

func TestPathWitnessAssumedCallsInTextAndHTML(t *testing.T) {
	files := map[string]string{
		"rows_test.go": `package p
import "testing"
func TestRows(t *testing.T) {
	t.Logf("start")
	rows := fetch()
	for _, row := range rows {
		if row == nil { t.Fatal("nil") }
	}
}
`,
	}
	r := lossScan(t, nil, files)
	found := t621Findings(r)
	if len(found) != 1 {
		t.Fatalf("expected 1 T621 finding, got %d", len(found))
	}
	w := found[0].Witness
	if w == nil || len(w.AssumedCalls) == 0 || w.AssumedCalls[0].Name != "t.Logf" || w.AssumedCalls[0].Span.Line != 4 {
		t.Fatalf("unexpected witness assumed calls: %+v", w)
	}

	var textBuf, htmlBuf bytes.Buffer
	writeText(&textBuf, r, false)
	if err := writeHTML(&htmlBuf, r); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(textBuf.String(), "assumes returns: t.Logf (rows_test.go:4)") {
		t.Fatalf("text output missing assumed calls:\n%s", textBuf.String())
	}
	if !strings.Contains(htmlBuf.String(), "<code>t.Logf</code> (rows_test.go:4)") {
		t.Fatalf("HTML output missing assumed calls:\n%s", htmlBuf.String())
	}

	// Redaction hides the assumed call name and path across views.
	redact(r)
	var redText, redHTML, redSARIF bytes.Buffer
	writeText(&redText, r, false)
	if err := writeHTML(&redHTML, r); err != nil {
		t.Fatal(err)
	}
	if err := writeSARIF(&redSARIF, r); err != nil {
		t.Fatal(err)
	}
	for name, out := range map[string]string{"text": redText.String(), "html": redHTML.String(), "sarif": redSARIF.String()} {
		if strings.Contains(out, "t.Logf") || strings.Contains(out, "rows_test.go") {
			t.Fatalf("redacted %s leaked assumed call or path:\n%s", name, out)
		}
	}
}
