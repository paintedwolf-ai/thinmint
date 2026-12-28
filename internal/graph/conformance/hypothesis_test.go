package conformance_test

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// Through the common frontend, T405 stays unknown for bare truthiness on an
// unknown-domain Hypothesis parameter, clears on a proven relational check,
// and matches on a constant true assertion.
func TestHypothesisT405Outcomes(t *testing.T) {
	t.Parallel()
	plan := *pairPlan(t)
	const head = "from hypothesis import given, strategies as st\n\n"
	for name, tc := range map[string]struct {
		body, want string
	}{
		"bare truthiness on generated input stays unknown": {
			body: "@given(st.booleans())\ndef test_a(x):\n    assert x\n",
			want: "unknown",
		},
		"relational check on generated input clears": {
			body: "@given(st.integers())\ndef test_a(x):\n    assert x > 0\n",
			want: "clear",
		},
		"named keyword-only relational check clears": {
			body: "@given(x=st.integers())\ndef test_a(*, x):\n    assert x > 0\n",
			want: "clear",
		},
		"constant true assertion matches": {
			body: "@given(st.integers())\ndef test_a(x):\n    assert True\n",
			want: "match",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := pair{Surface: "py", Rule: "T405"}
			c := pairCase{
				Expect: tc.want,
				files:  map[string]string{"test_a.py": head + tc.body},
			}
			got, detail, _ := answer(plan, p, &c)
			if got != tc.want {
				t.Errorf("got %q (detail=%q), want %q", got, detail, tc.want)
			}
		})
	}
}

func TestOuterWriteRetainsEqualityCheck(t *testing.T) {
	t.Parallel()
	plan := *pairPlan(t)
	for _, tc := range []struct {
		name, body, want string
	}{
		{
			name: "positive outer write clears while retaining equality check",
			body: "def test_paint():\n    paints = 0\n    def view(v):\n        nonlocal paints\n        paints = v\n    view(compute(1))\n    before = paints\n    view(compute(2))\n    assert paints == before\n",
			want: "clear",
		},
		{
			name: "shadowed local write matches same_value",
			body: "def test_paint():\n    paints = 0\n    def view(v):\n        paints = v\n    view(compute(1))\n    before = paints\n    view(compute(2))\n    assert paints == before\n",
			want: "match",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{
				"prod.py":      "def compute(x):\n    return x + 1\n",
				"test_view.py": "from prod import compute\n" + tc.body,
			}
			g := lowered(t, files)
			if g.Failed() || len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 {
				t.Fatalf("expected retained 2-operand equality check, got failed=%t checks=%d", g.Failed(), len(g.Checks))
			}
			got, detail, _ := answer(plan, pair{Surface: "py", Rule: "same_value"}, &pairCase{Expect: tc.want, files: files})
			if got != tc.want {
				t.Fatalf("same_value = %s, want %s (%s)", got, tc.want, detail)
			}
		})
	}
}

