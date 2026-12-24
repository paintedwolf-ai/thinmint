package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func recoveryCase(t *testing.T, production, body string) *graph.Test {
	t.Helper()
	return lowerFiles(t, map[string]string{
		"guard.go":      "package sample\n" + production,
		"guard_test.go": "package sample\nimport \"testing\"\nfunc TestGuard(t *testing.T) {\n" + body + "\n}",
	}, "guard_test.go")
}

func caughtPanic(p *graph.Path) bool {
	return slices.ContainsFunc(p.Exits, func(e *graph.Exit) bool {
		return e.Caught && e.Certain && !e.Implicit
	})
}

func TestRecoveryInsideProductionCall(t *testing.T) {
	for _, handler := range []string{"catch", "func() { recover() }"} {
		production := "func catch() { recover() }\nfunc leaf() { defer " + handler + "(); panic(1) }\nfunc outer() { leaf() }"
		const check = "if read() != 2 { t.Fatal() }"
		nested := recoveryCase(t, production, "outer()\n"+check)
		op := operationNamed(t, nested, "outer")
		if !op.Production || op.Total || op.Pure || op.Summary == nil || op.Summary.Complete || nested.Cost.Entered != 0 {
			t.Errorf("%s: wrapper=%+v summary=%+v entered=%d", handler, op, op.Summary, nested.Cost.Entered)
		}
		if len(nested.Checks) != 1 || !slices.ContainsFunc(nested.Paths, func(p *graph.Path) bool {
			return slices.Contains(p.Checks, nested.Checks[0])
		}) {
			t.Errorf("%s: no path to the check after the wrapper returned", handler)
		}

		direct := recoveryCase(t, production, "leaf()\n"+check)
		if operationNamed(t, direct, "leaf").Total || len(direct.Checks) != 1 || !slices.ContainsFunc(direct.Paths, func(p *graph.Path) bool {
			return caughtPanic(p) && slices.Contains(p.Checks, direct.Checks[0])
		}) {
			t.Errorf("%s: no recovery path returning to the check", handler)
		}
	}

	uncaught := recoveryCase(t, "func leaf() { panic(1) }", "leaf()\nif read() != 2 { t.Fatal() }")
	if len(uncaught.Checks) != 1 {
		t.Fatalf("uncaught panic: got %d checks", len(uncaught.Checks))
	}
	if on, known := uncaught.OnModeledPath(uncaught.Checks[0]); on || !known {
		t.Errorf("check after uncaught panic: on=%v known=%v", on, known)
	}
}

func TestRecoveryAtTestBoundary(t *testing.T) {
	const production = `func catch() { recover() }
func guard(run func()) { defer catch(); run() }
func relay(run func()) { guard(run) }`
	direct := recoveryCase(t, production, "defer catch()\npanic(1)")
	if !slices.ContainsFunc(direct.Paths, caughtPanic) {
		t.Error("the deferred helper did not catch the test panic")
	}

	for _, call := range []string{"guard", "relay"} {
		t.Run(call, func(t *testing.T) {
			const after = "\nif read() != 2 { t.Fatal() }"
			callback := recoveryCase(t, production, call+"(func(){\nif input() != 3 { t.Fatal() }\n})"+after)
			if len(callback.Checks) != 2 || callback.Checks[0].Line != 5 || callback.Checks[1].Line != 7 {
				t.Fatalf("callback and subsequent check sites: %+v", callback.Checks)
			}
			if !slices.ContainsFunc(callback.Paths, func(p *graph.Path) bool {
				return slices.Equal(p.Checks, callback.Checks)
			}) {
				t.Error("no path runs the callback check and continues to the caller check")
			}

			fatal := recoveryCase(t, production, call+"(func(){ t.Fatal() })"+after)
			if len(fatal.Paths) == 0 {
				t.Fatal("missing failure path")
			}
			for _, p := range fatal.Paths {
				if len(p.Checks) != 0 || !slices.ContainsFunc(p.Exits, func(e *graph.Exit) bool {
					return e.Kind == "fail" && !e.Caught && e.Span.Line == 4 && e.Certain
				}) {
					t.Errorf("test failure did not end the test: %+v", p)
				}
			}

			recovered := recoveryCase(t, production, call+"(func(){ panic(1) })"+after)
			if len(recovered.Checks) != 1 || !slices.ContainsFunc(recovered.Paths, func(p *graph.Path) bool {
				return caughtPanic(p) && slices.Contains(p.Checks, recovered.Checks[0])
			}) {
				t.Error("no path returns from a recovered callback panic to the caller check")
			}
		})
	}
}

