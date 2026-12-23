package lower

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func lowerPython(t *testing.T, files map[string]string) map[string]*graph.Test {
	t.Helper()
	var trees []*syntax.Tree
	for path, src := range files {
		surface, _ := language.ForPath(path)
		tree, err := syntax.Parse(path, surface, []byte(src))
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		trees = append(trees, tree)
	}
	set := frameworks.Builtin()
	l := New(resolve.New(trees, nil, set, nil), set, nil)
	out := map[string]*graph.Test{}
	for _, tree := range trees {
		tests, _, err := l.File(tree)
		if err != nil {
			t.Fatalf("lower %s: %v", tree.Path(), err)
		}
		for _, test := range tests {
			out[test.Name] = test
		}
	}
	return out
}

func TestFoldPureValueSelectingBranches(t *testing.T) {
	t.Run("20 sequential local default selections stay on one path without path limit", func(t *testing.T) {
		var body strings.Builder
		for i := range 20 {
			fmt.Fprintf(&body, "    a%d = get_val(%d)\n    if a%d is None:\n        a%d = %d\n", i, i, i, i, i)
		}
		src := "def test_a():\n" + body.String() + "    assert a0 == 0\n"
		got := lowerPython(t, map[string]string{"test_a.py": src})["test_a"]
		if slices.Contains(got.Reasons, "path limit") {
			t.Errorf("pure local default branches hit path limit: reasons=%v", got.Reasons)
		}
		if len(got.Paths) != 1 {
			t.Errorf("got %d paths, want 1", len(got.Paths))
		}
	})

	t.Run("20 sequential ternaries stay on one path", func(t *testing.T) {
		var body strings.Builder
		for i := range 20 {
			fmt.Fprintf(&body, "    y%d = 1 if flag(%d) else 2\n", i, i)
		}
		src := "def test_a():\n" + body.String() + "    assert y0 == 1\n"
		got := lowerPython(t, map[string]string{"test_a.py": src})["test_a"]
		if slices.Contains(got.Reasons, "path limit") {
			t.Errorf("pure ternaries hit path limit: reasons=%v", got.Reasons)
		}
		if len(got.Paths) != 1 {
			t.Errorf("got %d paths, want 1", len(got.Paths))
		}
	})

	t.Run("preserves correlation across folded variables", func(t *testing.T) {
		src := `def test_a():
    ok = flag()
    if ok:
        valid = True
        x = 1
    else:
        valid = False
        x = 2
    if valid:
        if x == 2:
            assert False
        assert x == 1
`
		got := lowerPython(t, map[string]string{"test_a.py": src})["test_a"]
		for _, c := range got.Checks {
			if c.Span.Line == 11 {
				onPath, known := got.OnModeledPath(c)
				if onPath || !known {
					t.Errorf("impossible correlated branch (assert False) reported onPath=%v known=%v", onPath, known)
				}
			}
		}
	})

	t.Run("preserves correlation through equality guard on folded value", func(t *testing.T) {
		src := `def test_a():
    ok = flag()
    if ok:
        err = None
        x = 1
    else:
        err = "bad"
        x = 2
    if err is None:
        if x == 2:
            assert False
        assert x == 1
`
		got := lowerPython(t, map[string]string{"test_a.py": src})["test_a"]
		for _, c := range got.Checks {
			if c.Span.Line == 11 {
				onPath, known := got.OnModeledPath(c)
				if onPath || !known {
					t.Errorf("impossible correlated branch via err is None reported onPath=%v known=%v", onPath, known)
				}
			}
		}
	})

	t.Run("preserves guard effects without speculative double lowering", func(t *testing.T) {
		// Guard calls flag() once; unchosen arm references missing_name which
		// must disqualify folding BEFORE eval so flag() is not evaluated twice
		// and no speculative operations/unknowns leak.
		withMissing := lowerPython(t, map[string]string{
			"test_a.py": "def test_a():\n    x = 1\n    if flag():\n        x = 2\n    else:\n        x = missing_name\n    assert x == 2\n",
		})["test_a"]
		flagOps := 0
		for _, op := range withMissing.Operations {
			if op.Name == "flag" {
				flagOps++
			}
		}
		if flagOps != 1 {
			t.Errorf("guard call flag() recorded %d operations, want 1", flagOps)
		}

		// Observable guard binding (walrus) must be visible inside both folded arms
		// and after the branch.
		withWalrus := lowerPython(t, map[string]string{
			"test_a.py": "def test_a():\n    if (g := flag()):\n        x = 1\n    else:\n        x = 2\n    assert g == x\n",
		})["test_a"]
		walrusFlagOps := 0
		for _, op := range withWalrus.Operations {
			if op.Name == "flag" {
				walrusFlagOps++
			}
		}
		if walrusFlagOps != 1 || len(withWalrus.Paths) != 1 {
			t.Errorf("walrus guard: flagOps=%d paths=%d, want 1 and 1", walrusFlagOps, len(withWalrus.Paths))
		}
	})

	t.Run("defeating controls do not fold checks, exits, calls, member writes, or captured locals", func(t *testing.T) {
		withCheck := lowerPython(t, map[string]string{
			"test_a.py": "def test_a():\n    c = flag()\n    if c:\n        assert c\n",
		})["test_a"]
		if len(withCheck.Paths) != 2 {
			t.Errorf("branch with check got %d paths, want 2", len(withCheck.Paths))
		}

		withReturn := lowerPython(t, map[string]string{
			"test_a.py": "def test_a():\n    c = flag()\n    if c:\n        return\n    assert 1 == 1\n",
		})["test_a"]
		if len(withReturn.Paths) != 2 {
			t.Errorf("branch with return got %d paths, want 2", len(withReturn.Paths))
		}

		withThrow := lowerPython(t, map[string]string{
			"test_a.py": "def test_a():\n    c = flag()\n    if c:\n        raise ValueError('bad')\n    assert 1 == 1\n",
		})["test_a"]
		if len(withThrow.Checks) != 2 {
			t.Errorf("branch with throw got %d checks, want 2", len(withThrow.Checks))
		}

		withCall := lowerPython(t, map[string]string{
			"test_a.py": "def test_a():\n    c = flag()\n    if c:\n        x = make()\n    else:\n        x = 1\n    assert x == 1\n",
		})["test_a"]
		if !withCall.Incomplete() {
			t.Errorf("branch with unresolved call must remain incomplete")
		}

		// Member writes are excluded from folding (unsafe with descriptors/setters/aliases).
		withMemberWrite := lowerPython(t, map[string]string{
			"test_a.py": "class Box:\n    def __init__(self):\n        self.v = 0\n\ndef test_a():\n    b = Box()\n    if flag():\n        b.v = 1\n    else:\n        b.v = 2\n    assert b.v == 1\n",
		})["test_a"]
		if len(withMemberWrite.Paths) != 2 || len(withMemberWrite.Checks) != 1 {
			t.Errorf("member write control: paths=%d checks=%d, want 2 and 1", len(withMemberWrite.Paths), len(withMemberWrite.Checks))
		}

		// Variable assigned only on one arm (unbound on the other) is not folded.
		withOneSideUnbound := lowerPython(t, map[string]string{
			"test_a.py": "def test_a():\n    if flag():\n        only_then = 1\n    assert 1 == 1\n",
		})["test_a"]
		if len(withOneSideUnbound.Paths) != 1 || len(withOneSideUnbound.Checks) != 1 {
			t.Errorf("one-side unbound control: paths=%d checks=%d, want 1 and 1", len(withOneSideUnbound.Paths), len(withOneSideUnbound.Checks))
		}
	})

	t.Run("bounded truth evaluation across shared, independent, nested, and budget-exhausted guards", func(t *testing.T) {
		// Shared guard agreeing true: x == y is known true on both arms.
		sharedTrue := lowerPython(t, map[string]string{
			"test_a.py": `def test_a():
    a = flag()
    x = 1 if a else 2
    y = 1 if a else 2
    if x != y:
        assert False
    if x == y:
        assert True
`,
		})["test_a"]
		if len(sharedTrue.Paths) != 1 || len(sharedTrue.Paths[0].Checks) != 1 {
			t.Errorf("shared guard agreeing true: got %d paths, %d checks on path 0, want 1 and 1", len(sharedTrue.Paths), len(sharedTrue.Paths[0].Checks))
		}

		// Shared guard agreeing false: x == y is known false on both arms.
		sharedFalse := lowerPython(t, map[string]string{
			"test_a.py": `def test_a():
    a = flag()
    x = 1 if a else 2
    y = 2 if a else 1
    if x == y:
        assert False
    assert True
`,
		})["test_a"]
		if len(sharedFalse.Paths) != 1 || len(sharedFalse.Paths[0].Checks) != 1 {
			t.Errorf("shared guard agreeing false: got %d paths, %d checks on path 0, want 1 and 1", len(sharedFalse.Paths), len(sharedFalse.Paths[0].Checks))
		}

		// Independent guards with overlapping values: must terminate (no recursion) and stay unknown (2 paths).
		indepUnknown := lowerPython(t, map[string]string{
			"test_a.py": `def test_a():
    a = flag_a()
    b = flag_b()
    x = 1 if a else 2
    y = 1 if b else 2
    if x == y:
        assert True
`,
		})["test_a"]
		if len(indepUnknown.Paths) != 2 {
			t.Errorf("independent guards unknown: got %d paths, want 2", len(indepUnknown.Paths))
		}

		// Independent guards with disjoint values: both arms agree false (1 path).
		indepFalse := lowerPython(t, map[string]string{
			"test_a.py": `def test_a():
    a = flag_a()
    b = flag_b()
    x = 1 if a else 2
    y = 3 if b else 4
    if x == y:
        assert False
    assert True
`,
		})["test_a"]
		if len(indepFalse.Paths) != 1 || len(indepFalse.Paths[0].Checks) != 1 {
			t.Errorf("independent guards agreeing false: got %d paths, %d checks on path 0, want 1 and 1", len(indepFalse.Paths), len(indepFalse.Paths[0].Checks))
		}

		// Nested guards: agreeing false (1 path) and disagreeing unknown (2 paths).
		nestedAgree := lowerPython(t, map[string]string{
			"test_a.py": `def test_a():
    a = flag_a()
    b = flag_b()
    x = (1 if b else 2) if a else 3
    if x == 4:
        assert False
    assert True
`,
		})["test_a"]
		if len(nestedAgree.Paths) != 1 || len(nestedAgree.Paths[0].Checks) != 1 {
			t.Errorf("nested guards agreeing false: got %d paths, %d checks on path 0, want 1 and 1", len(nestedAgree.Paths), len(nestedAgree.Paths[0].Checks))
		}

		nestedUnknown := lowerPython(t, map[string]string{
			"test_a.py": `def test_a():
    a = flag_a()
    b = flag_b()
    x = (1 if b else 2) if a else 3
    if x == 2:
        assert True
`,
		})["test_a"]
		if len(nestedUnknown.Paths) != 2 {
			t.Errorf("nested guards unknown: got %d paths, want 2", len(nestedUnknown.Paths))
		}

		// Budget-exhausted deep nested guards (16 leaves > maxTruthSplits):
		// must return unknown conservatively without exponential enumeration.
		budgetExhausted := lowerPython(t, map[string]string{
			"test_a.py": `def test_a():
    a = flag(1)
    b = flag(2)
    c = flag(3)
    d = flag(4)
    l0 = (1 if d else 2) if c else (3 if d else 4)
    l1 = (5 if d else 6) if c else (7 if d else 8)
    r0 = (9 if d else 10) if c else (11 if d else 12)
    r1 = (13 if d else 14) if c else (15 if d else 16)
    x = (l0 if b else l1) if a else (r0 if b else r1)
    if x == 99:
        assert True
`,
		})["test_a"]
		if len(budgetExhausted.Paths) != 2 {
			t.Errorf("budget-exhausted nested guards: got %d paths, want 2 (conservative unknown)", len(budgetExhausted.Paths))
		}

		// Cache soundness: evaluating (x == 1) outside any assumption produces
		// unknown, and evaluating it inside bothArmsAgree proves true on a=true
		// and false on a=false. Neither branch-specific answer may leak into the
		// shared/outer cache (so `(x == 1) or (x == 1)` stays open with 2 paths:
		// one running the true-arm check at line 8 and the other running the
		// distinct else-arm control at line 10), and an outer cached unknown
		// must not suppress proving `x != y` false under active assumptions.
		cacheSound := lowerPython(t, map[string]string{
			"test_a.py": `def test_a():
    a = flag()
    x = 1 if a else 2
    y = 1 if a else 2
    if (x == 1) or (x == 1):
        if x == 2:
            assert False
        assert x == 1
    else:
        assert x == 2
    if x != y:
        assert False
`,
		})["test_a"]
		if len(cacheSound.Paths) != 2 {
			t.Errorf("cache soundness: expected 2 paths for (x == 1) or (x == 1), got %d", len(cacheSound.Paths))
		}
		trueArmPaths, elseArmPaths := 0, 0
		for i, p := range cacheSound.Paths {
			var lines []int
			for _, c := range p.Checks {
				lines = append(lines, c.Span.Line)
			}
			switch {
			case slices.Equal(lines, []int{8}):
				trueArmPaths++
			case slices.Equal(lines, []int{10}):
				elseArmPaths++
			default:
				t.Errorf("cache soundness: path %d ran check lines %v, want [8] or [10]", i, lines)
			}
		}
		if trueArmPaths != 1 || elseArmPaths != 1 {
			t.Errorf("cache soundness: got %d true-arm paths and %d else-arm paths, want 1 and 1", trueArmPaths, elseArmPaths)
		}
		for _, c := range cacheSound.Checks {
			if c.Span.Line == 7 || c.Span.Line == 12 {
				onPath, known := cacheSound.OnModeledPath(c)
				if onPath || !known {
					t.Errorf("cache soundness: unreachable assert False at line %d reported onPath=%v known=%v", c.Span.Line, onPath, known)
				}
			}
		}
	})

	t.Run("folded selection near compound and short-circuit checks preserves reached checks, failures, and bypasses", func(t *testing.T) {
		src := `package p

import (
	"testing"
	"github.com/stretchr/testify/assert"
)

func TestFoldShortCircuitKnownFalseSkipsRight(t *testing.T) {
	x := 1
	if flag() {
		x = 1
	} else {
		x = 1
	}
	if assert.True(t, x == 2 && sideEffect()) {
		x = 3
	}
	assert.NotZero(t, x)
}

func TestFoldShortCircuitKnownTrueRunsRight(t *testing.T) {
	x := 1
	if flag() {
		x = 1
	} else {
		x = 1
	}
	if assert.True(t, x == 1 && other() == 3) {
		x = 3
	}
	assert.NotZero(t, x)
}

func TestFoldShortCircuitUndecidedCompound(t *testing.T) {
	x := 1
	if flag() {
		x = 2
	}
	if assert.True(t, x == 2 && other() == 3) {
		x = 3
	}
	assert.NotZero(t, x)
}

func TestFoldNearShortCircuitChecks(t *testing.T) {
	x := 1
	if flag() {
		x = 2
	}
	if assert.Equal(t, x, 2) && assert.Equal(t, other(), 3) {
		x = 3
	}
	assert.NotZero(t, x)
}

func TestFoldNearShortCircuitBypass(t *testing.T) {
	x := 1
	if flag() {
		x = 2
	}
	if ok() && assert.Equal(t, x, 2) {
		x = 3
	}
	assert.NotZero(t, x)
}
`
		tests := lowerPython(t, map[string]string{"p_test.go": src})

		// 1. Known-failing first operand (x == 2) short-circuits before sideEffect()
		// on non-empty modeled paths and reaches both the x == 2 check and NotZero.
		knownFalse := tests["TestFoldShortCircuitKnownFalseSkipsRight"]
		if len(knownFalse.Paths) == 0 {
			t.Fatalf("TestFoldShortCircuitKnownFalseSkipsRight: got 0 paths, want > 0")
		}
		var kfEqCheck, kfNotZero *graph.Check
		for _, c := range knownFalse.Checks {
			if c.Span.Line == 15 && c.Kind == "equal" {
				kfEqCheck = c
			}
			if c.Span.Line == 18 {
				kfNotZero = c
			}
		}
		if kfEqCheck == nil || kfNotZero == nil {
			t.Fatalf("TestFoldShortCircuitKnownFalseSkipsRight: missing expected checks (eq=%v notZero=%v)", kfEqCheck != nil, kfNotZero != nil)
		}
		kfReachedEq, kfReachedNZ := false, false
		for _, p := range knownFalse.Paths {
			for _, op := range p.Operations {
				if op.Name == "sideEffect" {
					t.Errorf("TestFoldShortCircuitKnownFalseSkipsRight: sideEffect() should be bypassed on modeled paths when x == 2 is known false")
				}
			}
			if slices.Contains(p.Checks, kfEqCheck) {
				kfReachedEq = true
			}
			if slices.Contains(p.Checks, kfNotZero) {
				kfReachedNZ = true
			}
		}
		if !kfReachedEq || !kfReachedNZ {
			t.Errorf("TestFoldShortCircuitKnownFalseSkipsRight: reached eq=%v notZero=%v, want both true", kfReachedEq, kfReachedNZ)
		}

		// 2. Known-true first operand (x == 1) executes other() == 3 on modeled paths
		// and reaches both compound checks plus NotZero.
		knownTrue := tests["TestFoldShortCircuitKnownTrueRunsRight"]
		if len(knownTrue.Paths) == 0 {
			t.Fatalf("TestFoldShortCircuitKnownTrueRunsRight: got 0 paths, want > 0")
		}
		var ktLeft, ktRight, ktNotZero *graph.Check
		for _, c := range knownTrue.Checks {
			if c.Span.Line == 28 && c.Kind == "equal" {
				if ktLeft == nil || c.Span.Column < ktLeft.Span.Column {
					if ktLeft != nil {
						ktRight = ktLeft
					}
					ktLeft = c
				} else {
					ktRight = c
				}
			}
			if c.Span.Line == 31 {
				ktNotZero = c
			}
		}
		if ktLeft == nil || ktRight == nil || ktNotZero == nil {
			t.Fatalf("TestFoldShortCircuitKnownTrueRunsRight: missing expected checks (left=%v right=%v notZero=%v)", ktLeft != nil, ktRight != nil, ktNotZero != nil)
		}
		ktRanOther, ktReachedBoth := false, false
		for _, p := range knownTrue.Paths {
			for _, op := range p.Operations {
				if op.Name == "other" {
					ktRanOther = true
				}
			}
			if slices.Contains(p.Checks, ktLeft) && slices.Contains(p.Checks, ktRight) && slices.Contains(p.Checks, ktNotZero) {
				ktReachedBoth = true
			}
		}
		if !ktRanOther || !ktReachedBoth {
			t.Errorf("TestFoldShortCircuitKnownTrueRunsRight: ranOther=%v reachedBoth=%v, want both true", ktRanOther, ktReachedBoth)
		}

		// 3. Undecided folded selection feeding a compound check preserves both
		// sides of the short-circuit bypass (other() skipped when x == 1, executed
		// when x == 2) and reaches all check identities.
		undecided := tests["TestFoldShortCircuitUndecidedCompound"]
		if len(undecided.Paths) == 0 {
			t.Fatalf("TestFoldShortCircuitUndecidedCompound: got 0 paths, want > 0")
		}
		var uLeft, uRight, uNotZero *graph.Check
		for _, c := range undecided.Checks {
			if c.Span.Line == 39 && c.Kind == "equal" {
				if uLeft == nil || c.Span.Column < uLeft.Span.Column {
					if uLeft != nil {
						uRight = uLeft
					}
					uLeft = c
				} else {
					uRight = c
				}
			}
			if c.Span.Line == 42 {
				uNotZero = c
			}
		}
		if uLeft == nil || uRight == nil || uNotZero == nil {
			t.Fatalf("TestFoldShortCircuitUndecidedCompound: missing expected checks (left=%v right=%v notZero=%v)", uLeft != nil, uRight != nil, uNotZero != nil)
		}
		var uBypassOther, uRanOther bool
		for _, p := range undecided.Paths {
			ran := false
			for _, op := range p.Operations {
				if op.Name == "other" {
					ran = true
				}
			}
			if ran && slices.Contains(p.Checks, uLeft) && slices.Contains(p.Checks, uRight) {
				uRanOther = true
			}
			if !ran && slices.Contains(p.Checks, uLeft) && slices.Contains(p.Checks, uNotZero) {
				uBypassOther = true
			}
		}
		if !uBypassOther || !uRanOther {
			t.Errorf("TestFoldShortCircuitUndecidedCompound: bypassOther=%v ranOther=%v, want both true", uBypassOther, uRanOther)
		}

		// 4. Short-circuit && of two testify checks: must preserve both the
		// bypass path (first check fails, second skipped) and the path where
		// both checks execute, plus the failure exit identifying firstCheck.
		both := tests["TestFoldNearShortCircuitChecks"]
		if len(both.Paths) == 0 {
			t.Fatalf("TestFoldNearShortCircuitChecks: got 0 paths, want > 0")
		}
		if len(both.Checks) != 3 {
			t.Fatalf("TestFoldNearShortCircuitChecks: got %d checks, want 3", len(both.Checks))
		}
		var firstCheck, secondCheck *graph.Check
		for _, c := range both.Checks {
			if c.Span.Line == 50 {
				if firstCheck == nil || c.Span.Column < firstCheck.Span.Column {
					if firstCheck != nil {
						secondCheck = firstCheck
					}
					firstCheck = c
				} else {
					secondCheck = c
				}
			}
		}
		if firstCheck == nil || secondCheck == nil {
			t.Fatalf("TestFoldNearShortCircuitChecks: missing line-50 checks")
		}
		var bypassPath, bothChecksPath, firstFailExit bool
		for _, p := range both.Paths {
			hasFirst := slices.Contains(p.Checks, firstCheck)
			hasSecond := slices.Contains(p.Checks, secondCheck)
			if hasFirst && !hasSecond {
				bypassPath = true
			}
			if hasFirst && hasSecond {
				bothChecksPath = true
			}
			for _, ex := range p.Exits {
				if ex.Kind == "fail" && ex.Check == firstCheck {
					firstFailExit = true
				}
			}
		}
		if !bypassPath || !bothChecksPath || !firstFailExit {
			t.Errorf("TestFoldNearShortCircuitChecks: bypassPath=%v bothChecksPath=%v firstFailExit=%v, want all true", bypassPath, bothChecksPath, firstFailExit)
		}

		// 5. Short-circuit bypass guard: preserves both the path where ok() is
		// false (assert.Equal skipped) and the path where assert.Equal runs.
		bypass := tests["TestFoldNearShortCircuitBypass"]
		if len(bypass.Paths) == 0 {
			t.Fatalf("TestFoldNearShortCircuitBypass: got 0 paths, want > 0")
		}
		if len(bypass.Checks) != 2 {
			t.Fatalf("TestFoldNearShortCircuitBypass: got %d checks, want 2", len(bypass.Checks))
		}
		var eqCheck *graph.Check
		for _, c := range bypass.Checks {
			if c.Span.Line == 61 {
				eqCheck = c
			}
		}
		if eqCheck == nil {
			t.Fatalf("TestFoldNearShortCircuitBypass: missing line-61 check")
		}
		var skippedCheck, ranCheck bool
		for _, p := range bypass.Paths {
			if slices.Contains(p.Checks, eqCheck) {
				ranCheck = true
			} else {
				skippedCheck = true
			}
		}
		if !skippedCheck || !ranCheck {
			t.Errorf("TestFoldNearShortCircuitBypass: skippedCheck=%v ranCheck=%v, want both true", skippedCheck, ranCheck)
		}
	})

	t.Run("hasVerdictChecks stays bounded on shared DAGs and long chains", func(t *testing.T) {
		// Repeated `x = x and x` builds an exponentially-sharing DAG in O(n)
		// nodes; hasVerdictChecks must terminate linearly via its visited set
		// and fail closed when a long chain exceeds maxVerdictWalk.
		var dag strings.Builder
		dag.WriteString("def test_dag():\n    x = flag()\n")
		for range 28 {
			dag.WriteString("    x = x and x\n")
		}
		dag.WriteString("    if x:\n        y = 1\n    else:\n        y = 2\n    assert y == 1\n")
		gotDag := lowerPython(t, map[string]string{"test_dag.py": dag.String()})["test_dag"]
		if len(gotDag.Checks) != 1 {
			t.Errorf("shared DAG test: got %d checks, want 1", len(gotDag.Checks))
		}

		// Long chain exceeding maxVerdictWalk fails closed (does not fold) and
		// still reaches a check embedded in one arm.
		var chain strings.Builder
		chain.WriteString("package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestLongChain(t *testing.T) {\n\tx := assert.Equal(t, a(), 1)\n")
		for i := range 70 {
			fmt.Fprintf(&chain, "\tx = x && f(%d)\n", i)
		}
		chain.WriteString("\ty := 1\n\tif x {\n\t\ty = 2\n\t}\n\tassert.NotZero(t, y)\n}\n")
		gotChain := lowerPython(t, map[string]string{"p_test.go": chain.String()})["TestLongChain"]
		if len(gotChain.Checks) != 2 {
			t.Errorf("long chain test: got %d checks, want 2", len(gotChain.Checks))
		}
	})
}

