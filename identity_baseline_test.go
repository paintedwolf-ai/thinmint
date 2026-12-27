package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	files := map[string]string{"lib.py": "def bump(n): return n+1\n", "test_x.py": "from lib import bump\ndef test_a(): assert bump(3)>0\ndef test_b(): assert bump(4)>0\n"}
	repo := newIdentityRepo(t, files)
	files["test_x.py"] += "def test_c(): assert bump(5)>0\n"
	repo.replace(files)
	selected := repo.scan(engine.Options{Base: "HEAD", Diagnostics: true})
	if len(selected.Run.Errors) > 0 || len(selected.Diagnostics) != 1 || selected.Diagnostics[0].Test != "test_c" {
		t.Fatalf("expected only the added test, got %v, errors %v", selected.Diagnostics, selected.Run.Errors)
	}
}

func TestDeletedSourceWithMissingKeys(t *testing.T) {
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

func (repo *identityRepo) checkOrigin(path, change string) {
	t := repo.t
	t.Helper()
	r := repo.scan(engine.Options{Base: "HEAD", Paths: []string{path}})
	var want []string
	if change == "added" {
		want = []string{"GCONST"}
	}
	if len(r.Groups) != 1 || r.Groups[0].Change != change || !slices.Equal(gatedRules(r), want) {
		t.Errorf("%s: expected %s, got %v, gates %v", path, change, r.Groups, gatedRules(r))
	}
	direct := repo.scan(engine.Options{Base: "HEAD", Paths: []string{path}, Direct: true})
	if !slices.Equal(gatedRules(direct), want) || (change == "ambiguous" && !warned(direct, path)) {
		t.Errorf("%s: direct %s, gates %v, warnings %v", path, change, gatedRules(direct), direct.Run.Warnings)
	}
}

func TestMoveUsesTheDeclaredSurface(t *testing.T) {
	const body = "import { it, expect } from 'vitest';\nit('reads', () => { expect(true).toStrictEqual(true); });\n"
	const edited = body + "// trailing comment\n"
	jest := strings.Replace(body, "vitest", "@jest/globals", 1)
	_, ambient, _ := strings.Cut(body, "\n")
	loss := map[string]string{"source.ts": body + "const broken = ;\n"}
	const goTest = "package sample\nimport (\n \"testing\"\n \"github.com/stretchr/testify/assert\"\n)\nfunc TestRead(t *testing.T) { assert.True(t, true) }\n"
	files := func(suffixes ...string) map[string]string {
		m := map[string]string{}
		for _, suffix := range suffixes {
			m["source."+suffix] = body
		}
		return m
	}
	for _, tc := range []struct {
		name          string
		before, after map[string]string
		to, change    string
	}{
		{"alias", files("js"), files("mjs"), "mjs", "moved"},
		{"different grammar", files("ts"), files("tsx"), "tsx", "ambiguous"},
		{"edited across surfaces", files("ts"), map[string]string{"source.tsx": edited}, "tsx", "ambiguous"},
		{"edited and displaced", files("ts"), map[string]string{"source.ts": "export const n = 1;", "source.tsx": edited}, "tsx", "ambiguous"},
		{"edited copy", files("ts"), map[string]string{"source.ts": body, "source.tsx": edited}, "tsx", "added"},
		{"different runner and surface", files("ts"), map[string]string{"source.tsx": jest}, "tsx", "ambiguous"},
		{"ambient", map[string]string{"source.ts": ambient}, map[string]string{"source.tsx": ambient + "// edited\n"}, "tsx", "ambiguous"},
		{"deleted with loss", loss, map[string]string{"source.tsx": edited}, "tsx", "ambiguous"},
		{"unseen name with loss", loss, map[string]string{"source.tsx": strings.Replace(body, "reads", "writes", 1)}, "tsx", "ambiguous"},
		{"displaced with loss", loss, map[string]string{"source.ts": "export const n = 1;", "source.tsx": edited}, "tsx", "ambiguous"},
		{"unrelated loss", map[string]string{"sample_test.go": goTest + "func broken( {"}, map[string]string{"source.tsx": edited}, "tsx", "added"},
		{"different runner same surface", files("ts"), map[string]string{"source.mts": jest}, "mts", "ambiguous"},
		{"replaced", files("ts"), map[string]string{"source.ts": "export const n = 1;", "source.tsx": body}, "tsx", "ambiguous"},
		{"kept and edited", files("ts"), map[string]string{"source.ts": body + "export const n = 1;", "source.tsx": body}, "tsx", "added"},
		{"different surface", files("js"), files("ts"), "ts", "ambiguous"},
		{"retained", files("ts"), files("ts", "tsx"), "tsx", "added"},
		{"multiple retained", files("ts", "mts"), files("ts", "mts", "cts"), "cts", "added"},
		{"claimed alias", files("ts"), files("mts", "tsx"), "mts", "moved"},
		{"extra copy", files("ts"), files("mts", "tsx"), "tsx", "added"},
		{"duplicate origins", files("ts", "mts"), files("tsx"), "tsx", "ambiguous"},
		{"different bytes", files("ts"), map[string]string{"source.tsx": strings.Replace(body, "reads", "writes", 1)}, "tsx", "added"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newIdentityRepo(t, tc.before)
			repo.replace(tc.after)
			repo.checkOrigin("source."+tc.to, tc.change)
		})
	}
}