func TestRecoveryDoesNotHideCallerEffects(t *testing.T) {
	const leaf = "func leaf(){ defer func(){ recover() }(); panic(1) }\n"
	stopped := recoveryCase(t, leaf+"func outer(){ leaf(); panic(2) }", "outer()\nif read() != 4 { t.Fatal() }")
	op := operationNamed(t, stopped, "outer")
	if len(op.FailureExits) != 1 || op.FailureExits[0].Line != 3 || len(stopped.Checks) != 1 {
		t.Fatalf("wrapper failures=%+v checks=%d", op.FailureExits, len(stopped.Checks))
	}
	if on, known := stopped.OnModeledPath(stopped.Checks[0]); on || !known {
		t.Errorf("check after wrapper panic: on=%v known=%v", on, known)
	}

	changed := recoveryCase(t, leaf+"func outer(xs []int){ leaf(); xs[0] = 1 }", "xs := []int{0}\nouter(xs)")
	op = operationNamed(t, changed, "outer")
	if !slices.ContainsFunc(op.Effects, func(e *graph.Effect) bool {
		return e.Kind == "write" && e.Span.Line == 3 && e.Subject != nil && slices.Contains(op.Arguments, e.Subject)
	}) {
		t.Errorf("wrapper omitted write to argument: %+v", op.Effects)
	}
}

func TestRecoveryWrapperCanStillFail(t *testing.T) {
	const production = `func divide(i int) int {
	defer func(){ if i > 0 { recover() } }()
	return 1 / i
}
func outer(i int) int { _ = divide(i); return 2 }`
	gt := recoveryCase(t, production, "if outer(0) != 2 { t.Fatal() }")
	op := operationNamed(t, gt, "outer")
	if op.Total || op.Pure || op.Summary == nil || op.Summary.Complete {
		t.Fatalf("conditional recovery left a possible division failure: %+v, summary=%+v", op, op.Summary)
	}
}

// Enter the same production guard with and without a handler. Only the explicit
// testing failure and the test's own panic guard state checks.
func TestProductionPanicGuard(t *testing.T) {
	for name, handler := range map[string]string{"escapes": "", "caught": "defer func(){ recover() }()"} {
		t.Run(name, func(t *testing.T) {
			production := `import "testing"
var input int
func validate(t *testing.T, n int) {
	` + handler + `
	if n < 0 { panic("negative") }
	if n == 0 { t.Fatal() }
}`
			gt := recoveryCase(t, production, "validate(t, input)\nif input == 9 { panic(\"unexpected\") }")
			if len(gt.Checks) != 2 || gt.Checks[0].Path != "guard.go" || gt.Checks[0].Line != 7 ||
				gt.Checks[1].Path != "guard_test.go" || gt.Checks[1].Line != 5 {
				t.Fatalf("expected guards at guard.go:7 and guard_test.go:5, got %d checks", len(gt.Checks))
			}
			handled := handler != ""
			if !slices.ContainsFunc(gt.Paths, func(p *graph.Path) bool {
				return slices.Contains(p.Checks, gt.Checks[1]) == handled && slices.ContainsFunc(p.Exits, func(e *graph.Exit) bool {
					return e.Kind == "throw" && e.Span.Path == "guard.go" && e.Span.Line == 6 && e.Certain && !e.Implicit && e.Caught == handled
				})
			}) {
				t.Fatalf("missing production throw path with caught=%v", handled)
			}
		})
	}
}

