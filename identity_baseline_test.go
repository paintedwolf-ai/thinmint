package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Inert gated policy. The scopes cover every way a finding gets its identity.
const identityPolicy = `schema: thinmint.rules/v1
rules:
- {id: GCONST, title: Constant, scope: test, severity: high, claim: cannot_fail, gate: true, select: {from: test.checks, as: item, where: {any: [{call: [check.equal_constant, item]}, {call: [check.positive_constant, item]}]}}, witness: source_span, risk: r, advice: a}
`

type identityRepo struct {
	t    *testing.T
	dir  string
	plan *query.Plan
}

func newIdentityRepo(t *testing.T, files map[string]string) *identityRepo {
	t.Helper()
	return identityRepoWithPolicy(t, files, identityPolicy)
}

var (
	identityPlanMu    sync.Mutex
	identityPlanCache = map[string]*query.Plan{}
)

func compiledIdentityPlan(t *testing.T, rules string) *query.Plan {
	t.Helper()
	identityPlanMu.Lock()
	plan := identityPlanCache[rules]
	identityPlanMu.Unlock()
	if plan != nil {
		return plan
	}
	policy := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(policy, []byte(rules), 0o644); err != nil {
		t.Fatal(err)
	}
	compiled, err := compile(policy, false)
	if err != nil {
		t.Fatal(err)
	}
	identityPlanMu.Lock()
	if existing := identityPlanCache[rules]; existing != nil {
		compiled = existing
	} else {
		identityPlanCache[rules] = compiled
	}
	identityPlanMu.Unlock()
	return compiled
}