// Unsettled discovery on intact input has no registered declaration to pair.
func TestDeletedPossibleTestDoesNotMaskAddition(t *testing.T) {
	repo := newIdentityRepo(t, map[string]string{
		"test_old.py": "from outside import Base\nclass Service(Base):\n    def test_ping(self): pass\n",
	})
	if base := repo.scan(engine.Options{}); len(base.Run.PossibleTests) != 1 || base.Run.Tests != 0 {
		t.Fatalf("expected an open registration, got %d tests and %v", base.Run.Tests, base.Run.PossibleTests)
	}
	repo.replace(map[string]string{"test_new.py": "def test_math(): assert True\n"})
	for _, direct := range []bool{false, true} {
		r := repo.scan(engine.Options{Base: "HEAD", Direct: direct})
		if !slices.Equal(gatedRules(r), []string{"GCONST"}) {
			t.Errorf("direct %t: unrelated addition lost its gate", direct)
		}
	}
}

func TestNonregularMoveOrigins(t *testing.T) {
	const keep = "def test_keep(): pass\n"
	const weak = "def test_weak(): assert True\n"
	for _, tc := range []struct {
		name          string
		wasLink, link bool
		change        string
	}{
		{"deleted link", true, false, "ambiguous"},
		{"retained link", true, true, "added"},
		{"regular became link", false, true, "ambiguous"},
		{"regular moved", false, false, "moved"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newIdentityRepo(t, map[string]string{"test_keep.py": keep, "test_old.py": weak})
			link := func() {
				if err := os.Symlink("test_keep.py", "test_old.py"); err != nil {
					t.Fatal(err)
				}
				runGit(t, repo.dir, "add", "test_old.py")
			}
			if tc.wasLink {
				if err := os.Remove("test_old.py"); err != nil {
					t.Fatal(err)
				}
				link()
				runGit(t, repo.dir, "commit", "-qm", "link")
			}
			repo.replace(map[string]string{"test_keep.py": keep, "test_new.py": weak})
			if tc.link {
				link()
			}
			repo.checkOrigin("test_new.py", tc.change)
		})
	}
}

func TestMoveRequiresRegistration(t *testing.T) {
	const body = "import { run, other } from './runner';\nimport { expect } from 'vitest';\nrun('reads', () => { expect(true).toStrictEqual(true); });\nother('reads', () => { expect(false).toStrictEqual(false); });\n"
	const test = "export { it as run } from 'vitest';\n"
	const ordinary = "export function run(name: string, fn: () => void) {}\n"
	const helper = "export function other(name: string, fn: () => void) {}\n"
	const swapped = "export { it as other } from 'vitest';\n"
	for _, tc := range []struct {
		before     string
		registered int
		change     string
	}{
		{ordinary + helper, 0, "added"},
		{test + helper, 1, "ambiguous"},
	} {
		repo := newIdentityRepo(t, map[string]string{"old.ts": body, "runner.ts": tc.before})
		before := repo.scan(engine.Options{})
		if before.Run.Tests != tc.registered || len(before.Run.PossibleTests) > 0 {
			t.Fatalf("unexpected registrations: %d, %v", before.Run.Tests, before.Run.PossibleTests)
		}
		repo.replace(map[string]string{"new.tsx": body, "runner.ts": test + helper})
		repo.checkOrigin("new.tsx", tc.change)
	}

	// An exact same-surface candidate may supply no registration. Check
	// other origins for the unpaired test even when only one path is named.
	for _, tc := range []struct {
		name                string
		other               string
		registered, claimed bool
		change              string
	}{
		{"no prior test", ordinary, false, false, "added"},
		{"unclaimed", ordinary, true, false, "ambiguous"},
		{"paired", test, true, false, "moved"},
		{"accounted for", ordinary, true, true, "added"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := map[string]string{"b/old.tsx": body, "b/runner.ts": tc.other + helper, "a/runner.ts": test + helper}
			after := map[string]string{"a/new.tsx": body, "a/runner.ts": test + helper}
			if tc.registered {
				before["a/old.ts"] = body
			}
			if tc.claimed {
				after["a/same.mts"] = body
			}
			repo := newIdentityRepo(t, before)
			base := repo.scan(engine.Options{Paths: []string{"b/old.tsx"}})
			if (base.Run.Tests == 1) != (tc.other == test) || len(base.Run.PossibleTests) > 0 {
				t.Fatalf("unexpected same-surface registrations: %d, %v", base.Run.Tests, base.Run.PossibleTests)
			}
			repo.replace(after)
			repo.checkOrigin("a/new.tsx", tc.change)
		})
	}

	// The original bytes survive but their runner no longer registers the test.
	kept := newIdentityRepo(t, map[string]string{"a/old.ts": body, "a/runner.ts": test + helper})
	kept.replace(map[string]string{"a/old.ts": body, "a/runner.ts": ordinary + helper, "b/new.tsx": body, "b/runner.ts": test + helper})
	kept.checkOrigin("b/new.tsx", "ambiguous")

	// Same name and registration count, but a different occurrence survived.
	repo := newIdentityRepo(t, map[string]string{"old.ts": body, "runner.ts": test + helper})
	repo.replace(map[string]string{"same.ts": body, "runner.ts": ordinary + swapped, "copy.tsx": body})
	repo.checkOrigin("copy.tsx", "ambiguous")

	for _, tc := range []struct{ dest, change string }{
		{"helper.py", "ambiguous"},
		{"test_moved.py", "added"},
	} {
		const original = "def test_number(): assert True\n"
		repo := newIdentityRepo(t, map[string]string{"test_old.py": original})
		repo.replace(map[string]string{tc.dest: original, "test_copy.py": original + "# copy\n"})
		repo.checkOrigin("test_copy.py", tc.change)
	}
}

