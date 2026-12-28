package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
)

func lowerSingleTest(t *testing.T, path, src string) *graph.Test {
	t.Helper()
	idx := index.New(map[string]bool{path: true}, frameworks.Builtin())
	if err := idx.Add(path, []byte(src)); err != nil {
		t.Fatal(err)
	}
	tests, readErr := idx.Open().Tests(path, graph.FileLimit)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(tests) != 1 {
		t.Fatalf("%s: expected 1 test, got %d", path, len(tests))
	}
	return tests[0]
}

func scanBundledForCaught(t *testing.T, files map[string]string) *engine.Report {
	t.Helper()
	stageFixture(t, nil, files)
	plan := bundledPlanForTests(t)
	rep := mustScan(t, plan, engine.Options{
		Severity:    "low",
		Workers:     1,
		Diagnostics: true,
		Frameworks:  frameworks.Builtin(),
	})
	return rep
}

func TestCaughtAssertionPythonHandlerCompatibilityAndRethrow(t *testing.T) {
	t.Run("assert_false_caught_by_assertion_error_matches", func(t *testing.T) {
		rep := scanBundledForCaught(t, map[string]string{
			"test_py_caught.py": `def test_caught_assertion_error():
    try:
        assert False
    except AssertionError:
        pass
`,
		})
		requireSingleTest(t, "py/assertion_error", rep, true)
		if !hasRule(rep, "T624") {
			t.Errorf("expected T624 when assert False is swallowed by except AssertionError")
		}
	})

	t.Run("assert_false_caught_by_value_error_clears_with_narrow_unknown", func(t *testing.T) {
		src := `def test_caught_value_error():
    try:
        assert False
    except ValueError:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_py_narrow.py": src})
		requireSingleTest(t, "py/value_error", rep, true)
		if hasRule(rep, "T624") {
			t.Errorf("except ValueError must not claim assert False was caught (T624), groups=%+v", rep.Groups)
		}
		gt := lowerSingleTest(t, "test_py_narrow.py", src)
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) || p.HasCaughtFailure() {
				t.Errorf("except ValueError must not catch assert False: paths=%+v", gt.Paths)
			}
		}
	})

	t.Run("assert_false_rethrown_by_assertion_error_clears", func(t *testing.T) {
		rep := scanBundledForCaught(t, map[string]string{
			"test_py_rethrow.py": `def test_rethrow_assertion_error():
    try:
        assert False
    except AssertionError:
        raise
`,
		})
		requireSingleTest(t, "py/rethrow", rep, true)
		if hasRule(rep, "T624") {
			t.Errorf("rethrowing AssertionError must clear T624, groups=%+v", rep.Groups)
		}
	})

	t.Run("explicit_raise_caught_by_exception_graph_only", func(t *testing.T) {
		src := `def test_explicit_raise_swallowed():
    try:
        raise RuntimeError("boom")
    except Exception:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{
			"test_py_explicit_raise.py": src,
		})
		requireSingleTest(t, "py/explicit_raise", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("explicit raise alone must not trigger T624, groups=%+v", rep.Groups)
		}
		gt := lowerSingleTest(t, "test_py_explicit_raise.py", src)
		saw := false
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) && p.HasCaughtFailure() {
				saw = true
			}
		}
		if !saw {
			t.Errorf("explicit raise swallowed by except Exception must still produce a successful caught path")
		}
	})
}

