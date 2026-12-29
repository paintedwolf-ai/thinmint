package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestIdenticalSourceRowEvidence(t *testing.T) {
	t.Parallel()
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
					t.Parallel()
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
	t.Parallel()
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
			t.Parallel()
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
	t.Parallel()
	const path = "example.test.ts"
	for _, tc := range []struct{ before, after, change string }{
		{"1", "2", "added"},
		{"make(1)", "2", "ambiguous"},
		{"[1]", "[2]", "ambiguous"},
	} {
		repo := newIdentityRepo(t, map[string]string{path: importedRowTest, "table.ts": "export const cases = [[" + tc.before + "]]"})
		table := "export const cases = [[" + tc.after + "]]"
		for _, suffix := range []string{"", "// Edited sibling\n"} {
			repo.replace(map[string]string{path: importedRowTest + suffix, "table.ts": table})
			r := repo.scan(engine.Options{Base: "HEAD"})
			if tc.change == "ambiguous" {
				if len(r.Groups) != 1 || !r.Groups[0].AmbiguousBase || len(gatedRules(r)) != 0 {
					t.Errorf("unproved row became definite: %v", r.Groups)
				}
			} else if len(r.Groups) != 1 || r.Groups[0].Change != "dependency" || !slices.Equal(gatedRules(r), []string{"GCONST"}) {
				t.Errorf("imported row lost its dependency or gate: %v", r.Groups)
			}
			direct := repo.scan(engine.Options{Base: "HEAD", Direct: true})
			if direct.Run.Tests != 0 || suffix != "" && tc.change == "ambiguous" && !warned(direct, path) {
				t.Errorf("wrong direct selection: %v, %v", direct.Groups, direct.Run.Warnings)
			}
		}
		edited := strings.ReplaceAll(importedRowTest, "true", "false")
		repo.replace(map[string]string{path: edited, "table.ts": table})
		repo.checkOrigin(path, tc.change)
	}
}

