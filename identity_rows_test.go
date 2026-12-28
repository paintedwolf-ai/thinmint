package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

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

const collectionRowTest = `package p
import ("testing"; "github.com/stretchr/testify/assert")
const prefix = "tag"
func TestRows(t *testing.T) {
	cases := %s
	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) { assert.True(t, true) })
	}
}
`

func TestLiteralRowAcknowledgements(t *testing.T) {
	const first = `{title:"a",items:[]string{"x"}}`
	const other = `{title:"a",items:[]string{"y"}}`
	const shape = `[]struct{title string;items []string}`
	files := func(table string) map[string]string {
		return map[string]string{"cases_test.go": fmt.Sprintf(collectionRowTest, table)}
	}
	before := shape + "{" + first + "}"
	repo := newIdentityRepo(t, files(before))
	prior := findingIDs(repo.scan(engine.Options{}), "GCONST")
	if len(prior) != 1 {
		t.Fatalf("initial row findings %v", prior)
	}
	acks := acknowledge(prior)
	repo.replace(files(shape + "{" + other + "}"))
	inserted := findingIDs(repo.scan(engine.Options{}), "GCONST")
	if len(inserted) != 1 || inserted[0] == prior[0] {
		t.Fatalf("different inputs share identity: %v and %v", prior, inserted)
	}
	for _, tc := range []struct {
		name, table      string
		covered, visible int
	}{
		{"layout", shape + "{/* note */ " + first + "}", 1, 0},
		{"insert before", shape + "{" + other + "," + first + "}", 1, 1},
		{"insert after", shape + "{" + first + "," + other + "}", 1, 1},
		{"replace", strings.Replace(before, `"x"`, `"j"`, 1), 0, 1},
		{"change type", strings.Replace(before, "title string", "extra int;title string", 1), 0, 1},
		{"duplicate", shape + "{" + first + "," + first + "}", 0, 2},
		{"computed", strings.Replace(before, `"x"`, `prefix+"x"`, 1), 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo.replace(files(tc.table))
			full := repo.scan(engine.Options{Acknowledgements: acks})
			left := findingIDs(full, "GCONST")
			if len(full.Acknowledged) != tc.covered || len(left) != tc.visible {
				t.Fatalf("acknowledged %v, visible %v", full.Acknowledged, left)
			}
			if tc.covered == 1 && tc.visible == 1 && !slices.Equal(left, inserted) {
				t.Fatalf("visible %v, want inserted row %v", left, inserted)
			}
			changed := repo.scan(engine.Options{Base: "HEAD", Acknowledgements: acks, BaseAcknowledgements: acks})
			if got := findingIDs(changed, "GCONST"); !slices.Equal(got, left) || len(changed.GateFindings(true)) != 0 {
				t.Fatalf("changed findings %v, expected %v without proven novelty", got, left)
			}
			for _, g := range changed.Groups {
				for _, f := range g.Findings {
					if !f.BaseUnknown {
						t.Errorf("finding %s received an unwarranted base verdict", f.ID)
					}
				}
			}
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
			repo := newIdentityRepo(t, map[string]string{file: fmt.Sprintf(collectionRowTest, tc.before), "p.go": "package p"})
			prior := findingIDs(repo.scan(engine.Options{}), "GCONST")
			repo.replace(map[string]string{file: fmt.Sprintf(collectionRowTest, tc.after), "p.go": "package p\n"})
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
			r := repo.scan(engine.Options{Base: "HEAD"})
			if len(r.Resolved) != 0 || len(r.GateFindings(true)) != 0 {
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

func TestOpenRowAcknowledgements(t *testing.T) {
	const original = `{title:"a",items:[]string{prefix+"x"}}`
	const replacement = `{title:"a",items:[]string{prefix+"j"}}`
	const literal = `{title:"a",items:[]string{"y"}}`
	files := func(rows string) map[string]string {
		return map[string]string{"cases_test.go": fmt.Sprintf(collectionRowTest, `[]struct{title string;items []string}{`+rows+"}")}
	}
	repo := newIdentityRepo(t, files(original))
	prior := findingIDs(repo.scan(engine.Options{}), "GCONST")
	if len(prior) != 1 {
		t.Fatalf("initial findings %v", prior)
	}
	acks := acknowledge(prior)
	for _, tc := range []struct {
		name, rows string
		count      int
		matches    bool
	}{
		{"singleton", replacement, 1, true},
		{"mixed", literal + "," + replacement, 2, true},
		{"two computed", strings.Replace(literal, `"y"`, `prefix+"y"`, 1) + "," + replacement, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo.replace(files(tc.rows))
			plain := repo.scan(engine.Options{})
			want := findingIDs(plain, "GCONST")
			if len(want) != tc.count || slices.Contains(want, prior[0]) != tc.matches || plain.Run.AckWarning != "" {
				t.Fatalf("unexpected row identities %v after %v", want, prior)
			}
			full := repo.scan(engine.Options{Acknowledgements: acks})
			if got := findingIDs(full, "GCONST"); !slices.Equal(got, want) || len(full.GateFindings(false)) != len(want) || len(full.Acknowledged) != 0 {
				t.Fatalf("full findings %v, gates %v, acknowledgements %v", got, full.GateFindings(false), full.Acknowledged)
			}
			warning := full.Run.AckWarning
			if strings.Contains(warning, prior[0]) != tc.matches || slices.Contains(full.Run.Warnings, warning) != tc.matches || (len(full.StaleAcknowledgements) == 0) != tc.matches {
				t.Fatalf("warnings %v, stale %v", full.Run.Warnings, full.StaleAcknowledgements)
			}
			changed := repo.scan(engine.Options{Base: "HEAD", Acknowledgements: acks, BaseAcknowledgements: acks})
			if got := findingIDs(changed, "GCONST"); !slices.Equal(got, want) || len(changed.GateFindings(true)) != 0 || len(changed.Acknowledged)+len(changed.StaleAcknowledgements)+len(changed.AddedAcknowledgements) != 0 || changed.Run.AckWarning != warning {
				t.Fatalf("changed findings %v, gates %v, warnings %v", got, changed.GateFindings(true), changed.Run.Warnings)
			}
			for _, g := range changed.Groups {
				for _, f := range g.Findings {
					if !f.BaseUnknown {
						t.Errorf("computed row %s received a base verdict", f.ID)
					}
				}
			}
		})
	}
}

func TestNamedRowBindings(t *testing.T) {
	files := func(names, row string) map[string]string {
		return map[string]string{
			"data.py": fmt.Sprintf("names = '%s'\nrows = [%s]\n", names, row),
			"test_row.py": `import pytest
from data import names, rows

@pytest.fixture
def x(): return 0

@pytest.fixture
def y(): return 0

@pytest.mark.parametrize(names, rows)
def test_row(x, y): assert True
`,
		}
	}
	for _, tc := range []struct {
		label, names, row, after, values string
		same                             bool
	}{
		{"column permutation", "x,y", "(1,2)", "y, x", "(2,1)", true},
		{"names only", "x,y", "(1,2)", "y,x", "(1,2)", false},
		{"values only", "x,y", "(1,2)", "x,y", "(2,1)", false},
		{"other fixture", "x", "1", "y", "1", false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			repo := newIdentityRepo(t, files(tc.names, tc.row))
			before := findingIDs(repo.scan(engine.Options{}), "GCONST")
			repo.replace(files(tc.after, tc.values))
			after := findingIDs(repo.scan(engine.Options{}), "GCONST")
			if len(before) != 1 || len(after) != 1 || slices.Equal(before, after) != tc.same {
				t.Fatalf("row findings %v -> %v", before, after)
			}
			ack := repo.scan(engine.Options{Acknowledgements: acknowledge(before)})
			if (len(ack.Acknowledged) == 1) != tc.same {
				t.Errorf("acknowledgements %v", ack.Acknowledged)
			}
			changed := repo.scan(engine.Options{Base: "HEAD"})
			if len(changed.Groups) != 1 || changed.Groups[0].AmbiguousBase || (len(gatedRules(changed)) == 1) == tc.same {
				t.Errorf("dependency groups %v gates %v", changed.Groups, gatedRules(changed))
			}
			if direct := repo.scan(engine.Options{Base: "HEAD", Direct: true}); len(direct.Groups) != 0 {
				t.Errorf("direct selected %v", direct.Groups)
			}
		})
	}
	for _, names := range []string{"x,x", "x,missing"} {
		t.Run(names, func(t *testing.T) {
			repo := newIdentityRepo(t, files(names, "(1,2)"))
			repo.replace(files("x,y", "(3,4)"))
			changed := repo.scan(engine.Options{Base: "HEAD"})
			if len(changed.Groups) != 1 || !changed.Groups[0].AmbiguousBase || len(gatedRules(changed)) != 0 {
				t.Fatalf("incomplete prior binding groups %v gates %v", changed.Groups, gatedRules(changed))
			}
		})
	}
}

func TestNamedRowDeclaration(t *testing.T) {
	const path = "test_columns.py"
	files := func(binding, params string) map[string]string {
		return map[string]string{path: fmt.Sprintf("import pytest\n@pytest.mark.parametrize(%s)\ndef test_row(%s): assert True\n", binding, params)}
	}
	for _, tc := range []struct {
		label, before, params, after, updated, change string
		same                                          bool
	}{
		{"prefix fixture", "'x',[1]", "x", "'x',[1]", "tmp_path,x", "modified", true},
		{"suffix fixture", "'x',[1]", "x", "'x',[1]", "x,tmp_path", "modified", true},
		{"product", "'x',[1])\n@pytest.mark.parametrize('y',[2]", "x,y", "'y',[2])\n@pytest.mark.parametrize('x',[1]", "x,y", "modified", true},
		{"signature permutation", "'x,y',[(1,2)]", "x,y", "'x,y',[(1,2)]", "y,x", "modified", true},
		{"changed key", "'x',[1]", "x", "'total',[1]", "total", "ambiguous", false},
		{"changed value", "'x',[1]", "x", "'x',[2]", "tmp_path,x", "added", false},
		{"collection", "'x',[[1]]", "x", "'x',[[1]]", "tmp_path,x", "ambiguous", true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			repo := newIdentityRepo(t, files(tc.before, tc.params))
			before := findingIDs(repo.scan(engine.Options{}), "GCONST")
			repo.replace(files(tc.after, tc.updated))
			after := findingIDs(repo.scan(engine.Options{}), "GCONST")
			if len(before) != 1 || len(after) != 1 || slices.Equal(before, after) != tc.same {
				t.Errorf("row identity %v -> %v", before, after)
			}
			repo.checkOrigin(path, tc.change)
		})
	}
}
