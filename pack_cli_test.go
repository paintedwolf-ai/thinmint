package main

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

const (
	packPredicateYAML = `schema: thinmint.rules/v1
predicates:
- name: team.constant
  params: [{c: Check}]
  where: {fact: [check_operator, c, constant]}
`
	packPredicateJSON = `{"schema": "thinmint.rules/v1", "predicates": [
  {"name": "team.constant", "params": [{"c": "Check"}], "where": {"fact": ["check_operator", "c", "constant"]}}
]}
`
	packRuleYAML = `schema: thinmint.rules/v1
rules:
- id: TEAM1
  title: Constant check
  scope: test
  about: check
  severity: high
  claim: cannot_fail
  gate: true
  risk: It cannot fail.
  advice: Check a result.
  witness: source_span
  select: {from: test.checks, as: c, where: {call: [team.constant, c]}}
`
	packRuleJSON = `{"schema": "thinmint.rules/v1", "rules": [{
  "id": "TEAM1", "title": "Constant check", "scope": "test", "about": "check", "severity": "high",
  "claim": "cannot_fail", "gate": true, "risk": "It cannot fail.", "advice": "Check a result.", "witness": "source_span",
  "select": {"from": "test.checks", "as": "c", "where": {"call": ["team.constant", "c"]}}
}]}
`
)

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func packManifest(modules ...string) string {
	return "schema: thinmint.pack/v1\nname: team\nvocabulary: thinmint.vocab/v1\nmodules:\n- " + strings.Join(modules, "\n- ") + "\n"
}

// A pack means the same thing in either syntax, reads only what it declares,
// and is named in the run record.
func TestPackSelection(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	mixed := writeTree(t, map[string]string{
		"pack.yaml": packManifest("lib/predicates.yaml", "rules.json"), "lib/predicates.yaml": packPredicateYAML, "rules.json": packRuleJSON,
		"unlisted.yaml": "invalid: [unclosed\n",
	})
	flipped := writeTree(t, map[string]string{
		"pack.json":           `{"schema": "thinmint.pack/v1", "name": "team", "vocabulary": "thinmint.vocab/v1", "modules": ["lib/predicates.json", "rules.yaml"]}`,
		"lib/predicates.json": packPredicateJSON, "rules.yaml": packRuleYAML,
	})
	repo := initIdentityRepo(t, map[string]string{
		"test_pack.py": "def test_weak():\n    assert True\n\ndef test_control():\n    x = compute()\n    assert x == 1\n",
		"pack.yaml":    packManifest("rules.yaml"), "rules.yaml": packRuleYAML,
	})

	findings := func(rep *engine.Report) (ids []string) {
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				ids = append(ids, g.Test+" "+f.Rule.ID+" "+f.ID)
			}
		}
		return ids
	}
	yaml, json := cliReport(t, bin, repo, "--rules-file", mixed), cliReport(t, bin, repo, "--rules-file", flipped)
	if ids := findings(yaml); len(ids) != 1 || !strings.HasPrefix(ids[0], "test_weak TEAM1 ") || !slices.Equal(ids, findings(json)) {
		t.Fatalf("findings %v and %v, want the same single TEAM1 on test_weak", ids, findings(json))
	}
	if yaml.Run.Catalog != json.Run.Catalog {
		t.Errorf("equivalent packs compiled to %s and %s", yaml.Run.Catalog, json.Run.Catalog)
	}
	if p := yaml.Run.Pack; p == nil || p.Name != "team" || p.Vocabulary != "thinmint.vocab/v1" || p.Digest == "" || !slices.Equal(p.Modules, []string{"lib/predicates.yaml", "rules.json"}) {
		t.Errorf("run record pack = %+v", p)
	}
	if yaml.Run.Pack.Digest == json.Run.Pack.Digest {
		t.Error("packs with different contents share a digest")
	}
	// The checkout's own pack is data, not policy.
	bundled := cliReport(t, bin, repo)
	if bundled.Run.Pack != nil || slices.ContainsFunc(findings(bundled), func(id string) bool { return strings.Contains(id, " TEAM1 ") }) {
		t.Errorf("default scan used the checkout's pack: %+v %v", bundled.Run.Pack, findings(bundled))
	}
	if code, out, stderr := runBinary(t, bin, repo, "rules", "validate", mixed); code != 0 || !strings.Contains(out, "pack team, 2 modules, vocabulary thinmint.vocab/v1") {
		t.Errorf("validate exited %d: %s%s", code, out, stderr)
	}
	for _, args := range [][]string{{"rules", "--rules-file", mixed, "show", "TEAM1"}, {"predicates", "--rules-file", mixed, "show", "team.constant"}} {
		if code, out, stderr := runBinary(t, bin, repo, args...); code != 0 || !strings.Contains(out, args[len(args)-1]) {
			t.Errorf("%v exited %d: %s%s", args, code, out, stderr)
		}
	}

	// The pack's gated rule decides the exit status.
	for _, tc := range []struct {
		body string
		want int
	}{
		{"def test_weak():\n    assert True\n", 1},
		{"def test_control():\n    x = compute()\n    assert x == 1\n", 0},
	} {
		gated := initIdentityRepo(t, map[string]string{"test_gate.py": tc.body})
		if code, _, stderr := runBinary(t, bin, gated, "scan", "--gate", "--rules-file", mixed); code != tc.want {
			t.Errorf("gate exited %d, want %d: %s", code, tc.want, stderr)
		}
	}
	if code, _, _ := runBinary(t, bin, repo, "scan", "--gate", "--rules-file", filepath.Join(mixed, "missing")); code != 2 {
		t.Errorf("missing pack exited %d, want 2", code)
	}
}