// Only the bridge changes. Both source locations have the same name, body
// and policy violation, so a name or count cannot distinguish the swap.
func TestEnrollmentThroughRunnerBinding(t *testing.T) {
	const body = `import {test, other} from "vite-plus/test";
import {expect} from "vitest";
test("reads", () => { expect(true).toStrictEqual(true); });
other("reads", () => { expect(true).toStrictEqual(true); });
`
	const first = "export { test } from 'vitest';\n"
	const second = "export { test as other } from 'vitest';\n"
	const plain = "export function test(name, fn) {}\n"
	const noop = "export function other(name, fn) {}\n"
	const opaque = "export { test } from './missing';\n"
	for _, ext := range []string{"js", "ts", "tsx"} {
		files := func(module string) map[string]string {
			return map[string]string{
				"tsconfig.json":       `{"compilerOptions":{"paths":{"vite-plus/test":["./bridge"]}}}`,
				"example.test." + ext: body,
				"bridge." + ext:       module,
			}
		}
		for _, tc := range []struct {
			name, before, after, change string
			prior, enrolled             int
		}{
			{"ordinary", plain + noop, noop + plain, "", 0, 0},
			{"registered", first + noop, noop + first, "", 3, 3},
			{"new", plain + noop, first + noop, "dependency", 0, 3},
			{"swap", first + noop, plain + second, "dependency", 3, 4},
			{"uncertain", opaque + noop, first + noop, "ambiguous", 0, 3},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				repo := newIdentityRepo(t, files(tc.before))
				check := func(line int, open bool) {
					t.Helper()
					full := repo.scan(engine.Options{})
					if (len(full.Run.PossibleTests) > 0) != open || (line == 0 && full.Run.Tests != 0) || (line != 0 && (len(full.Groups) != 1 || full.Groups[0].Declaration.Line != line)) {
						t.Fatalf("expected registration on line %d, got %d tests, %v possible", line, full.Run.Tests, full.Run.PossibleTests)
					}
				}
				check(tc.prior, tc.change == "ambiguous")
				repo.replace(files(tc.after))
				check(tc.enrolled, false)
				if direct := repo.scan(engine.Options{Base: "HEAD", Direct: true}); direct.Run.Tests != 0 || len(gatedRules(direct)) != 0 {
					t.Fatal("direct included a dependency-only change")
				}
				r := repo.scan(engine.Options{Base: "HEAD"})
				if tc.change == "" {
					if r.Run.Tests != 0 {
						t.Errorf("unchanged registrations selected: %v", r.Groups)
					}
					return
				}
				if len(r.Groups) != 1 || r.Groups[0].Change != tc.change || r.Groups[0].Declaration.Line != tc.enrolled || len(r.Groups[0].Findings) != 1 {
					t.Fatalf("expected %s at %d, got %v", tc.change, tc.enrolled, r.Groups)
				}
				if tc.change == "ambiguous" {
					if len(gatedRules(r)) != 0 || !r.Groups[0].Findings[0].BaseUnknown || !warned(r, "example.test."+ext) {
						t.Fatal("uncertain enrollment must stay local")
					}
				} else if !slices.Equal(gatedRules(r), []string{"GCONST"}) {
					t.Errorf("missing newly enrolled blocker: %v", gatedRules(r))
				}
			})
		}
	}
}