func identityRepoWithPolicy(t *testing.T, files map[string]string, rules string) *identityRepo {
	t.Helper()
	plan := compiledIdentityPlan(t, rules)
	dir := initIdentityRepo(t, files)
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
	o.Dir = r.dir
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

// Each arm can supply the name without overwriting the others.
func conditionalDefinitions(defs ...string) string {
	src := "import sys\n"
	for i, def := range defs {
		if i > 0 {
			src += "el"
		}
		src += fmt.Sprintf("if sys.version_info.minor == %d:\n", 10+i)
		src += "    " + strings.ReplaceAll(strings.TrimSpace(def), "\n", "\n    ") + "\n"
	}
	return src
}

func TestAcknowledgementStaysWithItsDuplicate(t *testing.T) {
	t.Parallel()
	const other = "def test_d():\n    assert run(1) == 2\n"
	for name, c := range map[string]struct{ kept, inserted string }{
		"control flow":   {"def test_d():\n    if flag:\n        pass\n    assert True\n\n", "def test_d():\n    for q in rows:\n        pass\n    assert True\n\n"},
		"nesting only":   {"def test_d():\n    if flag:\n        go = 1\n        up = 2\n    assert True\n\n", "def test_d():\n    if flag:\n        go = 1\n    up = 2\n    assert True\n\n"},
		"unused literal": {"def test_d():\n    x = 3\n    assert True\n\n", "def test_d():\n    x = 4\n    assert True\n\n"},
		"decorator":      {"@mark(1)\ndef test_d():\n    assert True\n\n", "@mark(2)\ndef test_d():\n    assert True\n\n"},
		"unresolved":     {"def test_d():\n    first(v)\n    assert True\n\n", "def test_d():\n    second(v)\n    assert True\n\n"},
	} {
		t.Run(name, func(t *testing.T) {
			repo := newIdentityRepo(t, map[string]string{"test_d.py": conditionalDefinitions(c.kept, other)})
			ids := findingIDs(repo.scan(engine.Options{}), "GCONST")
			if len(ids) != 1 {
				t.Fatalf("expected one finding, got %v", ids)
			}
			repo.replace(map[string]string{"test_d.py": conditionalDefinitions(c.inserted, c.kept, other)})
			rep := repo.scan(engine.Options{Acknowledgements: acknowledge(ids)})
			if len(rep.Groups) != 1 || len(rep.Acknowledged) != 1 || rep.Groups[0].Declaration.Start >= rep.Acknowledged[0].Span.Start {
				t.Fatalf("the inserted test must stay visible and the original acknowledged, got groups %+v acknowledged %+v", rep.Groups, rep.Acknowledged)
			}
			// Formatting and comments are not part of what a duplicate is.
			repo.replace(map[string]string{"test_d.py": conditionalDefinitions(strings.Replace(c.kept, "    assert True", "    # note\n\n    assert   True", 1), other)})
			if got := findingIDs(repo.scan(engine.Options{}), "GCONST"); !slices.Equal(got, ids) {
				t.Fatalf("formatting changed the ID from %v to %v", ids, got)
			}
		})
	}
}

func TestEditingOneDuplicateKeepsItsSiblings(t *testing.T) {
	t.Parallel()
	files := func(extra string) map[string]string {
		return map[string]string{"duplicate.test.js": `import { it, expect } from "vitest";
it("price", () => { ` + extra + `expect(true).toBe(true); });
it("price", () => { expect(1).toBe(1); });
`}
	}
	repo := newIdentityRepo(t, files(""))
	before := findingIDs(repo.scan(engine.Options{}), "GCONST")
	repo.replace(files("console.log(3); "))
	after := findingIDs(repo.scan(engine.Options{}), "GCONST")
	if len(before) != 2 || len(after) != 2 || before[0] == before[1] || before[0] == after[0] || before[1] != after[1] {
		t.Fatalf("only the edited duplicate may change identity: %v then %v", before, after)
	}
}

func TestInsertedRowKeepsAcknowledgementsWithTheirValues(t *testing.T) {
	t.Parallel()
	table := func(rows string) map[string]string {
		return map[string]string{
			"lib.py":    "def bump(n):\n    return n + 1\n",
			"test_r.py": "import pytest\nfrom lib import bump\n\n@pytest.mark.parametrize('n,m', [" + rows + "])\ndef test_r(n, m):\n    assert True\n\n@pytest.mark.parametrize('n,m', [" + rows + "])\ndef test_s(n, m):\n    assert bump(n) == m\n",
		}
	}
	repo := newIdentityRepo(t, table("(1, 2), (3, 4)"))
	full := repo.scan(engine.Options{})
	constants := findingIDs(full, "GCONST")
	if len(constants) != 2 {
		t.Fatalf("expected two row findings, got %v", constants)
	}
	repo.replace(table("(9, 9), (1, 2), (3, 4)"))
	rep := repo.scan(engine.Options{Acknowledgements: acknowledge(constants)})
	if left := findingIDs(rep, "GCONST"); len(left) != 1 || rep.Groups[0].Test != "test_r[0]" {
		t.Fatalf("only the inserted row may lose cover, got %v on %+v", left, rep.Groups)
	}
	changed := repo.scan(engine.Options{Base: "HEAD"})
	if got := gatedRules(changed); !slices.Equal(got, []string{"GCONST"}) {
		t.Fatalf("only the inserted row's constant is new, got %v", got)
	}
}

func TestIncompleteBaseIsNeverNew(t *testing.T) {
	t.Parallel()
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
	if len(findingIDs(rep, "GCONST")) != 4 || len(gatedRules(rep)) != 0 || len(rep.Run.GateCuts) != 4 || !rep.Run.Incomplete(true) {
		t.Fatalf("matches omitted at the base must stay visible and undecided: gated %v cuts %v", gatedRules(rep), rep.Run.GateCuts)
	}
	for _, f := range rep.Groups[0].Findings {
		if !slices.ContainsFunc(rep.Run.GateCuts, func(n engine.Notice) bool {
			return n.Rule == f.Rule.ID && n.Path == f.Span.Path && n.Line == f.Span.Line && n.Reason != ""
		}) {
			t.Errorf("missing comparison for %+v among %v", f.Span, rep.Run.GateCuts)
		}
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

func TestSuiteLabelsStayDistinctAcrossAdapters(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			const head = "import { describe, it, expect } from 'vitest';\n"
			const test = "it('w', () => { expect(true).toStrictEqual(true); });\n"
			suite := func(call, label string) string {
				return call + "(" + label + ", () => {\n" + test + "});\n"
			}
			path := "w.test." + ext
			a, b := suite("describe", "'A'"), suite("describe", "'B'")
			repo := newIdentityRepo(t, map[string]string{path: head + a})
			scan := func(src string, opts engine.Options) []string {
				t.Helper()
				repo.replace(map[string]string{path: head + src})
				return findingIDs(repo.scan(opts), "GCONST")
			}
			seen := map[string]string{}
			for _, src := range []string{a, b, suite("describe", "process.env.LABEL"), test} {
				ids := scan(src, engine.Options{})
				if len(ids) != 1 || ids[0] == "" || seen[ids[0]] != "" {
					t.Fatalf("expected distinct suite identities, got %v for %s after %v", ids, src, seen)
				}
				seen[ids[0]] = src
			}
			// Scheduling changes when A runs, not which suite owns its finding.
			conditional := suite("describe.skipIf(process.env.CI)", "'A'")
			idA, idB := scan(a, engine.Options{}), scan(b, engine.Options{})
			if ids := scan(conditional, engine.Options{}); !slices.Equal(ids, idA) {
				t.Fatalf("scheduling changed identity from %v to %v", idA, ids)
			}
			if ids := scan(b+conditional, engine.Options{Acknowledgements: acknowledge(idA)}); !slices.Equal(ids, idB) {
				t.Fatalf("expected only B %v after acknowledging A, got %v", idB, ids)
			}
		})
	}
}

