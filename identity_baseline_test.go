package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Inert gated policy. The scopes cover every way a finding gets its identity.
const identityPolicy = `schema: thinmint.rules/v1
rules:
- {id: GCONST, title: Constant, scope: test, severity: high, claim: cannot_fail, gate: true, select: {from: test.checks, as: item, where: {any: [{call: [check.equal_constant, item]}, {call: [check.positive_constant, item]}]}}, witness: source_span, risk: r, advice: a}
- {id: GGROUP, title: Group, scope: family, severity: high, claim: cannot_fail, gate: true, select: {from: families, as: group, where: {exists: {from: group.pairs, as: item, where: {fact: [nonexact, item.left]}}}}, witness: case_matrix, risk: r, advice: a}
- {id: GPAIR, title: Pair, scope: family, severity: high, claim: cannot_fail, gate: true, select: {from: family.pairs, as: item, where: {all: [{fact: [nonexact, item.left]}, {fact: [nonexact, item.right]}]}}, witness: case_matrix, risk: r, advice: a}
- {id: GTABLE, title: Table, scope: table, severity: high, claim: cannot_fail, gate: true, select: {from: tables, as: group, where: {call: [family.varied, group]}}, witness: case_matrix, risk: r, advice: a}
`

type identityRepo struct {
	t    *testing.T
	dir  string
	plan *query.Plan
}

func newIdentityRepo(t *testing.T, files map[string]string) *identityRepo {
	t.Helper()
	policy := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(policy, []byte(identityPolicy), 0o644); err != nil {
		t.Fatal(err)
	}
	plan, err := compile(policy, false)
	if err != nil {
		t.Fatal(err)
	}
	dir := initIdentityRepo(t, files)
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	return &identityRepo{t: t, dir: dir, plan: plan}
}

// replace makes files the complete tracked content of the working tree.
func (r *identityRepo) replace(files map[string]string) {
	r.t.Helper()
	runGit(r.t, r.dir, "rm", "-rfq", ".")
	for path, body := range files {
		full := filepath.Join(r.dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	runGit(r.t, r.dir, "add", "-A")
}

func (r *identityRepo) scan(o engine.Options) *engine.Report {
	r.t.Helper()
	o.Severity = "low"
	return mustScan(r.t, r.plan, o)
}

func findingIDs(rep *engine.Report, rule string) []string {
	var out []string
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == rule {
				out = append(out, f.ID)
			}
		}
	}
	return out
}

func acknowledge(ids []string) map[string]string {
	out := map[string]string{}
	for _, id := range ids {
		out[id] = "accepted"
	}
	return out
}

func gatedRules(rep *engine.Report) []string {
	var out []string
	for _, f := range rep.GateFindings(true) {
		out = append(out, f.Rule.ID)
	}
	slices.Sort(out)
	return out
}

func warned(rep *engine.Report, text string) bool {
	return slices.ContainsFunc(rep.Run.Warnings, func(w string) bool { return strings.Contains(w, text) })
}

