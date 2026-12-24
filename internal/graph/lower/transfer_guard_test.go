package lower

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestRecordedFailureBeforeTransfer(t *testing.T) {
	for _, transfer := range []string{"break", "continue", "return"} {
		t.Run(transfer, func(t *testing.T) {
			source := `for v := 0; v < 2; v = advance(v) {
	if read(v) != v { REPORT; ` + transfer + ` }
	if next(v) != 2 { t.Fatal() }
}
if done() != 3 { t.Fatal() }`
			read := func(report string) *graph.Test {
				return testOf(t, "go", strings.Replace(source, "REPORT", report, 1), "")
			}
			gt := read(`t.Errorf("bad %v", v)`)
			readOp, step := operationNamed(t, gt, "read"), operationNamed(t, gt, "advance")
			if len(gt.Checks) != 3 || gt.Checks[0].Fatal || !slices.Contains(gt.Checks[0].Operands, readOp.Results[0]) {
				t.Fatalf("missing nonfatal comparison of read(v): %+v", gt.Checks)
			}
			if !slices.ContainsFunc(gt.Exits, func(e *graph.Exit) bool { return e.Kind == transfer }) {
				t.Errorf("missing %s exit", transfer)
			}
			if !slices.ContainsFunc(gt.Paths, func(p *graph.Path) bool {
				return p.IsSuccessful() && slices.Equal(p.Checks, gt.Checks) && slices.Contains(p.Assumptions, readOp)
			}) {
				t.Error("passing path lost the later checks or the unresolved read assumption")
			}
			failed := false
			for _, p := range gt.Paths {
				if p.HasExit(byFailure) {
					failed = true
					if p.IsSuccessful() || slices.Contains(p.Checks, gt.Checks[1]) ||
						slices.Contains(p.Operations, step) != (transfer == "continue") ||
						slices.Contains(p.Checks, gt.Checks[2]) != (transfer != "return") {
						t.Errorf("failed path resumed at the wrong target: %+v", p)
					}
				} else if p.IsSuccessful() && !slices.Contains(p.Checks, gt.Checks[0]) {
					t.Errorf("successful path bypassed the guard: %+v", p)
				}
			}
			if !failed {
				t.Error("lost failing path")
			}
			for _, control := range []string{`t.Log(v)`, `if skip(v) { ` + transfer + ` }; t.Fail()`} {
				other := read(control)
				if len(other.Checks) != 2 || !other.Checks[0].Fatal || !other.Checks[1].Fatal {
					t.Errorf("%s: a path can leave without failing: %+v", control, other.Checks)
				}
			}
		})
	}
}

func TestRecordedFailureScope(t *testing.T) {
	for _, body := range []string{
		"t.Fail(); if choose() { return }",
		"if choose() { if skip() { return }; t.Fail() }",
		"if choose() { if skip() { return }; t.Fail(); return }",
	} {
		if gt := testOf(t, "go", body, ""); len(gt.Checks) != 0 {
			t.Errorf("%s: failure is not guaranteed within the arm: %+v", body, gt.Checks)
		}
	}
	for _, body := range []string{
		"if choose() { t.Fail(); if nested() { return }; return }",
		"if choose() { t.Fail(); if nested() { return } }",
	} {
		gt := testOf(t, "go", body, "")
		if len(gt.Checks) != 1 || gt.Checks[0].Fatal || !slices.Contains(gt.Checks[0].Operands, operationNamed(t, gt, "choose").Results[0]) {
			t.Errorf("%s: only choose guards a recorded failure: %+v", body, gt.Checks)
		}
	}
}

func TestRecordedFailureInHelper(t *testing.T) {
	const helper = `func verify(t *testing.T) {
	defer release()
	if read() != 3 { t.Error("bad read"); return }
	next()
}`
	gt := testOf(t, "go", "verify(t)\nif done() != 4 { t.Fatal() }", helper)
	if len(gt.Checks) != 2 || gt.Checks[0].Fatal || !gt.Checks[1].Fatal {
		t.Fatalf("expected helper and caller guards: %+v", gt.Checks)
	}
	if !slices.ContainsFunc(gt.Paths, func(p *graph.Path) bool {
		return p.HasExit(byFailure) && slices.Contains(p.Checks, gt.Checks[1]) &&
			slices.ContainsFunc(p.Operations, func(op *graph.Operation) bool { return op.Name == "release" }) &&
			!slices.ContainsFunc(p.Operations, func(op *graph.Operation) bool { return op.Name == "next" })
	}) {
		t.Error("a failing helper must run cleanup and return to its caller")
	}
}

func TestRecordedFailureAdapters(t *testing.T) {
	const web = `import test from "tape";
test("read", t => { if (read() !== 3) { REPORT; return; } });`
	const cpp = `#include <gtest/gtest.h>
TEST(Reader, Sample) { if (read() != 3) { REPORT; return; } }`
	for _, tc := range []struct{ path, source, failure, control string }{
		{"reader_test.cpp", cpp, "ADD_FAILURE()", "SUCCEED()"},
		{"reader.test.js", web, `t.fail("bad")`, `t.comment("bad")`},
		{"reader.test.ts", web, `t.fail("bad")`, `t.comment("bad")`},
		{"reader.test.tsx", web, `t.fail("bad")`, `t.comment("bad")`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			read := func(report string) *graph.Test {
				return lowerFiles(t, map[string]string{tc.path: strings.Replace(tc.source, "REPORT", report, 1)}, tc.path)
			}
			gt := read(tc.failure)
			if len(gt.Checks) != 1 || gt.Checks[0].Fatal || !slices.Contains(gt.Checks[0].Operands, operationNamed(t, gt, "read").Results[0]) {
				t.Fatalf("expected a nonfatal comparison: %+v", gt.Checks)
			}
			if other := read(tc.control); len(other.Checks) != 0 {
				t.Errorf("return without failure generated checks: %+v", other.Checks)
			}
		})
	}
}