func TestLoopCallbackAndFieldConstantControls(t *testing.T) {
	t.Parallel()

	t.Run("opaque call in loop body retains check", func(t *testing.T) {
		t.Parallel()
		opaque := lowered(t, python("def test_loop(items):\n    for item in items:\n        touch(item)\n        assert item == 1\n"))
		clean := lowered(t, python("def test_loop(items):\n    for item in items:\n        assert item == 1\n"))
		if opaque.Failed() || len(opaque.Checks) != 1 || len(opaque.Loops) != 1 {
			t.Fatalf("expected retained loop check: failed=%t checks=%d loops=%d", opaque.Failed(), len(opaque.Checks), len(opaque.Loops))
		}
		if len(opaque.Loops[0].Checks) != 1 || opaque.Loops[0].Checks[0] != opaque.Checks[0] {
			t.Fatalf("loop check not attached to loop: loopChecks=%d", len(opaque.Loops[0].Checks))
		}
		if opaque.Loops[0].Closed {
			t.Errorf("opaque loop unexpectedly marked Closed=true")
		}
		var touchOp *graph.Operation
		for _, op := range opaque.Operations {
			if op.Name == "touch" {
				touchOp = op
				break
			}
		}
		if touchOp == nil || !touchOp.Unknown {
			t.Fatalf("missing opaque touch operation: %+v", touchOp)
		}
		if !slices.ContainsFunc(opaque.Unknowns, func(u *graph.Unknown) bool {
			return u.Extent == graph.CallExtent && u.Call == touchOp
		}) {
			t.Errorf("missing CallExtent unknown provenance for touch in %+v", opaque.Unknowns)
		}
		if clean.Failed() || len(clean.Checks) != 1 || len(clean.Loops) != 1 || len(clean.Loops[0].Checks) != 1 {
			t.Fatalf("clean loop control failed: failed=%t checks=%d loops=%d", clean.Failed(), len(clean.Checks), len(clean.Loops))
		}
		if !clean.Loops[0].Closed {
			t.Errorf("clean loop control: closed=%t, want true", clean.Loops[0].Closed)
		}
		if slices.ContainsFunc(clean.Operations, func(op *graph.Operation) bool { return op.Name == "touch" }) {
			t.Errorf("clean loop control unexpectedly contained touch operation")
		}
		if slices.ContainsFunc(clean.Unknowns, func(u *graph.Unknown) bool { return u.Extent == graph.CallExtent }) {
			t.Errorf("clean loop control unexpectedly recorded CallExtent unknown: %+v", clean.Unknowns)
		}
	})

	t.Run("class field constant resolves distinct value", func(t *testing.T) {
		t.Parallel()
		known := lowered(t, python("class TestA:\n    LIMIT = 4\n    def test_a(self):\n        assert self.LIMIT == 4\n"))
		open := lowered(t, python("from vendor import limit\nclass TestA:\n    LIMIT = limit()\n    def test_a(self):\n        assert self.LIMIT == 4\n"))
		if known.Failed() || len(known.Checks) != 1 || len(known.Checks[0].Operands) != 2 {
			t.Fatalf("missing known field check: failed=%t checks=%d", known.Failed(), len(known.Checks))
		}
		if left := known.Checks[0].Operands[0]; left.Unknown || left.Raw != "4" {
			t.Errorf("known self.LIMIT operand = (raw=%q unknown=%t), want raw=\"4\" unknown=false", left.Raw, left.Unknown)
		}
		if open.Failed() || len(open.Checks) != 1 || len(open.Checks[0].Operands) != 2 {
			t.Fatalf("missing open field check: failed=%t checks=%d", open.Failed(), len(open.Checks))
		}
		if left := open.Checks[0].Operands[0]; left.Raw == "4" || left.Kind == known.Checks[0].Operands[0].Kind {
			t.Errorf("open self.LIMIT operand = (kind=%q raw=%q), want non-literal call distinct from constant 4", left.Kind, left.Raw)
		}
	})

	t.Run("module callback passed to production stays distinct", func(t *testing.T) {
		t.Parallel()
		const prod = "def run(cb):\n    return cb(1)\n"
		withHook := lowered(t, map[string]string{
			"prod.py":    prod,
			"test_cb.py": "from prod import run\ndef hook(x):\n    assert x > 0\n    return x + 1\ndef test_cb():\n    assert run(hook) == 2\n",
		})
		// External control defines the same unused hook alongside run(ext) so
		// unused module helpers cannot masquerade as invoked callback effects.
		withExt := lowered(t, map[string]string{
			"prod.py":    prod,
			"test_cb.py": "from prod import run\nfrom vendor import ext\ndef hook(x):\n    assert x > 0\n    return x + 1\ndef test_cb():\n    assert run(ext) == 2\n",
		})
		if withHook.Failed() || len(withHook.Checks) == 0 {
			t.Fatalf("missing callback check: failed=%t checks=%d", withHook.Failed(), len(withHook.Checks))
		}
		var runOp *graph.Operation
		for _, op := range withHook.Operations {
			if op.Name == "run" && op.Production {
				runOp = op
				break
			}
		}
		if runOp == nil {
			t.Fatalf("expected production run(hook) operation in %+v", withHook.Operations)
		}
		if len(runOp.Arguments) != 1 || runOp.Arguments[0] == nil || runOp.Arguments[0].Raw != "hook" {
			t.Fatalf("run(hook) arguments = %+v, want single hook argument", runOp.Arguments)
		}
		// Outer equality on line 6 must be an actual equality check against
		// literal 2 on a modeled path and tied to run(hook).
		outerHookCheck := slices.ContainsFunc(withHook.Checks, func(c *graph.Check) bool {
			on, known := withHook.OnModeledPath(c)
			return c.Path == "test_cb.py" && c.Line == 6 && known && on &&
				c.Kind == "equal" && len(c.Operands) == 2 &&
				c.Operands[0] != nil && c.Operands[0].Origin == runOp &&
				c.Operands[1] != nil && !c.Operands[1].Unknown && c.Operands[1].Kind == "number" && c.Operands[1].Raw == "2"
		})
		if !outerHookCheck {
			t.Errorf("missing modeled outer equality == 2 tied to run(hook) at test_cb.py:6: checks=%+v", withHook.Checks)
		}
		// Hook effect must either be inlined on a modeled path (not uninvoked aside)
		// or recorded as a scoped CallExtent callback unknown whose consumer
		// HiddenCheck() path returns runOp with a non-empty Callback enum.
		hookInlinedOnPath := slices.ContainsFunc(withHook.Checks, func(c *graph.Check) bool {
			on, known := withHook.OnModeledPath(c)
			return c.Path == "test_cb.py" && c.Line == 3 && known && on && !withHook.OnlyPerhapsRuns(c)
		})
		hookScopedUnknown := slices.ContainsFunc(withHook.Unknowns, func(u *graph.Unknown) bool {
			hiddenOp, hiddenOK := u.HiddenCheck()
			return hiddenOK && hiddenOp == runOp &&
				u.Callback != graph.NoCallback && u.CallbackAt == runOp &&
				u.Extent == graph.CallExtent && u.MayCheck &&
				u.Site.Path == "test_cb.py" && u.Site.Line == 2
		})
		if !hookInlinedOnPath && !hookScopedUnknown {
			t.Errorf("hook callback effect neither inlined on modeled path nor exposed via HiddenCheck() callback unknown: checks=%+v unknowns=%+v", withHook.Checks, withHook.Unknowns)
		}

		var extRunOp *graph.Operation
		for _, op := range withExt.Operations {
			if op.Name == "run" && op.Production {
				extRunOp = op
				break
			}
		}
		if extRunOp == nil || len(extRunOp.Arguments) != 1 || extRunOp.Arguments[0] == nil || extRunOp.Arguments[0].Raw != "ext" {
			t.Fatalf("external contrast missing run(ext): %+v", extRunOp)
		}
		outerExtCheck := slices.ContainsFunc(withExt.Checks, func(c *graph.Check) bool {
			on, known := withExt.OnModeledPath(c)
			return c.Path == "test_cb.py" && c.Line == 7 && known && on &&
				c.Kind == "equal" && len(c.Operands) == 2 &&
				c.Operands[0] != nil && c.Operands[0].Origin == extRunOp &&
				c.Operands[1] != nil && !c.Operands[1].Unknown && c.Operands[1].Kind == "number" && c.Operands[1].Raw == "2"
		})
		if !outerExtCheck {
			t.Errorf("external contrast missing modeled outer equality == 2 tied to run(ext) at test_cb.py:7: checks=%+v", withExt.Checks)
		}
		if slices.ContainsFunc(withExt.Checks, func(c *graph.Check) bool {
			return c.Path == "test_cb.py" && c.Line == 4
		}) {
			t.Errorf("external contrast unexpectedly included unused hook check")
		}
		if slices.ContainsFunc(withExt.Unknowns, func(u *graph.Unknown) bool {
			hiddenOp, hiddenOK := u.HiddenCheck()
			return u.Site.Path == "test_cb.py" && u.Site.Line == 3 &&
				(u.Callback != graph.NoCallback || u.CallbackAt == extRunOp || (hiddenOK && hiddenOp == extRunOp))
		}) {
			t.Errorf("external contrast unexpectedly recorded unused hook callback unknown")
		}
	})
}