func TestReplacedPriorSource(t *testing.T) {
	const old = "test_old.py"
	const added = "test_new.py"
	const test = "def test_weak(): assert True\n"
	const lost = test + "x = )\n"
	const helper = "n = 0\n"
	large := test + "#" + strings.Repeat("x", 4<<20)
	for _, tc := range []struct{ name, before, after, change string }{
		{"oversized", large, helper, "ambiguous"},
		{"still unread", large, large, "ambiguous"},
		{"lost", lost, helper, "ambiguous"},
		{"unchanged loss", lost, lost, "added"},
		{"intact", helper, "n = 1\n", "added"},
		{"visible", test, helper, "ambiguous"},
		{"copy", test, test + "# note\n", "added"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newIdentityRepo(t, map[string]string{old: tc.before})
			repo.replace(map[string]string{old: tc.after, added: test})
			repo.checkOrigin(added, tc.change)
		})
	}
}

const importedRowTest = `import {test,expect} from "vitest";
import {cases} from "./table";
test.each(cases)("reads", (value) => { expect(true).toStrictEqual(true) });
`

func TestImportedRowEnrollment(t *testing.T) {
	const rows = "[[1],[2]]"
	for _, ext := range []string{"js", "ts", "tsx"} {
		files := func(table string) map[string]string {
			return map[string]string{
				"example.test." + ext: importedRowTest, "table." + ext: "export const cases = " + table + ";\n",
			}
		}
		for _, tc := range []struct {
			name, before, after string
			gates               int
			ambiguous           bool
		}{
			{"insert", rows, "[[9],[1],[2]]", 1, false},
			{"append", rows, "[[1],[2],[9]]", 1, false},
			{"reorder", rows, "[[2],[1]]", 0, false},
			{"duplicate", rows, "[[1],[1],[2]]", 0, true},
			{"open", "load()", rows, 0, true},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				repo := newIdentityRepo(t, files(tc.before))
				ids := findingIDs(repo.scan(engine.Options{}), "GCONST")
				repo.replace(files(tc.after))
				full := findingIDs(repo.scan(engine.Options{}), "GCONST")
				r := repo.scan(engine.Options{Base: "HEAD"})
				gates := r.GateFindings(true)
				if len(full) < 2 || (tc.before == rows && len(ids) != 2) || len(gates) != tc.gates {
					t.Fatalf("before %d after %d selected %d gates %d", len(ids), len(full), len(r.Groups), len(gates))
				}
				for _, f := range gates {
					if slices.Contains(ids, f.ID) || !slices.Contains(full, f.ID) {
						t.Errorf("introduced wrong finding %s", f.ID)
					}
				}
				if tc.ambiguous != slices.ContainsFunc(r.Groups, func(g *engine.Group) bool { return g.AmbiguousBase }) {
					t.Errorf("expected ambiguous %t, got %d groups", tc.ambiguous, len(r.Groups))
				}
				if direct := repo.scan(engine.Options{Base: "HEAD", Direct: true}); direct.Run.Tests != 0 {
					t.Fatal("direct selected an imported row")
				}
			})
		}
	}
}

func TestIdenticalSourceRowEvidence(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		files := func(path, row string) map[string]string {
			return map[string]string{
				path + ".test." + ext: importedRowTest, "table." + ext: "export const cases = [[" + row + "]];\n",
			}
		}
		for _, tc := range []struct {
			before, after    string
			ambiguous, added bool
		}{
			{"make(1)", "1", true, false},
			{"1", "make(1)", true, false},
			{"2", "1", false, true},
			{"1", "1", false, false},
			{"1", "1n", false, true},
			{"1", "1.0", false, false},
		} {
			for _, dest := range []string{"example", "renamed", "exchange"} {
				t.Run(ext+"/"+dest+"/"+tc.before+"-"+tc.after, func(t *testing.T) {
					before, after := files("example", tc.before), files(dest, tc.after)
					if dest == "exchange" {
						const other = "export const ignored = 0;"
						before[dest+".test."+ext] = other
						after["example.test."+ext] = other
					}
					repo := newIdentityRepo(t, before)
					if dest == "example" && !tc.ambiguous {
						left := findingIDs(repo.scan(engine.Options{}), "GCONST")
						repo.replace(after)
						right := findingIDs(repo.scan(engine.Options{}), "GCONST")
						if len(left) != 1 || len(right) != 1 || slices.Equal(left, right) == tc.added {
							t.Fatalf("unexpected row identity %v -> %v", left, right)
						}
					} else {
						repo.replace(after)
					}
					for _, direct := range []bool{false, true} {
						r := repo.scan(engine.Options{Base: "HEAD", Direct: direct})
						var want []string
						if tc.added && (!direct || dest != "example") {
							want = []string{"GCONST"}
						}
						if gates := gatedRules(r); !slices.Equal(gates, want) {
							t.Errorf("direct=%v got gates %v, want %v", direct, gates, want)
						}
						if !direct && tc.ambiguous != slices.ContainsFunc(r.Groups, func(g *engine.Group) bool { return g.AmbiguousBase }) {
							t.Errorf("expected ambiguous=%v, got %d groups", tc.ambiguous, len(r.Groups))
						}
					}
				})
			}
		}
	}
}

