package main

import (
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/cli"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/test/invariants/cliinterface"
)

func TestCommandOptions(t *testing.T) {
	bin := buildThinmintBinary(t)
	const target = "test_choice.py::test_choice"
	dir := initGitFixture(t, map[string]string{"test_choice.py": "def test_choice():\n    assert True\n"})
	for _, args := range [][]string{
		{"scan", "--diff=false"},
		{"scan", "--entity", "Check"},
		{"languages", "--gate"},
		{"frameworks", "--format", "text"},
		{"rules", "--format", "json", "schema"},
		{"rules", "--by", "question", "test"},
		{"rules", "test", "--by", "entity"},
		{"predicates", "--limit", "1"},
		{"facts", "--format", "markdown", target},
		{"facts", "--workers", "-1", target},
		{"facts", "--entity=", target},
		{"facts", "--fact=", target},
		{"facts", "--entity", "Checkers", target},
		{"facts", "--entity", "Exit", target},
		{"facts", "--fact", "check_kinds", target},
		{"facts", "--fact", "exit_kind", target},
		{"facts", "--entity", "Loop", "--fact", "check_kind", target},
		{"facts", "--diff", "--entity", "Checkers", target, target},
		{"explain", "--rule", "T405", "--workers", "7", target},
		{"explain", "--rule", "T405", "--format", "sarif", target},
		{"explain", "--rule", "T405", "--gate", target},
		{"explain", "--rule", "T405", target, target},
	} {
		if code, out, err := runBinary(t, bin, dir, args...); code != 2 || out != "" || err == "" {
			t.Errorf("%v: exit %d, stdout=%q stderr=%q", args, code, out, err)
		}
	}
	for _, tc := range []struct {
		kind, name string
		count      int
	}{
		{"cHeCk", "check_kind", 1},
		{"Loop", "item_iteration", 0},
	} {
		code, out, stderr := runBinary(t, bin, dir, "facts", "--entity", tc.kind, "--fact", tc.name, "--format", "json", target)
		var facts engine.FactReport
		if code != 0 || json.Unmarshal([]byte(out), &facts) != nil || facts.Test != "test_choice" || len(facts.Entities) != tc.count {
			t.Fatalf("facts for %s: exit %d, %s %s", tc.kind, code, out, stderr)
		}
		for _, item := range facts.Entities {
			if !strings.EqualFold(item.Kind, tc.kind) || len(item.Facts) == 0 {
				t.Fatalf("missing facts: %+v", item)
			}
			for _, fact := range item.Facts {
				if fact.Name != tc.name {
					t.Errorf("unexpected fact: %+v", fact)
				}
			}
		}
	}
	for _, args := range [][]string{
		{"rules", "--rule", "T405", "test", "--format", "json"},
		{"rules", "--format", "json", "test", "--rule", "T405"},
	} {
		code, out, stderr := runBinary(t, bin, dir, args...)
		var results engine.ExampleTestReport
		if code != 0 || json.Unmarshal([]byte(out), &results) != nil || results.Passed == 0 || results.Passed != results.Total || len(results.Coverage) != 1 || results.Coverage[0].RuleID != "T405" {
			t.Fatalf("%v: exit %d, %s %s", args, code, out, stderr)
		}
	}
}

func TestUsageErrorSafety(t *testing.T) {
	bin := buildThinmintBinary(t)
	dir := t.TempDir()
	code, _, stderr := runBinary(t, bin, dir, "unknown")
	if got := cliinterface.ParseTopLevelHelpCommands(stderr); code != 2 || !slices.Equal(got, cliinterface.ExpectedCommands) {
		t.Fatalf("usage: exit %d, commands %v", code, got)
	}
	for _, args := range [][]string{{"scan", "--bad\n\x1b[2J"}, {"rules", "test", "--bad\n\x1b[2J"}, {"facts", "--format", "bad\n\x1b[2J"}} {
		code, _, stderr := runBinary(t, bin, dir, args...)
		if code != 2 || stderr == "" || strings.ContainsAny(strings.TrimSuffix(stderr, "\n"), "\n\x1b") {
			t.Errorf("unsafe diagnostic for %q: exit %d, %q", args, code, stderr)
		}
	}
}