func TestKnownTypeIsInstance(t *testing.T) {
	t.Run("case 17 default decides via isinstance", func(t *testing.T) {
		files := map[string]string{
			"shop.py": `import json

DEFAULT = {"tax": 2}


class Shop:
    def __init__(self, config=DEFAULT):
        self.config = config
        self.tax = 0
        self.load()

    def load(self):
        if self.config is None:
            return
        if isinstance(self.config, dict):
            self.tax = self.config["tax"]
        elif isinstance(self.config, str) and self.config.endswith(".json"):
            with open(self.config) as file:
                self.tax = json.load(file)["tax"]
`,
			"test_shop.py": `from elsewhere import config
from shop import Shop


class Quiet(Shop):
    def load(self):
        self.tax = 5


def test_default():
    assert Shop().tax == 2


def test_none():
    assert Shop(None).tax == 0


def test_file():
    assert Shop("shop.json").tax == 2


def test_not_known():
    assert Shop(config()).tax == 2


def test_overridden():
    assert Quiet("shop.json").tax == 5
`,
		}
		tests := lowerPython(t, files)
		for _, name := range []string{"test_default", "test_none", "test_overridden"} {
			if tests[name].Incomplete() {
				for _, u := range tests[name].Unknowns {
					t.Logf("%s unknown: %s at %s:%d (extent=%v)", name, u.Reason, u.Site.Path, u.Site.Line, u.Extent)
				}
				t.Errorf("%s unexpectedly incomplete: reasons=%v", name, tests[name].Reasons)
			}
		}
		for _, name := range []string{"test_file", "test_not_known"} {
			if !tests[name].Incomplete() {
				t.Errorf("%s expected incomplete, got complete", name)
			}
		}
	})

	t.Run("table-driven builtins, subclasses, and valid tuples", func(t *testing.T) {
		src := `class Base:
    pass

class Child(Base):
    pass

class MyDict(dict):
    pass

def test_exact():
    if not isinstance({}, dict):
        assert False
    if isinstance("hi", dict):
        assert False
    if isinstance(0x10, str):
        assert False
    if isinstance(1.5, int):
        assert False
    if not isinstance("hi", (dict, str)):
        assert False
    if isinstance(1.5, (dict, str)):
        assert False
    if not isinstance(Child(), Base):
        assert False
    if isinstance(Base(), Child):
        assert False
    if isinstance(1, Base):
        assert False
    if not isinstance(MyDict(), dict):
        assert False
    assert 1 == 1
`
		got := lowerPython(t, map[string]string{"test_a.py": src})["test_exact"]
		if len(got.Paths) != 1 || len(got.Paths[0].Checks) != 1 {
			t.Errorf("expected only final assert to execute on 1 path, got %d paths with %d checks on path 0", len(got.Paths), len(got.Paths[0].Checks))
		}
	})

	t.Run("defeating controls preserve unknown for shadowed, metaclass, __new__, ABC, earlier unknown tuple elem, and annotation", func(t *testing.T) {
		cases := map[string]string{
			"shadowed isinstance": `def isinstance(a, b):
    return False

def test_a():
    if isinstance({}, dict):
        assert True
`,
			"custom metaclass": `class Meta(type):
    def __instancecheck__(cls, inst):
        return True

class Custom(metaclass=Meta):
    pass

def test_a():
    if isinstance(1, Custom):
        assert True
`,
			"custom __new__ constructor": `class Base:
    pass

class CustomNew(Base):
    def __new__(cls):
        return 1

def test_a():
    if isinstance(CustomNew(), Base):
        assert True
`,
			"external ABC base": `from abc import ABC

class Base(ABC):
    pass

def test_a():
    if isinstance(1, Base):
        assert True
`,
			"external ABC target": `from collections.abc import Mapping

def test_a():
    if isinstance({}, Mapping):
        assert True
`,
			"earlier unknown tuple element may raise before later match": `def test_a():
    bad = unknown_target()
    if isinstance("hi", (bad, str)):
        assert True
`,
			"static type annotation is not runtime proof": `def make_dict() -> dict:
    return external_call()

def test_a():
    if isinstance(make_dict(), dict):
        assert True
`,
			"unknown subject": `def test_a():
    x = unknown_val()
    if isinstance(x, dict):
        assert True
`,
			"dynamic __class__ property on subject": `class Target:
    pass

class Spoofer:
    @property
    def __class__(self):
        return Target

def test_a():
    if isinstance(Spoofer(), Target):
        assert True
`,
			"__getattribute__ override on subject": `class Target:
    pass

class Proxy:
    def __getattribute__(self, name):
        return Target if name == "__class__" else object.__getattribute__(self, name)

def test_a():
    if isinstance(Proxy(), Target):
        assert True
`,
			"inherited __class__ hook on base": `class Target:
    pass

class BaseHook:
    __class__ = Target

class Derived(BaseHook):
    pass

def test_a():
    if isinstance(Derived(), Target):
        assert True
`,
			"external base on subject may supply dynamic hooks": `from elsewhere import ExternalBase

class Target:
    pass

class Sub(ExternalBase):
    pass

def test_a():
    if isinstance(Sub(), Target):
        assert True
`,
			"__new__ returning unrelated instance": `class Target:
    pass

class Redirect:
    def __new__(cls):
        return Target()

def test_a():
    if isinstance(Redirect(), Target):
        assert True
`,
		}
		for name, src := range cases {
			got := lowerPython(t, map[string]string{"test_a.py": src})["test_a"]
			if len(got.Paths) != 2 && !got.Incomplete() {
				t.Errorf("%s: expected branch to remain open (2 paths or incomplete), got %d paths, incomplete=%v", name, len(got.Paths), got.Incomplete())
			}
		}
	})
}