func TestRowFamilyOutsideSelectedPair(t *testing.T) {
	const path = "split.test.ts"
	const table = "table.ts"
	const old = "old.test.ts"
	const split = `import {test, expect} from "vitest";
 test.each([[2]])("reads", (value) => {expect(true).toStrictEqual(true)});
 `
	for _, tc := range []struct {
		name, destination, rows, change string
		existing, other                 bool
	}{
		{"split", "same.test.ts", "[[1]]", "ambiguous", false, false},
		{"survives", old, "[[1]]", "ambiguous", false, false},
		{"copy", old, "[[1],[2]]", "ambiguous", false, false},
		{"existing", "same.test.ts", "[[1]]", "ambiguous", true, false},
		{"other", old, "[[1]]", "added", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := map[string]string{old: importedRowTest, table: "export const cases = [[1],[2]];"}
			if tc.existing {
				before[path] = "export const n = 1;"
			}
			repo := newIdentityRepo(t, before)
			if base := repo.scan(engine.Options{}); base.Run.Tests != 2 {
				t.Fatalf("expected two original rows, got %d", base.Run.Tests)
			}
			target := split
			if tc.other {
				target = strings.Replace(target, "reads", "writes", 1)
			}
			repo.replace(map[string]string{tc.destination: importedRowTest, table: "export const cases = " + tc.rows + ";", path: target})
			repo.checkOrigin(path, tc.change)
			all := repo.scan(engine.Options{Base: "HEAD"})
			if !slices.ContainsFunc(all.Groups, func(g *engine.Group) bool { return g.Declaration.Path == path && g.Change == tc.change }) {
				t.Errorf("selection changed verdict, got %v", all.Groups)
			}
		})
	}
}

func TestEditedRowValues(t *testing.T) {
	const path = "example.test.ts"
	for _, tc := range []struct{ before, after, change string }{
		{"1", "2", "added"},
		{"make(1)", "2", "ambiguous"},
		{"[1]", "[2]", "ambiguous"},
	} {
		repo := newIdentityRepo(t, map[string]string{path: importedRowTest, "table.ts": "export const cases = [[" + tc.before + "]]"})
		repo.replace(map[string]string{path: importedRowTest + "// Edited sibling\n", "table.ts": "export const cases = [[" + tc.after + "]]"})
		repo.checkOrigin(path, tc.change)
	}
}

func TestRowValueFraming(t *testing.T) {
	const path = "test_numbers.py"
	files := func(row string) map[string]string {
		return map[string]string{path: "import pytest\n@pytest.mark.parametrize('x,y', [(" + row + ")])\ndef test_row(x,y): assert True\n"}
	}
	repo := newIdentityRepo(t, files(`'a', 'b"\x00"c'`))
	before := findingIDs(repo.scan(engine.Options{}), "GCONST")
	repo.replace(files(`'a"\x00"b', 'c'`))
	after := findingIDs(repo.scan(engine.Options{}), "GCONST")
	if len(before) != 1 || len(after) != 1 || slices.Equal(before, after) {
		t.Fatalf("distinct cells: %v, %v", before, after)
	}
	repo.checkOrigin(path, "added")
}