func TestRowValueFraming(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
			t.Parallel()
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
	t.Parallel()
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
			t.Parallel()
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
	t.Parallel()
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
			t.Parallel()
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
	t.Parallel()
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
			t.Parallel()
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
	t.Parallel()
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
			t.Parallel()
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
	t.Parallel()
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
			t.Parallel()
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
	t.Parallel()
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
			t.Parallel()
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
			t.Parallel()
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
	t.Parallel()
	const path = "test_columns.py"
	files := func(binding, params string) map[string]string {
		return map[string]string{path: fmt.Sprintf("import pytest\n@pytest.mark.parametrize(%s)\ndef test_row(%s): assert True\n", binding, params)}
	}
	for _, tc := range []struct {
		label, before, params, after, updated, change string
		same                                          bool
	}{
		{"single column", "['x'],[(False,)]", "x", "('x',),[(True,)]", "x", "added", false},
		{"whole tuple", "'x',[(False,)]", "x", "'x',[(True,)]", "x", "ambiguous", false},
		{"prefix fixture", "'x',[1]", "x", "'x',[1]", "tmp_path,x", "modified", true},
		{"suffix fixture", "'x',[1]", "x", "'x',[1]", "x,tmp_path", "modified", true},
		{"product", "'x',[1])\n@pytest.mark.parametrize('y',[2]", "x,y", "'y',[2])\n@pytest.mark.parametrize('x',[1]", "x,y", "modified", true},
		{"signature permutation", "'x,y',[(1,2)]", "x,y", "'x,y',[(1,2)]", "y,x", "modified", true},
		{"changed key", "'x',[1]", "x", "'total',[1]", "total", "ambiguous", false},
		{"changed value", "'x',[1]", "x", "'x',[2]", "tmp_path,x", "added", false},
		{"collection", "'x',[[1]]", "x", "'x',[[1]]", "tmp_path,x", "ambiguous", true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			t.Parallel()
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

func TestSubtestSequenceRows(t *testing.T) {
	t.Parallel()
	const row = "struct{Title string}"
	const one = `{Title:"one"}`
	const dense = `{0:{},1:` + one + "}"
	const sparse = `{1:` + one + "}"
	files := func(table string, saved bool) map[string]string {
		source := strings.Replace(collectionRowTest, "tc.title", "tc.Title", 1)
		if !saved {
			source = strings.Replace(source, "cases := %s\n\tfor _, tc := range cases", "for _, tc := range (%s)", 1)
		}
		if strings.HasPrefix(table, "cfg.") {
			source = strings.Replace(source, "import (", "import (\"example.org/kit/cfg\"; ", 1)
		}
		return map[string]string{
			"go.mod":       "module example.org/kit\n",
			"cfg/types.go": "package cfg\ntype Row struct{Title string}\ntype Rows [2]Row\ntype Alias = Rows\ntype Triple [3]Row\n",
			"rows_test.go": fmt.Sprintf(source, table) + "\nconst count = 2\nconst first = 0\n",
		}
	}
	for _, tc := range []struct {
		name, table string
		rows        int
	}{
		{"dense", "cfg.Rows" + dense, 2},
		{"bound", "[count]" + row + dense, 2},
		{"mixed", "cfg.Rows{0:{}, " + one + "}", 2},
		{"constant index", "cfg.Rows{first:{}," + one + "}", 2},
		{"unresolved index", "cfg.Rows{cfg.Start:{}," + one + "}", 0},
		{"mixed alias", "cfg.Alias{{}, 1:" + one + "}", 2},
		{"mixed reordered", "cfg.Triple{2:{},0:{}, " + one + "}", 3},
		{"gap before implicit", "cfg.Triple{1:{}, " + one + "}", 0},
		{"hex bound", "[0x2]" + row + "{0b0:{}, 0o1:" + one + "}", 2},
		{"map", "map[int]" + row + sparse, 1},
		{"gap", "cfg.Rows" + sparse, 0},
		{"tail", "cfg.Alias{" + one + "}", 0},
		{"array", "[count]" + row + sparse, 0},
		{"inferred", "[...]" + row + sparse, 0},
		{"slice", "[]" + row + sparse, 0},
		{"unknown", "cfg.Unavailable" + sparse, 0},
		{"large", "[257]" + row + "{256:" + one + "}", 0},
		{"overflow", "[]" + row + "{9223372036854775808:" + one + "}", 0},
	} {
		for _, saved := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/saved=%t", tc.name, saved), func(t *testing.T) {
				t.Parallel()
				r := newIdentityRepo(t, files(tc.table, saved)).scan(engine.Options{})
				if len(r.Run.Errors) != 0 || r.Run.Checks != max(1, tc.rows) || len(findingIDs(r, "GCONST")) != r.Run.Checks || len(r.GateFindings(false)) != tc.rows {
					t.Fatalf("checks=%d unresolved=%d findings=%v gates=%d errors=%v", r.Run.Checks, r.Run.Unresolved, findingIDs(r, "GCONST"), len(r.GateFindings(false)), r.Run.Errors)
				}
				for _, g := range r.Groups {
					if g.Incomplete != (tc.rows == 0) {
						t.Errorf("%s incomplete=%v", g.Test, g.Incomplete)
					}
				}
			})
		}
	}

	t.Run("intervening write", func(t *testing.T) {
		t.Parallel()
		docs := files("cfg.Rows{0:{},"+one+"}", true)
		docs["rows_test.go"] = strings.Replace(docs["rows_test.go"], "for _, tc", "cases[1].Title = \"changed\"\n	for _, tc", 1)
		r := newIdentityRepo(t, docs).scan(engine.Options{})
		if len(r.Run.Errors) != 0 || r.Run.Checks != 1 || len(r.Groups) != 1 || !r.Groups[0].Incomplete || len(r.GateFindings(false)) != 0 {
			t.Fatalf("modified table: checks=%d groups=%+v errors=%v", r.Run.Checks, r.Groups, r.Run.Errors)
		}
	})

	for _, target := range []string{"i, tc", "i"} {
		t.Run("observed position "+target, func(t *testing.T) {
			t.Parallel()
			input := func(table string) map[string]string {
				docs := files("[2]"+row+table, true)
				s := strings.Replace(docs["rows_test.go"], "_, tc :=", target+" :=", 1)
				if target == "i" {
					s = strings.Replace(s, "tc.Title", "cases[i].Title", 1)
				}
				docs["rows_test.go"] = strings.Replace(s, "assert.True", "_ = i; assert.True", 1)
				return docs
			}
			repo := newIdentityRepo(t, input(dense))
			prior := findingIDs(repo.scan(engine.Options{}), "GCONST")
			if len(prior) != 2 || prior[0] == prior[1] {
				t.Fatalf("initial rows %v", prior)
			}
			acks := acknowledge(prior)
			repo.replace(input("{first:{}," + one + "}"))
			if r := repo.scan(engine.Options{Acknowledgements: acks}); len(r.Acknowledged) != 2 {
				t.Fatalf("unchanged positions acknowledged %v", r.Acknowledged)
			}
			repo.replace(input("{" + one + ",{}}"))
			r := repo.scan(engine.Options{Acknowledgements: acks})
			if left := findingIDs(r, "GCONST"); len(r.Acknowledged) != 0 || len(left) != 2 {
				t.Fatalf("moved inputs acknowledged %v, visible %v", r.Acknowledged, left)
			}
		})
	}

	t.Run("positions and acknowledgements", func(t *testing.T) {
		t.Parallel()
		const typ = "[2]" + row
		repo := newIdentityRepo(t, files(typ+dense, true))
		prior := findingIDs(repo.scan(engine.Options{}), "GCONST")
		if len(prior) != 2 || prior[0] == prior[1] {
			t.Fatalf("dense identities %v", prior)
		}
		for _, written := range []string{"{1:" + one + ",0:{}}", "{0:{}," + one + "}", "{{},1:" + one + "}", "{first:{}," + one + "}"} {
			repo.replace(files(typ+written, true))
			if now := findingIDs(repo.scan(engine.Options{}), "GCONST"); !slices.Equal(prior, now) {
				t.Fatalf("%s changed positions from %v to %v", written, prior, now)
			}
			if changed := repo.scan(engine.Options{Base: "HEAD"}); len(changed.Groups) != 0 || len(changed.Run.Errors) != 0 {
				t.Fatalf("reordered entries changed rows: %+v", changed.Groups)
			}
			acks := acknowledge(prior)
			if kept := repo.scan(engine.Options{Acknowledgements: acks}); len(kept.Acknowledged) != 2 || len(kept.Groups) != 0 {
				t.Fatalf("reordered acknowledgements %+v", kept.Acknowledged)
			}
		}
		acks := acknowledge(prior)
		repo.replace(files(typ+sparse, true))
		open := repo.scan(engine.Options{})
		ids := findingIDs(open, "GCONST")
		if len(ids) != 1 || slices.Contains(prior, ids[0]) {
			t.Fatalf("unidentified row %v used dense identity %v", ids, prior)
		}
		for _, base := range []string{"", "HEAD"} {
			r := repo.scan(engine.Options{Base: base, Acknowledgements: acks, BaseAcknowledgements: acks})
			if len(r.Acknowledged) != 0 || !slices.Equal(findingIDs(r, "GCONST"), ids) || len(r.GateFindings(base != "")) != 0 {
				t.Fatalf("base %q acknowledged %v, groups %+v", base, r.Acknowledged, r.Groups)
			}
			if base != "" && !r.Groups[0].Findings[0].BaseUnknown {
				t.Fatal("sparse row received a base verdict")
			}
		}
	})
}