func TestContainerWalkLimitIsReported(t *testing.T) {
	t.Parallel()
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

func TestExpandedRowsKeepTheirChecks(t *testing.T) {
	t.Parallel()
	const size = 92
	var rows []string
	for i := range size {
		rows = append(rows, fmt.Sprintf("(%d,%d)", i, i+1))
	}
	repo := newIdentityRepo(t, map[string]string{
		"lib.py":       "def bump(n): return n+1\n",
		"test_rows.py": "import pytest\nfrom lib import bump\n@pytest.mark.parametrize('n,m', [" + strings.Join(rows, ",") + "])\ndef test_row(n,m):\n    assert bump(n)==m\n",
	})
	report := repo.scan(engine.Options{})
	if report.Run.Tests != size || report.Run.Checks != size || report.Run.Truncated != 0 || len(report.Run.Errors) > 0 {
		t.Fatalf("got %d tests, %d checks, %d truncations and errors %v", report.Run.Tests, report.Run.Checks, report.Run.Truncated, report.Run.Errors)
	}
}
func TestChangedSelectionKeepsOnlyTheAddedTest(t *testing.T) {
	t.Parallel()
	files := map[string]string{"lib.py": "def bump(n): return n+1\n", "test_x.py": "from lib import bump\ndef test_a(): assert bump(3)>0\ndef test_b(): assert bump(4)>0\n"}
	repo := newIdentityRepo(t, files)
	if full := repo.scan(engine.Options{}); full.Run.UncommittedTestChanges || full.Run.Tests != 2 {
		t.Fatal("expected two committed tests")
	}
	files["test_x.py"] += "def test_c(): assert bump(5)>0\n"
	if err := os.WriteFile(filepath.Join(repo.dir, "test_x.py"), []byte(files["test_x.py"]), 0o644); err != nil {
		t.Fatal(err)
	}
	if full := repo.scan(engine.Options{}); !full.Run.UncommittedTestChanges || full.Run.Tests != 3 {
		t.Fatal("an unstaged test addition should trigger the changed-scan hint")
	}
	repo.replace(files)
	selected := repo.scan(engine.Options{Base: "HEAD", Diagnostics: true})
	if len(selected.Run.Errors) > 0 || len(selected.Diagnostics) != 1 || selected.Diagnostics[0].Test != "test_c" {
		t.Fatalf("expected only the added test, got %v, errors %v", selected.Diagnostics, selected.Run.Errors)
	}
}

func TestDeletedSourceWithMissingKeys(t *testing.T) {
	t.Parallel()
	const existing = "def test_existing(): pass\n"
	const weak = "def test_existing(): assert True\n"
	const added = "def test_other(): assert True\n"
	unread := weak + "#" + strings.Repeat("x", 4<<20)
	repo := newIdentityRepo(t, map[string]string{"test_old.py": unread, "test_keep.py": existing})
	// Two unreadable files have no digest to establish an exact move.
	repo.replace(map[string]string{"test_unread.py": unread, "test_new.py": added, "test_keep.py": weak})
	for _, direct := range []bool{false, true} {
		for _, paths := range [][]string{nil, {"test_new.py"}} {
			r := repo.scan(engine.Options{Base: "HEAD", Direct: direct, Paths: paths})
			if !warned(r, "test_new.py") {
				t.Errorf("missing warning on an uncertain addition: %v", r.Run.Warnings)
			}
			block := r.GateFindings(true)
			if len(paths) == 0 {
				if len(block) != 1 || block[0].Span.Path != "test_keep.py" {
					t.Errorf("only the paired edit can block: %v", block)
				}
			} else if len(block) != 0 {
				t.Errorf("new origin blocked: %v", block)
			}
			var local int
			for _, g := range r.Groups {
				if g.Declaration.Path == "test_new.py" {
					local++
					if !g.AmbiguousBase || len(g.Findings) != 1 || !g.Findings[0].BaseUnknown {
						t.Errorf("lost the uncertain finding: %+v", g)
					}
				}
			}
			if direct && local != 0 || !direct && local != 1 {
				t.Errorf("direct %t: %d findings from the uncertain path", direct, local)
			}
		}
	}
}

func TestCollectionAfterReplacement(t *testing.T) {
	t.Parallel()
	const weak = "def test_rate(): assert True\n"
	const strong = "def test_rate(): assert price(1) == 2\n"
	const other = "def test_other(): assert price(1) == 2\n"
	const methods = "class TestRates:\n    def test_rate(self): assert True\n"
	for name, c := range map[string]struct{ before, after string }{
		"function": {weak + strong, weak + other},
		"method":   {methods + "    def test_rate(self): assert price(1) == 2\n", methods + "    def test_other(self): assert price(1) == 2\n"},
		"class":    {methods + "class TestRates:\n    def test_more(self): pass\n", methods + "class TestMore:\n    def test_more(self): pass\n"},
		"deleted":  {weak + "del test_rate\n", weak},
		"literal":  {weak + "test_rate = None\n", weak},
		"skip":     {"import pytest\npytestmark = pytest.mark.skip\n" + weak, weak},
	} {
		t.Run(name, func(t *testing.T) {
			files := func(src string) map[string]string {
				return map[string]string{"store.py": "def price(n): return n+1\n", "test_rates.py": "from store import price\n" + src}
			}
			repo := newIdentityRepo(t, files(c.before))
			if r := repo.scan(engine.Options{}); len(findingIDs(r, "GCONST")) != 0 || r.Run.Skipped != 1 {
				t.Fatalf("inactive test contributed to baseline: %+v", r)
			}
			repo.replace(files(c.after))
			active := findingIDs(repo.scan(engine.Options{}), "GCONST")
			if len(active) != 1 {
				t.Fatalf("activated test findings: %v", active)
			}
			for _, direct := range []bool{false, true} {
				r := repo.scan(engine.Options{Base: "HEAD", Direct: direct})
				var gatedIDs []string
				for _, f := range r.GateFindings(true) {
					gatedIDs = append(gatedIDs, f.ID)
				}
				if !slices.Equal(gatedRules(r), []string{"GCONST"}) || !slices.Equal(gatedIDs, active) || len(r.Groups) != 1 || r.Groups[0].Declaration.Path != "test_rates.py" || r.Groups[0].Change != "modified" {
					t.Fatalf("direct %t: expected activated finding %v to gate on test_rates.py, got gated=%v groups=%+v", direct, active, gatedIDs, r.Groups)
				}
			}
			// Inverse transition: replacing an active test keeps it skipped and non-gating.
			inv := newIdentityRepo(t, files(c.after))
			if beforeActive := findingIDs(inv.scan(engine.Options{}), "GCONST"); !slices.Equal(beforeActive, active) {
				t.Fatalf("inverse baseline findings = %v, want %v", beforeActive, active)
			}
			inv.replace(files(c.before))
			for _, direct := range []bool{false, true} {
				r := inv.scan(engine.Options{Base: "HEAD", Direct: direct})
				if len(gatedRules(r)) != 0 || len(findingIDs(r, "GCONST")) != 0 || r.Run.Skipped != 1 {
					t.Fatalf("inverse direct %t: replaced test must not gate, got skipped=%d groups=%+v", direct, r.Run.Skipped, r.Groups)
				}
			}
		})
	}
}

func TestRetainedAfterRemoval(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ src, remove string }{
		"decorator":       {"def expose(fn):\n    global test_saved\n    test_saved = fn\n    return fn\n@expose\ndef test_total(): assert True\n", "del test_total\n"},
		"call argument":   {"import pytest\ndef test_total(): assert True\ntest_saved = pytest.mark.slow(test_total)\n", "del test_total\n"},
		"nested subclass": {"class TestBase:\n    def test_total(self): assert True\nclass TestGroup:\n    class TestStore(TestBase): pass\n", "del TestBase\n"},
		"second binding":  {"def test_total(): assert True\ntest_saved = test_total\n", "del test_total\n"},
		"subclass":        {"import unittest\nclass TestBase(unittest.TestCase):\n    def test_total(self): assert True\nclass TestStore(TestBase): pass\n", "del TestBase\n"},
	} {
		t.Run(name, func(t *testing.T) {
			files := func(src string) map[string]string { return map[string]string{"test_price.py": src} }
			repo := newIdentityRepo(t, files(c.src))
			before := findingIDs(repo.scan(engine.Options{}), "GCONST")
			repo.replace(files(c.src + c.remove))
			r := repo.scan(engine.Options{})
			if len(before) != 1 || !slices.Equal(findingIDs(r, "GCONST"), before) || r.Run.Skipped != 0 {
				t.Fatalf("a surviving reference can still expose %v: %+v", before, r.Groups)
			}
			if changed := repo.scan(engine.Options{Base: "HEAD"}); len(gatedRules(changed)) != 0 {
				t.Fatalf("removal alone blocked: %+v", changed.Groups)
			}
		})
	}
}

