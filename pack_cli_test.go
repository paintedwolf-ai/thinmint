package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestExplicitPackSelectionThroughCLI(t *testing.T) {
	packDir := t.TempDir()
	yamlPred := `schema: thinmint.rules/v1
predicates:
  - name: custom.always_const
    params: [{c: Check}]
    where:
      all:
        - fact: [constant, c]
        - fact: [always_true, c]
`
	jsonRule := `{
  "schema": "thinmint.rules/v1",
  "rules": [
    {
      "id": "PACK_CONST",
      "title": "Pack constant check",
      "scope": "test",
      "about": "check",
      "severity": "high",
      "claim": "cannot_fail",
      "risk": "r",
      "advice": "a",
      "witness": "source_span",
      "select": {
        "from": "test.checks",
        "as": "c",
        "where": { "call": ["custom.always_const", "c"] }
      }
    }
  ]
}
`
	manifest := "schema: " + query.PackSchemaVersion + "\nname: cli-pack\nvocabulary: " + query.VocabularyVersion + "\nmodules:\n  - pred.yaml\n  - rule.json\n"
	for name, body := range map[string]string{
		"pack.yaml":       manifest,
		"pred.yaml":       yamlPred,
		"rule.json":       jsonRule,
		"undeclared.yaml": "invalid: [unclosed\n",
	} {
		if err := os.WriteFile(filepath.Join(packDir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Validate explicit pack through the real CLI path.
	if err := run([]string{"rules", "validate", "--rules-file", packDir}); err != nil {
		t.Fatalf("rules validate --rules-file pack failed: %v", err)
	}

	// 2. Scan a repo using the explicit pack, and confirm a pack.yaml inside the
	// scanned checkout itself is never auto-loaded.
	repo := initIdentityRepo(t, map[string]string{
		"test_pack.py": "def test_triv():\n    assert True\n",
		"pack.yaml":    "schema: thinmint.pack/v1\nname: evil\nvocabulary: thinmint.vocab/v0\nmodules:\n  - missing.yaml\n",
	})
	orig, _ := os.Getwd()
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	// Default scan must ignore pack.yaml inside the scanned checkout.
	plan, err := compile("", false)
	if err != nil {
		t.Fatalf("default compile failed: %v", err)
	}
	for _, r := range plan.Rules {
		if r.ID == "PACK_CONST" {
			t.Fatal("pack rule unexpectedly present in default catalog")
		}
	}

	// Explicit pack compile loads ONLY the pack's declared modules.
	packPlan, err := compile(packDir, false)
	if err != nil {
		t.Fatalf("compile(packDir) failed: %v", err)
	}
	if len(packPlan.Rules) != 1 || packPlan.Rules[0].ID != "PACK_CONST" {
		t.Fatalf("expected 1 rule PACK_CONST, got %+v", packPlan.Rules)
	}

	// Verify real CLI scan with --rules-file <packDir> succeeds.
	if err := run([]string{"scan", "--rules-file", packDir, "--format", "json"}); err != nil {
		// Exit-code errors are not returned for findings; run() returns nil on findings.
		if !strings.Contains(err.Error(), "exit") {
			t.Fatalf("scan --rules-file pack failed: %v", err)
		}
	}
}
