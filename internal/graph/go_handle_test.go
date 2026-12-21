package graph

import (
	"fmt"
	"slices"
	"testing"
)

// Output methods on the active Go testing handle evaluate their arguments
// without becoming call unknowns or reaching those arguments.
func TestGoHandleOutputDoesNotReachArguments(t *testing.T) {
	positive := one(t, "log_test.go", `package p
import "testing"
func TestLog(t *testing.T) {
	got := compute(1)
	t.Log(got)
	t.Logf("%v", got)
	if got != 2 {
		t.Fatal("bad")
	}
}`)
	if positive.Incomplete() {
		t.Fatalf("typed handle log left unknowns: %v (%v)", extents(positive), positive.Reasons)
	}
	if len(positive.Checks) != 1 {
		t.Fatalf("checks: %d", len(positive.Checks))
	}
	got := positive.Checks[0].Operands[0]
	if positive.Reached(got) || !positive.Supports(got) || !got.Used {
		t.Fatalf("got reached=%v supports=%v used=%v", positive.Reached(got), positive.Supports(got), got.Used)
	}

	// Control: an untyped call receiving got reaches it.
	control := one(t, "log_test.go", `package p
import "testing"
func TestLog(t *testing.T) {
	got := compute(1)
	helper(t, got)
	if got != 2 {
		t.Fatal("bad")
	}
}`)
	if control.Widest() != CallExtent || !control.Reached(control.Checks[0].Operands[0]) {
		t.Fatalf("control failed to reach got: %v", control.Reasons)
	}

	// Countercases: non-handle receiver, shadowed t, and goroutine capture stay unknown.
	for _, c := range []struct {
		name, stmt string
		want       Extent
		reach      bool
	}{
		{"non-handle", `other.Logf("%v", got)`, CallExtent, true},
		{"shadowed handle", `t = other(); t.Logf("%v", got)`, CallExtent, true},
		{"goroutine", `go func() { t.Logf("%v", got) }()`, ConstructExtent, false},
	} {
		x := one(t, "log_test.go", fmt.Sprintf(`package p
import "testing"
func TestLog(t *testing.T) {
	got := compute(1)
	%s
	if got != 2 {
		t.Fatal("bad")
	}
}`, c.stmt))
		if x.Widest() != c.want {
			t.Fatalf("%s: widest %v, want %v (%v)", c.name, x.Widest(), c.want, x.Reasons)
		}
		if c.reach {
			op := operationNamed(x, "compute")
			if op == nil || !x.Reached(op.Results[0]) {
				t.Fatalf("%s: expected got to be reached", c.name)
			}
		}
		if c.want == ConstructExtent && !slices.ContainsFunc(x.Paths, func(p *Path) bool { return p.Construct && !x.IsPathSuccessful(p) }) {
			t.Fatalf("%s: construct unknown did not mark path", c.name)
		}
	}
}

// Scoped state and pure structure methods on the active handle (both statements
// and value-returning expressions) lower cleanly without unknowns.
func TestGoHandleScopedStateAndName(t *testing.T) {
	x := one(t, "state_test.go", `package p
import "testing"
func TestState(t *testing.T) {
	t.Parallel()
	t.Helper()
	t.Setenv("MODE", "test")
	dir := t.TempDir()
	t.Chdir(dir)
	ctx := t.Context()
	name := t.Name()
	got := run(ctx, dir, name)
	if got != 1 {
		t.Fatal("bad")
	}
}`)
	if x.Incomplete() {
		t.Fatalf("active handle methods left unknowns: %v", x.Reasons)
	}
	if op := operationNamed(x, "t.TempDir"); op == nil || op.Unknown || op.Results[0].Type != "text" {
		t.Fatalf("t.TempDir operation: %+v", op)
	}
	if op := operationNamed(x, "t.Context"); op == nil || op.Unknown {
		t.Fatalf("t.Context operation: %+v", op)
	}
	if op := operationNamed(x, "t.Name"); op == nil || op.Unknown || !op.Pure || op.Results[0].Type != "text" {
		t.Fatalf("t.Name operation: %+v", op)
	}

	// Countercases: wrong arity, non-handle receiver, and shadowed handle stay unknown.
	for _, c := range []struct {
		name, stmt string
		want       Extent
	}{
		{"wrong arity", `t.Setenv("ONLY_ONE")`, CallExtent},
		{"non-handle", `other.Chdir("/tmp")`, CallExtent},
		{"shadowed handle", `t = other(); t.Chdir("/tmp")`, DeclarationExtent},
	} {
		y := one(t, "state_test.go", fmt.Sprintf(`package p
import "testing"
func TestState(t *testing.T) {
	%s
	if f(1) != 2 {
		t.Fatal("bad")
	}
}`, c.stmt))
		if y.Widest() != c.want {
			t.Fatalf("%s: widest %v, want %v (%v)", c.name, y.Widest(), c.want, y.Reasons)
		}
	}
}