func TestScalarPositionAcknowledgements(t *testing.T) {
	t.Parallel()
	// Per-row expected survival mask: true means prior[row] must be acknowledged,
	// false means prior[row] must NOT be acknowledged (row identity changed).
	keys := map[string][2]bool{
		`"b":20,"a":10`: {true, true},
		`"a":20,"b":10`: {false, false},
		`"c":10,"b":20`: {false, true},
		`"a":10,"b":30`: {true, false},
	}
	for _, tc := range []struct {
		target, use, table, before string
		after                      map[string][2]bool
	}{
		{"i", "_ = i", "[]int", "10,20", map[string][2]bool{"1:20,0:10": {true, true}, "20,10": {false, false}}},
		{"i, v", "_, _ = i, v", "[]int", "10,20", map[string][2]bool{"1:20,0:10": {true, true}, "20,10": {false, false}}},
		{"_, v", "_ = v", "[]int", "10,20", map[string][2]bool{"1:20,0:10": {true, true}, "20,10": {true, true}}},
		{"i, v", "_, _ = i, v", "map[string]int", `"a":10,"b":20`, keys},
		{"_, v", "_ = v", "map[string]int", `"a":10,"b":20`, keys},
		{"i, v", "_, _ = i, v", "map[int]int", "0:10,1:20", map[string][2]bool{"1:20,0:10": {true, true}, "0:20,1:10": {false, false}}},
		{"i, v", "_, _ = i, v", "map[string]int", `read():10,"b":20`, map[string][2]bool{`read():10,"b":20`: {false, true}}},
	} {
		t.Run(tc.table+"/"+tc.target, func(t *testing.T) {
			t.Parallel()
			input := func(values string) map[string]string {
				return map[string]string{"cases_test.go": fmt.Sprintf(`package p
import ("testing"; "github.com/stretchr/testify/assert")
func read() string{return "a"}
func TestRows(t *testing.T) {
 for %s := range %s{%s} {
  t.Run("case", func(t *testing.T) { %s; assert.True(t, true) })
 }
}
`, tc.target, tc.table, values, tc.use)}
			}
			repo := newIdentityRepo(t, input(tc.before))
			prior := findingIDs(repo.scan(engine.Options{}), "GCONST")
			if len(prior) != 2 || prior[0] == prior[1] {
				t.Fatalf("initial rows %v", prior)
			}
			ack := acknowledge(prior)
			for values, survive := range tc.after {
				repo.replace(input(values))
				wantCount := 0
				for _, ok := range survive {
					if ok {
						wantCount++
					}
				}
				r := repo.scan(engine.Options{Acknowledgements: ack})
				if len(r.Acknowledged) != wantCount || len(findingIDs(r, "GCONST")) != len(prior)-wantCount {
					t.Fatalf("%s: acknowledged %v, findings %v", values, r.Acknowledged, findingIDs(r, "GCONST"))
				}
				// Verify exact row-specific identity authorization with singleton acknowledgements.
				for rowIdx, wantSurvive := range survive {
					single := repo.scan(engine.Options{Acknowledgements: acknowledge([]string{prior[rowIdx]})})
					gotAck := len(single.Acknowledged) == 1 && single.Acknowledged[0].ID == prior[rowIdx]
					if gotAck != wantSurvive {
						t.Errorf("%s row %d (%s): singleton ack=%v, want %v (acked=%v)", values, rowIdx, prior[rowIdx], gotAck, wantSurvive, single.Acknowledged)
					}
					if !wantSurvive && len(single.Acknowledged) != 0 {
						t.Errorf("%s row %d: non-surviving singleton mask must produce zero acknowledgements, got %v", values, rowIdx, single.Acknowledged)
					}
				}
			}
		})
	}

	for _, reassign := range []struct {
		name string
		stmt string
	}{
		{"reassigned item drops original literal authorization", "v = 99"},
		{"reassigned key drops original literal authorization", "k = 99"},
	} {
		t.Run(reassign.name, func(t *testing.T) {
			t.Parallel()
			render := func(stmt string) map[string]string {
				return map[string]string{"cases_test.go": fmt.Sprintf(`package p
import ("testing"; "github.com/stretchr/testify/assert")
func TestRows(t *testing.T) {
 for k, v := range []int{10, 20} {
  %s
  t.Run("case", func(t *testing.T) { _, _ = k, v; assert.True(t, true) })
 }
}
`, stmt)}
			}
			repo := newIdentityRepo(t, render(""))
			prior := findingIDs(repo.scan(engine.Options{}), "GCONST")
			if len(prior) != 2 || prior[0] == prior[1] {
				t.Fatalf("initial rows %v", prior)
			}
			repo.replace(render(reassign.stmt))
			r := repo.scan(engine.Options{Acknowledgements: acknowledge(prior)})
			if len(r.Acknowledged) != 0 {
				t.Fatalf("reassigned row retained prior literal acknowledgement: %v", r.Acknowledged)
			}
			after := findingIDs(r, "GCONST")
			if len(after) != 2 {
				t.Fatalf("expected 2 visible findings after reassignment, got %v", after)
			}
			for _, id := range after {
				if slices.Contains(prior, id) {
					t.Errorf("reassigned row reused prior literal finding ID %s", id)
				}
			}
			// Open/unidentified rows cannot be suppressed even when re-acknowledging their displayed IDs.
			reacked := repo.scan(engine.Options{Acknowledgements: acknowledge(after)})
			if len(reacked.Acknowledged) != 0 {
				t.Fatalf("open reassigned rows must refuse acknowledgement of displayed IDs, got %v", reacked.Acknowledged)
			}
		})
	}
}

