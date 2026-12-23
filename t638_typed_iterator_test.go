package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func scanTypedIteratorFixture(t *testing.T, files map[string]string) *engine.Report {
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
		full := filepath.Join(dir, filepath.FromSlash(rel))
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

	plan := bundledPlanForTests(t)
	rep, err := engine.Scan(plan, engine.Options{Severity: "low", Diagnostics: true})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestT638TypedIteratorControls(t *testing.T) {
	t.Run("python_builtin_and_strict_modes", func(t *testing.T) {
		rep := scanTypedIteratorFixture(t, map[string]string{
			"prod.py": `def fetch():
    return [1, 2]

def fetch_other():
    return [1, 2]

def fetch_a():
    return [1, 2]

def fetch_b():
    return [1, 2]
`,
			"test_zip_modes.py": `from prod import fetch, fetch_other, fetch_a, fetch_b

def test_plain_zip():
    got = fetch()
    for a, b in zip(got, [1, 2]):
        assert a == b

def test_strict_true():
    got = fetch()
    for a, b in zip(got, [1, 2], strict=True):
        assert a == b

def test_strict_false():
    got = fetch()
    for a, b in zip(got, [1, 2], strict=False):
        assert a == b

def test_strict_dynamic(flag):
    got = fetch()
    for a, b in zip(got, [1, 2], strict=flag):
        assert a == b

def test_length_checked():
    got = fetch()
    expected = [1, 2]
    assert len(got) == len(expected)
    for a, b in zip(got, expected):
        assert a == b

def test_unrelated_length_still_fires():
    got = fetch()
    other_a = fetch_other()
    other_b = [1, 2]
    assert len(other_a) == len(other_b)
    for a, b in zip(got, [1, 2]):
        assert a == b

def test_two_static_literals_clears():
    for a, b in zip([1], [1, 2]):
        assert a == b

def test_multiple_dynamic_inputs_clears():
    got_a = fetch_a()
    got_b = fetch_b()
    for a, b, c in zip(got_a, got_b, [1, 2]):
        assert a == c and b == c
`,
		})

		discovered := map[string]bool{}
		for _, d := range rep.Diagnostics {
			discovered[d.Test] = true
		}
		firedT638 := map[string]bool{}
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T638" {
					firedT638[g.Test] = true
				}
			}
		}

		want := map[string]bool{
			"test_plain_zip":                      true,
			"test_strict_true":                    false,
			"test_strict_false":                   true,
			"test_strict_dynamic":                 false,
			"test_length_checked":                 false,
			"test_unrelated_length_still_fires":   true,
			"test_two_static_literals_clears":     false,
			"test_multiple_dynamic_inputs_clears": false,
		}
		for name, expectFire := range want {
			if !discovered[name] {
				t.Fatalf("test %s was not discovered (discovered=%v)", name, discovered)
			}
			if firedT638[name] != expectFire {
				t.Errorf("%s: T638 fired=%v, want %v", name, firedT638[name], expectFire)
			}
		}
	})

	t.Run("truncating_loop_three_valued_truth", func(t *testing.T) {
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
		if err := os.WriteFile(filepath.Join(dir, "prod.py"), []byte("def fetch():\n    return [1, 2]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "test_truth.py"), []byte(`from prod import fetch

def test_builtin_true():
    got = fetch()
    for a, b in zip(got, [1, 2]):
        assert a == b

def test_strict_false_truth():
    got = fetch()
    for a, b in zip(got, [1, 2], strict=True):
        assert a == b

def test_dynamic_unknown_truth(flag):
    got = fetch()
    for a, b in zip(got, [1, 2], strict=flag):
        assert a == b
`), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit("add", ".")
		runGit("commit", "-q", "-m", "init")

		policyDir := t.TempDir()
		policyPath := filepath.Join(policyDir, "trunc_truth.yaml")
		if err := os.WriteFile(policyPath, []byte(`schema: thinmint.rules/v1
rules:
  - id: E638_POS
    title: Truncating loop is true
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        exists:
          from: test.loops
          as: loop
          where:
            fact: [truncating_loop, loop]
    witness: source_span
    risk: Loop truncates.
    advice: Use strict=True.
  - id: E638_NEG
    title: Truncating loop is false
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        exists:
          from: test.loops
          as: loop
          where:
            not:
              fact: [truncating_loop, loop]
    witness: source_span
    risk: Loop does not truncate.
    advice: None.
`), 0o644); err != nil {
			t.Fatal(err)
		}

		orig, _ := os.Getwd()
		if err := os.Chdir(dir); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chdir(orig) })

		plan, err := compile(policyPath, false)
		if err != nil {
			t.Fatal(err)
		}
		rep, err := engine.Scan(plan, engine.Options{Severity: "low", Diagnostics: true})
		if err != nil {
			t.Fatal(err)
		}
		fired := map[string]map[string]bool{}
		for _, g := range rep.Groups {
			if fired[g.Test] == nil {
				fired[g.Test] = map[string]bool{}
			}
			for _, f := range g.Findings {
				fired[g.Test][f.Rule.ID] = true
			}
		}
		// True: positive fires, negated quiet.
		if !fired["test_builtin_true"]["E638_POS"] || fired["test_builtin_true"]["E638_NEG"] {
			t.Fatalf("test_builtin_true expected E638_POS=true E638_NEG=false, got %v", fired["test_builtin_true"])
		}
		// False: positive quiet, negated fires.
		if fired["test_strict_false_truth"]["E638_POS"] || !fired["test_strict_false_truth"]["E638_NEG"] {
			t.Fatalf("test_strict_false_truth expected E638_POS=false E638_NEG=true, got %v", fired["test_strict_false_truth"])
		}
		// Unknown: BOTH positive and negated stay quiet (not(Unknown) == Unknown).
		if fired["test_dynamic_unknown_truth"]["E638_POS"] || fired["test_dynamic_unknown_truth"]["E638_NEG"] {
			t.Fatalf("test_dynamic_unknown_truth expected both E638_POS and E638_NEG withheld (Unknown), got %v", fired["test_dynamic_unknown_truth"])
		}
		if rep.Run.Unknown == 0 {
			t.Fatalf("expected dynamic strict=flag to record Unknown truth, got Run.Unknown=0")
		}
	})

	t.Run("shadowed_local_imported_and_parameter_zip", func(t *testing.T) {
		rep := scanTypedIteratorFixture(t, map[string]string{
			"custom_zip.py": `def zip(left, right):
    if len(left) != len(right):
        raise ValueError("length mismatch")
    return [(left[i], right[i]) for i in range(len(left))]
`,
			"test_local_shadow.py": `def zip(left, right):
    if len(left) != len(right):
        raise ValueError("length mismatch")
    return [(left[i], right[i]) for i in range(len(left))]

def test_shadowed_local_zip():
    got = fetch()
    for a, b in zip(got, [1, 2]):
        assert a == b
`,
			"test_imported_zip.py": `from custom_zip import zip

def test_imported_zip():
    got = fetch()
    for a, b in zip(got, [1, 2]):
        assert a == b
`,
			"test_param_zip.py": `def test_param_zip(zip):
    got = fetch()
    for a, b in zip(got, [1, 2]):
        assert a == b
`,
		})

		discovered := map[string]bool{}
		for _, d := range rep.Diagnostics {
			discovered[d.Test] = true
		}
		for _, name := range []string{"test_shadowed_local_zip", "test_imported_zip", "test_param_zip"} {
			if !discovered[name] {
				t.Fatalf("test %s was not discovered (discovered=%v)", name, discovered)
			}
		}
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T638" {
					t.Errorf("shadowed/imported/parameter zip unexpectedly fired T638 on %s: %+v", g.Test, f)
				}
			}
		}
	})

	t.Run("non_python_zip_spelling_clears", func(t *testing.T) {
		rep := scanTypedIteratorFixture(t, map[string]string{
			"zip_test.go": `package sample

import "testing"

type pair struct{ a, b int }

func zip(xs, ys []int) []pair {
	if len(xs) != len(ys) {
		panic("length mismatch")
	}
	out := make([]pair, len(xs))
	for i := range xs {
		out[i] = pair{xs[i], ys[i]}
	}
	return out
}

func TestGoZip(t *testing.T) {
	got := fetch()
	for _, p := range zip(got, []int{1, 2}) {
		if p.a != p.b {
			t.Fatalf("got %d want %d", p.a, p.b)
		}
	}
}
`,
			"zip.test.js": `function zip(xs, ys) {
  if (xs.length !== ys.length) {
    throw new Error("length mismatch");
  }
  return xs.map((x, i) => [x, ys[i]]);
}

test("js zip spelling", () => {
  const got = fetch();
  for (const [a, b] of zip(got, [1, 2])) {
    expect(a).toBe(b);
  }
});
`,
		})

		discovered := map[string]bool{}
		for _, d := range rep.Diagnostics {
			discovered[d.Test] = true
		}
		if !discovered["TestGoZip"] {
			t.Fatalf("test TestGoZip was not discovered (discovered=%v)", discovered)
		}
		if len(rep.Run.Unsupported) == 0 {
			t.Fatalf("expected truthful unsupported notice for zip.test.js")
		}
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T638" {
					t.Errorf("non-Python zip spelling unexpectedly fired T638 on %s: %+v", g.Test, f)
				}
			}
		}
	})
}