// Cleanup with a function literal lowers as deferred teardown; an opaque
// function or call expression is a construct unknown.
func TestGoHandleCleanup(t *testing.T) {
	clean := one(t, "cleanup_test.go", `package p
import "testing"
func TestCleanup(t *testing.T) {
	got := compute(1)
	t.Cleanup(func() {
		t.Logf("done %v", got)
	})
	if got != 2 {
		t.Fatal("bad")
	}
}`)
	if clean.Incomplete() {
		t.Fatalf("clean Cleanup left unknowns: %v", clean.Reasons)
	}
	if len(clean.Paths) == 0 || !slices.ContainsFunc(clean.Paths, func(p *Path) bool { return clean.IsPathSuccessful(p) && !p.Construct }) {
		t.Fatalf("clean Cleanup paths: %+v", clean.Paths)
	}

	for _, c := range []struct {
		name, stmt string
		want       Extent
	}{
		{"opaque identifier", `t.Cleanup(teardownFn)`, ConstructExtent},
		{"opaque call", `t.Cleanup(makeTeardown())`, ConstructExtent},
		{"non-handle", `other.Cleanup(func() {})`, CallExtent},
	} {
		x := one(t, "cleanup_test.go", fmt.Sprintf(`package p
import "testing"
func TestCleanup(t *testing.T) {
	got := compute(1)
	%s
	if got != 2 {
		t.Fatal("bad")
	}
}`, c.stmt))
		if x.Widest() != c.want {
			t.Fatalf("%s: widest %v, want %v (%v)", c.name, x.Widest(), c.want, x.Reasons)
		}
		if c.want == ConstructExtent && !slices.ContainsFunc(x.Paths, func(p *Path) bool { return p.Construct && !x.IsPathSuccessful(p) }) {
			t.Fatalf("%s: construct unknown did not mark path", c.name)
		}
	}
}

