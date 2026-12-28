package conformance_test

import "testing"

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
		g := lowered(t, python("def test_loop(items):\n    for item in items:\n        touch(item)\n        assert item == 1\n"))
		if g.Failed() || len(g.Checks) != 1 || len(g.Loops) != 1 {
			t.Fatalf("expected retained loop check: failed=%t checks=%d loops=%d", g.Failed(), len(g.Checks), len(g.Loops))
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
		files := map[string]string{
			"prod.py":    "def run(cb):\n    return cb(1)\n",
			"test_cb.py": "from prod import run\ndef hook(x):\n    return x + 1\ndef test_cb():\n    assert run(hook) == 2\n",
		}
		g := lowered(t, files)
		if g.Failed() || len(g.Checks) != 1 {
			t.Fatalf("missing callback check: failed=%t checks=%d", g.Failed(), len(g.Checks))
		}
		hasRun := false
		for _, op := range g.Operations {
			if op.Name == "run" && op.Production {
				hasRun = true
			}
		}
		if !hasRun {
			t.Errorf("expected production run(hook) operation in %+v", g.Operations)
		}
	})
}