func TestWholeTableEvidence(t *testing.T) {
	const path = "example.test.ts"
	const plain = `import {test,expect} from "vitest";
test("reads", () => { expect(true).toStrictEqual(true) });
`
	literal := strings.Replace(plain, "reads", "reads[0]", 1)
	const scalar = "export const cases = [[1]]"
	for _, tc := range []struct {
		name, before, source, after, change string
	}{
		{"open to scalar", importedRowTest, "load()", importedRowTest + "// comment\n", "ambiguous"},
		{"open to single", importedRowTest, "load()", plain, "ambiguous"},
		{"empty to single", importedRowTest, "[]", plain, "ambiguous"},
		{"open to literal", importedRowTest, "load()", literal, "added"},
		{"open literal", strings.Replace(importedRowTest, "reads", "reads[0]", 1), "load()", literal, "ambiguous"},
		{"plain edit", literal, "[[1]]", strings.Replace(literal, "expect(true)", "void 1; expect(true)", 1), "modified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newIdentityRepo(t, map[string]string{path: tc.before, "table.ts": "export const cases = " + tc.source})
			before := findingIDs(repo.scan(engine.Options{}), "GCONST")
			repo.replace(map[string]string{path: tc.after, "table.ts": scalar})
			after := findingIDs(repo.scan(engine.Options{}), "GCONST")
			if len(before) != 1 || len(after) != 1 || slices.Equal(before, after) != (tc.change == "modified") {
				t.Fatalf("full-scan identity before %v after %v", before, after)
			}
			repo.checkOrigin(path, tc.change)
		})
	}
}

func TestLocalCollectionRowSites(t *testing.T) {
	const file = "cases_test.go"
	const table = `[]struct{ title string; items []string }{
		{title:"a", items: []string{"x"}},
		{title:"b", items: []string{"y"}},
	}`
	const keyed = `map[string]struct{ title string; items []string }{
		"a": {"a", []string{"x"}},
		"b": {"b", []string{"y"}},
	}`
	const template = `package p
import ("testing"; "github.com/stretchr/testify/assert")
const prefix = "tag"
func TestRows(t *testing.T) {
	cases := %s
	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) { assert.True(t, true) })
	}
}
`
	named := strings.NewReplacer(`{"a",`, `{title:"a", items:`, `{"b",`, `{title:"b", items:`).Replace(keyed)
	computed := strings.ReplaceAll(table, "title:", "title: prefix + ")
	dynamic := strings.NewReplacer(`"a":`, `prefix+"a":`, `"b":`, `prefix+"b":`).Replace(keyed)
	array := strings.Replace(table, "[]struct", "[2]struct", 1)
	insert := strings.Replace(table, `{title:"a"`, `{title:"new", items: []string{"z"}}, {title:"a"`, 1)
	for _, tc := range []struct {
		name, before, after string
		ambiguous           int
	}{
		{"same source", table, table, 0},
		{"keyed", keyed, keyed, 0},
		{"array", array, array, 0},
		{"insert", table, insert, 1},
		{"named map values", named, named, 0},
		{"unchanged computed key", dynamic, dynamic, 0},
		{"unchanged computed value", computed, computed, 0},
		{"computed key", dynamic, strings.Replace(dynamic, `+"a"`, `+"c"`, 1), 2},
		{"computed value", computed, strings.Replace(computed, `+ "a"`, `+ "c"`, 1), 2},
		{"before edit", table, "/* before */ " + table, 0},
		{"after edit", table, table + " /* after */", 0},
		{"other keys", keyed, strings.NewReplacer(`"a":`, `"c":`, `"b":`, `"d":`).Replace(keyed), 2},
		{"other values", table, strings.NewReplacer(`"x"`, `"j"`, `"y"`, `"k"`).Replace(table), 2},
		{"other type", table, strings.Replace(table, "title string;", "title string; unused int;", 1), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newIdentityRepo(t, map[string]string{file: fmt.Sprintf(template, tc.before), "p.go": "package p"})
			prior := findingIDs(repo.scan(engine.Options{}), "GCONST")
			repo.replace(map[string]string{file: fmt.Sprintf(template, tc.after), "p.go": "package p\n"})
			count := 2
			if tc.after == insert {
				count++
			}
			if full := repo.scan(engine.Options{}); len(findingIDs(full, "GCONST")) != count {
				t.Fatalf("missing row findings: %v", full.Groups)
			}
			for _, direct := range []bool{false, true} {
				r := repo.scan(engine.Options{Base: "HEAD", Direct: direct, BaseAcknowledgements: acknowledge(prior)})
				if len(r.GateFindings(true)) != 0 || len(r.Acknowledged) != 0 {
					t.Fatal("unproved new finding")
				}
				if tc.ambiguous == 0 || direct && tc.before == tc.after {
					if len(r.Groups) != 0 || len(r.Run.Warnings) != 0 {
						t.Fatalf("direct=%t: %v, warnings %v", direct, r.Groups, r.Run.Warnings)
					}
					continue
				}
				open := 0
				for _, g := range r.Groups {
					if g.AmbiguousBase {
						open++
						if len(g.Findings) != 1 || !g.Findings[0].BaseUnknown {
							t.Fatal("a row without an identity received a base verdict")
						}
						if tc.after == insert && !strings.HasSuffix(g.Test, "[0]") {
							t.Errorf("a retained row lost its origin: %s", g.Test)
						}
					}
				}
				if len(r.Run.Warnings) != 1 || direct && len(r.Groups) != 0 || !direct && open != tc.ambiguous {
					t.Fatalf("direct=%t: %v, warnings %v", direct, r.Groups, r.Run.Warnings)
				}
			}
		})
	}
}