// The split terms must each retain their own identity, including when
// the condition was assembled before the assertion that checks it.
func TestParsedCheckIdentity(t *testing.T) {
	t.Parallel()
	for _, assignment := range []bool{false, true} {
		t.Run(fmt.Sprintf("alias=%t", assignment), func(t *testing.T) {
			files := func(expr string) map[string]string {
				check := "assert " + expr
				if assignment {
					check = "ok = " + expr + "\n    assert ok"
				}
				return map[string]string{"test_prices.py": "def test_prices():\n    " + check + "\n"}
			}
			r := newIdentityRepo(t, files("1==1 and 'a b'=='a b'"))
			before := findingIDs(r.scan(engine.Options{}), "GCONST")
			if len(before) != 2 || before[0] == before[1] {
				t.Fatalf("expected two distinct constant checks, got %v", before)
			}
			for _, tc := range []struct {
				expr  string
				added int
			}{
				{"1 == 1 and 'a b' == 'a b'", 0},
				{"1 == 1 and 'a  b' == 'a  b'", 1},
			} {
				r.checkChange(files(tc.expr), before, tc.added, tc.added)
			}
		})
	}
}

func (r *identityRepo) checkChange(files map[string]string, before []string, added, resolved int) {
	r.t.Helper()
	r.replace(files)
	change := r.scan(engine.Options{Base: "HEAD"})
	if got := len(change.GateFindings(true)); got != added || len(change.Resolved) != resolved {
		r.t.Fatalf("got %d blockers, %d resolved, want %d and %d", got, len(change.Resolved), added, resolved)
	}
	acked := r.scan(engine.Options{Acknowledgements: acknowledge(before)})
	if len(acked.Acknowledged) != len(before)-resolved || len(acked.GateFindings(false)) != added {
		r.t.Fatalf("got %d acknowledged, %d blockers, want %d and %d", len(acked.Acknowledged), len(acked.GateFindings(false)), len(before)-resolved, added)
	}
}

