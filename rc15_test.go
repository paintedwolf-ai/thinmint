package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

type rc15ScanResult struct {
	discovered map[string]bool
	unresolved map[string]bool
	witnesses  map[string]*engine.Witness
}

const rc15RuleYAML = `schema: thinmint.rules/v1
rules:
- id: T639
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
`

func scanRC15Files(t *testing.T, files map[string]string) rc15ScanResult {
	t.Helper()
	endIfWaiting(t, files)
	dir := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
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

	rulePath := filepath.Join(t.TempDir(), "rc15.yaml")
	if err := os.WriteFile(rulePath, []byte(rc15RuleYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	plan, err := compile(rulePath, false)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := engine.Scan(plan, engine.Options{Severity: "low", Rules: []string{"T639"}, Diagnostics: true})
	if err != nil {
		t.Fatal(err)
	}
	res := rc15ScanResult{
		discovered: map[string]bool{},
		unresolved: map[string]bool{},
		witnesses:  map[string]*engine.Witness{},
	}
	for _, d := range rep.Diagnostics {
		res.discovered[d.Test] = true
		if d.Unresolved {
			res.unresolved[d.Test] = true
		}
	}
	for _, g := range rep.Groups {
		res.discovered[g.Test] = true
		for _, f := range g.Findings {
			if f.Rule.ID == "T639" {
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
			t.Errorf("%s: expected T639, got witnesses=%v unresolved=%v", pos, res.witnesses, res.unresolved[pos])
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
			t.Errorf("control %s unexpectedly reported T639 with witness %+v", ctrl, w)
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
			t.Errorf("abstention control %s unexpectedly reported T639 with witness %+v", ctrl, w)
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
	assertRC15Results(t, res,
		[]string{"prod_loop_vacuous", "prod_all_quantifier_vacuous", "prod_under_tests_path_still_production", "prod_cfg_comment_comma_still_production", "prod_cfg_quoted_comma_still_production", "prod_cfg_nested_any_still_production"},
		[]string{"control_prod_len_checked", "control_prod_any_quantifier", "control_cfg_test_impl_iter_all", "control_cfg_test_top_level_impl", "control_fixed_nonempty_generator", "control_integration_test_helper"},
		[]string{"control_vec_macro_input_abstains", "control_unresolved_zip_method_abstains"},
	)
}

func TestRC15CallbacksAndQuantifiersJSAndRuby(t *testing.T) {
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

test("control_shadowed_array_foreach", () => {
  makeShadowed().forEach((x) => {
    expect(x).toBe("a");
  });
});
`,
	})
	assertRC15Results(t, jsRes,
		[]string{"foreach_vacuous", "every_vacuous"},
		[]string{"control_foreach_len_checked", "control_some_quantifier"},
		[]string{"control_user_defined_foreach", "control_async_foreach", "control_union_return_foreach", "control_shadowed_array_foreach"},
	)

	rbRes := scanRC15Files(t, map[string]string{
		"lib/app.rb": `def normalize(xs)
  xs.select { |x| !x.empty? }
end
`,
		"lib/alt/app.rb": `def normalize(xs)
  xs.select { |x| !x.empty? }
end
`,
		"spec/app_spec.rb": `require_relative '../lib/app'

def fixture_rows
  ["a", "b"]
end

RSpec.describe 'app' do
  it 'each_vacuous' do
    normalize(["a"]).each do |x|
      expect(x).to eq("a")
    end
  end

  it 'control_spec_file_helper_each' do
    fixture_rows.each do |x|
      expect(x).to eq("a")
    end
  end
end
`,
		"spec/dup_spec.rb": `require_relative '../lib/app'
require_relative '../lib/alt/app'

RSpec.describe 'dup' do
  it 'control_duplicate_require_abstains' do
    normalize(["a"]).each do |x|
      expect(x).to eq("a")
    end
  end
end
`,
		"spec/shadow_spec.rb": `require_relative '../lib/app'

def normalize(xs)
  ["a"]
end

RSpec.describe 'shadow' do
  it 'control_local_shadow_wins' do
    normalize(["a"]).each do |x|
      expect(x).to eq("a")
    end
  end
end
`,
		"spec/uncalled_req_spec.rb": `def unused_loader
  require_relative '../lib/app'
end

RSpec.describe 'uncalled' do
  it 'control_uncalled_method_require_abstains' do
    normalize(["a"]).each do |x|
      expect(x).to eq("a")
    end
  end
end
`,
	})
	assertRC15Results(t, rbRes,
		[]string{"each_vacuous"},
		[]string{"control_spec_file_helper_each", "control_local_shadow_wins"},
		[]string{"control_duplicate_require_abstains", "control_uncalled_method_require_abstains"},
	)

	javaRes := scanRC15Files(t, map[string]string{
		"src/main/java/App.java": `public class App {
  public static String[] names(String x) {
    return new String[] { x };
  }
}
`,
		"src/test/java/AppTest.java": `import static com.google.common.truth.Truth.assertThat;
import org.junit.jupiter.api.Test;

public class AppTest {
  @Test
  public void truthIsNotNullStillVacuous() {
    String[] names = App.names("a");
    assertThat(names).isNotNull();
    for (String name : names) {
      assertThat(name).isEqualTo("a");
    }
  }

  @Test
  public void controlTruthIsNotEmptyBeforeLoop() {
    String[] names = App.names("a");
    assertThat(names).isNotEmpty();
    for (String name : names) {
      assertThat(name).isEqualTo("a");
    }
  }
}
`,
	})
	assertRC15Results(t, javaRes,
		[]string{"AppTest.truthIsNotNullStillVacuous"},
		[]string{"AppTest.controlTruthIsNotEmptyBeforeLoop"},
		nil,
	)
}

func TestNonEmptyVsPresentTextAdmitsWitness(t *testing.T) {
	dir := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-q")
	files := map[string]string{
		"src/main/java/Labels.java": `public class Labels {
  public static String format(String x) {
    return x.trim();
  }
}
`,
		"src/test/java/LabelsTest.java": `import static com.google.common.truth.Truth.assertThat;
import org.junit.jupiter.api.Test;

public class LabelsTest {
  @Test
  public void notNullOnlyAdmitsEmptyString() {
    String out = Labels.format("hello");
    assertThat(out).isNotNull();
  }

  @Test
  public void notEmptyRejectsEmptyString() {
    String out = Labels.format("hello");
    assertThat(out).isNotEmpty();
  }
}
`,
	}
	endIfWaiting(t, files)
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

	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := engine.Scan(plan, engine.Options{Severity: "low", Diagnostics: true})
	if err != nil {
		t.Fatal(err)
	}
	discovered := map[string]bool{}
	for _, d := range rep.Diagnostics {
		discovered[d.Test] = true
	}
	for _, name := range []string{"LabelsTest.notNullOnlyAdmitsEmptyString", "LabelsTest.notEmptyRejectsEmptyString"} {
		if !discovered[name] {
			t.Fatalf("test %s was not discovered (discovered=%v)", name, discovered)
		}
	}
	notNullAdmittedEmpty := false
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if f.Rule.Claim != "admits" || f.Witness == nil {
				continue
			}
			if g.Test == "LabelsTest.notNullOnlyAdmitsEmptyString" && f.Witness.Validated && f.Witness.ValidatedValue == "" {
				notNullAdmittedEmpty = true
			}
			if g.Test == "LabelsTest.notEmptyRejectsEmptyString" && (f.Witness.Value == "" || f.Witness.Value == "[]" || (f.Witness.Validated && (f.Witness.ValidatedValue == "" || f.Witness.ValidatedValue == "[]"))) {
				t.Errorf("isNotEmpty unexpectedly admitted empty witness: rule=%s witness=%+v", f.Rule.ID, f.Witness)
			}
		}
	}
	if !notNullAdmittedEmpty {
		t.Errorf("expected isNotNull-only test to emit an admits finding accepting empty string, got groups=%+v", rep.Groups)
	}
}

func TestStrongerThanNonEmptyMatchersAbstain(t *testing.T) {
	scanDefault := func(t *testing.T, files map[string]string) *engine.Report {
		t.Helper()
		dir := t.TempDir()
		runGit := func(args ...string) {
			cmd := exec.Command("git", args...)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(),
				"GIT_AUTHOR_NAME=Test",
				"GIT_AUTHOR_EMAIL=test@example.com",
				"GIT_COMMITTER_NAME=Test",
				"GIT_COMMITTER_EMAIL=test@example.com",
			)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, string(out))
			}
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

		plan, err := compile("", false)
		if err != nil {
			t.Fatal(err)
		}
		rep, err := engine.Scan(plan, engine.Options{Severity: "low", Diagnostics: true})
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}

	t.Run("cs", func(t *testing.T) {
		// C#: Single / ShouldHaveSingleItem / ContainSingle (exact size 1) and
		// ShouldNotBeNullOrWhiteSpace (rejects " ") must abstain rather than
		// claiming 2-element collections or " " pass.
		files := map[string]string{
			"src/App.cs": `public static class App {
  public static string[] Items(string x) => new[] { x };
  public static string Label(string x) => x.Trim();
}
`,
			"tests/AppTests.cs": `using Xunit;
using Shouldly;

public class AppTests {
  [Fact]
  public void SingleItemMustNotAdmitTwoElements() {
    var items = App.Items("a");
    Assert.Single(items);
  }

  [Fact]
  public void ShouldHaveSingleItemMustNotAdmitTwoElements() {
    var items = App.Items("a");
    items.ShouldHaveSingleItem();
  }

  [Fact]
  public void NotNullOrWhiteSpaceMustNotAdmitSpace() {
    var label = App.Label("hello");
    label.ShouldNotBeNullOrWhiteSpace();
  }
}
`,
		}
		endIfWaiting(t, files)
		csRep := scanDefault(t, files)
		csDiscovered := map[string]bool{}
		for _, d := range csRep.Diagnostics {
			csDiscovered[d.Test] = true
		}
		for _, name := range []string{
			"AppTests.SingleItemMustNotAdmitTwoElements",
			"AppTests.ShouldHaveSingleItemMustNotAdmitTwoElements",
			"AppTests.NotNullOrWhiteSpaceMustNotAdmitSpace",
		} {
			if !csDiscovered[name] {
				t.Fatalf("C# test %s was not discovered (discovered=%v)", name, csDiscovered)
			}
		}
		for _, g := range csRep.Groups {
			for _, f := range g.Findings {
				if f.Rule.Claim == "admits" {
					t.Errorf("C# stronger-than-nonempty test %s unexpectedly emitted admits finding %s (witness=%+v)", g.Test, f.Rule.ID, f.Witness)
				}
			}
		}

	})

	t.Run("php", func(t *testing.T) {
		// PHP: assertNotEmpty("0") fails in PHP because empty("0") is true;
		// assertNotEmpty must abstain and never claim "0", "", or [] passes.
		files := map[string]string{
			"src/App.php": `<?php
function normalize_val($x) {
  return trim($x);
}
`,
			"tests/AppTest.php": `<?php
use PHPUnit\Framework\TestCase;

final class AppTest extends TestCase {
  public function testNotEmptyMustNotAdmitZeroString(): void {
    $out = normalize_val("1");
    $this->assertNotEmpty($out);
  }
}
`,
		}
		endIfWaiting(t, files)
		phpRep := scanDefault(t, files)
		phpDiscovered := map[string]bool{}
		for _, d := range phpRep.Diagnostics {
			phpDiscovered[d.Test] = true
		}
		if !phpDiscovered["AppTest::testNotEmptyMustNotAdmitZeroString"] {
			t.Fatalf("PHP test was not discovered (discovered=%v)", phpDiscovered)
		}
		for _, g := range phpRep.Groups {
			for _, f := range g.Findings {
				if f.Rule.Claim == "admits" {
					t.Errorf("PHP assertNotEmpty test %s unexpectedly emitted admits finding %s (witness=%+v)", g.Test, f.Rule.ID, f.Witness)
				}
			}
		}
	})
}