func TestProductionExitAndTestFailure(t *testing.T) {
	gt := lowerFiles(t, map[string]string{
		"worker.py": `import sys
import pytest
def work(value):
    if value < 0:
        sys.exit(2)
    if value == 0:
        pytest.fail("empty")
`,
		"test_worker.py": `import pytest
from worker import work
def test_work(value):
    work(value)
    if value > 8:
        pytest.fail("unexpected")
`,
	}, "test_worker.py")
	if len(gt.Checks) != 2 || gt.Checks[0].Path != "worker.py" || gt.Checks[0].Line != 6 ||
		gt.Checks[1].Path != "test_worker.py" || gt.Checks[1].Line != 5 {
		t.Fatalf("expected guards at worker.py:6 and test_worker.py:5, got %d checks", len(gt.Checks))
	}
	if !slices.ContainsFunc(gt.Paths, func(p *graph.Path) bool {
		return len(p.Checks) == 0 && slices.ContainsFunc(p.Exits, func(e *graph.Exit) bool {
			return e.Kind == "throw" && e.Span.Path == "worker.py" && e.Span.Line == 5 && e.Certain && !e.Caught
		})
	}) {
		t.Error("no path leaves the worker through SystemExit before the test check")
	}
}

func TestLogPanicGuards(t *testing.T) {
	for _, call := range []string{`log.Panic("failed")`, `log.Panicf("failed: %d", n)`, `log.Panicln("failed")`} {
		t.Run(call, func(t *testing.T) {
			gt := recoveryCase(t, `import "log"
var n int
func validate() {
	defer func(){ recover() }()
	if n < 0 { `+call+` }
}`, "validate()")
			if len(gt.Checks) != 0 || !slices.ContainsFunc(gt.Paths, caughtPanic) {
				t.Errorf("expected a caught panic and no check, got %d checks", len(gt.Checks))
			}
		})
	}
}

func TestExpectedRuntimeExit(t *testing.T) {
	for _, code := range []string{"", "    assert caught.value.code == 7\n"} {
		gt := lowerFiles(t, map[string]string{
			"worker.py":      "import sys\nasync def start(value):\n    if value < 0:\n        sys.exit(7)\n",
			"test_worker.py": "import pytest\nfrom worker import start\nasync def test_start(value):\n    with pytest.raises(SystemExit) as caught:\n        await start(value)\n" + code,
		}, "test_worker.py")
		want := 1
		if code != "" {
			want++
		}
		if len(gt.Checks) != want || gt.Checks[0].Kind != "throws" || !slices.Equal(gt.Checks[0].ExpectedFailures, []string{"builtins.SystemExit"}) {
			t.Fatalf("expected SystemExit and %d checks, got %d checks", want, len(gt.Checks))
		}
		if code != "" {
			c := gt.Checks[1]
			if c.Kind != "equal" || len(c.Operands) != 2 || c.Operands[0].Unknown || c.Operands[0].Name != "code" || c.Operands[1].Raw != "7" {
				t.Fatalf("exit-code check: %+v", c)
			}
			value := graph.ProjectionBase(c.Operands[0])
			if ex := graph.ProjectionBase(value); ex == nil || value.Name != "value" || ex.Kind != "exception" {
				t.Fatalf("not a projection of the caught exception: %+v", c)
			}
		}
		if !slices.ContainsFunc(gt.Paths, func(p *graph.Path) bool {
			return slices.Equal(p.Checks, gt.Checks) && slices.ContainsFunc(p.Exits, func(e *graph.Exit) bool {
				return e.Kind == "throw" && e.Caught && !e.Implicit && e.Span.Path == "worker.py" && e.Span.Line == 4
			})
		}) {
			t.Errorf("no path caught the worker exit and visited all %d checks", want)
		}
	}
}