// Testify NotPanics, EqualError, PanicsWithValue, JSONEq and YAMLEq bind
// their operands with the right roles and fatality.
func TestTestifyAddedMethods(t *testing.T) {
	for _, c := range []struct {
		pkg, call, kind, variant string
		actual, expected         string
		fatal                    bool
	}{
		{"assert", `assert.NotPanics(t, fn)`, "throws", "negated", "fn", "", false},
		{"require", `require.NotPanicsf(t, fn, "msg")`, "throws", "negated", "fn", "", true},
		{"assert", `assert.EqualError(t, err, "boom")`, "equal", "error", "err", `"boom"`, false},
		{"require", `require.EqualErrorf(t, err, "boom", "msg")`, "equal", "error", "err", `"boom"`, true},
		{"assert", `assert.PanicsWithValue(t, "boom", fn)`, "throws", "", "fn", `"boom"`, false},
		{"require", `require.PanicsWithValuef(t, "boom", fn, "msg")`, "throws", "", "fn", `"boom"`, true},
		{"assert", `assert.JSONEq(t, want, got)`, "equal", "json", "got", "want", false},
		{"require", `require.JSONEqf(t, want, got, "msg")`, "equal", "json", "got", "want", true},
		{"assert", `assert.YAMLEq(t, want, got)`, "equal", "yaml", "got", "want", false},
		{"require", `require.YAMLEqf(t, want, got, "msg")`, "equal", "yaml", "got", "want", true},
	} {
		x := one(t, "testify_added_test.go", fmt.Sprintf(`package p
import (
	"testing"
	"github.com/stretchr/testify/%s"
)
func TestAdded(t *testing.T) {
	fn := makeFn()
	err := run()
	want := "a"
	got := compute()
	%s
}`, c.pkg, c.call))
		if x.Incomplete() {
			t.Fatalf("%s: unexpected unknowns %v", c.call, x.Reasons)
		}
		if len(x.Checks) != 1 {
			t.Fatalf("%s: got %d checks", c.call, len(x.Checks))
		}
		chk := x.Checks[0]
		if chk.Kind != c.kind || chk.Variant != c.variant || chk.Fatal != c.fatal {
			t.Fatalf("%s: got kind=%q variant=%q fatal=%v", c.call, chk.Kind, chk.Variant, chk.Fatal)
		}
		if len(chk.Original) == 0 || chk.Original[0] != c.actual {
			t.Fatalf("%s: actual=%v, want %q", c.call, chk.Original, c.actual)
		}
		if c.expected != "" && (len(chk.Original) < 2 || chk.Original[1] != c.expected) {
			t.Fatalf("%s: expected=%v, want %q", c.call, chk.Original, c.expected)
		}
	}

	// Control: unrelated import with the same method names is not Testify.
	ctrl := one(t, "testify_ctrl_test.go", `package p
import (
	"testing"
	"example.com/other/assert"
)
func TestOther(t *testing.T) {
	assert.JSONEq(t, "{}", got())
}`)
	if !ctrl.Incomplete() || len(ctrl.Checks) != 0 {
		t.Fatalf("unrelated import bound as testify: checks=%d reasons=%v", len(ctrl.Checks), ctrl.Reasons)
	}
}

// Same-package Go helpers attribute checks to the helper body and the call site,
// including non-first handle positions, variadic arguments, and *testing.B / testing.TB.
func TestGoSamePackageHelperAttribution(t *testing.T) {
	x := one(t, "helper_attr_test.go", `package p
import "testing"

func checkErr(err error, tb testing.TB, want string, notes ...string) {
	tb.Helper()
	tb.Logf("checking %v", err)
	if err == nil {
		tb.Fatal("expected error")
	}
	got := err.Error()
	if got != want {
		tb.Errorf("got %s, want %s", got, want)
	}
}

func checkBench(b *testing.B, got int) {
	b.Helper()
	_ = b.TempDir()
	if got != 7 {
		b.Fatal("bad")
	}
}

func TestHelpers(t *testing.T) {
	err := run()
	checkErr(err, t, "boom")
	checkErr(err, t, "boom", "extra", "context")
}`)
	if x.Incomplete() {
		t.Fatalf("same-package helpers left unknowns: %v", x.Reasons)
	}
	if len(x.Checks) != 4 {
		t.Fatalf("expected 4 checks from 2 calls, got %d", len(x.Checks))
	}
	for i, chk := range x.Checks {
		if chk.Line < 7 || chk.Line > 12 {
			t.Fatalf("check %d span line %d not in helper body", i, chk.Line)
		}
		if chk.CallSite.Line != 26 && chk.CallSite.Line != 27 {
			t.Fatalf("check %d call site line %d not in TestHelpers", i, chk.CallSite.Line)
		}
	}

	// Countercase: passing a non-handle value to a testing helper stays unknown.
	bad := one(t, "helper_bad_test.go", `package p
import "testing"
func checkErr(err error, tb testing.TB, want string) {
	tb.Helper()
	if err == nil {
		tb.Fatal("expected error")
	}
}
func TestBadHandle(t *testing.T) {
	fake := newFakeT()
	checkErr(run(), fake, "boom")
}`)
	if bad.Widest() != CallExtent || len(bad.Checks) != 0 {
		t.Fatalf("non-handle passed to helper: widest=%v checks=%d reasons=%v", bad.Widest(), len(bad.Checks), bad.Reasons)
	}

	// Countercase: an unknown statement inside a helper reaches only what it touches.
	partial := one(t, "helper_partial_test.go", `package p
import "testing"
func checkBoth(t *testing.T, a, b int) {
	t.Helper()
	opaqueInspect(a)
	if a != 1 || b != 2 {
		t.Fatal("bad")
	}
}
func TestPartial(t *testing.T) {
	a := f(1)
	b := g(2)
	checkBoth(t, a, b)
}`)
	if partial.Widest() != CallExtent || len(partial.Checks) != 2 {
		t.Fatalf("partial helper: widest=%v checks=%d reasons=%v", partial.Widest(), len(partial.Checks), partial.Reasons)
	}
	if !partial.Reached(partial.Checks[0].Operands[0]) || partial.Reached(partial.Checks[1].Operands[0]) {
		t.Fatalf("expected only a reached: a=%v b=%v", partial.Reached(partial.Checks[0].Operands[0]), partial.Reached(partial.Checks[1].Operands[0]))
	}
}

