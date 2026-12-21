package query

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func aboutCompletenessRegistry() Registry {
	return Registry{
		Choices: map[string][]string{
			"UnknownExtent": {"call", "variable", "construct", "declaration"},
		},
		Fields: map[string]map[string]string{
			"Test":    {"values": "[]Value", "checks": "[]Check", "unknowns": "[]Unknown"},
			"Value":   {},
			"Check":   {},
			"Unknown": {"reach": "[]Value"},
		},
		Scopes: map[string]map[string]string{
			"test": {"test": "Test"},
		},
		Facts: map[string][]string{
			"checked":         {"Value"},
			"weak":            {"Check"},
			"unknown_reaches": {"Unknown", "Value"},
			"unknown_extent":  {"Unknown", "UnknownExtent"},
			"testing_handle":  {"Value"},
		},
		Witnesses: map[string][]string{
			"source_span": {"Value", "Check"},
		},
	}
}

func TestAboutResultCompilerOwnedCompletenessUnderNegation(t *testing.T) {
	// Same rule and subject using negation (`not: checked`) with NO manual
	// completeness guard in `where` — the compiler supplies the guard from `about: result`.
	src := `schema: thinmint.rules/v1
rules:
  - id: RL_ABOUT_RESULT
    title: Unchecked value
    scope: test
    about: result
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.values
      as: v
      where:
        not:
          fact: [checked, v]
`
	plan, err := Compile([]Source{{Name: "about.yaml", Data: []byte(src)}}, aboutCompletenessRegistry())
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if plan.Rules[0].About != "result" {
		t.Fatalf("About = %q, want result", plan.Rules[0].About)
	}

	target := &Node{ID: "v1", Type: "Value", Fields: map[string]any{}}
	u := &Node{ID: "u1", Type: "Unknown", Fields: map[string]any{}}

	// 1. Complete input (no unknowns) -> matches under negation.
	completeTest := &Node{ID: "t_complete", Type: "Test", Fields: map[string]any{
		"values":   []*Node{target},
		"unknowns": []*Node{},
	}}
	resComplete := plan.Eval("test", map[string]any{"test": completeTest}, func(name string, args []any) Truth {
		if name == "checked" {
			return False
		}
		return False
	})
	if len(resComplete.Matches) != 1 || resComplete.Matches[0].Subject != target {
		t.Fatalf("complete input: expected 1 match on target, got %+v", resComplete)
	}

	// 2. Independent unknown (unknown_reaches is False for target) -> still matches.
	indepTest := &Node{ID: "t_indep", Type: "Test", Fields: map[string]any{
		"values":   []*Node{target},
		"unknowns": []*Node{u},
	}}
	resIndep := plan.Eval("test", map[string]any{"test": indepTest}, func(name string, args []any) Truth {
		return False
	})
	if len(resIndep.Matches) != 1 || resIndep.Matches[0].Subject != target {
		t.Fatalf("independent unknown: expected 1 match on target, got %+v", resIndep)
	}

	// 3. Relevant unresolved dependency (unknown_reaches is True) -> compiler prevents match under negation.
	resRelevant := plan.Eval("test", map[string]any{"test": indepTest}, func(name string, args []any) Truth {
		if name == "unknown_reaches" {
			return True
		}
		return False
	})
	if len(resRelevant.Matches) != 0 {
		t.Fatalf("relevant unknown: expected 0 matches, got %+v", resRelevant.Matches)
	}

	// 4. Uncertain reach (unknown_reaches is Unknown) -> preserves Unknown and prevents match.
	resUncertain := plan.Eval("test", map[string]any{"test": indepTest}, func(name string, args []any) Truth {
		if name == "unknown_reaches" {
			return Unknown
		}
		return False
	})
	if len(resUncertain.Matches) != 0 || resUncertain.Unknown == 0 {
		t.Fatalf("uncertain reach: expected 0 matches and Unknown>0, got %+v", resUncertain)
	}
}

func TestAboutCheckAndDeclarationCompleteness(t *testing.T) {
	src := `schema: thinmint.rules/v1
rules:
  - id: RL_ABOUT_CHECK
    title: Weak check
    scope: test
    about: check
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.checks
      as: c
      where:
        fact: [weak, c]
`
	plan, err := Compile([]Source{{Name: "check.yaml", Data: []byte(src)}}, aboutCompletenessRegistry())
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	chk := &Node{ID: "c1", Type: "Check", Fields: map[string]any{}}
	handle := &Node{ID: "h1", Type: "Value", Fields: map[string]any{}}
	other := &Node{ID: "v2", Type: "Value", Fields: map[string]any{}}

	// Unknown reaching only a testing handle -> check rule still matches.
	uHandle := &Node{ID: "u_h", Type: "Unknown", Fields: map[string]any{"reach": []*Node{handle}}}
	rootHandle := &Node{ID: "t1", Type: "Test", Fields: map[string]any{
		"checks":   []*Node{chk},
		"unknowns": []*Node{uHandle},
	}}
	resHandle := plan.Eval("test", map[string]any{"test": rootHandle}, func(name string, args []any) Truth {
		switch name {
		case "weak":
			return True
		case "testing_handle":
			return Truth(boolStr(args[0].(*Node) == handle))
		default:
			return False
		}
	})
	if len(resHandle.Matches) != 1 {
		t.Fatalf("testing-handle-only unknown: expected 1 match, got %+v", resHandle)
	}

	// Unknown reaching a non-handle value -> check rule abstains.
	uOther := &Node{ID: "u_o", Type: "Unknown", Fields: map[string]any{"reach": []*Node{other}}}
	rootOther := &Node{ID: "t2", Type: "Test", Fields: map[string]any{
		"checks":   []*Node{chk},
		"unknowns": []*Node{uOther},
	}}
	resOther := plan.Eval("test", map[string]any{"test": rootOther}, func(name string, args []any) Truth {
		if name == "weak" {
			return True
		}
		return False
	})
	if len(resOther.Matches) != 0 {
		t.Fatalf("non-handle unknown: expected 0 matches, got %+v", resOther.Matches)
	}
}