func TestAcknowledgementStaysWithItsDuplicate(t *testing.T) {
	const other = "def test_d():\n    assert run(1) == 2\n"
	for name, c := range map[string]struct{ kept, inserted string }{
		"control flow":   {"def test_d():\n    if flag:\n        pass\n    assert True\n\n", "def test_d():\n    for q in rows:\n        pass\n    assert True\n\n"},
		"nesting only":   {"def test_d():\n    if flag:\n        go = 1\n        up = 2\n    assert True\n\n", "def test_d():\n    if flag:\n        go = 1\n    up = 2\n    assert True\n\n"},
		"unused literal": {"def test_d():\n    x = 3\n    assert True\n\n", "def test_d():\n    x = 4\n    assert True\n\n"},
		"decorator":      {"@mark(1)\ndef test_d():\n    assert True\n\n", "@mark(2)\ndef test_d():\n    assert True\n\n"},
		"unresolved":     {"def test_d():\n    first(v)\n    assert True\n\n", "def test_d():\n    second(v)\n    assert True\n\n"},
	} {
		t.Run(name, func(t *testing.T) {
			repo := newIdentityRepo(t, map[string]string{"test_d.py": c.kept + other})
			ids := findingIDs(repo.scan(engine.Options{}), "GCONST")
			if len(ids) != 1 {
				t.Fatalf("expected one finding, got %v", ids)
			}
			repo.replace(map[string]string{"test_d.py": c.inserted + c.kept + other})
			rep := repo.scan(engine.Options{Acknowledgements: acknowledge(ids)})
			if len(rep.Groups) != 1 || len(rep.Acknowledged) != 1 || rep.Groups[0].Declaration.Start >= rep.Acknowledged[0].Span.Start {
				t.Fatalf("the inserted test must stay visible and the original acknowledged, got groups %+v acknowledged %+v", rep.Groups, rep.Acknowledged)
			}
			// Formatting and comments are not part of what a duplicate is.
			repo.replace(map[string]string{"test_d.py": strings.Replace(c.kept, "    assert True", "    # note\n\n    assert   True", 1) + other})
			if got := findingIDs(repo.scan(engine.Options{}), "GCONST"); !slices.Equal(got, ids) {
				t.Fatalf("formatting changed the ID from %v to %v", ids, got)
			}
		})
	}
}

func TestEditingOneDuplicateKeepsItsSiblings(t *testing.T) {
	repo := newIdentityRepo(t, map[string]string{"test_d.py": "def test_d():\n    assert True\n\ndef test_d():\n    assert 1 == 1\n"})
	before := findingIDs(repo.scan(engine.Options{}), "GCONST")
	repo.replace(map[string]string{"test_d.py": "def test_d():\n    print(3)\n    assert True\n\ndef test_d():\n    assert 1 == 1\n"})
	after := findingIDs(repo.scan(engine.Options{}), "GCONST")
	if len(before) != 2 || len(after) != 2 || before[0] == after[0] || before[1] != after[1] {
		t.Fatalf("only the edited duplicate may change identity: %v then %v", before, after)
	}
}

func TestInsertedRowKeepsAcknowledgementsWithTheirValues(t *testing.T) {
	table := func(rows string) map[string]string {
		return map[string]string{
			"lib.py":    "def bump(n):\n    return n + 1\n",
			"test_r.py": "import pytest\nfrom lib import bump\n\n@pytest.mark.parametrize('n,m', [" + rows + "])\ndef test_r(n, m):\n    assert True\n\n@pytest.mark.parametrize('n,m', [" + rows + "])\ndef test_s(n, m):\n    assert bump(n) == m\n",
		}
	}
	repo := newIdentityRepo(t, table("(1, 2), (3, 4)"))
	full := repo.scan(engine.Options{})
	constants, tables := findingIDs(full, "GCONST"), findingIDs(full, "GTABLE")
	if len(constants) != 2 || len(tables) != 1 {
		t.Fatalf("expected two row findings and one table finding, got %v and %v", constants, tables)
	}
	repo.replace(table("(9, 9), (1, 2), (3, 4)"))
	rep := repo.scan(engine.Options{Acknowledgements: acknowledge(constants)})
	if left := findingIDs(rep, "GCONST"); len(left) != 1 || rep.Groups[0].Test != "test_r[0]" {
		t.Fatalf("only the inserted row may lose cover, got %v on %+v", left, rep.Groups)
	}
	if got := findingIDs(rep, "GTABLE"); !slices.Equal(got, tables) {
		t.Fatalf("a table claim must not depend on its rows: %v then %v", tables, got)
	}
	changed := repo.scan(engine.Options{Base: "HEAD"})
	if got := gatedRules(changed); !slices.Equal(got, []string{"GCONST"}) {
		t.Fatalf("only the inserted row's constant is new, got %v", got)
	}
}

