package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestOverwriteAfterAssertionMessage(t *testing.T) {
	for _, tc := range []struct {
		name, check string
		unread      bool
	}{
		{"omitted", "assert ready(1)", true},
		{"unrelated", "assert ready(1), show(3)", true},
		{"impossible", "assert True, note", true},
		{"write only", "assert ready(1), (note := 8)", true},
		{"direct", "assert ready(1), note", false},
		{"nested", "assert ready(1), show(note)", false},
		{"formatted", "assert ready(1), f'{note}'", false},
		{"caught", "try:\n        assert ready(1), note\n    except AssertionError:\n        pass", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"lib.py":        "def describe(x): return x+1\ndef ready(n): return n>0\ndef show(value): return value+1\n",
				"test_model.py": "from lib import describe, ready, show\ndef test_totals():\n    note = describe(1)\n    " + tc.check + "\n    note = describe(2)\n    assert ready(2), note\n",
			}
			checkOverwrite(t, files, 3, tc.unread)
		})
	}
	for _, tc := range []struct {
		msg    string
		unread bool
	}{
		{", \"{}\", note", false},
		{", \"{x}\", x=note", false},
		{", \"{}\", 3", true},
	} {
		t.Run("format"+tc.msg, func(t *testing.T) {
			files := map[string]string{
				"Cargo.toml": "[package]\nname = \"sample\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
				"src/lib.rs": "fn describe(n:i32)->i32 { n+1 }\nfn ready(n:i32)->bool { n>0 }\n#[test] fn totals(){\n    let mut note=describe(1);\n    assert!(ready(1)" + tc.msg + ");\n    note=3;\n    assert_eq!(note,3);\n}",
			}
			checkOverwrite(t, files, 4, tc.unread)
		})
	}
}

func checkOverwrite(t *testing.T, files map[string]string, line int, want bool) {
	t.Helper()
	r := scanRevisionExact(t, files, files, engine.Options{Severity: "low", Workers: 1})
	if r.Run.Tests != 1 || r.Run.Checks != 2 || r.Run.Unresolved != 0 || len(r.Run.Errors) != 0 {
		t.Fatalf("unexpected scan: %+v", r.Run)
	}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T612" && f.Span.Line != line {
				t.Fatalf("unexpected overwritten operation: %+v", f)
			}
		}
	}
	if hasRule(r, "T612") != want {
		t.Errorf("want overwritten=%t, groups=%+v", want, r.Groups)
	}
}
