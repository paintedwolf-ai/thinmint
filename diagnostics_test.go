package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestDiagnosticsTrackDeclarationsRegardlessOfFindings(t *testing.T) {
	src := map[string]string{
		"private_test.go": `package fixture
import "testing"
func TestPrivate(t *testing.T) {
 outside.Unknown()
 outside.Another()
}
func TestClean(t *testing.T) { if value() != 4 { t.Fail() } }
`,
		"test_private.py":  "from pytest import mark\ndef test_private():\n    unknown()\n",
		"private.test.js":  "import {test} from 'node:test';test('private',()=>{ external(); });",
		"private.test.ts":  "import {test} from 'vitest';test('private',()=>{ external(); });",
		"private.test.tsx": "import {test} from '@jest/globals';test('private',()=>{ external(); });",
		"private.rs":       "#[test] fn private() { external(); }",
	}
	scanRevisions(t, src, src)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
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
		for lang, fw := range map[string]string{"go": "testing", "py": "pytest", "js": "node:test", "ts": "vitest", "tsx": "@jest/globals", "rs": "rust-test"} {
			row := b.Languages[lang][fw]
			if row == nil || row.Unresolved != 1 || row.Unrecognized != 1 {
				t.Fatalf("%s: %+v", lang, b.Languages[lang])
			}
		}
		row := b.Languages["go"]["testing"]
		if row.Stages["modeled"] != 1 || row.Stages["no_checks"] != 1 || row.Tests != 2 || row.Reasons["unresolved qualified call"] != 1 || len(b.Affected) != 6 {
			t.Fatalf("counts %+v", row)
		}
		for _, d := range b.Affected {
			if d.Language == "go" && d.Causes[0].Site.Line != 4 {
				t.Fatalf("expected first call: %+v", d)
			}
		}
		// Preserve the original for the second worker comparison.
		if workers == 4 {
			redact(r)
			out, err := json.Marshal(r.Breakdown())
			if err != nil || bytes.Contains(bytes.ToLower(out), []byte("private")) {
				t.Fatal("diagnostic leaked source metadata", err)
			}
		}
	}
}

func TestDiagnosticsSeparateUnknownRolesAndEffects(t *testing.T) {
	files := map[string]string{"test_roles.py": `def test_effect():
    prepare()
    assert compute() == 3
def test_role():
    assert lambda: value
def test_parent():
    pass
`}
	scanRevisions(t, files, files)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Scan(p, engine.Options{Diagnostics: true, Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, d := range r.Breakdown().Affected {
		got[d.Test] = d.Stage
	}
	if !reflect.DeepEqual(got, map[string]string{"test_effect": "incomplete_graph", "test_role": "assertion_roles", "test_parent": "no_checks"}) {
		t.Fatalf("%v", got)
	}
}

func TestDiagnosticTracingCountsChecksOnceAcrossOperations(t *testing.T) {
	files := map[string]string{"test_readout.py": "def test_readout():\n    assert len(values()) == 2\n    assert 1 == 1\n"}
	scanRevisions(t, files, files)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Scan(p, engine.Options{Diagnostics: true, Severity: "high"})
	if err != nil {
		t.Fatal(err)
	}
	b := r.Breakdown()
	totals := b.Languages["py"]["python-test"]
	if totals == nil || totals.Checks != 2 || totals.TracedChecks != 1 || totals.Independent != 2 || totals.ClosedOperations != 2 || len(b.Observations) != 2 {
		t.Fatalf("counts %+v observations %+v", totals, b.Observations)
	}
	redact(r)
	kinds := map[string]bool{}
	for _, o := range r.Breakdown().Observations {
		if o.Check == nil || o.Check.Line != 2 || o.Check.Path != o.Operation.Path || o.Check.Path != o.Declaration.Path || o.Check.Path == "test_readout.py" || o.Test == "test_readout" {
			t.Fatalf("inconsistent redacted trace %+v", o)
		}
		kinds[o.Kind] = true
	}
	if !kinds["cardinality"] || !kinds["equality"] {
		t.Fatalf("expected both operations, got %v", kinds)
	}
}