func TestInterfaceArgumentEffectContrast(t *testing.T) {
	t.Parallel()
	plan := *pairPlan(t)
	const prod = `package p

type Store interface {
	Save(n int) error
}

func run(s Store) error {
	return s.Save(3)
}
`
	const passedTest = `package p

import "testing"

type kept struct {
	last int
}

func (k *kept) Save(n int) error {
	k.last = n
	return nil
}

func TestRuns(t *testing.T) {
	k := &kept{}
	before := k.last
	run(k)
	if k.last == before {
		t.Fatal(k.last)
	}
}
`
	const unpassedTest = `package p

import "testing"

type kept struct {
	last int
}

func (k *kept) Save(n int) error {
	k.last = n
	return nil
}

func TestRuns(t *testing.T) {
	k := &kept{}
	before := k.last
	if k.last == before {
		t.Fatal(k.last)
	}
}
`
	passedFiles := map[string]string{"go.mod": "module example.com/p\n", "prod.go": prod, "prod_test.go": passedTest}
	unpassedFiles := map[string]string{"go.mod": "module example.com/p\n", "prod.go": prod, "prod_test.go": unpassedTest}

	passedGraph := lowered(t, passedFiles)
	if passedGraph.Failed() || len(passedGraph.Checks) != 1 || len(passedGraph.Checks[0].Operands) != 2 {
		t.Fatalf("passed interface graph missing check: failed=%t checks=%d", passedGraph.Failed(), len(passedGraph.Checks))
	}
	hasRunEffect := slices.ContainsFunc(passedGraph.Operations, func(op *graph.Operation) bool {
		return op.Name == "run" && op.Production && len(op.Effects) > 0
	})
	if !hasRunEffect {
		t.Errorf("expected production run(k) with write effect in %+v", passedGraph.Operations)
	}
	if !passedGraph.Checks[0].Operands[0].Unknown {
		t.Errorf("expected k.last after run(k) to reflect opaque interface effect")
	}

	passedAns, passedDetail, _ := answer(plan, pair{Surface: "go", Rule: "same_value"}, &pairCase{Expect: "clear", files: passedFiles})
	if passedAns != "clear" {
		t.Errorf("passed interface same_value = %q (detail=%q), want clear", passedAns, passedDetail)
	}
	unpassedAns, unpassedDetail, _ := answer(plan, pair{Surface: "go", Rule: "same_value"}, &pairCase{Expect: "match", files: unpassedFiles})
	if unpassedAns != "match" {
		t.Errorf("unpassed contrast same_value = %q (detail=%q), want match", unpassedAns, unpassedDetail)
	}
}