func TestParsedCheckChain(t *testing.T) {
	t.Parallel()
	files := func(body string) map[string]string {
		return map[string]string{"test_prices.py": "def test_prices():\n    " + body + "\n"}
	}
	r := newIdentityRepo(t, files("ok = 1==1<2\n    assert ok"))
	before := findingIDs(r.scan(engine.Options{}), "GCONST")
	if len(before) != 1 {
		t.Fatalf("expected one equal-constant term, got %v", before)
	}
	r.checkChange(files("ok = 1 == 1 < 2\n    assert ok\n    assert 2 == 2 == 2"), before, 2, 0)
}

func TestParsedCheckRepeatedChain(t *testing.T) {
	t.Parallel()
	files := func(body string) map[string]string {
		return map[string]string{"test_prices.py": "def test_prices():\n    " + body + "\n"}
	}
	r := newIdentityRepo(t, files("assert 1==1==1"))
	if before := findingIDs(r.scan(engine.Options{}), "GCONST"); len(before) != 2 {
		t.Fatalf("expected two equal-constant terms, got %v", before)
	}
	r.replace(files("assert 1 == 1 == 1\n    assert 2 == 2 == 2"))
	change := r.scan(engine.Options{Base: "HEAD"})
	if len(change.GateFindings(true)) != 2 || len(change.Resolved) != 0 {
		t.Fatalf("expected only the added chain to gate, got %d blockers and %d resolved", len(change.GateFindings(true)), len(change.Resolved))
	}
}