func TestCommandFindingSelection(t *testing.T) {
	bin := buildThinmintBinary(t)
	dir := initGitFixture(t, map[string]string{
		"test_choice.py": "def test_choice():\n    assert True\n",
		"test_other.py":  "def test_other():\n    assert True\n",
	})
	code, out, stderr := runBinary(t, bin, dir, "scan", "--format", "json", "test_choice.py")
	if code != 0 {
		t.Fatal(stderr)
	}
	r := decodeGateReport(t, out)
	if len(r.Groups) != 1 || len(r.Groups[0].Findings) != 1 {
		t.Fatal(out)
	}
	id := r.Groups[0].Findings[0].ID
	for _, args := range [][]string{{id}, {id, "test_choice.py"}, {id, "test_other.py", "test_choice.py"}} {
		code, out, stderr := runBinary(t, bin, dir, append([]string{"explain", "--format", "json"}, args...)...)
		if code != 0 {
			t.Fatalf("%v: %s", args, stderr)
		}
		result := decodeGateReport(t, out)
		if len(result.Groups) != 1 || len(result.Groups[0].Findings) != 1 || result.Groups[0].Findings[0].ID != id {
			t.Fatalf("%v: %s", args, out)
		}
	}
	for _, args := range [][]string{{"explain", id, "test_other.py"}, {"explain", "--rule", r.Groups[0].Findings[0].Rule.ID, id}} {
		if code, out, _ := runBinary(t, bin, dir, args...); code != 2 || out != "" {
			t.Fatalf("%v: exit %d, %s", args, code, out)
		}
	}
}

func TestRulesSubcommandFlagParity(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	spec, ok := cli.Lookup("rules")
	if !ok {
		t.Fatal("missing rules command spec")
	}
	specBySub := map[string][]cli.FlagSpec{}
	helpBySub := map[string]map[string]string{}
	for _, sub := range []string{"test", "reference"} {
		key := "rules " + sub
		specBySub[key] = spec.Options([]string{sub})
		out, err := exec.Command(bin, "rules", sub, "--help").CombinedOutput()
		if err != nil {
			t.Fatalf("thinmint rules %s --help failed: %v\n%s", sub, err, string(out))
		}
		helpBySub[key] = cliinterface.ParseHelpFlags(string(out))
	}
	for _, msg := range cliinterface.CheckCommandFlagParity(specBySub, helpBySub) {
		t.Error(msg)
	}
	dir := t.TempDir()
	for _, args := range [][]string{
		{"rules", "reference", "--format", "json"},
		{"rules", "--format", "json", "reference"},
	} {
		if code, out, stderr := runBinary(t, bin, dir, args...); code != 2 || out != "" || stderr == "" {
			t.Errorf("%v: exit %d, stdout=%q stderr=%q", args, code, out, stderr)
		}
	}
}

func TestRulesReferenceOrdering(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	dir := t.TempDir()

	runOK := func(args ...string) string {
		t.Helper()
		code, out, stderr := runBinary(t, bin, dir, args...)
		if code != 0 || stderr != "" || out == "" {
			t.Fatalf("%v: exit %d, stderr=%q, stdout len=%d", args, code, stderr, len(out))
		}
		return out
	}

	defOut := runOK("rules", "reference")
	entitySuffix := runOK("rules", "reference", "--by", "entity")
	entityPrefix := runOK("rules", "--by", "entity", "reference")
	questionSuffix := runOK("rules", "reference", "--by", "question")
	questionPrefix := runOK("rules", "--by", "question", "reference")

	if entitySuffix != defOut || entityPrefix != defOut {
		t.Fatalf("explicit --by entity output differs from default rules reference")
	}
	if questionSuffix != questionPrefix {
		t.Fatalf("prefix and suffix --by question outputs differ")
	}
	if questionSuffix == defOut {
		t.Fatalf("--by question output unexpectedly identical to default entity ordering")
	}
	if !strings.HasPrefix(defOut, "# Query vocabulary\n") || !strings.Contains(defOut, "\n## Scopes\n") || !strings.Contains(defOut, "\n## Native facts\n") {
		t.Errorf("entity reference missing expected entity headings")
	}
	if !strings.HasPrefix(questionSuffix, "# Query vocabulary by question\n") || strings.Contains(questionSuffix, "\n## Scopes\n") || strings.Contains(questionSuffix, "\n## Native facts\n") || !strings.Contains(questionSuffix, "\n## ") {
		t.Errorf("question reference missing expected question grouping")
	}
	for name := range engine.Registry().Facts {
		entry := "- `" + name + "("
		if !strings.Contains(defOut, entry) {
			t.Errorf("entity reference missing fact %s", name)
		}
		if !strings.Contains(questionSuffix, entry) {
			t.Errorf("question reference missing fact %s", name)
		}
	}
	for _, args := range [][]string{
		{"rules", "reference", "--by", "invalid"},
		{"rules", "--by", "invalid", "reference"},
	} {
		if code, out, stderr := runBinary(t, bin, dir, args...); code != 2 || out != "" || stderr == "" {
			t.Errorf("%v: exit %d, stdout=%q stderr=%q", args, code, out, stderr)
		}
	}
}
