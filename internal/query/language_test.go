package query

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

func aboutCompletenessRegistry() Registry {
	return Registry{
		Choices: map[string][]string{
			"UnknownExtent": {"call", "variable", "construct", "declaration"},
		},
		Fields: map[string]map[string]string{
			"Test":    {"values": "[]Value", "checks": "[]Check", "operations": "[]Value", "unknowns": "[]Unknown"},
			"Change":  {"before": "Test", "after": "Test"},
			"Value":   {"dependencies": "[]Value"},
			"Check":   {"operands": "[]Value"},
			"Unknown": {"reach": "[]Value"},
		},
		Scopes: map[string]map[string]string{
			"test":   {"test": "Test"},
			"change": {"before": "Test", "after": "Test", "change": "Change"},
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

func TestAboutResultTraceRulePreservesUnknownVsFalseUnderNegationAndUniversal(t *testing.T) {
	// Rule uses BOTH negation (`not: checked`) and a local universal (`every:` over
	// `v.dependencies`) with NO manual completeness guard — derived from `about: result`.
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
        all:
          - not:
              fact: [checked, v]
          - every:
              from: v.dependencies
              as: dep
              where:
                not:
                  fact: [checked, dep]
`
	plan, err := Compile([]Source{{Name: "about.yaml", Data: []byte(src)}}, aboutCompletenessRegistry())
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if plan.Rules[0].About != "result" {
		t.Fatalf("About = %q, want result", plan.Rules[0].About)
	}

	dep := &Node{ID: "d1", Type: "Value", Fields: map[string]any{"dependencies": []*Node{}}}
	target := &Node{ID: "v1", Type: "Value", Fields: map[string]any{"dependencies": []*Node{dep}}}
	u := &Node{ID: "u1", Type: "Unknown", Fields: map[string]any{}}

	rootWithUnknown := &Node{ID: "t1", Type: "Test", Fields: map[string]any{
		"values":   []*Node{target},
		"unknowns": []*Node{u},
	}}
	rootComplete := &Node{ID: "t_clean", Type: "Test", Fields: map[string]any{
		"values":   []*Node{target},
		"unknowns": []*Node{},
	}}

	// 1. Definite False control (checked == True) -> Truth == False (NOT Unknown).
	trFalse, err := plan.TraceRule("RL_ABOUT_RESULT", "test", map[string]any{"test": rootWithUnknown}, func(name string, args []any) Truth {
		if name == "checked" {
			return True
		}
		return False
	})
	if err != nil || len(trFalse.Bindings) != 1 || trFalse.Bindings[0].Truth != False {
		t.Fatalf("definite false control: err=%v bindings=%+v", err, trFalse.Bindings)
	}

	// 2. Complete input -> Truth == True.
	trComplete, err := plan.TraceRule("RL_ABOUT_RESULT", "test", map[string]any{"test": rootComplete}, func(name string, args []any) Truth {
		return False
	})
	if err != nil || len(trComplete.Bindings) != 1 || trComplete.Bindings[0].Truth != True {
		t.Fatalf("complete input: err=%v bindings=%+v", err, trComplete.Bindings)
	}

	// 3. Independent unknown (unknown_reaches == False) -> Truth == True.
	trIndep, err := plan.TraceRule("RL_ABOUT_RESULT", "test", map[string]any{"test": rootWithUnknown}, func(name string, args []any) Truth {
		return False
	})
	if err != nil || len(trIndep.Bindings) != 1 || trIndep.Bindings[0].Truth != True {
		t.Fatalf("independent unknown: err=%v bindings=%+v", err, trIndep.Bindings)
	}

	// 4. Relevant unknown (unknown_reaches == True) -> Truth == Unknown (NOT False!) with unknown_reaches cause.
	trRel, err := plan.TraceRule("RL_ABOUT_RESULT", "test", map[string]any{"test": rootWithUnknown}, func(name string, args []any) Truth {
		if name == "unknown_reaches" {
			return True
		}
		return False
	})
	if err != nil || len(trRel.Bindings) != 1 {
		t.Fatalf("relevant unknown trace failed: err=%v bindings=%+v", err, trRel.Bindings)
	}
	bRel := trRel.Bindings[0]
	if bRel.Truth != Unknown || bRel.Decisive == nil || bRel.Decisive.Op != "unknown_reaches" || bRel.Decisive.Truth != Unknown {
		t.Fatalf("relevant unknown: want Truth=Unknown Decisive=unknown_reaches(Unknown), got %+v", bRel)
	}

	// 5. Uncertain reach (unknown_reaches == Unknown) -> Truth == Unknown with unknown_reaches decisive step.
	trUnc, err := plan.TraceRule("RL_ABOUT_RESULT", "test", map[string]any{"test": rootWithUnknown}, func(name string, args []any) Truth {
		if name == "unknown_reaches" {
			return Unknown
		}
		return False
	})
	if err != nil || len(trUnc.Bindings) != 1 {
		t.Fatalf("uncertain reach trace failed: err=%v bindings=%+v", err, trUnc.Bindings)
	}
	bUnc := trUnc.Bindings[0]
	if bUnc.Truth != Unknown || bUnc.Decisive == nil || bUnc.Decisive.Op != "unknown_reaches" {
		t.Fatalf("uncertain reach: want Truth=Unknown Decisive=unknown_reaches, got %+v", bUnc)
	}
}

func TestAboutCheckConsultsSelectedCheckOperands(t *testing.T) {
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
	x := &Node{ID: "x", Type: "Value", Fields: map[string]any{}}
	y := &Node{ID: "y", Type: "Value", Fields: map[string]any{}}
	chkX := &Node{ID: "cx", Type: "Check", Fields: map[string]any{"operands": []*Node{x}}}
	u := &Node{ID: "u1", Type: "Unknown", Fields: map[string]any{"reach": []*Node{y}}}
	root := &Node{ID: "t1", Type: "Test", Fields: map[string]any{
		"checks":   []*Node{chkX},
		"unknowns": []*Node{u},
	}}

	// 1. Unrelated unknown reaching non-handle y (not operand x) -> chkX STILL matches!
	trUnrelated, err := plan.TraceRule("RL_ABOUT_CHECK", "test", map[string]any{"test": root}, func(name string, args []any) Truth {
		switch name {
		case "weak":
			return True
		case "unknown_reaches":
			if args[1].(*Node) == y {
				return True
			}
			return False
		default:
			return False
		}
	})
	if err != nil || len(trUnrelated.Bindings) != 1 || trUnrelated.Bindings[0].Truth != True {
		t.Fatalf("unrelated non-handle unknown must not suppress chkX: err=%v bindings=%+v", err, trUnrelated.Bindings)
	}

	// 2. Unknown reaching chkX's operand x -> abstains with Truth == Unknown and unknown_reaches cause.
	trRelated, err := plan.TraceRule("RL_ABOUT_CHECK", "test", map[string]any{"test": root}, func(name string, args []any) Truth {
		switch name {
		case "weak":
			return True
		case "unknown_reaches":
			if args[1].(*Node) == x {
				return True
			}
			return False
		default:
			return False
		}
	})
	if err != nil || len(trRelated.Bindings) != 1 || trRelated.Bindings[0].Truth != Unknown || trRelated.Bindings[0].Decisive == nil || trRelated.Bindings[0].Decisive.Op != "unknown_reaches" {
		t.Fatalf("operand-reaching unknown must abstain Unknown: err=%v bindings=%+v", err, trRelated.Bindings)
	}

	// 3. Construct-wide unknown -> abstains with Truth == Unknown and unknown_extent decisive step.
	trConstruct, err := plan.TraceRule("RL_ABOUT_CHECK", "test", map[string]any{"test": root}, func(name string, args []any) Truth {
		switch name {
		case "weak":
			return True
		case "unknown_extent":
			if args[1].(string) == "construct" {
				return True
			}
			return False
		default:
			return False
		}
	})
	if err != nil || len(trConstruct.Bindings) != 1 || trConstruct.Bindings[0].Truth != Unknown || trConstruct.Bindings[0].Decisive == nil || trConstruct.Bindings[0].Decisive.Op != "unknown_extent" {
		t.Fatalf("construct unknown must abstain Unknown: err=%v bindings=%+v", err, trConstruct.Bindings)
	}
}

func TestDeclarationWideUniversalScopeEnforcement(t *testing.T) {
	rejected := map[string]struct {
		src     string
		wantSub string
	}{
		"direct about:check with none over test.checks": {
			src: `schema: thinmint.rules/v1
rules:
  - id: R_DIRECT_NONE
    title: Direct none over test.checks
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
        all:
          - fact: [weak, c]
          - none:
              from: test.checks
              as: other
              where: { not: { fact: [weak, other] } }
`,
			wantSub: "declaration-wide none over Test.checks cannot be guarded by about: check",
		},
		"direct about:check with negated exists over test.checks": {
			src: `schema: thinmint.rules/v1
rules:
  - id: R_NEG_EXISTS
    title: Negated exists over test.checks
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
        all:
          - fact: [weak, c]
          - not:
              exists:
                from: test.checks
                as: other
                where: { not: { fact: [weak, other] } }
`,
			wantSub: "declaration-wide negated exists over Test.checks cannot be guarded by about: check",
		},
		"nested predicate none over test.checks with about:check": {
			src: `schema: thinmint.rules/v1
predicates:
  - name: local.no_strong_checks
    params: [{t: Test}]
    where:
      none:
        from: t.checks
        as: other
        where: { not: { fact: [weak, other] } }
rules:
  - id: R_NESTED_PRED
    title: Nested none over test.checks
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
        all:
          - fact: [weak, c]
          - call: [local.no_strong_checks, test]
`,
			wantSub: "declaration-wide none over Test.checks cannot be guarded by about: check",
		},
		"omitted about with direct none over test.checks": {
			src: `schema: thinmint.rules/v1
rules:
  - id: R_OMIT_DIRECT
    title: Omitted about with none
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
        none:
          from: test.checks
          as: other
          where: { not: { fact: [weak, other] } }
`,
			wantSub: "declaration-wide none over Test.checks requires about: checks or about: declaration",
		},
		"about:checks rejects uncovered test.operations": {
			src: `schema: thinmint.rules/v1
rules:
  - id: R_CHECKS_ON_OPS
    title: Checks scope on operations
    scope: test
    about: checks
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.checks
      as: c
      where:
        none:
          from: test.operations
          as: op
          where: { fact: [checked, op] }
`,
			wantSub: "declaration-wide none over Test.operations cannot be guarded by about: checks; use about: declaration",
		},
		"omitted about with nested predicate negated exists over test.checks": {
			src: `schema: thinmint.rules/v1
predicates:
  - name: local.has_strong_check
    params: [{t: Test}]
    where:
      exists:
        from: t.checks
        as: other
        where: { not: { fact: [weak, other] } }
rules:
  - id: R_OMIT_NESTED
    title: Omitted about with nested negated exists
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
        not:
          call: [local.has_strong_check, test]
`,
			wantSub: "declaration-wide negated exists over Test.checks requires about: checks or about: declaration",
		},
	}
	for name, tc := range rejected {
		t.Run(name, func(t *testing.T) {
			_, err := Compile([]Source{{Name: "scope.yaml", Data: []byte(tc.src)}}, aboutCompletenessRegistry())
			if err == nil {
				t.Fatalf("expected compile error containing %q, got nil", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) || !strings.Contains(err.Error(), "scope.yaml:") {
				t.Fatalf("error = %q, want substring %q with source location", err.Error(), tc.wantSub)
			}
		})
	}

	// Safely scoped about: declaration with none over test.checks compiles cleanly.
	safeDecl := `schema: thinmint.rules/v1
rules:
  - id: R_SAFE_DECL
    title: Safe declaration-wide check
    scope: test
    about: declaration
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.checks
      as: c
      where:
        none:
          from: test.checks
          as: other
          where: { not: { fact: [weak, other] } }
`
	safeDeclPlan, err := Compile([]Source{{Name: "safe.yaml", Data: []byte(safeDecl)}}, aboutCompletenessRegistry())
	if err != nil {
		t.Fatalf("safe about:declaration rejected: %v", err)
	}
	// Adding a universal over test.checks must NOT weaken about:declaration's
	// abstention on a call-extent unknown.
	chk := &Node{ID: "c1", Type: "Check", Fields: map[string]any{"operands": []*Node{}}}
	uCall := &Node{ID: "u_call", Type: "Unknown", Fields: map[string]any{"reach": []*Node{}}}
	declRoot := &Node{ID: "t_decl", Type: "Test", Fields: map[string]any{
		"checks":   []*Node{chk},
		"unknowns": []*Node{uCall},
	}}
	trDecl, err := safeDeclPlan.TraceRule("R_SAFE_DECL", "test", map[string]any{"test": declRoot}, func(name string, args []any) Truth {
		switch name {
		case "weak":
			return True
		case "unknown_extent":
			if args[1].(string) == "call" {
				return True
			}
			return False
		default:
			return False
		}
	})
	if err != nil || len(trDecl.Bindings) != 1 || trDecl.Bindings[0].Truth != Unknown || trDecl.Bindings[0].Decisive == nil || trDecl.Bindings[0].Decisive.Op != "unknown_extent" {
		t.Fatalf("about:declaration must still abstain Unknown on call unknown even with test.checks universal: err=%v bindings=%+v", err, trDecl.Bindings)
	}

	// Independent local claim: about: check with none over c.operands compiles cleanly.
	safeLocal := `schema: thinmint.rules/v1
rules:
  - id: R_SAFE_LOCAL
    title: Safe local operand check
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
        none:
          from: c.operands
          as: op
          where: { fact: [checked, op] }
`
	if _, err := Compile([]Source{{Name: "local.yaml", Data: []byte(safeLocal)}}, aboutCompletenessRegistry()); err != nil {
		t.Fatalf("safe local about:check rejected: %v", err)
	}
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
		"rejects inert about family": {
			src: `schema: thinmint.rules/v1
rules:
  - id: R_INERT_FAMILY
    title: t
    scope: test
    about: family
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select: { from: test.checks, as: c, where: { fact: [weak, c] } }
`,
			wantSub: `invalid about scope "family"`,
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

func TestLoadPackNestedPathsSymlinksDuplicatesAndAggregateLimits(t *testing.T) {
	dir := t.TempDir()
	subDir := filepath.Join(dir, "nested")
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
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
	for rel, body := range map[string]string{
		"preds.yaml":        yamlMod,
		"nested/rules.json": jsonMod,
		"undeclared.yaml":   "this is not valid: [yaml\n",
		"pack.yaml":         "schema: thinmint.pack/v1\nname: acme-rules\nvocabulary: " + VocabularyVersion + "\nmodules:\n  - preds.yaml\n  - nested/rules.json\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Valid nested path + mixed YAML/JSON + undeclared sibling ignored.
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

	// 2. Aggregate bundle size bound enforced across declared modules during loading.
	tightLim := docload.DefaultLimits()
	tightLim.MaxFile = 4096
	tightLim.MaxBundle = len(yamlMod) + 10 // fits preds.yaml alone, fails when nested/rules.json is added
	if _, _, err := LoadPackWithLimits(dir, tightLim); err == nil {
		t.Fatal("expected aggregate bundle size limit failure")
	}
	tightMods := docload.DefaultLimits()
	tightMods.MaxModules = 1
	if _, _, err := LoadPackWithLimits(dir, tightMods); err == nil {
		t.Fatal("expected MaxModules limit failure")
	}

	// 3. Intermediate directory symlink refusal.
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "ext.yaml"), []byte(yamlMod), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "linkdir")); err != nil {
		t.Fatal(err)
	}
	symManifest := "schema: thinmint.pack/v1\nname: acme-rules\nvocabulary: " + VocabularyVersion + "\nmodules:\n  - linkdir/ext.yaml\n"
	if err := os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte(symManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadPack(dir); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected intermediate symlink refusal, got %v", err)
	}

	// 4. Noncanonical duplicate module path refusal.
	dupManifest := "schema: thinmint.pack/v1\nname: acme-rules\nvocabulary: " + VocabularyVersion + "\nmodules:\n  - preds.yaml\n  - ./preds.yaml\n"
	if err := os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte(dupManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadPack(dir); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate module refusal, got %v", err)
	}

	// 5. Mismatched vocabulary version must fail clearly naming both versions.
	badManifest := "schema: thinmint.pack/v1\nname: acme-rules\nvocabulary: thinmint.vocab/v0\nmodules:\n  - nested/rules.json\n"
	if err := os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte(badManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err = LoadPack(dir)
	if err == nil || !strings.Contains(err.Error(), "thinmint.vocab/v0") || !strings.Contains(err.Error(), VocabularyVersion) {
		t.Fatalf("expected vocabulary mismatch error naming both versions, got %v", err)
	}

	// 6. Filename containing literal ".." (e.g. v1..v2.yaml) loads cleanly, while
	// parent-directory traversal components ("../" and "nested/../") are rejected.
	if err := os.WriteFile(filepath.Join(dir, "v1..v2.yaml"), []byte(yamlMod), 0o600); err != nil {
		t.Fatal(err)
	}
	dotdotManifest := "schema: thinmint.pack/v1\nname: acme-rules\nvocabulary: " + VocabularyVersion + "\nmodules:\n  - v1..v2.yaml\n  - nested/rules.json\n"
	if err := os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte(dotdotManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, srcs, err := LoadPack(dir); err != nil || len(srcs) != 2 {
		t.Fatalf("expected v1..v2.yaml to load cleanly (ignoring undeclared.yaml), got err=%v len=%d", err, len(srcs))
	}
	for _, badRel := range []string{"../outside.yaml", "nested/../preds.yaml"} {
		travManifest := "schema: thinmint.pack/v1\nname: acme-rules\nvocabulary: " + VocabularyVersion + "\nmodules:\n  - " + badRel + "\n"
		if err := os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte(travManifest), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := LoadPack(dir); err == nil || !strings.Contains(err.Error(), "escapes") {
			t.Fatalf("expected traversal path %q to be rejected, got %v", badRel, err)
		}
	}

	// 7. Conflicting pack manifests (pack.yaml + pack.json) must fail closed
	// naming both paths, while an ordinary bundle directory without a manifest
	// has IsPackDir == false.
	if err := os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte(dotdotManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	jsonManifest := `{"schema":"thinmint.pack/v1","name":"acme-rules","vocabulary":"` + VocabularyVersion + `","modules":["preds.yaml"]}`
	if err := os.WriteFile(filepath.Join(dir, "pack.json"), []byte(jsonManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if !IsPackDir(dir) {
		t.Fatal("expected IsPackDir to be true when conflicting manifests exist")
	}
	_, _, err = LoadPack(dir)
	if err == nil || !strings.Contains(err.Error(), "pack.yaml") || !strings.Contains(err.Error(), "pack.json") {
		t.Fatalf("expected conflicting manifests error naming both pack.yaml and pack.json, got %v", err)
	}
	plainDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(plainDir, "preds.yaml"), []byte(yamlMod), 0o600); err != nil {
		t.Fatal(err)
	}
	if IsPackDir(plainDir) {
		t.Fatal("expected ordinary bundle dir without manifest to have IsPackDir == false")
	}
}

func TestCompletenessGuardIgnoresAuthorPredicatesAndValidatesRegistry(t *testing.T) {
	// Standalone compile defines always-true predicates named `test.closed_checks`
	// and `test.complete`. Compiler-owned `about:` guards must ignore them and
	// still abstain on incomplete evidence while preserving definite False under negation.
	src := `schema: thinmint.rules/v1
predicates:
  - name: test.closed_checks
    params: [{suite_case: Test}]
    where:
      none:
        from: suite_case.values
        as: v
        where:
          all:
            - fact: [checked, v]
            - not: { fact: [checked, v] }
  - name: test.complete
    params: [{suite_case: Test}]
    where:
      none:
        from: suite_case.values
        as: v
        where:
          all:
            - fact: [checked, v]
            - not: { fact: [checked, v] }
rules:
  - id: RL_SPOOF_CHECKS
    title: Checks scope immune to spoofed predicate
    scope: test
    about: checks
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.checks
      as: c
      where:
        all:
          - not: { fact: [weak, c] }
          - none:
              from: test.checks
              as: other
              where: { fact: [weak, other] }
  - id: RL_SPOOF_DECL
    title: Declaration scope immune to spoofed predicate
    scope: test
    about: declaration
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.checks
      as: c
      where:
        all:
          - not: { fact: [weak, c] }
          - none:
              from: test.operations
              as: op
              where: { fact: [checked, op] }
`
	plan, err := Compile([]Source{{Name: "spoof.yaml", Data: []byte(src)}}, aboutCompletenessRegistry())
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	val := &Node{Type: "Value", ID: "val1"}
	chkNonWeak := &Node{Type: "Check", ID: "chk_ok", Fields: map[string]any{"operands": []*Node{val}}}
	chkWeak := &Node{Type: "Check", ID: "chk_weak", Fields: map[string]any{"operands": []*Node{val}}}
	uCall := &Node{Type: "Unknown", ID: "u_call", Fields: map[string]any{"reach": []*Node{val}}}

	testNode := &Node{
		Type: "Test",
		ID:   "t1",
		Fields: map[string]any{
			"values":     []*Node{val},
			"checks":     []*Node{chkNonWeak},
			"operations": []*Node{val},
			"unknowns":   []*Node{uCall},
		},
	}
	facts := func(name string, args []any) Truth {
		switch name {
		case "weak":
			if args[0].(*Node) == chkWeak {
				return True
			}
			return False
		case "checked":
			return False
		case "testing_handle":
			return False
		case "unknown_extent":
			if args[1].(string) == "call" {
				return True
			}
			return False
		}
		return False
	}

	// 1. Both rules must abstain (Unknown) despite always-true same-named predicates.
	for _, ruleID := range []string{"RL_SPOOF_CHECKS", "RL_SPOOF_DECL"} {
		res, err := plan.EvalRule(ruleID, "test", map[string]any{"test": testNode}, facts)
		if err != nil {
			t.Fatalf("EvalRule(%s): %v", ruleID, err)
		}
		if len(res.Matches) != 0 {
			t.Fatalf("%s matched despite blocking unknown: %+v", ruleID, res.Matches)
		}
		tr, err := plan.TraceRule(ruleID, "test", map[string]any{"test": testNode}, facts)
		if err != nil {
			t.Fatalf("TraceRule(%s): %v", ruleID, err)
		}
		if len(tr.Bindings) != 1 || tr.Bindings[0].Truth != Unknown {
			t.Fatalf("%s trace = %+v, want single Unknown binding", ruleID, tr.Bindings)
		}
		if tr.Bindings[0].Decisive == nil {
			t.Fatalf("%s expected decisive completeness cause, got nil", ruleID)
		}
	}

	// 2. Definite False under negation (`not: weak(chkWeak)`) must remain False even with the unknown.
	testFalse := &Node{
		Type: "Test",
		ID:   "t2",
		Fields: map[string]any{
			"values":     []*Node{val},
			"checks":     []*Node{chkWeak},
			"operations": []*Node{val},
			"unknowns":   []*Node{uCall},
		},
	}
	for _, ruleID := range []string{"RL_SPOOF_CHECKS", "RL_SPOOF_DECL"} {
		tr, err := plan.TraceRule(ruleID, "test", map[string]any{"test": testFalse}, facts)
		if err != nil {
			t.Fatalf("TraceRule(%s false): %v", ruleID, err)
		}
		if len(tr.Bindings) != 1 || tr.Bindings[0].Truth != False {
			t.Fatalf("%s false-negation trace = %+v, want single False binding", ruleID, tr.Bindings)
		}
	}

	// 3. Missing required registry support must fail at compile time for both `about:` and `complete:`.
	noHandleReg := aboutCompletenessRegistry()
	delete(noHandleReg.Facts, "testing_handle")
	for _, bad := range []struct {
		name    string
		reg     Registry
		src     string
		wantSub string
	}{
		{
			name: "about checks missing testing_handle",
			reg:  noHandleReg,
			src: `schema: thinmint.rules/v1
rules:
  - id: R_NO_HANDLE
    title: t
    scope: test
    about: checks
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select: { from: test.checks, as: c, where: { fact: [weak, c] } }
`,
			wantSub: "requires testing_handle",
		},
		{
			name: "complete checks missing testing_handle",
			reg:  noHandleReg,
			src: `schema: thinmint.rules/v1
predicates:
  - name: p.checks
    params: [{suite_case: Test}]
    where: { complete: [checks, suite_case] }
`,
			wantSub: "requires testing_handle",
		},
	} {
		t.Run(bad.name, func(t *testing.T) {
			if _, err := Compile([]Source{{Name: "missing.yaml", Data: []byte(bad.src)}}, bad.reg); err == nil || !strings.Contains(err.Error(), bad.wantSub) {
				t.Fatalf("Compile(%s) err = %v, want substring %q", bad.name, err, bad.wantSub)
			}
		})
	}

	// 4. Local `complete` discharge must bind the exact Test owner and reject
	// mismatched subjects, disjunctions, negations, and uncovered collections.
	for _, tc := range []struct {
		name    string
		src     string
		wantErr string
	}{
		{
			name: "mismatched Test owner rejected",
			src: `schema: thinmint.rules/v1
predicates:
  - name: p.mismatch
    params: [{t1: Test}, {t2: Test}]
    where:
      all:
        - complete: [checks, t2]
        - none:
            from: t1.checks
            as: c
            where: { fact: [weak, c] }
rules:
  - id: R_MISMATCH
    title: t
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
      where: { call: [p.mismatch, test, test] }
`,
			wantErr: "declaration-wide none over Test.checks cannot be guarded by about: check",
		},
		{
			name: "disjunction cannot discharge universal",
			src: `schema: thinmint.rules/v1
rules:
  - id: R_DISJ
    title: t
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
        any:
          - complete: [checks, test]
          - none:
              from: test.checks
              as: other
              where: { fact: [weak, other] }
`,
			wantErr: "declaration-wide none over Test.checks cannot be guarded by about: check",
		},
		{
			name: "negation cannot discharge universal",
			src: `schema: thinmint.rules/v1
rules:
  - id: R_NEG
    title: t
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
        not:
          all:
            - complete: [checks, test]
            - exists:
                from: test.checks
                as: other
                where: { fact: [weak, other] }
`,
			wantErr: "declaration-wide negated exists over Test.checks cannot be guarded by about: check",
		},
		{
			name: "uncovered collection cannot be discharged by checks",
			src: `schema: thinmint.rules/v1
rules:
  - id: R_UNCOVERED
    title: t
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
        all:
          - complete: [checks, test]
          - none:
              from: test.operations
              as: op
              where: { fact: [checked, op] }
`,
			wantErr: "declaration-wide none over Test.operations cannot be guarded by about: check",
		},
		{
			name: "matching Test owner in positive all accepted",
			src: `schema: thinmint.rules/v1
predicates:
  - name: p.branch_local
    params: [{t: Test}, {c: Check}]
    where:
      any:
        - fact: [weak, c]
        - all:
            - complete: [checks, t]
            - not:
                exists:
                  from: t.checks
                  as: other
                  where: { fact: [weak, other] }
rules:
  - id: R_MATCHING
    title: t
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
      where: { call: [p.branch_local, test, c] }
`,
		},
		{
			name: "wrapped predicate p(test) remaps slot back to caller test",
			src: `schema: thinmint.rules/v1
predicates:
  - name: p.no_weak
    params: [{t: Test}]
    where:
      none:
        from: t.checks
        as: other
        where: { fact: [weak, other] }
rules:
  - id: R_WRAPPED_OK
    title: t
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
        all:
          - complete: [checks, test]
          - call: [p.no_weak, test]
`,
		},
		{
			name: "change scope: guarding before cannot discharge after.checks directly",
			src: `schema: thinmint.rules/v1
rules:
  - id: R_CHANGE_CROSS_DIRECT
    title: t
    scope: change
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: before.checks
      as: c
      where:
        all:
          - complete: [checks, before]
          - not:
              exists:
                from: after.checks
                as: other
                where: { fact: [weak, other] }
`,
			wantErr: "declaration-wide negated exists over Test.checks (after) requires complete: [checks, after]",
		},
		{
			name: "change scope: guarding before cannot discharge wrapped call p(after)",
			src: `schema: thinmint.rules/v1
predicates:
  - name: p.no_weak
    params: [{t: Test}]
    where:
      none:
        from: t.checks
        as: other
        where: { fact: [weak, other] }
rules:
  - id: R_CHANGE_CROSS_CALL
    title: t
    scope: change
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: before.checks
      as: c
      where:
        all:
          - complete: [checks, before]
          - call: [p.no_weak, before]
          - call: [p.no_weak, after]
`,
			wantErr: "declaration-wide none over Test.checks (after) requires complete: [checks, after]",
		},
		{
			name: "change scope: guarding after discharges after.checks directly and via p(after)",
			src: `schema: thinmint.rules/v1
predicates:
  - name: p.no_weak
    params: [{t: Test}]
    where:
      none:
        from: t.checks
        as: other
        where: { fact: [weak, other] }
rules:
  - id: R_CHANGE_AFTER_OK
    title: t
    scope: change
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: before.checks
      as: c
      where:
        all:
          - complete: [checks, after]
          - call: [p.no_weak, after]
`,
		},
		{
			name: "nested Change parameter: change.before guard cannot discharge p(change) over change.after.checks",
			src: `schema: thinmint.rules/v1
predicates:
  - name: p.after_no_weak
    params: [{ch: Change}]
    where:
      none:
        from: ch.after.checks
        as: other
        where: { fact: [weak, other] }
rules:
  - id: R_NESTED_CHANGE_MISMATCH
    title: t
    scope: change
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: before.checks
      as: c
      where:
        all:
          - complete: [checks, change.before]
          - call: [p.after_no_weak, change]
`,
			wantErr: "declaration-wide none over Test.checks (change.after) requires complete: [checks, change.after]",
		},
		{
			name: "nested Change parameter: change.after guard discharges p(change) over change.after.checks",
			src: `schema: thinmint.rules/v1
predicates:
  - name: p.after_no_weak
    params: [{ch: Change}]
    where:
      none:
        from: ch.after.checks
        as: other
        where: { fact: [weak, other] }
rules:
  - id: R_NESTED_CHANGE_OK
    title: t
    scope: change
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: before.checks
      as: c
      where:
        all:
          - complete: [checks, change.after]
          - call: [p.after_no_weak, change]
`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Compile([]Source{{Name: "discharge.yaml", Data: []byte(tc.src)}}, aboutCompletenessRegistry())
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Compile(%s) unexpected error: %v", tc.name, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Compile(%s) err = %v, want substring %q", tc.name, err, tc.wantErr)
			}
		})
	}
}
