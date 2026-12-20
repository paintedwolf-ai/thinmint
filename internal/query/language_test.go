package query

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRuleLanguageOperatorsAndAbout(t *testing.T) {
	src := `schema: thinmint.rules/v1
rules:
  - id: RL_EXACT
    title: Exactly one cheap check
    scope: test
    about: declaration
    assume:
      - closed_checks
    severity: high
    risk: r
    advice: a
    witness: check_span
    select:
      as: c
      from: test.checks
      where:
        all:
          - let:
              as: self
              value: c
              in: { fact: [cheap, self] }
          - exactly:
              count: 1
              as: other
              from: test.checks
              where: { fact: [cheap, other] }
`
	plan, err := Compile([]Source{{Name: "rl.yaml", Data: []byte(src)}}, evalCostRegistry())
	if err != nil {
		t.Fatal(err)
	}
	if plan.Rules[0].About != "declaration" || len(plan.Rules[0].Assume) != 1 || plan.Rules[0].Assume[0] != "closed_checks" {
		t.Fatalf("unexpected about/assume: %+v", plan.Rules[0])
	}

	c1 := &Node{ID: "c1", Type: "check", Fields: map[string]any{}}
	c2 := &Node{ID: "c2", Type: "check", Fields: map[string]any{}}
	root := &Node{ID: "t1", Type: "test", Fields: map[string]any{"checks": []*Node{c1, c2}}}

	// Exactly 1 cheap check (c1) -> matches c1.
	res := plan.Eval("test", map[string]any{"test": root}, func(name string, args []any) Truth {
		if name == "cheap" && args[0].(*Node) == c1 {
			return True
		}
		return False
	})
	if len(res.Matches) != 1 || res.Matches[0].Subject != c1 {
		t.Fatalf("expected 1 match on c1, got %+v", res.Matches)
	}

	// Incomplete collection -> exactly must return Unknown, never a false match.
	incRoot := &Node{ID: "t2", Type: "test", Fields: map[string]any{"checks": []*Node{c1}}, Incomplete: map[string]bool{"checks": true}}
	resInc := plan.Eval("test", map[string]any{"test": incRoot}, func(name string, args []any) Truth {
		return True
	})
	if len(resInc.Matches) != 0 || resInc.Unknown == 0 {
		t.Fatalf("expected 0 matches and Unknown>0 on incomplete collection, got %+v", resInc)
	}
}

func TestCompilerFactSuggestion(t *testing.T) {
	src := `schema: thinmint.rules/v1
rules:
  - id: RL_TYPO
    title: Typo
    scope: test
    severity: high
    risk: r
    advice: a
    witness: check_span
    select:
      as: c
      from: test.checks
      where: { fact: [cheep, c] }
`
	_, err := Compile([]Source{{Name: "typo.yaml", Data: []byte(src)}}, evalCostRegistry())
	if err == nil || !strings.Contains(err.Error(), "did you mean cheap?") {
		t.Fatalf("expected did you mean cheap?, got %v", err)
	}
}

func TestLoadPackAndVocabularyVersion(t *testing.T) {
	dir := t.TempDir()
	mod := `schema: thinmint.rules/v1
rules:
  - id: PACK_1
    title: Pack rule
    scope: test
    severity: high
    risk: r
    advice: a
    witness: check_span
    select:
      as: c
      from: test.checks
      where: { fact: [cheap, c] }
`
	if err := os.WriteFile(filepath.Join(dir, "rules.yaml"), []byte(mod), 0o600); err != nil {
		t.Fatal(err)
	}

	// Valid vocabulary version
	manifest := "schema: thinmint.pack/v1\nname: acme-rules\nvocabulary: " + VocabularyVersion + "\nmodules:\n  - rules.yaml\n"
	if err := os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	info, sources, err := LoadPack(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "acme-rules" || info.Digest == "" || len(sources) != 1 {
		t.Fatalf("unexpected pack info: %+v (%d sources)", info, len(sources))
	}
	if _, err := Compile(sources, evalCostRegistry()); err != nil {
		t.Fatal(err)
	}

	// Mismatched vocabulary version must fail clearly
	badManifest := "schema: thinmint.pack/v1\nname: acme-rules\nvocabulary: thinmint.vocab/v0\nmodules:\n  - rules.yaml\n"
	if err := os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte(badManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err = LoadPack(dir)
	if err == nil || !strings.Contains(err.Error(), "thinmint.vocab/v0") || !strings.Contains(err.Error(), VocabularyVersion) {
		t.Fatalf("expected vocabulary mismatch error naming both versions, got %v", err)
	}
}