func familyCases(cases ...string) map[string]string {
	var b strings.Builder
	b.WriteString("from lib import bump, other\n")
	for _, c := range cases {
		name, extra, _ := strings.Cut(c, ":")
		fmt.Fprintf(&b, "\ndef test_%s():\n%s    assert bump(%d) > 0\n", name, extra, int(name[0]))
	}
	return map[string]string{"lib.py": "def bump(n):\n    return n + 1\n\ndef other(n):\n    return n + 1\n", "test_f.py": b.String()}
}

func TestFamilyIdentityIgnoresMembershipAndOrder(t *testing.T) {
	repo := newIdentityRepo(t, familyCases("a", "b"))
	base := repo.scan(engine.Options{})
	group, pair := findingIDs(base, "GGROUP"), findingIDs(base, "GPAIR")
	if len(group) != 1 || len(pair) != 1 {
		t.Fatalf("expected one group and one pair finding, got %v and %v", group, pair)
	}

	repo.replace(familyCases("b", "a"))
	reordered := repo.scan(engine.Options{})
	if !slices.Equal(findingIDs(reordered, "GGROUP"), group) || !slices.Equal(findingIDs(reordered, "GPAIR"), pair) {
		t.Fatalf("reordering cases changed an ID: %+v", reordered.Groups)
	}

	repo.replace(familyCases("0", "a", "b"))
	for _, direct := range []bool{false, true} {
		rep := repo.scan(engine.Options{Base: "HEAD", Direct: direct})
		if !slices.Equal(findingIDs(rep, "GGROUP"), group) {
			t.Fatalf("a new first case changed the group ID (direct=%v)", direct)
		}
		// Both pairs with the added case are new. The family weakness is not.
		if got := gatedRules(rep); !slices.Equal(got, []string{"GPAIR", "GPAIR"}) {
			t.Fatalf("direct=%v gated %v", direct, got)
		}
	}
	full := findingIDs(repo.scan(engine.Options{}), "GPAIR")
	for _, o := range []engine.Options{{Paths: []string{"test_f.py"}}, {Workers: 1}, {Workers: 6}} {
		if got := findingIDs(repo.scan(o), "GPAIR"); !slices.Equal(got, full) {
			t.Fatalf("%+v reported %v, a full scan reports %v", o, got, full)
		}
	}
}

func TestUndecidedFamilyMemberNeverGates(t *testing.T) {
	repo := newIdentityRepo(t, familyCases("a", "b"))
	files := familyCases("a:    n = 2\n", "b:    n = 1\n")
	files["test_f.py"] += "\ndef test_a():\n    assert other(3) == 4\n"
	repo.replace(files)
	rep := repo.scan(engine.Options{Base: "HEAD", Direct: true})
	if len(findingIDs(rep, "GPAIR")) != 1 || !warned(rep, "GPAIR: base comparison incomplete") {
		t.Fatalf("the finding and its unknown base must both be visible: %+v %v", rep.Groups, rep.Run.Warnings)
	}
	if got := gatedRules(rep); len(got) != 0 || len(rep.Resolved) != 0 {
		t.Fatalf("an ambiguous member proves neither a new nor a resolved finding: gated %v resolved %+v", got, rep.Resolved)
	}
}