func TestParsedCheckInputsThroughHelper(t *testing.T) {
	t.Parallel()
	files := func(expr string) map[string]string {
		return map[string]string{
			"app.py":          "def price(): return 2\ndef fee(): return 3\n",
			"test_shop.py":    "from test_support import check_total\ndef test_total(): check_total(2)\n",
			"test_support.py": "from app import price, fee\ndef check_total(total):\n    assert " + expr + "\n",
		}
	}
	r := newIdentityRepo(t, files("(total==price(), {})"))
	before := findingIDs(r.scan(engine.Options{}), "GCONST")
	if len(before) != 1 {
		t.Fatalf("expected one helper finding, got %v", before)
	}
	r.checkChange(files("(total == price( ), { })"), before, 0, 0)
	r.checkChange(files("(total == fee( ), { })"), before, 1, 1)
	r.checkChange(files("(total == price( ), [ ])"), before, 1, 1)
}

func TestPriorHelperCoverage(t *testing.T) {
	t.Parallel()
	const opaque = "from outside import verify\n"
	const known = "from test_checks import verify\n"
	const wrapper = "def inner():verify()\ndef run():inner()\n"
	const local = "    assert (1 == 2, 'local')\n"
	const call = "    verify()\n"
	const extra = "    separate()\n"
	const start = "def test_price():\n"
	const via = "from test_helpers import verify, separate\n" + start
	const nested = "from test_helpers import run\n" + start + "    run()\n"
	files := func(imports, body string) map[string]string {
		return map[string]string{
			"test_checks.py":  "def verify():assert (1 == 3, 'price')\n",
			"test_helpers.py": imports + "def separate():assert (2 == 4, 'other')\n",
			"test_price.py":   body,
		}
	}
	for _, tc := range []struct {
		name, before, after, from, to string
		open                          int
		openPath                      string
		fresh                         string
	}{
		{"reexport", opaque, known, via + call, via + call, 1, "test_checks.py", ""},
		{"visible", "def verify():pass\n", known, via + call, via + call, 0, "", "test_checks.py"},
		{"added direct", opaque, known, via + call, via + local + call, 1, "test_checks.py", "test_price.py"},
		{"added helper", opaque, known, via + call, via + "    verify( ) # same call\n" + extra, 1, "test_checks.py", "test_helpers.py"},
		{"added duplicate", opaque, known, via + call, via + call + call, 2, "test_checks.py", ""},
		{"excess under ambiguity", opaque, known, via + extra + call, via + extra + extra, 1, "test_helpers.py", ""},
		{"retained opaque added duplicate visible", opaque, known, via + call + extra, via + call + extra + extra, 1, "test_checks.py", "test_helpers.py"},
		{"no opaque added duplicate visible", "def verify():pass\n", known, via + extra, via + extra + extra, 0, "", "test_helpers.py"},
		{"same-count hidden rewrite", opaque, known, via + call, via + extra, 1, "test_helpers.py", ""},
		{"nested", opaque + wrapper, known + wrapper, nested, nested + local, 1, "test_checks.py", "test_price.py"},
		{"moved behind wrapper", opaque, known + wrapper, via + call, nested, 1, "test_checks.py", ""},
		{"nested gap removed", "from outside import log\ndef verify():\n    log('checking')\n    assert price()==3\ndef price():return 3\n", "def verify():assert (price()==3,'price')\ndef price():return 3\n", via + call, via + call, 0, "", "test_helpers.py"},
		{"removed hidden", opaque, known, via + call, via + local, 0, "", "test_price.py"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, after := files(tc.before, tc.from), files(tc.after, tc.to)
			repo := newIdentityRepo(t, before)
			repo.replace(after)
			for _, direct := range []bool{false, true} {
				r := repo.scan(engine.Options{Base: "HEAD", Direct: direct})
				if direct && tc.from == tc.to {
					if r.Run.Tests != 0 {
						t.Fatal("dependency selected in direct scan")
					}
					continue
				}
				if len(r.Groups) != 1 {
					t.Fatalf("groups: %+v", r.Groups)
				}
				g := r.Groups[0]
				open := 0
				for _, f := range g.Findings {
					if r.BaseUnknown(g, f.ID) {
						if f.Span.Path != tc.openPath || r.IsNewFinding(g, f.ID) {
							t.Errorf("wrong withheld claim: %+v (want path %q)", f, tc.openPath)
						}
						open++
					}
				}
				gated := r.GateFindings(true)
				if open != tc.open || tc.fresh == "" && len(gated) != 0 || tc.fresh != "" && (len(gated) != 1 || gated[0].Span.Path != tc.fresh) {
					t.Fatalf("direct=%t withheld=%d gates=%+v", direct, open, gated)
				}
			}
		})
	}
}

