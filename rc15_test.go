package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

type rc15ScanResult struct {
	plan       *query.Plan
	files      map[string]string
	discovered map[string]bool
	declPath   map[string]string
	unresolved map[string]bool
	witnesses  map[string]*engine.Witness
}

const rc15RuleYAML = `schema: thinmint.rules/v1
rules:
- id: EmptyIteration
  title: Checks hold for an empty result
  scope: test
  about: checks
  severity: low
  claim: admits
  select:
    from: test.results
    as: res
    where:
      all:
      - fact: [production, res.origin]
      - not:
          call: [test.reached, test, res]
      - fact: [accepts_empty_collection, test, res]
  witness: typed_value
  risk: Every modeled check on this production result still holds when the result is empty, because checks run only inside an iteration or universal quantifier over it.
  advice: Assert the expected size or at least one expected element before iterating.
- id: ProductionResult
  title: Production result probe
  scope: test
  about: checks
  severity: low
  claim: cannot_fail
  select:
    from: test.results
    as: res
    where:
      fact: [production, res.origin]
  witness: source_span
  risk: Probe rule for independent production attribution verification.
  advice: Probe only.
`

func scanRC15Files(t *testing.T, files map[string]string) rc15ScanResult {
	t.Helper()
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		testgit.Run(t, dir, args...)
	}
	runGit("init", "-q")
	for rel, body := range files {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")

	orig, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	testgit.IsolateProcess(t)

	rulePath := filepath.Join(t.TempDir(), "rc15.yaml")
	if err := os.WriteFile(rulePath, []byte(rc15RuleYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	plan, err := compile(rulePath, false)
	if err != nil {
		t.Fatal(err)
	}
	rep := mustScan(t, plan, engine.Options{Severity: "low", Rules: []string{"EmptyIteration"}, Diagnostics: true})
	res := rc15ScanResult{
		plan:       plan,
		files:      files,
		discovered: map[string]bool{},
		declPath:   map[string]string{},
		unresolved: map[string]bool{},
		witnesses:  map[string]*engine.Witness{},
	}
	for _, d := range rep.Diagnostics {
		res.discovered[d.Test] = true
		res.declPath[d.Test] = d.Declaration.Path
		if d.Unresolved {
			res.unresolved[d.Test] = true
		}
	}
	for _, g := range rep.Groups {
		res.discovered[g.Test] = true
		for _, f := range g.Findings {
			if f.Rule.ID == "EmptyIteration" {
				res.witnesses[g.Test] = f.Witness
			}
		}
	}
	return res
}

func assertRC15Results(t *testing.T, res rc15ScanResult, positives, rejectedControls, abstainedControls []string) {
	t.Helper()
	for _, pos := range positives {
		if !res.discovered[pos] {
			t.Errorf("%s: test declaration was not discovered (discovered=%v)", pos, res.discovered)
			continue
		}
		w, ok := res.witnesses[pos]
		if !ok {
			t.Errorf("%s: expected EmptyIteration, got witnesses=%v unresolved=%v", pos, res.witnesses, res.unresolved[pos])
			continue
		}
		if w == nil || w.Type != "collection" || w.Value != "[]" {
			t.Errorf("%s: expected validated empty collection witness, got %+v", pos, w)
		}
	}
	for _, ctrl := range rejectedControls {
		if !res.discovered[ctrl] {
			t.Errorf("control %s: test declaration was not discovered (discovered=%v)", ctrl, res.discovered)
			continue
		}
		if w, ok := res.witnesses[ctrl]; ok {
			t.Errorf("control %s unexpectedly reported EmptyIteration with witness %+v", ctrl, w)
		}
		if res.unresolved[ctrl] {
			t.Errorf("control %s cleared via unresolved/unknown rather than genuine rejection", ctrl)
		}
	}
	for _, ctrl := range abstainedControls {
		if !res.discovered[ctrl] {
			t.Errorf("abstention control %s: test declaration was not discovered (discovered=%v)", ctrl, res.discovered)
			continue
		}
		if w, ok := res.witnesses[ctrl]; ok {
			t.Errorf("abstention control %s unexpectedly reported EmptyIteration with witness %+v", ctrl, w)
		}
	}
}

func TestRC15VacuousIterationPython(t *testing.T) {
	res := scanRC15Files(t, map[string]string{
		"app.py": `def normalize(xs):
    out = list(xs)
    return out
`,
		"test_rc15.py": `from app import normalize

def test_for_loop_over_prod():
    for name in normalize(["a"]):
        assert name == "a"

def test_all_quantifier_over_prod():
    assert all(n == "z" for n in normalize(["z"]))

def test_nonnegative_len_still_vacuous():
    out = normalize(["a"])
    assert len(out) >= 0
    for name in out:
        assert name == "a"

def test_control_len_checked():
    out = normalize(["a", "b"])
    assert len(out) == 2
    for name in out:
        assert name == "a"

def test_control_len_gt_zero():
    out = normalize(["a"])
    assert len(out) > 0
    for name in out:
        assert name == "a"

def test_control_literal_loop():
    for name in ["a", "b"]:
        assert name == "a"

def test_control_any_quantifier():
    assert any(n == "z" for n in normalize(["z"]))

def test_control_unknown_escape():
    out = normalize(["a"])
    unknown_check(out)
    for name in out:
        assert name == "a"

def test_nonstrict_zip_vacuous():
    got = normalize(["B", "a"])
    for a, b in zip(got, ["b", "a"]):
        assert a == b

def test_control_strict_zip_raises_on_empty():
    got = normalize(["B", "a"])
    for a, b in zip(got, ["b", "a"], strict=True):
        assert a == b

def test_control_shadowed_zip():
    def zip(a, b):
        return [(a, b)]
    got = normalize(["B", "a"])
    for a, b in zip(got, ["b", "a"]):
        assert a == b
`,
	})
	assertRC15Results(t, res,
		[]string{"test_for_loop_over_prod", "test_all_quantifier_over_prod", "test_nonnegative_len_still_vacuous", "test_nonstrict_zip_vacuous"},
		[]string{"test_control_len_checked", "test_control_len_gt_zero", "test_control_literal_loop", "test_control_any_quantifier", "test_control_strict_zip_raises_on_empty"},
		[]string{"test_control_unknown_escape", "test_control_shadowed_zip"},
	)
}

func TestRC15RustProductionAttributionAndReplay(t *testing.T) {
	res := scanRC15Files(t, map[string]string{
		"src/weekday_set.rs": `pub struct WeekdaySet(u8);

pub fn normalize(xs: &[i32]) -> Vec<i32> {
    let mut out = Vec::new();
    for x in xs {
        if *x > 0 {
            out.push(*x);
        }
    }
    out
}

pub fn normalize_vec(xs: Vec<i32>) -> Vec<i32> {
    let mut out = Vec::new();
    for x in xs {
        if x > 0 {
            out.push(x);
        }
    }
    out
}

pub struct PairStream;

impl PairStream {
    pub fn zip(&self, _peer: &[i32]) -> Vec<(i32, i32)> {
        let mut out = Vec::new();
        out.push((1, 1));
        out
    }
}

pub fn make_stream() -> PairStream {
    PairStream
}

pub fn fixed_cases() -> impl Iterator<Item = u8> {
    (0b0000_0000..0b1000_0000).map(|x| x)
}

#[cfg(test)]
/// Test-only impl on a production type
impl WeekdaySet {
    fn test_only_cases() -> Vec<u8> {
        let mut v = Vec::new();
        v.push(1);
        v
    }
}

#[cfg(test)]
mod tests {
    use super::{WeekdaySet, normalize, normalize_vec, fixed_cases, make_stream};

    impl WeekdaySet {
        fn iter_all() -> impl Iterator<Item = Self> {
            (0b0000_0000..0b1000_0000).map(Self)
        }
    }

    #[test]
    fn prod_loop_vacuous() {
        for x in normalize(&[1]) {
            assert_eq!(x, 1);
        }
    }

    #[test]
    fn prod_all_quantifier_vacuous() {
        let out = normalize(&[1]);
        assert!(out.iter().all(|x| *x > 0));
    }

    #[test]
    fn control_prod_len_checked() {
        let out = normalize(&[1]);
        assert_eq!(out.len(), 1);
        for x in out {
            assert_eq!(x, 1);
        }
    }

    #[test]
    fn control_prod_any_quantifier() {
        let out = normalize(&[1]);
        assert!(out.iter().any(|x| *x > 0));
    }

    #[test]
    fn control_cfg_test_impl_iter_all() {
        for set1 in WeekdaySet::iter_all() {
            assert!(set1.0 < 128);
        }
    }

    #[test]
    fn control_cfg_test_top_level_impl() {
        for x in WeekdaySet::test_only_cases() {
            assert!(x > 0);
        }
    }

    #[test]
    fn control_fixed_nonempty_generator() {
        for x in fixed_cases() {
            assert!(x < 128);
        }
    }

    #[test]
    fn control_vec_macro_input_abstains() {
        // vec![1] is an unmodeled Rust macro invocation; preserve uncertainty.
        for x in normalize_vec(vec![1]) {
            assert_eq!(x, 1);
        }
    }

    #[test]
    fn control_unresolved_zip_method_abstains() {
        // Custom PairStream::zip is not std::iter::Iterator::zip; preserve uncertainty.
        let stream = make_stream();
        for (a, b) in stream.zip(&[1]) {
            assert_eq!(a, b);
        }
    }
}
`,
		"tests/integration.rs": `pub fn normalize_under_tests_path(xs: &[i32]) -> Vec<i32> {
    let mut out = Vec::new();
    for x in xs {
        if *x > 0 {
            out.push(*x);
        }
    }
    out
}

#[cfg(test)]
fn integration_cases() -> Vec<i32> {
    let mut v = Vec::new();
    v.push(1);
    v
}

#[cfg(all(target_os = "linux" /* ,test, */))]
pub fn prod_cfg_comment_comma(xs: &[i32]) -> Vec<i32> {
    let mut out = Vec::new();
    for x in xs {
        if *x > 0 {
            out.push(*x);
        }
    }
    out
}

#[cfg(all(feature = "a,test,b"))]
pub fn prod_cfg_quoted_comma(xs: &[i32]) -> Vec<i32> {
    let mut out = Vec::new();
    for x in xs {
        if *x > 0 {
            out.push(*x);
        }
    }
    out
}

#[cfg(all(any(test, feature = "bench"), target_os = "linux"))]
pub fn prod_cfg_nested_any(xs: &[i32]) -> Vec<i32> {
    let mut out = Vec::new();
    for x in xs {
        if *x > 0 {
            out.push(*x);
        }
    }
    out
}

#[test]
fn prod_under_tests_path_still_production() {
    for x in normalize_under_tests_path(&[1]) {
        assert_eq!(x, 1);
    }
}

#[test]
fn prod_cfg_comment_comma_still_production() {
    for x in prod_cfg_comment_comma(&[1]) {
        assert_eq!(x, 1);
    }
}

#[test]
fn prod_cfg_quoted_comma_still_production() {
    for x in prod_cfg_quoted_comma(&[1]) {
        assert_eq!(x, 1);
    }
}

#[test]
fn prod_cfg_nested_any_still_production() {
    for x in prod_cfg_nested_any(&[1]) {
        assert_eq!(x, 1);
    }
}

#[test]
fn control_integration_test_helper() {
    for x in integration_cases() {
        assert_eq!(x, 1);
    }
}
`,
	})
	wantRust := []string{
		"prod_loop_vacuous",
		"prod_all_quantifier_vacuous",
		"control_prod_len_checked",
		"control_prod_any_quantifier",
		"control_fixed_nonempty_generator",
		"control_cfg_test_top_level_impl",
		"control_cfg_test_impl_iter_all",
		"control_vec_macro_input_abstains",
		"control_unresolved_zip_method_abstains",
		"prod_under_tests_path_still_production",
		"prod_cfg_comment_comma_still_production",
		"prod_cfg_quoted_comma_still_production",
		"prod_cfg_nested_any_still_production",
		"control_integration_test_helper",
	}
	for _, name := range wantRust {
		if !res.discovered[name] {
			t.Errorf("missing expected Rust test %q in discovered=%v", name, res.discovered)
		}
	}
	if len(res.discovered) != len(wantRust) {
		t.Fatalf("expected %d Rust tests, got %d (%v)", len(wantRust), len(res.discovered), res.discovered)
	}
	for _, noClaim := range []string{
		"control_prod_len_checked",
		"control_fixed_nonempty_generator",
		"control_prod_any_quantifier",
		"control_cfg_test_top_level_impl",
		"control_cfg_test_impl_iter_all",
		"control_vec_macro_input_abstains",
		"control_unresolved_zip_method_abstains",
		"control_integration_test_helper",
	} {
		if res.witnesses[noClaim] != nil {
			t.Errorf("Rust control %q unexpectedly produced EmptyIteration witness: %+v", noClaim, res.witnesses[noClaim])
		}
	}
	if res.unresolved["control_fixed_nonempty_generator"] {
		t.Error("control_fixed_nonempty_generator should be cleanly rejected, not unresolved")
	}
	for _, openCtrl := range []string{
		"control_cfg_test_top_level_impl",
		"control_cfg_test_impl_iter_all",
		"control_vec_macro_input_abstains",
		"control_unresolved_zip_method_abstains",
		"control_integration_test_helper",
	} {
		if !res.unresolved[openCtrl] {
			t.Errorf("Rust control %q expected unresolved/open classification rather than silent drop", openCtrl)
		}
	}
	// Inspect lowered Rust operations directly so production attribution
	// (Production || MayBeProduction) is verified independently of replay.
	tracked := make(map[string]bool, len(res.files))
	for rel := range res.files {
		tracked[rel] = true
	}
	idx := index.New(tracked, frameworks.Builtin())
	for rel, body := range res.files {
		if err := idx.Add(rel, []byte(body)); err != nil {
			t.Fatalf("index.Add(%q): %v", rel, err)
		}
	}
	openIdx := idx.Open()
	loweredByTest := map[string]*graph.Test{}
	for _, fpath := range []string{"src/weekday_set.rs", "tests/integration.rs"} {
		tests, err := openIdx.Tests(fpath, graph.FileLimit)
		if err != nil {
			t.Fatalf("open.Tests(%q): %v", fpath, err)
		}
		for _, gt := range tests {
			loweredByTest[gt.Name] = gt
		}
	}

	// Distinguish the single known unsupported quantifier case separately.
	if w := res.witnesses["prod_all_quantifier_vacuous"]; w != nil {
		if w.Type != "collection" || w.Value != "[]" {
			t.Errorf("Rust prod_all_quantifier_vacuous produced unexpected witness %+v", w)
		}
	} else if !res.unresolved["prod_all_quantifier_vacuous"] {
		t.Error("Rust prod_all_quantifier_vacuous expected either valid empty-collection witness or unresolved classification")
	}

	// For the 5 Rust for-loop prod_* cases currently reaching replay, do not
	// allow silent regression to unresolved or arbitrary unknown: require either
	// a valid empty-collection witness OR both production attribution
	// (Production || MayBeProduction on the lowered call + non-False
	// ProductionResult) and accepts_empty_collection on the same binding SubjectID.
	emptyOpts := engine.Options{Severity: "low", Rules: []string{"EmptyIteration"}}
	prodOpts := engine.Options{Severity: "low", Rules: []string{"ProductionResult"}}
	prodCalls := map[string]string{
		"prod_loop_vacuous":                       "normalize",
		"prod_under_tests_path_still_production":  "normalize_under_tests_path",
		"prod_cfg_comment_comma_still_production": "prod_cfg_comment_comma",
		"prod_cfg_quoted_comma_still_production":  "prod_cfg_quoted_comma",
		"prod_cfg_nested_any_still_production":    "prod_cfg_nested_any",
	}
	for _, pos := range []string{
		"prod_loop_vacuous",
		"prod_under_tests_path_still_production",
		"prod_cfg_comment_comma_still_production",
		"prod_cfg_quoted_comma_still_production",
		"prod_cfg_nested_any_still_production",
	} {
		gt := loweredByTest[pos]
		if gt == nil {
			t.Errorf("Rust prod %q missing from lowered tests", pos)
			continue
		}
		callName := prodCalls[pos]
		var callOp *graph.Operation
		for _, op := range gt.Operations {
			if op.Name == callName {
				callOp = op
				break
			}
		}
		if callOp == nil || callOp.Target == "" || (!callOp.Production && !callOp.MayBeProduction) {
			t.Errorf("Rust prod %q call %q missing production attribution: op=%+v", pos, callName, callOp)
		}
		if w := res.witnesses[pos]; w != nil {
			if w.Type != "collection" || w.Value != "[]" {
				t.Errorf("Rust prod %q produced unexpected witness %+v", pos, w)
			}
			continue
		}
		if res.unresolved[pos] {
			t.Errorf("Rust prod %q regressed to unresolved instead of reaching replay on a production binding", pos)
			continue
		}
		target := res.declPath[pos] + "::" + pos
		prodExp, err := engine.ExplainRule(res.plan, prodOpts, "ProductionResult", target)
		if err != nil {
			t.Errorf("Rust prod %q: ExplainRule(ProductionResult, %q): %v", pos, target, err)
			continue
		}
		prodSubjects := map[string]bool{}
		for _, b := range prodExp.Bindings {
			if b.Truth == query.True || b.Truth == query.Unknown {
				prodSubjects[b.SubjectID] = true
			}
		}
		emptyExp, err := engine.ExplainRule(res.plan, emptyOpts, "EmptyIteration", target)
		if err != nil {
			t.Errorf("Rust prod %q: ExplainRule(EmptyIteration, %q): %v", pos, target, err)
			continue
		}
		matchedSameBinding := false
		for _, b := range emptyExp.Bindings {
			if !prodSubjects[b.SubjectID] {
				continue
			}
			for _, s := range b.Steps {
				if s.Op == "accepts_empty_collection" {
					matchedSameBinding = true
					break
				}
			}
		}
		if !matchedSameBinding {
			t.Errorf("Rust prod %q missing same-binding production attribution + accepts_empty_collection proof (prodSubjects=%v emptyBindings=%+v)", pos, prodSubjects, emptyExp.Bindings)
		}
	}

	// Negative control: dropping production classification on the same for-loop
	// shape (control_integration_test_helper calls #[cfg(test)] integration_cases)
	// must NOT carry Production or MayBeProduction on the lowered operation.
	negTest := loweredByTest["control_integration_test_helper"]
	if negTest == nil {
		t.Fatal("missing lowered test for control_integration_test_helper")
	}
	var negOp *graph.Operation
	for _, op := range negTest.Operations {
		if op.Name == "integration_cases" {
			negOp = op
			break
		}
	}
	if negOp == nil {
		t.Fatalf("missing integration_cases operation in control_integration_test_helper: %+v", negTest.Operations)
	}
	if negOp.Production || negOp.MayBeProduction {
		t.Errorf("non-production #[cfg(test)] helper integration_cases unexpectedly attributed as production: %+v", negOp)
	}
}

func TestRC15CallbacksAndQuantifiersTS(t *testing.T) {
	jsRes := scanRC15Files(t, map[string]string{
		"app.ts": `export function normalize(xs: string[]): string[] {
  const out = xs.filter((x) => x.length > 0);
  return out;
}

export class CustomRunner {
  forEach(cb: (x: string) => void): void {
    cb("a");
  }
}

export function makeRunner(): CustomRunner {
  return new CustomRunner();
}

export function makeUnion(): CustomRunner | string[] {
  return new CustomRunner();
}
`,
		"shadowed.ts": `type Array<T> = { forEach(cb: (x: T) => void): void };
export function makeShadowed(): Array<string> {
  return { forEach(cb) { cb("a"); } };
}
`,
		"app.test.ts": `import { normalize, makeRunner, makeUnion } from "./app";
import { makeShadowed } from "./shadowed";

test("foreach_vacuous", () => {
  normalize(["a"]).forEach((x) => {
    expect(x).toBe("a");
  });
});

test("every_vacuous", () => {
  expect(normalize(["a"]).every((x) => x === "a")).toBe(true);
});

test("control_foreach_len_checked", () => {
  const out = normalize(["a"]);
  expect(out).toHaveLength(1);
  out.forEach((x) => {
    expect(x).toBe("a");
  });
});

test("control_some_quantifier", () => {
  expect(normalize(["a"]).some((x) => x === "a")).toBe(true);
});

test("control_user_defined_foreach", () => {
  makeRunner().forEach((x) => {
    expect(x).toBe("a");
  });
});

test("control_async_foreach", () => {
  normalize(["a"]).forEach(async (x) => {
    expect(x).toBe("a");
  });
});

test("control_union_return_foreach", () => {
  makeUnion().forEach((x) => {
    expect(x).toBe("a");
  });
});

test("forof_vacuous", () => {
  for (const x of normalize(["a"])) {
    expect(x).toBe("a");
  }
});

test("control_forof_len_checked", () => {
  const out = normalize(["a"]);
  expect(out).toHaveLength(1);
  for (const x of out) {
    expect(x).toBe("a");
  }
});

test("control_shadowed_array_foreach", () => {
  makeShadowed().forEach((x) => {
    expect(x).toBe("a");
  });
});
`,
	})
	wantTS := []string{
		"foreach_vacuous",
		"every_vacuous",
		"control_foreach_len_checked",
		"control_some_quantifier",
		"control_user_defined_foreach",
		"control_async_foreach",
		"control_union_return_foreach",
		"control_shadowed_array_foreach",
		"forof_vacuous",
		"control_forof_len_checked",
	}
	for _, name := range wantTS {
		if !jsRes.discovered[name] {
			t.Errorf("missing expected TS test %q in discovered=%v", name, jsRes.discovered)
		}
	}
	if len(jsRes.discovered) != len(wantTS) {
		t.Fatalf("expected %d TypeScript tests, got %d (%v)", len(wantTS), len(jsRes.discovered), jsRes.discovered)
	}
	// Positive witness on supported for-of vacuous iteration.
	if w := jsRes.witnesses["forof_vacuous"]; w == nil || w.Type != "collection" || w.Value != "[]" || jsRes.unresolved["forof_vacuous"] {
		t.Errorf("forof_vacuous: expected resolved empty-collection witness, got witness=%+v unresolved=%v", w, jsRes.unresolved["forof_vacuous"])
	}
	// Callback/quantifier positives must either emit a valid empty-collection
	// witness or stay explicitly unresolved (unsupported), never silently clear.
	for _, pos := range []string{"foreach_vacuous", "every_vacuous"} {
		if w := jsRes.witnesses[pos]; w != nil {
			if w.Type != "collection" || w.Value != "[]" {
				t.Errorf("TS %q produced unexpected witness %+v", pos, w)
			}
		} else if !jsRes.unresolved[pos] {
			t.Errorf("TS %q produced neither witness nor unresolved classification", pos)
		}
	}
	// Cleanly rejected control vs unresolved unsupported controls.
	if jsRes.witnesses["control_forof_len_checked"] != nil || jsRes.unresolved["control_forof_len_checked"] {
		t.Errorf("control_forof_len_checked: expected cleanly rejected, got witness=%+v unresolved=%v",
			jsRes.witnesses["control_forof_len_checked"], jsRes.unresolved["control_forof_len_checked"])
	}
	for _, noClaim := range []string{
		"control_foreach_len_checked",
		"control_some_quantifier",
		"control_user_defined_foreach",
		"control_async_foreach",
		"control_union_return_foreach",
		"control_shadowed_array_foreach",
	} {
		if jsRes.witnesses[noClaim] != nil {
			t.Errorf("TS control %q unexpectedly produced EmptyIteration witness: %+v", noClaim, jsRes.witnesses[noClaim])
		}
		if !jsRes.unresolved[noClaim] {
			t.Errorf("TS control %q expected unresolved classification for unsupported callback/quantifier", noClaim)
		}
	}
}