func TestRowBindingTransitions(t *testing.T) {
	t.Parallel()
	const py = "test_value.py"
	const plain = "def test_value(): assert True"
	const named = "import pytest\n@pytest.mark.parametrize('n', [1])\ndef test_value(n): assert True"
	for _, change := range []struct{ name, before, after string }{
		{"introduce", plain, named}, {"collapse", named, plain},
	} {
		t.Run(change.name, func(t *testing.T) {
			t.Parallel()
			repo := newIdentityRepo(t, map[string]string{py: change.before})
			repo.replace(map[string]string{py: change.after})
			repo.checkOrigin(py, "ambiguous")
		})
	}

	const path = "rates.test.js"
	const single = "test('value', () => { expect(true).toBe(true) });"
	const row = "test.each([[1]])('value', n => { expect(true).toBe(true) });"
	const wide = "test.each([[1, 2]])('value', (n, m) => { expect(true).toBe(true) });"
	const suite = "describe('rates', () => { " + single + " });"
	const wideTable = "describe.each([[1,2]])('rates', (n,m) => { " + single + " });"
	const table = "describe.each([1])('rates', n => { " + single + " });"
	files := func(body string) map[string]string {
		return map[string]string{path: "import { test, expect, describe } from 'vitest';\n" + body}
	}
	for _, tc := range []struct{ name, before, after, change string }{
		{"new table", single, row, "ambiguous"},
		{"single again", row, single, "ambiguous"},
		{"more arguments", row, wide, "ambiguous"},
		{"fewer arguments", wide, row, "ambiguous"},
		{"suite table", suite, table, "ambiguous"},
		{"plain suite", table, suite, "ambiguous"},
		{"suite more arguments", table, wideTable, "ambiguous"},
		{"suite fewer arguments", wideTable, table, "ambiguous"},
		{"direct new inputs", strings.Replace(wide, "[1, 2]", "[1]", 1), wide, "added"},
		{"suite new inputs", strings.Replace(wideTable, "[1,2]", "[1]", 1), wideTable, "added"},
		{"suite value", table, strings.Replace(table, "[1]", "[2]", 1), "added"},
		{"paired neighbor", single, single + row, "added"},
		{"mixed loop and table flattened equal width", "for (const a of [1]) { test.each([[2]])('rate', n => { expect(true).toBe(true) }) }", "test.each([[3, 2]])('rate', (a, n) => { expect(true).toBe(true) })", "ambiguous"},
		{"flat table split into loop and table", "test.each([[3, 2]])('rate', (a, n) => { expect(true).toBe(true) })", "for (const a of [1]) { test.each([[2]])('rate', n => { expect(true).toBe(true) }) }", "ambiguous"},
		{"mixed loop and table flattened swapped order", "for (const a of [1]) { test.each([[2]])('rate', n => { expect(true).toBe(true) }) }", "test.each([[2, 1]])('rate', (n, a) => { expect(true).toBe(true) })", "ambiguous"},
		{"mixed loop and table value change only", "for (const a of [1]) { test.each([[2]])('rate', n => { expect(true).toBe(true) }) }", "for (const a of [1]) { test.each([[3]])('rate', n => { expect(true).toBe(true) }) }", "added"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := newIdentityRepo(t, files(tc.before))
			repo.replace(files(tc.after))
			repo.checkOrigin(path, tc.change)
		})
	}
	t.Run("mixed loop and table flattened with unchanged values pairs without false gate", func(t *testing.T) {
		t.Parallel()
		before := files("for (const a of [1]) { test.each([[2]])('rate', n => { expect(true).toBe(true) }) }")
		after := files("test.each([[1, 2]])('rate', (a, n) => { expect(true).toBe(true) })")
		repo := newIdentityRepo(t, before)
		priorIDs := findingIDs(repo.scan(engine.Options{}), "GCONST")
		repo.replace(after)
		afterIDs := findingIDs(repo.scan(engine.Options{}), "GCONST")
		if len(priorIDs) != 1 || !slices.Equal(priorIDs, afterIDs) {
			t.Fatalf("expected identical finding ID across same flattened values, before=%v after=%v", priorIDs, afterIDs)
		}
		for _, direct := range []bool{false, true} {
			r := repo.scan(engine.Options{Base: "HEAD", Direct: direct})
			if len(r.Groups) != 1 || r.Groups[0].Change != "modified" || r.Groups[0].AmbiguousBase || len(r.GateFindings(true)) != 0 {
				t.Fatalf("direct=%t: expected paired non-gating modified group, got groups=%+v gated=%+v", direct, r.Groups, r.GateFindings(true))
			}
		}
	})
	t.Run("suite external width beside unrelated edit", func(t *testing.T) {
		t.Parallel()
		const local = "import {cases} from './table'; describe.each(cases)('rates', (n,m) => { " + single + " });"
		for _, tc := range []struct {
			name, beforeBody, afterBody string
			wantChange                  string
			wantDirect                  int
		}{
			{"no unrelated edit", local, local, "dependency", 0},
			{"unrelated edit after suite", local, local + "\nconst other = 1;", "dependency", 0},
			{"unrelated edit before suite", local, "import {cases} from './table'; const other = 1;\ndescribe.each(cases)('rates', (n,m) => { " + single + " });", "dependency", 0},
			{"changed registration", local, "import {cases} from './table'; describe.each(cases)('rates', (n,m) => { test('value', () => { expect(1).toBe(1) }); });", "added", 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				before := files(tc.beforeBody)
				before["table.js"] = "export const cases = [[1]]"
				after := files(tc.afterBody)
				after["table.js"] = "export const cases = [[1,2]]"
				repo := newIdentityRepo(t, before)
				repo.replace(after)
				r := repo.scan(engine.Options{Base: "HEAD"})
				if len(r.Groups) != 1 || r.Groups[0].AmbiguousBase || r.Groups[0].Change != tc.wantChange || !slices.Equal(gatedRules(r), []string{"GCONST"}) {
					t.Errorf("ordinary: got groups=%+v gated=%v, want 1 %s GCONST", r.Groups, gatedRules(r), tc.wantChange)
				}
				direct := repo.scan(engine.Options{Base: "HEAD", Direct: true})
				if len(direct.Groups) != tc.wantDirect {
					t.Errorf("direct: got %d groups (%+v), want %d", len(direct.Groups), direct.Groups, tc.wantDirect)
				}
			})
		}
		t.Run("same-file edited table stays added", func(t *testing.T) {
			t.Parallel()
			before := files("const cases = [[1]];\ndescribe.each(cases)('rates', (n,m) => { " + single + " });")
			after := files("const cases = [[1,2]];\ndescribe.each(cases)('rates', (n,m) => { " + single + " });")
			repo := newIdentityRepo(t, before)
			repo.replace(after)
			for _, direct := range []bool{false, true} {
				r := repo.scan(engine.Options{Base: "HEAD", Direct: direct})
				if len(r.Groups) != 1 || r.Groups[0].AmbiguousBase || r.Groups[0].Change != "added" || !slices.Equal(gatedRules(r), []string{"GCONST"}) {
					t.Errorf("direct=%t: same-file table edit got groups=%+v gated=%v, want added GCONST", direct, r.Groups, gatedRules(r))
				}
			}
		})
		t.Run("duplicate suite origins stay ambiguous", func(t *testing.T) {
			t.Parallel()
			const dup = "import {cases} from './table';\ndescribe.each(cases)('rates', (n,m) => { " + single + " });\ndescribe.each(cases)('rates', (n,m) => { " + single + " });"
			before := files(dup)
			before["table.js"] = "export const cases = [[1]]"
			after := files("const other = 1;\n" + dup)
			after["table.js"] = "export const cases = [[1,2]]"
			repo := newIdentityRepo(t, before)
			repo.replace(after)
			ordinary := repo.scan(engine.Options{Base: "HEAD"})
			if len(ordinary.Groups) != 2 || len(ordinary.GateFindings(true)) != 0 || !warned(ordinary, path) {
				t.Fatalf("duplicate suite ordinary: got groups=%+v gated=%+v warnings=%v", ordinary.Groups, ordinary.GateFindings(true), ordinary.Run.Warnings)
			}
			for _, g := range ordinary.Groups {
				if !g.AmbiguousBase || g.Change != "ambiguous" {
					t.Errorf("duplicate suite group = %+v, want ambiguous", g)
				}
			}
			direct := repo.scan(engine.Options{Base: "HEAD", Direct: true})
			if len(direct.Groups) != 0 || len(direct.GateFindings(true)) != 0 {
				t.Errorf("duplicate suite direct: got groups=%+v gated=%+v, want empty", direct.Groups, direct.GateFindings(true))
			}
		})
	})
	t.Run("external width", func(t *testing.T) {
		t.Parallel()
		table := func(rows string) map[string]string {
			project := files("import {cases} from './table'; test.each(cases)('value', (n,m) => {expect(true).toBe(true)})")
			project["table.js"] = "export const cases = " + rows
			return project
		}
		repo := newIdentityRepo(t, table("[[1]]"))
		repo.replace(table("[[1,2]]"))
		r := repo.scan(engine.Options{Base: "HEAD"})
		if len(r.Groups) != 1 || r.Groups[0].Change != "dependency" || !slices.Equal(gatedRules(r), []string{"GCONST"}) {
			t.Errorf("unchanged registration lost new external input: %v", r.Groups)
		}
		if direct := repo.scan(engine.Options{Base: "HEAD", Direct: true}); len(direct.Groups) != 0 {
			t.Errorf("direct selected external change: %v", direct.Groups)
		}
	})
	t.Run("unrelated addition beside repeated cases", func(t *testing.T) {
		t.Parallel()
		repo := newIdentityRepo(t, files(single+single))
		repo.replace(files(row + row + strings.Replace(single, "value", "peer", 1)))
		full := repo.scan(engine.Options{})
		if len(full.Groups) != 3 {
			t.Fatalf("full scan expected 3 groups (2 repeated + peer), got %+v", full.Groups)
		}
		var peerID string
		for _, g := range full.Groups {
			if g.Test == "peer" && len(g.Findings) == 1 {
				peerID = g.Findings[0].ID
			}
		}
		if peerID == "" {
			t.Fatalf("full scan missing peer finding: %+v", full.Groups)
		}

		ordinary := repo.scan(engine.Options{Base: "HEAD"})
		if len(ordinary.Groups) != 3 || !warned(ordinary, path) {
			t.Fatalf("ordinary scan expected 3 groups and %s warning, got warnings=%v groups=%+v", path, ordinary.Run.Warnings, ordinary.Groups)
		}
		var ambNames []string
		for _, g := range ordinary.Groups {
			if g.Test == "peer" {
				if g.AmbiguousBase || g.Change != "added" || len(g.Findings) != 1 || g.Findings[0].BaseUnknown {
					t.Errorf("ordinary peer group = %+v, want non-ambiguous added", g)
				}
				continue
			}
			ambNames = append(ambNames, g.Test)
			if !g.AmbiguousBase || g.Change != "ambiguous" || len(g.Findings) != 1 || !g.Findings[0].BaseUnknown {
				t.Errorf("ordinary ambiguous group = %+v, want ambiguous BaseUnknown", g)
			}
		}
		if len(ambNames) != 2 {
			t.Fatalf("ordinary scan expected 2 ambiguous groups, got %v", ambNames)
		}
		if gated := ordinary.GateFindings(true); len(gated) != 1 || gated[0].Rule.ID != "GCONST" || gated[0].ID != peerID {
			t.Fatalf("ordinary gated = %+v, want only peer %q", gated, peerID)
		}

		direct := repo.scan(engine.Options{Base: "HEAD", Direct: true})
		if len(direct.Groups) != 1 || direct.Groups[0].Test != "peer" || direct.Groups[0].AmbiguousBase || !warned(direct, path) {
			t.Fatalf("direct scan expected only peer + %s warning, got warnings=%v groups=%+v", path, direct.Run.Warnings, direct.Groups)
		}
		if gated := direct.GateFindings(true); len(gated) != 1 || gated[0].Rule.ID != "GCONST" || gated[0].ID != peerID {
			t.Fatalf("direct gated = %+v, want only peer %q", gated, peerID)
		}
	})
}
