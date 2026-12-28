package main

import (
	"bytes"
	"errors"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

type failingWriter struct {
	limit   int
	written int
	err     error
}

func (f *failingWriter) Write(p []byte) (int, error) {
	if f.written >= f.limit {
		return 0, f.err
	}
	remain := f.limit - f.written
	if len(p) <= remain {
		f.written += len(p)
		return len(p), nil
	}
	f.written += remain
	return remain, f.err
}

func TestReportRenderersPropagateWriteErrors(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("simulated sink write failure")

	rep := &engine.Report{
		Run: engine.Run{
			Schema: "thinmint/v1",
			Files:  1,
			Tests:  1,
			Checks: 1,
		},
		Groups: []*engine.Group{
			{
				ID:          "grp1",
				Test:        "test_example",
				Severity:    "medium",
				Declaration: graph.Span{Path: "test_example.py", Line: 1},
				Findings: []engine.Finding{
					{
						ID:       "fnd1",
						Rule:     query.Rule{ID: "T405", Title: "Constant check", Claim: "cannot_fail", Severity: "medium"},
						Evidence: "True",
						Span:     graph.Span{Path: "test_example.py", Line: 2},
					},
				},
			},
		},
	}
	whyNot := &engine.WhyNotReport{
		RuleID: "T405",
		Path:   "test_example.py",
		Test:   "test_example",
		Bindings: []engine.WhyNotBinding{
			{
				SubjectID:      "check#0",
				Span:           graph.Span{Path: "test_example.py", Line: 2},
				Truth:          query.True,
				Emitted:        false,
				WithheldReason: "replay withheld",
			},
		},
	}
	gated := map[string]bool{"fnd1": true}
	gatedList := []engine.Finding{rep.Groups[0].Findings[0]}

	renderers := []struct {
		name string
		call func(w interface{ Write([]byte) (int, error) }) error
	}{
		{"text", func(w interface{ Write([]byte) (int, error) }) error { return writeText(w, rep, false, gated) }},
		{"markdown", func(w interface{ Write([]byte) (int, error) }) error {
			return writeMarkdown(w, rep, gated, gatedList, true)
		}},
		{"sarif", func(w interface{ Write([]byte) (int, error) }) error { return writeSARIF(w, rep, gated, true) }},
		{"whynot", func(w interface{ Write([]byte) (int, error) }) error { return writeWhyNot(w, whyNot) }},
	}

	for _, r := range renderers {
		t.Run(r.name, func(t *testing.T) {
			t.Parallel()
			var okBuf bytes.Buffer
			if err := r.call(&okBuf); err != nil {
				t.Fatalf("healthy sink failed: %v", err)
			}
			if okBuf.Len() == 0 {
				t.Fatal("healthy sink produced empty output")
			}

			immediate := &failingWriter{limit: 0, err: sentinel}
			if err := r.call(immediate); !errors.Is(err, sentinel) {
				t.Fatalf("immediate failing writer error = %v, want %v", err, sentinel)
			}

			afterPrefix := &failingWriter{limit: min(16, okBuf.Len()/2), err: sentinel}
			if err := r.call(afterPrefix); !errors.Is(err, sentinel) {
				t.Fatalf("fail-after-prefix writer error = %v, want %v", err, sentinel)
			}
		})
	}
}