func TestIncompleteBaseIsNeverNew(t *testing.T) {
	constants := func(from, to int) map[string]string {
		var b strings.Builder
		b.WriteString("def test_a():\n")
		for i := from; i < to; i++ {
			fmt.Fprintf(&b, "    assert %d == %d\n", i, i)
		}
		return map[string]string{"test_a.py": b.String()}
	}
	repo := newIdentityRepo(t, constants(0, 40))
	repo.replace(constants(36, 40))
	rep := repo.scan(engine.Options{Base: "HEAD"})
	if len(findingIDs(rep, "GCONST")) != 4 || len(gatedRules(rep)) != 0 || !warned(rep, "GCONST: base comparison incomplete") {
		t.Fatalf("matches omitted at the base must stay visible and undecided: gated %v warnings %v", gatedRules(rep), rep.Run.Warnings)
	}
	for _, f := range rep.Groups[0].Findings {
		if !f.BaseUnknown {
			t.Fatalf("an undecided finding must say so: %+v", f)
		}
	}

	control := newIdentityRepo(t, constants(0, 4))
	control.replace(constants(3, 6))
	if got := gatedRules(control.scan(engine.Options{Base: "HEAD"})); !slices.Equal(got, []string{"GCONST", "GCONST"}) {
		t.Fatalf("a complete base proves two additions, got %v", got)
	}

	lost := newIdentityRepo(t, map[string]string{"test_a.py": "def test_a():\n    assert True\n    x = = 3\n"})
	lost.replace(map[string]string{"test_a.py": "def test_a():\n    assert True\n    x = 3\n"})
	rep = lost.scan(engine.Options{Base: "HEAD"})
	if len(findingIDs(rep, "GCONST")) != 1 || len(gatedRules(rep)) != 0 || !warned(rep, "no unique comparable base") {
		t.Fatalf("parse loss at the base must stay visible and undecided: %+v %v", rep.Groups, rep.Run.Warnings)
	}
}

func TestMovedDeclarationsAreNotNew(t *testing.T) {
	const body = "def helper(v):\n    return v\n\ndef test_a():\n    helper(1)\n    assert True\n"
	const small = "def test_m():\n    assert 1 == 1\n"
	class := func(a, b string) string {
		return "class TestA:\n    def test_k(self):\n        assert run() == 1\n" + a + "\nclass TestB:\n    def test_z(self):\n        assert run() == 1\n" + b
	}
	const method = "    def test_x(self):\n        assert True\n"
	for name, c := range map[string]struct {
		before, after map[string]string
		gated         []string
	}{
		"renamed":             {map[string]string{"test_a.py": body}, map[string]string{"test_z.py": body}, nil},
		"renamed and edited":  {map[string]string{"test_a.py": body}, map[string]string{"test_z.py": body + "\ndef test_q():\n    assert run() == 3\n"}, nil},
		"unrelated deletion":  {map[string]string{"test_a.py": small}, map[string]string{"test_z.py": body}, []string{"GCONST"}},
		"copied":              {map[string]string{"test_a.py": body}, map[string]string{"test_a.py": body, "test_z.py": body}, []string{"GCONST"}},
		"exchanged":           {map[string]string{"test_a.py": body, "test_b.py": small}, map[string]string{"test_a.py": small, "test_b.py": body}, nil},
		"between classes":     {map[string]string{"test_a.py": class(method, "")}, map[string]string{"test_a.py": class("", method)}, nil},
		"copied to a class":   {map[string]string{"test_a.py": class(method, "")}, map[string]string{"test_a.py": class(method, method)}, []string{"GCONST"}},
		"moved class, edited": {map[string]string{"test_a.py": class(method, "")}, map[string]string{"test_a.py": class("", strings.Replace(method, "True", "True, 1", 1))}, []string{"GCONST"}},
	} {
		t.Run(name, func(t *testing.T) {
			repo := newIdentityRepo(t, c.before)
			repo.replace(c.after)
			full := repo.scan(engine.Options{})
			changed := repo.scan(engine.Options{Base: "HEAD"})
			if got := gatedRules(changed); !slices.Equal(got, c.gated) {
				t.Fatalf("gated %v, want %v", got, c.gated)
			}
			if got := gatedRules(repo.scan(engine.Options{Base: "HEAD", Direct: true})); !slices.Equal(got, c.gated) {
				t.Fatalf("--direct gated %v, want %v", got, c.gated)
			}
			all := findingIDs(full, "GCONST")
			for _, id := range findingIDs(changed, "GCONST") {
				if !slices.Contains(all, id) {
					t.Fatalf("changed scan reports %s, full scan reports %v", id, all)
				}
			}
		})
	}
}