func TestPackRejections(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	outside := filepath.Join(writeTree(t, map[string]string{"rules.yaml": packRuleYAML, "sub/rules.yaml": packRuleYAML}), "rules.yaml")
	manifest := func(modules ...string) map[string]string {
		return map[string]string{"pack.yaml": packManifest(modules...), "predicates.yaml": packPredicateYAML, "rules.yaml": packRuleYAML}
	}
	with := func(files map[string]string, name, body string) map[string]string {
		files[name] = body
		return files
	}
	edit := func(old, new string) map[string]string {
		return with(manifest("predicates.yaml", "rules.yaml"), "pack.yaml", strings.Replace(packManifest("predicates.yaml", "rules.yaml"), old, new, 1))
	}
	for _, tc := range []struct {
		name  string
		files map[string]string
		links map[string]string
		at    string // file:line prefix inside the pack
		want  string
	}{
		{"parent path", manifest("../rules.yaml"), nil, "pack.yaml:5:", "inside the pack"},
		{"inner parent path", manifest("sub/../rules.yaml"), nil, "pack.yaml:5:", "inside the pack"},
		{"absolute path", manifest(outside), nil, "pack.yaml:5:", "inside the pack"},
		{"unclean path", manifest("./rules.yaml"), nil, "pack.yaml:5:", "clean"},
		{"backslash", manifest(`..\rules.yaml`), nil, "pack.yaml:5:", "slash-separated"},
		{"duplicate", manifest("rules.yaml", "rules.yaml"), nil, "pack.yaml:6:", "duplicate module"},
		{"missing", manifest("absent.yaml"), nil, "pack.yaml:5:", "no such file"},
		{"directory", with(manifest("sub"), "sub/rules.yaml", packRuleYAML), nil, "pack.yaml:5:", "not a regular file"},
		{"linked module", manifest("linked.yaml"), map[string]string{"linked.yaml": outside}, "pack.yaml:5:", "symlink"},
		{"linked directory", manifest("linked/rules.yaml"), map[string]string{"linked": filepath.Dir(outside)}, "pack.yaml:5:", "symlink"},
		{"manifest directory", map[string]string{"pack.yaml/inner.yaml": packManifest("predicates.yaml", "rules.yaml"), "predicates.yaml": packPredicateYAML, "rules.yaml": packRuleYAML}, nil, "", "pack.yaml"},
		{"linked manifest", map[string]string{"rules.yaml": packRuleYAML}, map[string]string{"pack.yaml": outside}, "", "pack.yaml"},
		{"two manifests", with(manifest("rules.yaml"), "pack.json", "{}"), nil, "", "conflicting pack manifests"},
		{"pack version", edit("pack/v1", "pack/v2"), nil, "pack.yaml:1:", "expected schema thinmint.pack/v1"},
		{"vocabulary version", edit("vocab/v1", "vocab/v2"), nil, "pack.yaml:3:", "offers thinmint.vocab/v1"},
		{"tables key", edit("modules:", "tables: [t.yaml]\nmodules:"), nil, "pack.yaml:", `unknown field "tables"`},
		{"module version", with(manifest("rules.yaml"), "rules.yaml", strings.Replace(packRuleYAML, "rules/v1", "rules/v2", 1)), nil, "rules.yaml:1:", "thinmint.rules/v1"},
		{"bundled predicate", with(manifest("predicates.yaml", "rules.yaml"), "predicates.yaml", packPredicateYAML+"- name: check.positive\n  params: [{c: Check}]\n  where: {fact: [check_operator, c, constant]}\n"), nil, "predicates.yaml:6:", "predicate check.positive is already defined at predicates/"},
		{"predicate in two modules", with(manifest("predicates.yaml", "z.yaml"), "z.yaml", packPredicateYAML), nil, "z.yaml:3:", "predicate team.constant is already defined at "},
		{"predicate cycle", with(manifest("predicates.yaml"), "predicates.yaml", strings.Replace(packPredicateYAML, "{fact: [check_operator, c, constant]}", "{call: [team.constant, c]}", 1)), nil, "predicates.yaml:", "cycle"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := writeTree(t, tc.files)
			for name, target := range tc.links {
				if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
					t.Fatal(err)
				}
			}
			for _, args := range [][]string{{"rules", "validate", dir}, {"scan", "--rules-file", dir}} {
				code, _, stderr := runBinary(t, bin, dir, args...)
				at := ""
				if tc.at != "" {
					at = filepath.Join(dir, tc.at)
				}
				if code != 2 || !strings.Contains(stderr, tc.want) || !strings.Contains(stderr, at) {
					t.Errorf("%s exited %d: %s\nwant %q at %s", args[0], code, stderr, tc.want, at)
				}
			}
		})
	}
}

