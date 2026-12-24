package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestOverwrittenBuiltinResult(t *testing.T) {
	const model = `class Meter:
    hits = 0
    def __str__(self):
        self.hits += 1
        return 'seen'
    def __iter__(self):
        self.hits += 1
        return iter((True,))
    def __reversed__(self):
        self.hits += 1
        return iter((True,))
    def __index__(self):
        self.hits += 1
        return 1
    def __bool__(self):
        self.hits += 1
        return True

def read(subject):
    return `
	const test = `from model import Meter, read

def test_read():
    subject = Meter()
    result = read(subject)
    result = 2
    assert result == 2
    assert subject.hits == `
	for _, tc := range []struct{ effectful, builtin string }{
		{"str(subject)", "str(4)"},
		{"all(subject)", "all((True, False))"},
		{"all([subject])", "all([True])"},
		{"any([subject])", "any([False])"},
		{"zip([1], subject)", "zip([1], [subject])"},
		{"enumerate(subject)", "enumerate([subject])"},
		{"enumerate([2], subject)", "enumerate([2], 1)"},
		{"enumerate([2], start=subject)", "enumerate([2], start=1)"},
		{"reversed(subject)", "reversed([subject])"},
		{"range(subject)", "range(1)"},
		{"range(0, 2, subject)", "range(0, 2, 1)"},
	} {
		for _, expr := range []string{tc.effectful, tc.builtin} {
			t.Run(expr, func(t *testing.T) {
				want := expr == tc.builtin
				hits := "1"
				if want {
					hits = "0"
				}
				files := map[string]string{"model.py": model + expr + "\n", "test_model.py": test + hits + "\n"}
				r := scanRevisionExact(t, files, files, engine.Options{Diagnostics: true, Severity: "low", Workers: 1})
				if r.Run.Tests != 1 || r.Run.Checks != 2 || r.Run.Unresolved != 0 {
					t.Fatalf("expected both checks on one resolved test: %+v", r.Run)
				}
				if hasRule(r, "T612") != want {
					t.Errorf("overwritten pure result: want %v, findings %+v", want, r.Groups)
				}
				for _, g := range r.Groups {
					for _, f := range g.Findings {
						if f.Rule.ID == "T612" && f.Span.Line != 5 {
							t.Errorf("wrong operation: %+v", f.Span)
						}
					}
				}
			})
		}
	}
}