func TestPriorHelperCoverageCompetesWithLocalInEitherFileOrder(t *testing.T) {
	t.Parallel()
	const opaque = "from outside import verify\n"
	const body = "from test_helpers import verify\ndef test_price():\n    assert (1 == 3, 'price')\n    verify()\n"
	for _, helperFile := range []string{"test_checks.py", "test_z_checks.py"} {
		t.Run(helperFile, func(t *testing.T) {
			mod := helperFile[:len(helperFile)-3]
			before := map[string]string{
				helperFile:        "def verify():assert (1 == 3, 'price')\n",
				"test_helpers.py": opaque,
				"test_price.py":   body,
			}
			after := map[string]string{
				helperFile:        "def verify():assert (1 == 3, 'price')\n",
				"test_helpers.py": "from " + mod + " import verify\n",
				"test_price.py":   body,
			}
			repo := newIdentityRepo(t, before)
			repo.replace(after)
			noBase := repo.scan(engine.Options{})
			r := repo.scan(engine.Options{Base: "HEAD"})
			if len(r.Groups) != 1 || len(noBase.Groups) != 1 {
				t.Fatalf("groups: base=%+v noBase=%+v", r.Groups, noBase.Groups)
			}
			if got := r.GateFindings(true); len(got) != 0 {
				t.Fatalf("expected 0 gates, got %+v", got)
			}
			g := r.Groups[0]
			if len(g.Findings) != 2 || len(noBase.Groups[0].Findings) != 2 {
				t.Fatalf("findings: base=%+v noBase=%+v", g.Findings, noBase.Groups[0].Findings)
			}
			// Public acknowledgement IDs must match the no-base scan exactly.
			for i := range g.Findings {
				if g.Findings[i].ID != noBase.Groups[0].Findings[i].ID {
					t.Fatalf("finding %d ID changed: base=%s noBase=%s", i, g.Findings[i].ID, noBase.Groups[0].Findings[i].ID)
				}
			}
			var sawLocal, sawHelper bool
			for _, f := range g.Findings {
				switch f.Span.Path {
				case "test_price.py":
					sawLocal = true
					if r.IsNewFinding(g, f.ID) || r.BaseUnknown(g, f.ID) {
						t.Errorf("unchanged local finding should match base: new=%t baseUnknown=%t", r.IsNewFinding(g, f.ID), r.BaseUnknown(g, f.ID))
					}
				case helperFile:
					sawHelper = true
					if r.IsNewFinding(g, f.ID) || !r.BaseUnknown(g, f.ID) {
						t.Errorf("newly visible helper finding should be withheld: new=%t baseUnknown=%t", r.IsNewFinding(g, f.ID), r.BaseUnknown(g, f.ID))
					}
				default:
					t.Errorf("unexpected finding path: %+v", f)
				}
			}
			if !sawLocal || !sawHelper {
				t.Fatalf("missing findings: sawLocal=%t sawHelper=%t", sawLocal, sawHelper)
			}
		})
	}
}