func TestSuiteLabelsStayDistinctAcrossAdapters(t *testing.T) {
	ruby := func(label string) string {
		return "require 'rspec'\nRSpec.describe " + label + " do\n  it 'w' do\n    expect(true).to eq(true)\n  end\nend\n"
	}
	pest := func(label string) string {
		return "<?php\ndescribe(" + label + ", function () {\n  it('w', function () { expect(1)->toEqual(1); });\n});\n"
	}
	web := func(label string) string {
		return "import { describe, it, expect } from 'vitest';\ndescribe(" + label + ", () => {\n  it('w', () => { expect(true).toBe(true); });\n});\n"
	}
	doctest := func(label string) string {
		return "#include \"doctest.h\"\nTEST_SUITE(" + label + ") {\nTEST_CASE(\"w\") { CHECK(true); }\n}\n"
	}
	for name, c := range map[string]struct {
		path     string
		variants []string
	}{
		"ruby":    {"w_spec.rb", []string{ruby("'A'"), ruby("'B'"), ruby("Foo, '#a'"), ruby("Foo, '#b'"), ruby("label"), "require 'rspec'\nit 'w' do\n  expect(true).to eq(true)\nend\n"}},
		"pest":    {"tests/WTest.php", []string{pest("'A'"), pest("'B'"), pest("$label"), "<?php\nit('w', function () { expect(1)->toEqual(1); });\n"}},
		"web":     {"w.test.js", []string{web("'A'"), web("'B'"), "import { describe, it, expect } from 'vitest';\ndescribe.skipIf(ci)('A', () => {\n  it('w', () => { expect(true).toBe(true); });\n});\n", "import { it, expect } from 'vitest';\nit('w', () => { expect(true).toBe(true); });\n"}},
		"doctest": {"tests/w_test.cpp", []string{doctest("\"A\""), doctest("\"B\""), doctest("LABEL"), "#include \"doctest.h\"\nTEST_CASE(\"w\") { CHECK(true); }\n"}},
		"gtest":   {"tests/w_test.cpp", []string{"#include <gtest/gtest.h>\nnamespace a { TEST(S, w) { EXPECT_TRUE(true); } }\n", "#include <gtest/gtest.h>\nnamespace { TEST(S, w) { EXPECT_TRUE(true); } }\n", "#include <gtest/gtest.h>\nTEST(S, w) { EXPECT_TRUE(true); }\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			repo := newIdentityRepo(t, map[string]string{c.path: c.variants[0]})
			if _, isWaiting := language.WaitingFor(c.path); isWaiting {
				rep := repo.scan(engine.Options{})
				if len(rep.Groups) != 0 || !warned(rep, "not supported yet") {
					t.Fatalf("%s: waiting surface expected 0 groups and 'not supported yet' warning, got groups=%d warnings=%v", name, len(rep.Groups), rep.Run.Warnings)
				}
				return
			}
			seen := map[string]int{}
			for i, body := range c.variants {
				repo.replace(map[string]string{c.path: body})
				ids := findingIDs(repo.scan(engine.Options{}), "GCONST")
				if len(ids) != 1 {
					t.Fatalf("variant %d: expected one finding, got %v", i, ids)
				}
				if prior, repeated := seen[ids[0]]; repeated {
					t.Fatalf("variants %d and %d share an identity:\n%s\n%s", prior, i, c.variants[prior], body)
				}
				seen[ids[0]] = i
			}
		})
	}
	// Two computed labels are not evidence of two suites.
	repo := newIdentityRepo(t, map[string]string{"w_spec.rb": ruby("\"x#{a}\"") + ruby("\"x#{b}\"")})
	repo.replace(map[string]string{"w_spec.rb": strings.ReplaceAll(ruby("\"x#{a}\"")+ruby("\"x#{b}\""), "(true).to", "(true).to  ")})
	rep := repo.scan(engine.Options{Base: "HEAD"})
	if _, isWaiting := language.WaitingFor("w_spec.rb"); isWaiting {
		if len(gatedRules(rep)) != 0 || !warned(rep, "not supported yet") {
			t.Fatalf("waiting ruby surface expected 0 gated rules and 'not supported yet' warning, got %v", rep.Run.Warnings)
		}
		return
	}
	if !warned(rep, "no unique comparable base") || len(gatedRules(rep)) != 0 {
		t.Fatalf("computed suite labels must leave the pairing ambiguous: %v", rep.Run.Warnings)
	}
}