func TestExplicitNonAssertionThrowsAndNestedHandlers(t *testing.T) {
	// 1. Explicit matching vs mismatching non-assertion throws and nested handlers.
	t.Run("explicit_matching_narrow_value_error", func(t *testing.T) {
		src := `def test_matching_narrow():
    try:
        raise ValueError("boom")
    except ValueError:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_nested.py": src})
		requireSingleTest(t, "explicit_matching_narrow_value_error", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("explicit raise ValueError must not claim T624, groups=%+v", rep.Groups)
		}
		gt := lowerSingleTest(t, "test_nested.py", src)
		if !slices.ContainsFunc(gt.Paths, func(p *graph.Path) bool { return gt.IsPathSuccessful(p) && p.HasCaughtFailure() }) {
			t.Errorf("matching except ValueError should produce a caught successful path, paths=%+v", gt.Paths)
		}
	})
	t.Run("explicit_mismatching_narrow_key_error", func(t *testing.T) {
		src := `def test_mismatching_narrow():
    try:
        raise ValueError("boom")
    except KeyError:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_nested.py": src})
		requireSingleTest(t, "explicit_mismatching_narrow_key_error", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("mismatching except KeyError must not claim T624, groups=%+v", rep.Groups)
		}
		gt := lowerSingleTest(t, "test_nested.py", src)
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) || p.HasCaughtFailure() {
				t.Errorf("mismatching except KeyError must not catch ValueError, paths=%+v", gt.Paths)
			}
		}
	})
	t.Run("nested_inner_mismatch_outer_match_swallows_assertion", func(t *testing.T) {
		src := `def test_nested_narrow_then_broad():
    try:
        try:
            assert False
        except ValueError:
            pass
    except AssertionError:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_nested.py": src})
		requireSingleTest(t, "nested_inner_mismatch_outer_match", rep, true)
		if !hasRule(rep, "T624") {
			t.Errorf("outer except AssertionError after non-matching inner except ValueError must fire T624, groups=%+v", rep.Groups)
		}
	})
	t.Run("nested_uncertain_inner_handler_preserves_unknown", func(t *testing.T) {
		src := `def test_nested_unknown_then_broad():
    try:
        try:
            assert False
        except UnknownErr:
            pass
    except AssertionError:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_nested.py": src})
		d := requireSingleTest(t, "nested_uncertain_inner", rep, true)
		if !d.Unresolved || !slices.ContainsFunc(d.Causes, func(c engine.Cause) bool { return c.Reason == "a handler that may not take what is thrown" }) {
			t.Errorf("uncertain inner handler must record handler unknown, got Unresolved=%v causes=%+v", d.Unresolved, d.Causes)
		}
	})

	// 2. Nested broad handlers: inner rethrow caught by outer swallow -> T624;
	// inner swallow before outer rethrow -> T624; both rethrow -> clears T624.
	for _, tc := range []struct {
		name string
		src  string
		want bool
	}{
		{
			name: "nested_inner_rethrow_outer_swallow",
			src: `def test_inner_rethrow_outer_swallow():
    try:
        try:
            assert False
        except AssertionError:
            raise
    except Exception:
        pass
`,
			want: true,
		},
		{
			name: "nested_inner_swallow_outer_rethrow",
			src: `def test_inner_swallow_outer_rethrow():
    try:
        try:
            assert False
        except AssertionError:
            pass
    except Exception:
        raise
`,
			want: true,
		},
		{
			name: "nested_both_rethrow_clears",
			src: `def test_both_rethrow():
    try:
        try:
            assert False
        except AssertionError:
            raise
    except Exception:
        raise
`,
			want: false,
		},
		{
			name: "nested_handler_restores_prior_context_for_outer_rethrow",
			src: `def test_nested_handler_restores_prior_context():
    try:
        try:
            assert False
        except AssertionError:
            try:
                raise ValueError("inner")
            except Exception:
                pass
            raise
    except AssertionError:
        pass
`,
			want: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := scanBundledForCaught(t, map[string]string{"test_nested_broad.py": tc.src})
			requireSingleTest(t, tc.name, rep, true)
			if got := hasRule(rep, "T624"); got != tc.want {
				t.Errorf("%s: T624=%v, want %v (groups=%+v)", tc.name, got, tc.want, rep.Groups)
			}
		})
	}

	t.Run("nested_inner_fresh_exception_escapes_outer_assertion_handler", func(t *testing.T) {
		src := `def test_inner_fresh_exception_escapes_outer_assertion_handler():
    try:
        try:
            assert False
        except AssertionError:
            raise ValueError("fresh")
    except AssertionError:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_fresh_escape.py": src})
		requireSingleTest(t, "nested_inner_fresh_exception_escapes_outer_assertion_handler", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("fresh ValueError raised inside inner handler must escape outer AssertionError handler (no T624), groups=%+v", rep.Groups)
		}
		idx := index.New(map[string]bool{"test_fresh_escape.py": true}, frameworks.Builtin())
		if err := idx.Add("test_fresh_escape.py", []byte(src)); err != nil {
			t.Fatal(err)
		}
		tests, readErr := idx.Open().Tests("test_fresh_escape.py", graph.FileLimit)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if len(tests) != 1 {
			t.Fatalf("expected 1 test, got %d", len(tests))
		}
		for _, p := range tests[0].Paths {
			if tests[0].IsPathSuccessful(p) {
				t.Errorf("fresh ValueError raised inside inner handler must not yield a successful path under outer AssertionError handler")
			}
		}
	})
}

func TestAssertionOnlyHandlerVsCatchAllAndShadowedIdentity(t *testing.T) {
	lowerSingle := func(t *testing.T, path, src string) *graph.Test {
		t.Helper()
		idx := index.New(map[string]bool{path: true}, frameworks.Builtin())
		if err := idx.Add(path, []byte(src)); err != nil {
			t.Fatal(err)
		}
		tests, readErr := idx.Open().Tests(path, graph.FileLimit)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if len(tests) != 1 {
			t.Fatalf("%s: expected 1 test, got %d", path, len(tests))
		}
		return tests[0]
	}

	// 1. raise ValueError() with except AssertionError (assertion-only) vs except Exception (catch-all).
	t.Run("raise_value_error_with_except_assertion_error_not_caught", func(t *testing.T) {
		src := `def test_raise_value_error_assertion_handler():
    try:
        raise ValueError("boom")
    except AssertionError:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_ae.py": src})
		requireSingleTest(t, "raise_ve/assertion_error", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("except AssertionError must not claim raise ValueError() was caught (T624), groups=%+v", rep.Groups)
		}
		gt := lowerSingle(t, "test_ae.py", src)
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) {
				t.Errorf("except AssertionError on raise ValueError() must not produce a successful path")
			}
			if p.HasCaughtFailure() {
				t.Errorf("except AssertionError on raise ValueError() must not produce a caught failure")
			}
		}
	})

	t.Run("raise_value_error_with_except_exception_caught", func(t *testing.T) {
		src := `def test_raise_value_error_exception_handler():
    try:
        raise ValueError("boom")
    except Exception:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_ex.py": src})
		requireSingleTest(t, "raise_ve/exception", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("explicit raise ValueError() alone must not trigger T624, groups=%+v", rep.Groups)
		}
		gt := lowerSingle(t, "test_ex.py", src)
		sawCaughtSuccess := false
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) && p.HasCaughtFailure() {
				sawCaughtSuccess = true
			}
		}
		if !sawCaughtSuccess {
			t.Errorf("except Exception catching raise ValueError() must produce a successful caught path")
		}
	})

	// 2. assert False with locally shadowed AssertionError vs builtin AssertionError.
	t.Run("assert_false_with_shadowed_local_class_assertion_error_abstains", func(t *testing.T) {
		src := `class AssertionError(Exception):
    pass

def test_shadowed_class():
    try:
        assert False
    except AssertionError:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_shadow_cls.py": src})
		requireSingleTest(t, "shadow_cls", rep, true)
		if hasRule(rep, "T624") {
			t.Errorf("local class AssertionError must not claim builtin assert False was caught, groups=%+v", rep.Groups)
		}
		gt := lowerSingle(t, "test_shadow_cls.py", src)
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) || p.HasCaughtFailure() {
				t.Errorf("shadowed AssertionError class must not produce a successful or caught path")
			}
		}
	})

	t.Run("assert_false_with_rebound_assertion_error_abstains", func(t *testing.T) {
		src := `AssertionError = ValueError

def test_shadowed_assign():
    try:
        assert False
    except AssertionError:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_shadow_assign.py": src})
		requireSingleTest(t, "shadow_assign", rep, true)
		if hasRule(rep, "T624") {
			t.Errorf("rebound AssertionError must not claim builtin assert False was caught, groups=%+v", rep.Groups)
		}
		gt := lowerSingle(t, "test_shadow_assign.py", src)
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) || p.HasCaughtFailure() {
				t.Errorf("rebound AssertionError must not produce a successful or caught path")
			}
		}
	})

	t.Run("assert_false_with_builtin_assertion_error_matches", func(t *testing.T) {
		src := `def test_builtin_assertion_error():
    try:
        assert False
    except AssertionError:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_builtin_ae.py": src})
		requireSingleTest(t, "builtin_ae", rep, true)
		if !hasRule(rep, "T624") {
			t.Errorf("builtin except AssertionError catching assert False must trigger T624")
		}
		gt := lowerSingle(t, "test_builtin_ae.py", src)
		sawCaughtSuccess := false
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) && p.HasCaughtFailure() {
				sawCaughtSuccess = true
			}
		}
		if !sawCaughtSuccess {
			t.Errorf("builtin except AssertionError catching assert False must produce a successful caught path")
		}
	})

	t.Run("python_system_exit_under_except_exception_not_caught", func(t *testing.T) {
		src := `def test_system_exit_except_exception():
    try:
        raise SystemExit(1)
    except Exception:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_sysexit_ex.py": src})
		requireSingleTest(t, "sysexit/exception", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("except Exception must not catch raise SystemExit(1), groups=%+v", rep.Groups)
		}
		gt := lowerSingle(t, "test_sysexit_ex.py", src)
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) || p.HasCaughtFailure() {
				t.Errorf("except Exception on raise SystemExit(1) must not produce a successful or caught path")
			}
		}
	})

	t.Run("python_system_exit_under_except_base_exception_caught", func(t *testing.T) {
		src := `def test_system_exit_except_base_exception():
    try:
        raise SystemExit(1)
    except BaseException:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_sysexit_base.py": src})
		requireSingleTest(t, "sysexit/base_exception", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("explicit raise SystemExit(1) alone must not trigger T624, groups=%+v", rep.Groups)
		}
		gt := lowerSingle(t, "test_sysexit_base.py", src)
		saw := false
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) && p.HasCaughtFailure() {
				saw = true
			}
		}
		if !saw {
			t.Errorf("except BaseException catching raise SystemExit(1) must produce a successful caught path")
		}
	})

	t.Run("python_unresolved_raise_under_except_exception_abstains", func(t *testing.T) {
		src := `def test_unresolved_raise_except_exception():
    try:
        raise make_error()
    except Exception:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_unres_raise.py": src})
		requireSingleTest(t, "unres_raise/exception", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("except Exception must abstain on unresolved raise make_error(), groups=%+v", rep.Groups)
		}
		gt := lowerSingle(t, "test_unres_raise.py", src)
		for _, p := range gt.Paths {
			if !p.Unknown && (gt.IsPathSuccessful(p) || p.HasCaughtFailure()) {
				t.Errorf("except Exception on unresolved raise must not produce a proven successful or caught path: %+v", p)
			}
		}
	})

}

func TestCaughtAssertionHandlerFallbackAndFixtureSpan(t *testing.T) {
	for _, tc := range []struct {
		name, handler string
		swallowed     bool
	}{
		{"direct", "assert got == ['b', 'a']", false},
		{"helper", "check_reversed(got)", false},
		{"branch", "if True: check_reversed(got)", false},
		{"loop", "for want in (['b', 'a'],): assert got == want", false},
		{"unreachable", "if False: check_reversed(got)", true},
		{"unused result", "identity(got)", true},
		{"caught again", "try:\n            check_reversed(got)\n        except AssertionError:\n            pass", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := scanBundledForCaught(t, map[string]string{
				"prod.py": "def render(x):\n    return x\n",
				"test_fallback.py": `from prod import render

def identity(items): return items
def check_reversed(items): assert items == ["b", "a"]

def test_alternate_order():
    got = render(["a", "b"])
    try:
        assert got == ["a", "b"]
    except AssertionError:
        ` + tc.handler + "\n",
			})
			d := requireSingleTest(t, tc.name, rep, true)
			found := false
			for _, g := range rep.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == "T624" && f.Span.Line == 9 {
						found = true
					}
				}
			}
			if found != tc.swallowed || !tc.swallowed && (hasRule(rep, "T624") || d.Checks < 2) {
				t.Fatalf("outer failure swallowed = %v, checks = %d, findings = %+v", found, d.Checks, rep.Groups)
			}
		})
	}

	t.Run("vacuous_and_constant_equality_in_handler_still_match_t624", func(t *testing.T) {
		for name, handlerCheck := range map[string]string{
			"positive_constant": "assert True",
			"equal_constant":    "assert 1 == 1",
		} {
			t.Run(name, func(t *testing.T) {
				rep := scanBundledForCaught(t, map[string]string{
					"prod.py":                 "def render(x):\n    return x\n",
					"test_vacuous_handler.py": "from prod import render\n\ndef test_vacuous_catch():\n    got = render([\"a\", \"b\"])\n    try:\n        assert got == [\"a\", \"b\"]\n    except AssertionError:\n        " + handlerCheck + "\n",
				})
				if !hasRule(rep, "T624") {
					t.Fatalf("T624 must still match when except AssertionError only runs %q", handlerCheck)
				}
			})
		}
	})

	t.Run("earlier_handler_check_does_not_mask_later_swallowed_failure", func(t *testing.T) {
		rep := scanBundledForCaught(t, map[string]string{
			"prod.py": "def render(x):\n    return x\n",
			"test_two_handlers.py": `from prod import render

def test_earlier_handler_then_swallow():
    got = render(["a", "b"])
    try:
        assert got == ["a", "b"]
    except AssertionError:
        assert got == ["b", "a"]
    try:
        assert got == ["c"]
    except AssertionError:
        pass
`,
		})
		var found []engine.Finding
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T624" {
					found = append(found, f)
				}
			}
		}
		if len(found) == 0 {
			t.Fatalf("T624 must still match later swallowed failure even when an earlier handler asserted a fallback")
		}
		for _, f := range found {
			if f.Span.Path != "test_two_handlers.py" || f.Span.Line != 10 {
				t.Errorf("T624 blamed %s:%d instead of the swallowed check at test_two_handlers.py:10", f.Span.Path, f.Span.Line)
			}
			requireCaughtWitness(t, f, f.Span.Line-1, f.Span.Line+1)
		}
	})

	t.Run("swallowed_failure_with_fixture_and_intest_loops_blames_check", func(t *testing.T) {
		rep := scanBundledForCaught(t, map[string]string{
			"conftest.py": `import pytest

@pytest.fixture(autouse=True)
def _clean_env():
    for key in ["A", "B"]:
        pass
`,
			"prod.py": "def compute(x):\n    return x + 1\n",
			"test_fixture_span.py": `from prod import compute

def test_swallowed_with_loops():
    for step in [1, 2]:
        got = compute(step)
    try:
        assert got == 3
    except AssertionError:
        pass
`,
		})
		var found []engine.Finding
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T624" {
					found = append(found, f)
				}
			}
		}
		if len(found) == 0 {
			t.Fatalf("expected T624 on swallowed assertion with fixture and in-test loops, groups=%+v", rep.Groups)
		}
		for _, f := range found {
			if f.Span.Path != "test_fixture_span.py" || f.Span.Line != 7 {
				t.Errorf("T624 blamed %s:%d instead of the swallowed check at test_fixture_span.py:7", f.Span.Path, f.Span.Line)
			}
			requireCaughtWitness(t, f, f.Span.Line-1, f.Span.Line+1)
		}
	})

	t.Run("zero_iteration_path_with_unrelated_caught_exception_keeps_loop_span_and_evidence", func(t *testing.T) {
		hasSite := func(sites []graph.Span, path string, line int) bool {
			return slices.ContainsFunc(sites, func(s graph.Span) bool {
				return s.Path == path && s.Line == line
			})
		}
		const prod = "import sys\ndef fetch():\n    return sys.argv[1:]\n"
		for _, tc := range []struct {
			name        string
			files       map[string]string
			wantPath    string
			wantLine    int
			wantRelated []graph.Span
		}{
			{
				name: "try_except_prefix",
				files: map[string]string{
					"prod.py": prod,
					"test_unrelated_catch.py": `from prod import fetch

def test_loop_after_ordinary_catch():
    try:
        raise ValueError("ignored")
    except ValueError:
        pass
    rows = fetch()
    for row in rows:
        assert row
`,
				},
				wantPath:    "test_unrelated_catch.py",
				wantLine:    9,
				wantRelated: []graph.Span{{Path: "test_unrelated_catch.py", Line: 4}},
			},
			{
				name: "no_prefix_control",
				files: map[string]string{
					"prod.py": prod,
					"test_no_prefix.py": `from prod import fetch

def test_loop_only():
    rows = fetch()
    for row in rows:
        assert row
`,
				},
				wantPath: "test_no_prefix.py",
				wantLine: 5,
			},
			{
				name: "dynamic_if_prefix",
				files: map[string]string{
					"prod.py": prod,
					"test_if_prefix.py": `import sys
from prod import fetch

def test_loop_after_dynamic_if():
    if len(sys.argv) > 10:
        pass
    rows = fetch()
    for row in rows:
        assert row
`,
				},
				wantPath:    "test_if_prefix.py",
				wantLine:    8,
				wantRelated: []graph.Span{{Path: "test_if_prefix.py", Line: 5}},
			},
			{
				name: "constant_if_prefix",
				files: map[string]string{
					"prod.py": prod,
					"test_if_const.py": `from prod import fetch

def test_loop_after_const_if():
    flag = True
    if flag:
        pass
    rows = fetch()
    for row in rows:
        assert row
`,
				},
				wantPath:    "test_if_const.py",
				wantLine:    8,
				wantRelated: []graph.Span{{Path: "test_if_const.py", Line: 5}},
			},
			{
				name: "try_finally_prefix",
				files: map[string]string{
					"prod.py": prod,
					"test_try_finally.py": `from prod import fetch

def test_loop_after_try_finally():
    try:
        x = 1
    finally:
        x = 2
    rows = fetch()
    for row in rows:
        assert row
`,
				},
				wantPath:    "test_try_finally.py",
				wantLine:    9,
				wantRelated: []graph.Span{{Path: "test_try_finally.py", Line: 4}},
			},
			{
				name: "unchecked_for_prefix",
				files: map[string]string{
					"prod.py": prod,
					"test_two_zero.py": `from prod import fetch

def test_loop_after_unchecked_loop():
    for a in fetch():
        pass
    for b in fetch():
        assert b
`,
				},
				wantPath:    "test_two_zero.py",
				wantLine:    6,
				wantRelated: []graph.Span{{Path: "test_two_zero.py", Line: 4}},
			},
			{
				name: "multi_visit_setup_loop_keeps_decl",
				files: map[string]string{
					"prod.py": prod,
					"test_multi_visit.py": `from prod import fetch

def test_setup_then_dynamic():
    for k in [1, 2]:
        pass
    rows = fetch()
    for row in rows:
        assert row
`,
				},
				wantPath: "test_multi_visit.py",
				wantLine: 3,
				wantRelated: []graph.Span{
					{Path: "test_multi_visit.py", Line: 4},
					{Path: "test_multi_visit.py", Line: 7},
				},
			},
			{
				name: "multi_visit_fixture_loop_keeps_decl",
				files: map[string]string{
					"conftest.py": `import pytest

@pytest.fixture(autouse=True)
def _clean():
    for k in ["a", "b"]:
        pass
`,
					"prod.py": prod,
					"test_fixture_loop.py": `from prod import fetch

def test_with_fixture_loop():
    rows = fetch()
    for row in rows:
        assert row
`,
				},
				wantPath: "test_fixture_loop.py",
				wantLine: 3,
				wantRelated: []graph.Span{
					{Path: "conftest.py", Line: 5},
					{Path: "test_fixture_loop.py", Line: 5},
				},
			},
			{
				name: "external_helper_loop_after_const_if_keeps_decl",
				files: map[string]string{
					"prod.py": prod,
					"test_helper_const_if.py": `from prod import fetch
def verify(rows):
    for row in rows:
        assert row
def test_x():
    flag = True
    if flag:
        pass
    verify(fetch())
`,
				},
				wantPath: "test_helper_const_if.py",
				wantLine: 5,
				wantRelated: []graph.Span{
					{Path: "test_helper_const_if.py", Line: 3},
					{Path: "test_helper_const_if.py", Line: 7},
				},
			},
			{
				name: "external_helper_loop_after_unchecked_for_keeps_decl",
				files: map[string]string{
					"prod.py": prod,
					"test_helper_unchecked_for.py": `from prod import fetch
def verify(rows):
    for row in rows:
        assert row
def test_x():
    for a in fetch():
        pass
    verify(fetch())
`,
				},
				wantPath: "test_helper_unchecked_for.py",
				wantLine: 5,
				wantRelated: []graph.Span{
					{Path: "test_helper_unchecked_for.py", Line: 3},
					{Path: "test_helper_unchecked_for.py", Line: 6},
				},
			},
			{
				name: "external_helper_loop_before_trailing_if_keeps_decl",
				files: map[string]string{
					"prod.py": prod,
					"test_helper_trailing_if.py": `from prod import fetch
def verify(rows):
    for row in rows:
        assert row
def test_x():
    verify(fetch())
    flag = True
    if flag:
        pass
`,
				},
				wantPath: "test_helper_trailing_if.py",
				wantLine: 5,
				wantRelated: []graph.Span{
					{Path: "test_helper_trailing_if.py", Line: 3},
					{Path: "test_helper_trailing_if.py", Line: 8},
				},
			},
			{
				name: "external_helper_loop_no_prefix_control",
				files: map[string]string{
					"prod.py": prod,
					"test_helper_no_prefix.py": `from prod import fetch
def verify(rows):
    for row in rows:
        assert row
def test_x():
    verify(fetch())
`,
				},
				wantPath: "test_helper_no_prefix.py",
				wantLine: 5,
				wantRelated: []graph.Span{
					{Path: "test_helper_no_prefix.py", Line: 3},
				},
			},
			{
				name: "external_helper_loop_multi_visit_setup_keeps_decl",
				files: map[string]string{
					"prod.py": prod,
					"test_helper_multi_visit.py": `from prod import fetch
def verify(rows):
    for row in rows:
        assert row
def test_x():
    for k in [1, 2]:
        pass
    verify(fetch())
`,
				},
				wantPath: "test_helper_multi_visit.py",
				wantLine: 5,
				wantRelated: []graph.Span{
					{Path: "test_helper_multi_visit.py", Line: 3},
					{Path: "test_helper_multi_visit.py", Line: 6},
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rep := scanBundledForCaught(t, tc.files)
				var t621 []engine.Finding
				for _, g := range rep.Groups {
					for _, f := range g.Findings {
						if f.Rule.ID == "T624" {
							t.Errorf("unexpected T624 finding: %+v", f)
						}
						if f.Rule.ID == "T621" {
							t621 = append(t621, f)
						}
					}
				}
				if len(t621) == 0 {
					t.Fatalf("expected T621 finding, groups=%+v", rep.Groups)
				}
				for _, f := range t621 {
					if f.Span.Path != tc.wantPath || f.Span.Line != tc.wantLine {
						t.Errorf("T621 primary span = %s:%d, want %s:%d (related=%+v)", f.Span.Path, f.Span.Line, tc.wantPath, tc.wantLine, f.Related)
					}
					for _, rel := range tc.wantRelated {
						if !hasSite(f.Related, rel.Path, rel.Line) {
							t.Errorf("T621 related = %+v, want site %s:%d", f.Related, rel.Path, rel.Line)
						}
					}
				}
			})
		}

		for _, tc := range []struct {
			name  string
			files map[string]string
		}{
			{
				name: "external_helper_loop_nonempty_list_clear",
				files: map[string]string{
					"prod.py": prod,
					"test_helper_nonempty.py": `from prod import fetch
def verify(rows):
    for row in rows:
        assert row
def test_x():
    flag = True
    if flag:
        pass
    verify(["a"])
`,
				},
			},
			{
				name: "external_helper_loop_prechecked_rows_clear",
				files: map[string]string{
					"prod.py": prod,
					"test_helper_prechecked.py": `from prod import fetch
def verify(rows):
    for row in rows:
        assert row
def test_x():
    rows = fetch()
    assert rows
    verify(rows)
`,
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rep := scanBundledForCaught(t, tc.files)
				if rep.Run.Tests != 1 {
					t.Fatalf("tests = %d, want 1", rep.Run.Tests)
				}
				for _, g := range rep.Groups {
					for _, f := range g.Findings {
						if f.Rule.ID == "T621" || f.Rule.ID == "T624" {
							t.Errorf("unexpected %s finding on clear control: %+v", f.Rule.ID, f)
						}
					}
				}
			})
		}

		t.Run("caught_priority_and_loop_span_after_unrelated_try", func(t *testing.T) {
			rep := scanBundledForCaught(t, map[string]string{
				"prod.py": prod,
				"test_caught_and_loop.py": `from prod import fetch

def test_caught_inside_loop_after_try():
    try:
        raise ValueError("ignored")
    except ValueError:
        pass
    rows = fetch()
    for row in rows:
        try:
            assert row
        except AssertionError:
            pass
`,
			})
			var t621, t624 []engine.Finding
			for _, g := range rep.Groups {
				for _, f := range g.Findings {
					switch f.Rule.ID {
					case "T621":
						t621 = append(t621, f)
					case "T624":
						t624 = append(t624, f)
					}
				}
			}
			if len(t624) == 0 {
				t.Fatalf("expected T624 finding, groups=%+v", rep.Groups)
			}
			for _, f := range t624 {
				if f.Span.Path != "test_caught_and_loop.py" || f.Span.Line != 11 {
					t.Errorf("T624 primary span = %s:%d, want test_caught_and_loop.py:11", f.Span.Path, f.Span.Line)
				}
				requireCaughtWitness(t, f, 10, 12)
			}
			if len(t621) == 0 {
				t.Fatalf("expected T621 finding, groups=%+v", rep.Groups)
			}
			for _, f := range t621 {
				if f.Span.Path != "test_caught_and_loop.py" || f.Span.Line != 9 {
					t.Errorf("T621 primary span = %s:%d, want test_caught_and_loop.py:9 (related=%+v)", f.Span.Path, f.Span.Line, f.Related)
				}
				if !hasSite(f.Related, "test_caught_and_loop.py", 4) {
					t.Errorf("T621 related = %+v, want unrelated try site test_caught_and_loop.py:4", f.Related)
				}
			}
		})
	})
}

func TestHandlerWithoutModeledTypes(t *testing.T) {
	const file = "test_total.py"
	for _, tc := range []struct {
		clause, body string
		caught       bool
	}{
		{"except", "pass", true},
		{"except* ValueError", "pass", false},
		{"except* AssertionError", "pass", false},
		{"except* Exception", "raise", false},
	} {
		t.Run(tc.clause, func(t *testing.T) {
			src := "def test_total():\n    try:\n        assert False\n    " + tc.clause + ":\n        " + tc.body + "\n"
			report := scanBundledForCaught(t, map[string]string{file: src})
			requireSingleTest(t, file, report, true)
			if got := hasRule(report, "T624"); got != tc.caught {
				t.Errorf("T624 = %t, want %t", got, tc.caught)
			}
			test := lowerSingleTest(t, file, src)
			if tc.caught {
				return
			}
			var caught, escaped bool
			for _, p := range test.Paths {
				if test.IsPathSuccessful(p) {
					t.Error("unmodeled handler established a successful path")
				}
				caught = caught || p.Unknown && p.HasCaughtFailure()
				escaped = escaped || !p.HasCaughtFailure() && p.HasExit("throw")
			}
			if !caught || !escaped {
				t.Errorf("possible catch %t, possible escape %t", caught, escaped)
			}
			if tc.body == "raise" && !slices.ContainsFunc(test.Unknowns, func(u *graph.Unknown) bool { return u.Jumps }) {
				t.Error("lost transfer inside handler")
			}
		})
	}
}

func TestCaughtAssertionTruth(t *testing.T) {
	for _, tc := range []struct {
		expr           string
		always, caught bool
	}{
		{"True", true, false},
		{"1 == 1", true, false}, {"1 == 2", false, true},
		{"'a' == 'a'", true, false}, {"'a' == 'b'", false, true},
		{"True == True", true, false}, {"True == False", false, true},
		{"0.5", true, false}, {"+0.5", true, false}, {"-0.5", true, false},
		{"-0.0", false, true}, {"+0", false, true}, {"0", false, true},
		{"-Price()", false, true},
		{"tmp_path.name", false, true},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			r := scanBundledForCaught(t, map[string]string{
				"test_price.py": "class Price:\n    def __neg__(self): return 0\n\ndef test_price(tmp_path):\n    try:\n        assert " + tc.expr + "\n    except AssertionError:\n        pass\n",
			})
			if always, caught := hasRule(r, "T405"), hasRule(r, "T624"); always != tc.always || caught != tc.caught {
				t.Errorf("always passes = %v, caught failure = %v, want %v and %v", always, caught, tc.always, tc.caught)
			}
		})
	}
}

func TestCaughtProductionResult(t *testing.T) {
	for _, expr := range []string{"obj.amount(items)==3", "obj.quote(items)['ready']==3", "ordinary()==3"} {
		t.Run(expr, func(t *testing.T) {
			r := scanBundledForCaught(t, map[string]string{
				"price.py":      priceReader,
				"test_price.py": readPrice + "    try:\n        assert " + expr + "\n    except AssertionError:\n        pass\n",
			})
			if !hasRule(r, "T624") || hasRule(r, "T405") {
				t.Fatal("failure of the production check is swallowed")
			}
		})
	}
}

func TestCaughtProductionTruth(t *testing.T) {
	for _, annotation := range []string{"", " -> bool"} {
		for _, expr := range []string{"ready('example')", "ready('example') == True"} {
			t.Run(expr+annotation, func(t *testing.T) {
				r := scanBundledForCaught(t, map[string]string{
					"service.py":      "import requests\ndef ready(url)" + annotation + ":\n    return requests.get(url).ok\n",
					"test_service.py": "from service import ready\ndef test_ready():\n    try:\n        assert " + expr + "\n    except AssertionError:\n        pass\n",
				})
				if !hasRule(r, "T624") || hasRule(r, "T405") {
					t.Fatal("a failed production check can end in success")
				}
			})
		}
	}
}

func TestCaughtCallbackCheck(t *testing.T) {
	for _, expr := range []string{"calls == 1", "1 == calls", "calls >= 1"} {
		t.Run(expr, func(t *testing.T) {
			r := scanBundledForCaught(t, map[string]string{
				"service.py": "import requests\ndef notify(done):\n    requests.get('https://example.invalid')\n    done()\n",
				"test_service.py": `from service import notify

def test_notify():
    calls = 0
    def count():
        nonlocal calls
        calls += 1
    notify(count)
    try:
        assert ` + expr + `
    except AssertionError:
        pass
`,
			})
			if !hasRule(r, "T624") || hasRule(r, "T405") {
				t.Fatal("the test swallows a failure to notify")
			}
		})
	}
}

func TestWrittenComparisonPaths(t *testing.T) {
	for _, rhs := range []string{"1", "2"} {
		for path, src := range map[string]string{
			"match_test.go": "package match\nimport (\"testing\"; \"github.com/stretchr/testify/require\")\nfunc TestMatch(t *testing.T){ require.Equal(t,1," + rhs + ") }\n",
			"test_match.py": "def test_match():\n    assert 1 == " + rhs + "\n",
		} {
			d := lowerSingleTest(t, path, src)
			if len(d.Checks) != 1 || len(d.Paths) == 0 {
				t.Fatalf("%s: expected paths for one comparison", path)
			}
			for _, p := range d.Paths {
				if p.Unknown || d.IsPathSuccessful(p) != (rhs == "1") {
					t.Errorf("%s: 1 == %s unexpected path %+v", path, rhs, p)
				}
			}
		}
	}
}

// A test can consume a detached rejection, but it cannot rescue a hook
// which already failed by returning the same handle to its runner.
func TestCaughtAssertionRequiresSuccessfulSetup(t *testing.T) {
	for _, runner := range []string{"@jest/globals", "vitest"} {
		for _, ext := range []string{"js", "ts", "tsx"} {
			for _, tc := range []struct {
				name, setup string
				runs        bool
			}{
				{"returned", "() => { saved = reject(); return saved }", false},
				{"direct", "() => reject()", false},
				{"awaited", "async () => { await reject() }", false},
				{"detached", "() => { saved = reject() }", true},
				{"resolved", "() => { saved = ok(); return saved }", true},
			} {
				t.Run(runner+"/"+ext+"/"+tc.name, func(t *testing.T) {
					path := "case.test." + ext
					src := "import {test, beforeEach, expect} from '" + runner + "';\n" + `
let saved;
async function reject() { throw 3 }
async function ok() {}
async function verify() { expect(41).toBe(42) }
beforeEach(` + tc.setup + `);
test("case", async () => {
    try { await saved } catch (e) {}
    try { await verify() } catch (e) {}
});
`
					g := lowerSingleTest(t, path, src)
					if g.Incomplete() || len(g.Checks) != 1 || g.IsIdle(g.Checks[0]) == tc.runs {
						t.Fatalf("expected assertion reached=%t, checks %d, reasons %v", tc.runs, len(g.Checks), g.Reasons)
					}
					if slices.ContainsFunc(g.Paths, g.IsPathSuccessful) != tc.runs {
						t.Fatalf("unexpected successful completion, paths %v", g.Paths)
					}
					r := scanBundledForCaught(t, map[string]string{path: src})
					f := findRuleFinding(r, "T624")
					if (f != nil) != tc.runs || f != nil && (f.Span.Line != g.Checks[0].Line || f.Witness == nil || f.Witness.Type != "feasible_path") {
						t.Fatalf("expected caught check witness=%t, got %+v", tc.runs, f)
					}
				})
			}
		}
	}
}
