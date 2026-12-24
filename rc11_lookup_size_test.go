package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func scanRC11Fixture(t *testing.T, policyPath string, files map[string]string) *engine.Report {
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

	plan, err := compile(policyPath, false)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := engine.Scan(plan, engine.Options{Severity: "low", Diagnostics: true})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestRC11SizeOfContract(t *testing.T) {
	policyDir := t.TempDir()
	policyPath := filepath.Join(policyDir, "size_truth.yaml")
	if err := os.WriteFile(policyPath, []byte(`schema: thinmint.rules/v1
rules:
  - id: ESIZE_POS
    title: Standard size true
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [size, item.subject]
    witness: source_span
    risk: Subject is size projection.
    advice: Check contents.
  - id: ESIZE_NEG
    title: Standard size false
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        not:
          fact: [size, item.subject]
    witness: source_span
    risk: Subject is not size projection.
    advice: None.
`), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("unsupported_surfaces_report_truthfully", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			files map[string]string
		}{
			{"java", map[string]string{"src/test/java/SizeTest.java": "import org.junit.jupiter.api.Test;\nclass SizeTest { @Test void t() {} }\n"}},
			{"ts", map[string]string{"size.test.ts": "test('s', () => { expect([1]).toHaveLength(1); });\n"}},
			{"rs", map[string]string{"vec_loop.rs": "#[test] fn t() {}\n"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rep := scanRC11Fixture(t, policyPath, tc.files)
				if rep.Run.Tests != 0 || len(rep.Groups) != 0 {
					t.Fatalf("%s: expected 0 tests and 0 findings, got tests=%d groups=%d", tc.name, rep.Run.Tests, len(rep.Groups))
				}
				requireUnsupportedSurfaces(t, rep.Run.Unsupported, tc.name)
			})
		}
	})

	t.Run("python_builtin_len_vs_shadowed_len", func(t *testing.T) {
		rep := scanRC11Fixture(t, policyPath, map[string]string{
			"test_len.py": `def test_builtin_len():
    xs = fetch()
    assert len(xs) == 2

def test_param_shadowed_len(len):
    xs = fetch()
    assert len(xs) == 2
`,
			"test_module_shadow_len.py": `def len(x):
    return 1

def test_module_def_shadowed_len():
    xs = fetch()
    assert len(xs) == 2
`,
			"test_module_opaque_shadow_len.py": `def len(x):
    return custom(x)

def test_module_opaque_shadowed_len():
    xs = fetch()
    assert len(xs) == 2
`,
			"test_module_import_len.py": `from custom_len import len

def test_module_import_shadowed_len():
    xs = fetch()
    assert len(xs) == 2
`,
		})
		fired := map[string]map[string]bool{}
		for _, g := range rep.Groups {
			if fired[g.Test] == nil {
				fired[g.Test] = map[string]bool{}
			}
			for _, f := range g.Findings {
				fired[g.Test][f.Rule.ID] = true
			}
		}
		if !fired["test_builtin_len"]["ESIZE_POS"] || fired["test_builtin_len"]["ESIZE_NEG"] {
			t.Fatalf("test_builtin_len expected POS=true NEG=false, got %v", fired["test_builtin_len"])
		}
		if fired["test_param_shadowed_len"]["ESIZE_POS"] || fired["test_param_shadowed_len"]["ESIZE_NEG"] {
			t.Fatalf("test_param_shadowed_len expected both withheld (Unknown), got %v", fired["test_param_shadowed_len"])
		}
		if fired["test_module_def_shadowed_len"]["ESIZE_POS"] || !fired["test_module_def_shadowed_len"]["ESIZE_NEG"] {
			t.Fatalf("test_module_def_shadowed_len (resolved constant return) expected POS=false NEG=true, got %v", fired["test_module_def_shadowed_len"])
		}
		if fired["test_module_opaque_shadowed_len"]["ESIZE_POS"] || fired["test_module_opaque_shadowed_len"]["ESIZE_NEG"] {
			t.Fatalf("test_module_opaque_shadowed_len expected both withheld (Unknown), got %v", fired["test_module_opaque_shadowed_len"])
		}
		if fired["test_module_import_shadowed_len"]["ESIZE_POS"] || fired["test_module_import_shadowed_len"]["ESIZE_NEG"] {
			t.Fatalf("test_module_import_shadowed_len expected both withheld (Unknown), got %v", fired["test_module_import_shadowed_len"])
		}
	})

}