func TestContainerWalkLimitIsReported(t *testing.T) {
	nested := func(depth int) map[string]string {
		body := "if true != true { t.Fatal() }"
		for range depth {
			body = "t.Run(\"d\", func(t *testing.T) { " + body + " })"
		}
		return map[string]string{"go.mod": "module example.test/m\n", "m_test.go": "package m\nimport \"testing\"\nfunc TestA(t *testing.T) { " + body + " }\n"}
	}
	for depth, limited := range map[int]bool{3: false, 60: true} {
		rep := newIdentityRepo(t, nested(depth)).scan(engine.Options{})
		if got := rep.Run.Unknowns.Causes["subtest depth limit"] > 0; got != limited {
			t.Fatalf("depth %d: reported limit %v, want %v: %+v", depth, got, limited, rep.Run.Unknowns)
		}
	}
}

func TestComparisonLimitsFollowActiveScopes(t *testing.T) {
	const size = 92
	var rows []string
	for i := range size {
		rows = append(rows, fmt.Sprintf("(%d,%d)", i, i+1))
	}
	repo := newIdentityRepo(t, map[string]string{
		"lib.py":       "def bump(n): return n+1\n",
		"test_rows.py": "import pytest\nfrom lib import bump\n@pytest.mark.parametrize('n,m', [" + strings.Join(rows, ",") + "])\ndef test_row(n,m):\n    assert bump(n)==m\n",
	})
	plan := *repo.plan
	for _, tc := range []struct {
		scope string
		cuts  int
	}{{"test", 0}, {"family", 1}, {"table", 1}, {"", 2}} {
		repo.plan.Rules = slices.DeleteFunc(slices.Clone(plan.Rules), func(r query.Rule) bool { return tc.scope != "" && r.Scope != tc.scope })
		report := repo.scan(engine.Options{})
		if report.Run.Tests != size || report.Run.Checks != size || report.Run.Truncated != tc.cuts {
			t.Errorf("scope %q: got %d tests, %d checks, %d truncations, want %d truncations", tc.scope, report.Run.Tests, report.Run.Checks, report.Run.Truncated, tc.cuts)
		}
	}
}

func TestSiblingSelectionFollowsCaseComparisons(t *testing.T) {
	repo := newIdentityRepo(t, familyCases("a", "b"))
	repo.replace(familyCases("a", "b", "c"))
	opts := engine.Options{Base: "HEAD", Diagnostics: true}
	full := repo.scan(opts)
	if len(full.Diagnostics) != 3 || len(findingIDs(full, "GPAIR")) == 0 {
		t.Fatalf("expected comparisons with two unchanged cases, got %d diagnostics and %d pairs", len(full.Diagnostics), len(findingIDs(full, "GPAIR")))
	}
	repo.plan.Rules = slices.DeleteFunc(repo.plan.Rules, func(r query.Rule) bool { return r.Scope == "family" })
	selected := repo.scan(opts)
	if len(selected.Diagnostics) != 1 || selected.Diagnostics[0].Test != "test_c" {
		t.Fatalf("expected only the added test, got %v", selected.Diagnostics)
	}
}
