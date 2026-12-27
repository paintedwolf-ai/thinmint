package main

import (
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"slices"
	"strings"
	"testing"
)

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
	repo := newIdentityRepo(t, map[string]string{path: importedRowTest, "table.ts": "export const cases = load()"})
	repo.replace(map[string]string{path: importedRowTest + "// comment\n", "table.ts": "export const cases = [[1]]"})
	repo.checkOrigin(path, "ambiguous")
}