func TestOccupiedDestinations(t *testing.T) {
	const a, b, c, d = "test_a.py", "test_b.py", "test_c.py", "test_d.py"
	const first = "def test_x(): pass\n"
	const second = "def test_x(): assert True\n"
	const third = "def test_x(): assert 2 == 2\n"
	const note = "# copied\n"
	for _, tc := range []struct {
		name, path, change string
		before, after      map[string]string
	}{
		{"displaced", c, "ambiguous",
			map[string]string{a: first, b: second},
			map[string]string{b: first, c: second + note}},
		{"retained", c, "added",
			map[string]string{a: first, b: second},
			map[string]string{a: first + note, b: first, c: second + note}},
		{"chain", d, "ambiguous",
			map[string]string{a: first, b: second, c: third},
			map[string]string{b: first, c: second, d: third + note}},
		{"copies", d, "added",
			map[string]string{a: first, b: second, c: third},
			map[string]string{a: first + note, b: first, c: second, d: third + note}},
		{"cycle", d, "added",
			map[string]string{a: first, b: second, c: third},
			map[string]string{a: third, b: first, c: second, d: third + note}},
		{"competing copies", c, "ambiguous",
			map[string]string{a: second, b: first},
			map[string]string{b: second, c: second}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const keep = "test_keep.py"
			tc.before[keep] = "def test_kept(): pass\n"
			tc.after[keep] = "def test_kept(): assert True\n"
			repo := newIdentityRepo(t, tc.before)
			repo.replace(tc.after)
			repo.checkOrigin(tc.path, tc.change)
			if tc.name == "chain" || tc.name == "cycle" {
				repo.checkOrigin(c, "moved")
			}
			if tc.name == "cycle" {
				repo.checkOrigin(a, "moved")
			}
			for _, direct := range []bool{false, true} {
				r := repo.scan(engine.Options{Base: "HEAD", Direct: direct})
				gates := map[string]bool{}
				for _, f := range r.GateFindings(true) {
					gates[f.Span.Path] = true
				}
				if !gates[keep] || gates[tc.path] != (tc.change == "added") || warned(r, tc.path) != (tc.change == "ambiguous") {
					t.Errorf("direct=%t gates=%v warnings=%v", direct, gates, r.Run.Warnings)
				}
			}
		})
	}
}

func TestCopyOriginIndependentOfSelection(t *testing.T) {
	const goTest = `package p
import ("testing";"github.com/stretchr/testify/assert")
func TestX(t *testing.T) { assert.True(t,true) }
`
	const (
		imports = "import {it,expect} from 'vitest';\n"
		first   = "it('reads',()=>{expect(true).toStrictEqual(true)});\n"
		second  = "it('reads',()=>{expect(false).toStrictEqual(false)});\n"
		edit    = "it('reads',()=>{expect(3).toStrictEqual(3)});\n"
		other   = "it('reads',()=>{expect(4).toStrictEqual(4)});\n"
		table   = "it.each([[1]])('reads',()=>{expect(true).toStrictEqual(true)});\n"
	)
	writes := func(body string) string { return strings.Replace(body, "reads", "writes", 1) }
	for _, tc := range []struct{ name, file, old, current, copy, change string }{
		{"Go copy", "x_test.go", goTest, goTest, goTest, "added"},
		{"Go move", "x_test.go", goTest, "", goTest, "moved"},
		{"both changed", "x.test.ts", imports + first + second, imports + edit + other, imports + second, "ambiguous"},
		{"surviving bodies", "x.test.ts", imports + first + second, imports + second + first, imports + second, "added"},
		{"one body", "x.test.ts", imports + first + second, imports + first + other, imports + second, "ambiguous"},
		{"distinct", "x.test.ts", imports + writes(first) + second, imports + writes(edit) + other, imports + second, "added"},
		{"table replaces sibling", "x.test.ts", imports + first + second, imports + first + table, imports + second, "ambiguous"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := "a/"+tc.file, "b/"+tc.file
			repo := newIdentityRepo(t, map[string]string{a: tc.old})
			after := map[string]string{b: tc.copy}
			if tc.current != "" {
				after[a] = tc.current
			}
			repo.replace(after)
			repo.checkOrigin(b, tc.change)
			for _, direct := range []bool{false, true} {
				r := repo.scan(engine.Options{Base: "HEAD", Direct: direct})
				var changes []string
				for _, g := range r.Groups {
					if g.Declaration.Path == b {
						changes = append(changes, g.Change)
					}
				}
				var want []string
				if !direct || tc.change == "added" {
					want = []string{tc.change}
				}
				gate := false
				for _, f := range r.GateFindings(true) {
					gate = gate || f.Span.Path == b
				}
				if !slices.Equal(changes, want) || gate != (tc.change == "added") || warned(r, b) != (tc.change == "ambiguous") {
					t.Errorf("direct=%t %s changes %v, gate=%t, warnings=%v", direct, b, changes, gate, r.Run.Warnings)
				}
			}
		})
	}
}