func boolStr(b bool) string {
	if b {
		return string(True)
	}
	return string(False)
}

func TestCompilerRejectsUnsupportedDeclarationsAndNoFuzzySuggestions(t *testing.T) {
	cases := map[string]struct {
		src     string
		wantSub string
		forbid  string
	}{
		"rejects assume override": {
			src: `schema: thinmint.rules/v1
rules:
  - id: R_ASSUME
    title: t
    scope: test
    assume: [closed_checks]
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select: { from: test.checks, as: c, where: { fact: [weak, c] } }
`,
			wantSub: `unknown field "assume"`,
		},
		"rejects let binding": {
			src: `schema: thinmint.rules/v1
rules:
  - id: R_LET
    title: t
    scope: test
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.checks
      as: c
      where:
        let: { as: x, value: c, in: { fact: [weak, x] } }
`,
			wantSub: `unknown expression operator "let"`,
		},
		"rejects exactly quantifier": {
			src: `schema: thinmint.rules/v1
rules:
  - id: R_EXACTLY
    title: t
    scope: test
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.checks
      as: c
      where:
        exactly: { count: 1, from: test.checks, as: o, where: { fact: [weak, o] } }
`,
			wantSub: `unknown expression operator "exactly"`,
		},
		"rejects mismatched about subject": {
			src: `schema: thinmint.rules/v1
rules:
  - id: R_BAD_ABOUT
    title: t
    scope: test
    about: result
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select: { from: test.checks, as: c, where: { fact: [weak, c] } }
`,
			wantSub: `about "result" requires Value or Observation subject, got Check`,
		},
		"exact unknown fact diagnostic without fuzzy suggestion": {
			src: `schema: thinmint.rules/v1
rules:
  - id: R_TYPO
    title: t
    scope: test
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select: { from: test.checks, as: c, where: { fact: [weakk, c] } }
`,
			wantSub: "unknown fact weakk",
			forbid:  "did you mean",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Compile([]Source{{Name: "case.yaml", Data: []byte(tc.src)}}, aboutCompletenessRegistry())
			if err == nil {
				t.Fatalf("expected compile error containing %q, got nil", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantSub)
			}
			if tc.forbid != "" && strings.Contains(err.Error(), tc.forbid) {
				t.Fatalf("error = %q, must not contain %q", err.Error(), tc.forbid)
			}
			if !strings.Contains(err.Error(), "case.yaml:") {
				t.Fatalf("error = %q, expected source location", err.Error())
			}
		})
	}
}

func TestLoadPackMixedYAMLJSONAndDeclaredModulesOnly(t *testing.T) {
	dir := t.TempDir()
	yamlMod := `schema: thinmint.rules/v1
predicates:
  - name: local.is_weak
    params: [{c: Check}]
    where: { fact: [weak, c] }
`
	jsonMod := `{
  "schema": "thinmint.rules/v1",
  "rules": [
    {
      "id": "PACK_JSON_1",
      "title": "JSON pack rule",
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
        "where": { "call": ["local.is_weak", "c"] }
      }
    }
  ]
}
`
	// Undeclared invalid sibling file must NOT be loaded.
	undeclared := "this is not valid: [yaml\n"
	for rel, body := range map[string]string{
		"preds.yaml":      yamlMod,
		"rules.json":      jsonMod,
		"undeclared.yaml": undeclared,
		"pack.yaml":       "schema: thinmint.pack/v1\nname: acme-rules\nvocabulary: " + VocabularyVersion + "\nmodules:\n  - preds.yaml\n  - rules.json\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if !IsPackDir(dir) {
		t.Fatal("expected IsPackDir to be true")
	}
	info, sources, err := LoadPack(dir)
	if err != nil {
		t.Fatalf("LoadPack: %v", err)
	}
	if info.Name != "acme-rules" || info.Digest == "" || len(sources) != 2 {
		t.Fatalf("unexpected pack info: %+v (%d sources)", info, len(sources))
	}
	plan, err := Compile(sources, aboutCompletenessRegistry())
	if err != nil {
		t.Fatalf("Compile pack: %v", err)
	}
	if len(plan.Rules) != 1 || plan.Rules[0].ID != "PACK_JSON_1" {
		t.Fatalf("unexpected compiled pack rules: %+v", plan.Rules)
	}

	// Mismatched vocabulary version must fail clearly naming both versions.
	badManifest := "schema: thinmint.pack/v1\nname: acme-rules\nvocabulary: thinmint.vocab/v0\nmodules:\n  - rules.json\n"
	if err := os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte(badManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err = LoadPack(dir)
	if err == nil || !strings.Contains(err.Error(), "thinmint.vocab/v0") || !strings.Contains(err.Error(), VocabularyVersion) {
		t.Fatalf("expected vocabulary mismatch error naming both versions, got %v", err)
	}
}