func TestCompileFromRejectsBundledNestedDirectories(t *testing.T) {
	t.Parallel()
	base := fstest.MapFS{
		"predicates/p.yaml": {Data: []byte(packPredicateYAML)},
		"rules/r.yaml":      {Data: []byte(packRuleYAML)},
	}
	// Positive control: the exact base fixture without nested directories compiles cleanly.
	plan, err := compileFrom(base, "", false)
	if err != nil {
		t.Fatalf("positive control compileFrom failed: %v", err)
	}
	if len(plan.Rules) != 1 || plan.Rules[0].ID != "TEAM1" {
		t.Fatalf("positive control rules = %+v, want single TEAM1", plan.Rules)
	}

	for _, tc := range []struct {
		name      string
		extraPath string
		extraBody string
		wantDir   string
		wantName  string
	}{
		{
			name:      "nested_rules_dir",
			extraPath: "rules/nested/extra.yml",
			extraBody: packRuleYAML,
			wantDir:   "rules",
			wantName:  "nested",
		},
		{
			name:      "nested_predicates_dir",
			extraPath: "predicates/sub/extra.yaml",
			extraBody: packPredicateYAML,
			wantDir:   "predicates",
			wantName:  "sub",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bundled := maps.Clone(base)
			bundled[tc.extraPath] = &fstest.MapFile{Data: []byte(tc.extraBody)}
			_, err := compileFrom(bundled, "", false)
			if !errors.Is(err, errBundledNestedDirectory) {
				t.Fatalf("error = %v, want errors.Is(_, errBundledNestedDirectory)", err)
			}
			var nested *bundledNestedDirError
			if !errors.As(err, &nested) {
				t.Fatalf("error = %T (%v), want *bundledNestedDirError", err, err)
			}
			if nested.dir != tc.wantDir || nested.name != tc.wantName {
				t.Fatalf("bundledNestedDirError = {dir:%q name:%q}, want {dir:%q name:%q}", nested.dir, nested.name, tc.wantDir, tc.wantName)
			}
		})
	}
}

func TestCompileFromIgnoresNonRuleBundledAssets(t *testing.T) {
	t.Parallel()
	bundled := fstest.MapFS{
		"predicates/p.yaml":    {Data: []byte(packPredicateYAML)},
		"predicates/README.md": {Data: []byte("# notes\n")},
		"rules/r.yaml":         {Data: []byte(packRuleYAML)},
		"rules/README.md":      {Data: []byte("# notes\n")},
	}
	plan, err := compileFrom(bundled, "", false)
	if err != nil {
		t.Fatalf("compileFrom with non-rule assets failed: %v", err)
	}
	if len(plan.Rules) != 1 || plan.Rules[0].ID != "TEAM1" {
		t.Fatalf("rules = %+v, want single TEAM1", plan.Rules)
	}
}

func TestCompileFromPreservesExternalPacks(t *testing.T) {
	t.Parallel()
	extDir := writeTree(t, map[string]string{
		"pack.yaml":           packManifest("lib/predicates.yaml", "rules.yaml"),
		"lib/predicates.yaml": packPredicateYAML,
		"rules.yaml":          packRuleYAML,
	})
	bundled := fstest.MapFS{
		"predicates/base.yaml": {Data: []byte("schema: thinmint.rules/v1\npredicates:\n- name: base.constant\n  params: [{c: Check}]\n  where: {fact: [check_operator, c, constant]}\n")},
		// External packs replace bundled rules, so a nested directory under bundled
		// rules must not interfere with loading an external pack.
		"rules/ignored/nested.yaml": {Data: []byte(packRuleYAML)},
	}
	plan, err := compileFrom(bundled, extDir, false)
	if err != nil {
		t.Fatalf("compileFrom external pack failed: %v", err)
	}
	if plan.Pack == nil || plan.Pack.Name != "team" || plan.Pack.Vocabulary != "thinmint.vocab/v1" {
		t.Fatalf("plan.Pack = %+v, want team pack metadata", plan.Pack)
	}
	if len(plan.Rules) != 1 || plan.Rules[0].ID != "TEAM1" {
		t.Fatalf("rules = %+v, want single external TEAM1 rule", plan.Rules)
	}
}