// Go expression switch statements lower to chained conditionals with default as
// the final else branch. Fallthrough, switch-level break, and type switches stay unknown.
func TestGoExpressionSwitch(t *testing.T) {
	tagged := one(t, "switch_test.go", `package p
import "testing"
func TestSwitch(t *testing.T) {
	got := compute()
	switch k := classify(got); k {
	case 1, 2:
		if got != 10 {
			t.Fatal("bad")
		}
	case 3:
		if got != 20 {
			t.Fatal("bad")
		}
	default:
		t.Fatalf("unexpected %v", k)
	}
}`)
	if tagged.Incomplete() {
		t.Fatalf("expression switch left unknowns: %v", tagged.Reasons)
	}
	if len(tagged.Checks) != 2 {
		t.Fatalf("expected 2 checks across cases, got %d", len(tagged.Checks))
	}
	var okPaths, failPaths int
	for _, p := range tagged.Paths {
		if p.IsSuccessful() {
			okPaths++
		} else {
			failPaths++
		}
	}
	if okPaths != 2 || failPaths != 1 {
		t.Fatalf("expected 2 successful case paths and 1 failing default path, got ok=%d fail=%d", okPaths, failPaths)
	}

	tagless := one(t, "switch_tagless_test.go", `package p
import "testing"
func TestTagless(t *testing.T) {
	got := compute()
	switch {
	case got > 0:
		if got != 5 {
			t.Fatal("bad")
		}
	default:
		t.Fatal("non-positive")
	}
}`)
	if tagless.Incomplete() || len(tagless.Checks) != 1 {
		t.Fatalf("tagless switch: checks=%d reasons=%v", len(tagless.Checks), tagless.Reasons)
	}

	for _, c := range []struct {
		name, body string
	}{
		{"fallthrough", `switch got { case 1: fallthrough; case 2: if got != 2 { t.Fatal("bad") } }`},
		{"switch break", `switch got { case 1: break; default: if got != 2 { t.Fatal("bad") } }`},
		{"type switch", `switch any(got).(type) { case int: if got != 1 { t.Fatal("bad") } }`},
	} {
		x := one(t, "switch_bad_test.go", fmt.Sprintf(`package p
import "testing"
func TestBadSwitch(t *testing.T) {
	got := compute()
	%s
}`, c.body))
		if x.Widest() != ConstructExtent {
			t.Fatalf("%s: widest %v, want ConstructExtent (%v)", c.name, x.Widest(), x.Reasons)
		}
	}
}