func TestAffectedTable(t *testing.T) {
	const cases = `import pytest
from lib import helper

prefix = "one"
@pytest.mark.parametrize("run,entry", [(False,[prefix]), (True,[prefix]), (False,0)])
def test_rows(run,entry):
    if run:
        assert helper(1) == 1
    assert True
`
	const same = "def helper(x): return x\n"
	files := func(body, helper string) map[string]string {
		return map[string]string{"test_cases.py": body, "lib.py": helper}
	}
	for _, tc := range []struct {
		name, body, helper string
		affected           bool
	}{
		{"unchanged", cases, same + "\n", false},
		{"provider", strings.Replace(cases, "one", "two", 1), same, true},
		{"one dependency", cases, "def helper(x): return x+1\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newIdentityRepo(t, files(cases, same))
			ids := findingIDs(repo.scan(engine.Options{}), "GCONST")
			if len(ids) != 3 {
				t.Fatalf("expected three findings, got %v", ids)
			}
			repo.replace(files(tc.body, tc.helper))
			r := repo.scan(engine.Options{Base: "HEAD", BaseAcknowledgements: acknowledge(ids)})
			if len(r.Acknowledged) != 0 || len(r.GateFindings(true)) != 0 {
				t.Fatal("transferred a finding across an unidentified row")
			}
			if !tc.affected {
				if len(r.Groups) != 0 || len(r.Run.Warnings) != 0 {
					t.Fatalf("unchanged table selected: %v %v", r.Groups, r.Run.Warnings)
				}
				return
			}
			want := 2
			if tc.helper != same {
				want++
			}
			if len(r.Groups) != want {
				t.Fatalf("expected %d affected rows, got %d", want, len(r.Groups))
			}
			for _, g := range r.Groups {
				if len(g.Findings) != 1 {
					t.Fatalf("missing row finding: %+v", g)
				}
				if g.Test == "test_rows[2]" {
					if g.Change != "dependency" || g.AmbiguousBase || g.Findings[0].BaseUnknown {
						t.Fatal("lost the proved scalar pair")
					}
				} else if !g.AmbiguousBase || !g.Findings[0].BaseUnknown {
					t.Fatalf("transferred base verdict: %+v", g)
				}
			}
		})
	}
}

func TestTableSelectionAndExternalOrigins(t *testing.T) {
	const path = "rows.tsx"
	const table = `import { it, expect } from 'vitest';
import { helper } from './lib';
it.each([[1],[1]])('reads', x => {
    expect(helper(x)).toBe(x);
    expect(true).toStrictEqual(true);
});
`
	const helper = "export function helper(x: number) { return x; }\n"
	const damage = "const broken = ;\n"
	for _, tc := range []struct {
		name, prior, dependency string
		affected                bool
	}{
		{"unrelated loss", table, helper, false},
		{"changed dependency", table, "export function helper(x: number) { return x+1; }\n", true},
		{"local loss", table + damage, helper, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newIdentityRepo(t, map[string]string{path: tc.prior, "lib.ts": helper, "lost.ts": damage})
			repo.replace(map[string]string{path: table, "lib.ts": tc.dependency})
			ids := findingIDs(repo.scan(engine.Options{}), "GCONST")
			if len(ids) != 2 {
				t.Fatalf("expected two row findings, got %v", ids)
			}
			r := repo.scan(engine.Options{Base: "HEAD", BaseAcknowledgements: acknowledge(ids)})
			if len(r.Acknowledged) != 0 || len(r.Resolved) != 0 || len(r.GateFindings(true)) != 0 {
				t.Fatal("treated an unidentified row as paired or new")
			}
			if !tc.affected {
				if len(r.Groups) != 0 || warned(r, path) {
					t.Fatalf("unrelated loss selected unchanged rows: %v %v", r.Groups, r.Run.Warnings)
				}
				return
			}
			if len(r.Groups) != 2 || !warned(r, path) {
				t.Fatalf("expected two ambiguous rows: %v %v", r.Groups, r.Run.Warnings)
			}
			for _, g := range r.Groups {
				if !g.AmbiguousBase || len(g.Findings) != 1 || !g.Findings[0].BaseUnknown {
					t.Fatalf("lost row uncertainty: %+v", g)
				}
			}
		})
	}
}