func TestPriorFixtureCalls(t *testing.T) {
	t.Parallel()
	const fixture = "import pytest\nfrom test_helpers import verify\n@pytest.fixture(autouse=True)\ndef setup():\n    verify()\n"
	const body = "def test_shop():\n    assert 1!=2\n"
	const local = "    assert (1==2,'local')\n"
	files := func(hook, helper, test string) map[string]string {
		return map[string]string{"conftest.py": hook, "test_helpers.py": helper, "test_shop.py": test}
	}
	for _, tc := range []struct {
		name, hook, test string
		gates            int
	}{
		{"test shifted", fixture, "# shop\n" + body, 0},
		{"fixture shifted", "# setup\n" + fixture, body, 0},
		{"independent check", fixture, body + local, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newIdentityRepo(t, files(fixture, "from outside import verify\n", body))
			repo.replace(files(tc.hook, "def verify():assert (2==3,'price')\n", tc.test))
			r := repo.scan(engine.Options{Base: "HEAD"})
			if len(r.Groups) != 1 || len(r.GateFindings(true)) != tc.gates {
				t.Fatalf("groups=%d gates=%v", len(r.Groups), r.GateFindings(true))
			}
			g := r.Groups[0]
			seen := false
			for _, f := range g.Findings {
				if f.Span.Path == "test_helpers.py" {
					seen = r.BaseUnknown(g, f.ID)
				}
			}
			if !seen {
				t.Fatal("missing uncertainty for previously unread fixture call")
			}
		})
	}
}

func TestRemovedHelperCoverage(t *testing.T) {
	t.Parallel()
	const body = "from test_checks import verify, other\ndef test_price():\n    verify()\n    other()\n"
	files := func(check string) map[string]string {
		return map[string]string{"test_price.py": body, "test_checks.py": check}
	}
	baseChecks := "def verify():assert (1==2, 'price')\ndef other():assert (3==4, 'other')\n"
	for _, tc := range []struct {
		name      string
		to        string
		wantLines []int
	}{
		{"opaque hides all resolutions", "from outside import verify\ndef other():pass\n", nil},
		{"visible single removal", "def verify():pass\ndef other():assert (3==4, 'other')\n", []int{1}},
		{"visible both removed", "def verify():pass\ndef other():pass\n", []int{1, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newIdentityRepo(t, files(baseChecks))
			repo.replace(files(tc.to))
			r := repo.scan(engine.Options{Base: "HEAD"})
			if r.Run.Tests != 1 {
				t.Fatalf("tests=%d, want 1", r.Run.Tests)
			}
			var gotLines []int
			for _, res := range r.Resolved {
				if res.RuleID != "GCONST" || res.Test != "test_price" || res.Span.Path != "test_checks.py" {
					t.Errorf("unexpected resolved finding: %+v", res)
				}
				gotLines = append(gotLines, res.Span.Line)
			}
			slices.Sort(gotLines)
			if !slices.Equal(gotLines, tc.wantLines) {
				t.Fatalf("resolved lines=%v, want %v (full=%+v)", gotLines, tc.wantLines, r.Resolved)
			}
		})
	}
}

func TestPriorHelperRegions(t *testing.T) {
	const prod = "import sys\nCOLORS={'a':'red','b':'blue'}\ndef items():return ['a','b']\ndef pick(x):return COLORS[x]\ndef fetch():return sys.argv[1:]\n"
	const setup = "from prod import items,pick,fetch\n"
	const call = setup + "from test_helpers import verify\ndef test_shop():\n    verify()\n"
	const known = setup + "def verify():\n"
	const opaque = "from outside import verify\n"
	const empty = "    rows=fetch()\n    for row in rows:\n        assert row\n"
	for _, tc := range []struct {
		name, before, body, local, rule string
		open, fresh                     int
	}{
		{"zero visit path", opaque, empty, "", "T621", 1, 0},
		{"added path", known + "    pass\n", empty, "", "T621", 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := func(helper, local string) map[string]string {
				return map[string]string{"test_shop.py": call + local, "test_helpers.py": helper, "prod.py": prod}
			}
			base := stageFixture(t, files(tc.before, ""), files(known+tc.body, tc.local))
			r := mustScan(t, bundledPlanForTests(t), engine.Options{Base: base, Severity: "low"})
			var open, fresh int
			for _, g := range r.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID != tc.rule {
						continue
					}
					if r.BaseUnknown(g, f.ID) {
						open++
					}
					if r.IsNewFinding(g, f.ID) {
						fresh++
						if tc.local != "" && f.Span.Path != "test_shop.py" {
							t.Errorf("wrong new finding: %v", f.Span)
						}
					}
				}
			}
			if open != tc.open || fresh != tc.fresh {
				t.Fatalf("%s open=%d new=%d", tc.rule, open, fresh)
			}
		})
	}
}
