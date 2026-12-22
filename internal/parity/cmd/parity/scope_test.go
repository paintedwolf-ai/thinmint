package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const scopeRules = `schema: thinmint.rules/v1
rules:
  - id: CONSTANT
    title: Constant assertion
    severity: medium
    claim: cannot_fail
    scope: test
    select:
      from: test.checks
      as: item
      where:
        call: [check.positive_constant, item]
    witness: source_span
    risk: %s
    advice: Check a computed result.
`

// Compare reports written by the scanner itself, so a field that the scanner
// stops recording fails here.
func TestParityOnScannerReports(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "thinmint")
	build := exec.Command("go", "build", "-o", bin, "../../../..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	repo := filepath.Join(dir, "repo")
	write := func(path, content string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write(filepath.Join(repo, "test_a.py"), "def test_a():\n    assert True\n")
	write(filepath.Join(repo, "sub", "test_b.py"), "def test_b():\n    assert True\n")
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "base"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	rules := write(filepath.Join(dir, "rules.yaml"), strings.Replace(scopeRules, "%s", "Never fails.", 1))
	edited := write(filepath.Join(dir, "edited.yaml"), strings.Replace(scopeRules, "%s", "Cannot fail.", 1))
	pack := func(name string) string {
		root := filepath.Join(dir, name)
		write(filepath.Join(root, "rules.yaml"), strings.Replace(scopeRules, "%s", "Never fails.", 1))
		write(filepath.Join(root, "pack.yaml"), "schema: thinmint.pack/v1\nname: "+name+"\nvocabulary: thinmint.vocab/v1\nmodules:\n- rules.yaml\n")
		return root
	}
	n := 0
	scan := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"scan", "--format", "json"}, args...)...)
		cmd.Dir = repo
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("scan %v: %v", args, err)
		}
		n++
		return write(filepath.Join(dir, "reports", string(rune('a'+n))+".json"), string(out))
	}
	compare := func(before, after string) (int, jsonOutput, string) {
		t.Helper()
		var out, stderr bytes.Buffer
		code := run([]string{"--format", "json", before, after}, &out, &stderr)
		var parsed jsonOutput
		if out.Len() > 0 {
			if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
				t.Fatal(err)
			}
		}
		return code, parsed, stderr.String()
	}

	whole := scan("--rules-file", rules)
	for _, tc := range []struct {
		name, before, after string
		code                int
		status, reason      string
	}{
		{"whole repository", whole, scan("--rules-file", rules), 0, "complete_parity", ""},
		{"severity filter on both", scan("--rules-file", rules, "--severity", "high"), scan("--rules-file", rules, "--severity", "high"), 2, "incomplete", "--severity high (groups before filter: 2, shown: 0)"},
		{"severity filter hiding nothing", scan("--rules-file", rules, "--severity", "medium"), whole, 2, "incomplete", "--severity medium"},
		{"rule filter on both", scan("--rules-file", rules, "--rule", "CONSTANT"), scan("--rules-file", rules, "--rule", "CONSTANT"), 2, "incomplete", "--rule CONSTANT"},
		{"same path", scan("--rules-file", rules, "sub"), scan("--rules-file", rules, "sub"), 0, "partial_parity", `paths ["sub"]`},
		{"different paths", scan("--rules-file", rules, "sub"), whole, 2, "incomplete", "different selections"},
		{"same change", scan("--rules-file", rules, "--changed", "HEAD"), scan("--rules-file", rules, "--changed", "HEAD"), 0, "partial_parity", "changes since"},
		{"direct against whole change", scan("--rules-file", rules, "--changed", "HEAD"), scan("--rules-file", rules, "--changed", "HEAD", "--direct"), 2, "incomplete", "different selections"},
		{"same pack", scan("--rules-file", pack("team")), scan("--rules-file", pack("team")), 0, "complete_parity", ""},
		{"another pack with the same rules", scan("--rules-file", pack("team")), scan("--rules-file", pack("other")), 0, "partial_parity", "pack mismatch: baseline=team"},
		{"pack against a bundle", scan("--rules-file", pack("team")), whole, 0, "partial_parity", "candidate=none"},
		{"another catalog", whole, scan("--rules-file", edited), 0, "partial_parity", "catalog_digest mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, got, stderr := compare(tc.before, tc.after)
			detail := strings.Join(append(got.Diff.IncompleteReasons, got.Diff.ObservedLimitations...), "\n")
			if code != tc.code || got.Status != tc.status || !strings.Contains(detail, tc.reason) {
				t.Errorf("exit %d status %q, want %d %q with %q\n%s%s", code, got.Status, tc.code, tc.status, tc.reason, detail, stderr)
			}
		})
	}

	// Removing any field that a scan always writes invalidates the report.
	data, err := os.ReadFile(whole)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"run.request", "run.request.severity", "run.unanalyzed_paths", "run.tests", "run.unresolved_tests", "run.before_filter", "run.warnings", "groups", "groups.0.findings", "groups.0.findings.0.evidence", "groups.0.findings.0.rule"} {
		t.Run("without "+path, func(t *testing.T) {
			var report any
			if err := json.Unmarshal(data, &report); err != nil {
				t.Fatal(err)
			}
			keys := strings.Split(path, ".")
			node := report
			for _, key := range keys[:len(keys)-1] {
				if list, ok := node.([]any); ok {
					node = list[0]
				} else {
					node = node.(map[string]any)[key]
				}
			}
			object := node.(map[string]any)
			if _, ok := object[keys[len(keys)-1]]; !ok {
				t.Fatalf("scanner wrote no %s", path)
			}
			delete(object, keys[len(keys)-1])
			stripped, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			file := write(filepath.Join(t.TempDir(), "stripped.json"), string(stripped))
			for _, pair := range [][2]string{{whole, file}, {file, whole}} {
				if code, _, stderr := compare(pair[0], pair[1]); code != 2 || !strings.Contains(stderr, keys[len(keys)-1]) {
					t.Errorf("exit %d, stderr %q", code, stderr)
				}
			}
		})
	}
}
