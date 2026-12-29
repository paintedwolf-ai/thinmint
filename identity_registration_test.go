package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestMoveUsesTheDeclaredSurface(t *testing.T) {
	t.Parallel()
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
			t.Parallel()
			repo := newIdentityRepo(t, tc.before)
			repo.replace(tc.after)
			repo.checkOrigin("source."+tc.to, tc.change)
		})
	}
}

// Unsettled discovery on intact input has no registered declaration to pair.
func TestDeletedPossibleTestDoesNotMaskAddition(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
			t.Parallel()
			repo := newIdentityRepo(t, map[string]string{"test_keep.py": keep, "test_old.py": weak})
			link := func() {
				if err := os.Symlink("test_keep.py", filepath.Join(repo.dir, "test_old.py")); err != nil {
					t.Fatal(err)
				}
				runGit(t, repo.dir, "add", "test_old.py")
			}
			if tc.wasLink {
				if err := os.Remove(filepath.Join(repo.dir, "test_old.py")); err != nil {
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
	t.Parallel()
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
			t.Parallel()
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

// Only the bridge changes enrollment. Both sites have the same name, body
// and policy violation, so a name or count cannot distinguish the swap.
func TestEnrollmentThroughRunnerBinding(t *testing.T) {
	t.Parallel()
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
			name, bridge, code string
			gates              int
		}{
			{"trivia", plain + second, "\n" + strings.Replace(body, "other(", "other( /* note */ ", 1), 1},
			{"sibling", plain + second, body + "export const balance=2;", 1},
			{"stable", first + noop, body + "// layout", 0},
			{"unresolved sibling", plain + second, "// layout\n" + body, 1},
			{"dormant", plain + second, strings.Replace(body, "{ expect", "{ const unused=1; expect", 1), 1},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				path := "example.test." + ext
				before, after := files(first+noop), files(tc.bridge)
				after[path] = tc.code
				if tc.name == "unresolved sibling" {
					const sibling = "import {it} from './missing'; it('third',()=>{});\n"
					before[path] += sibling
					after[path] += sibling
				}
				repo := newIdentityRepo(t, before)
				repo.replace(after)
				changed := engine.Options{Base: "HEAD", Paths: []string{path}}
				r := repo.scan(changed)
				if len(gatedRules(r)) != tc.gates || r.Run.Tests != tc.gates || tc.gates > 0 && r.Groups[0].Change != "dependency" {
					t.Fatalf("wrong enrollment: %d selected, gates %v", r.Run.Tests, gatedRules(r))
				}
				changed.Direct = true
				if repo.scan(changed).Run.Tests != 0 {
					t.Fatal("unexpected direct change")
				}
			})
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
				t.Parallel()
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

const importedRowTest = `import {test,expect} from "vitest";
import {cases} from "./table";
test.each(cases)("reads", (value) => { expect(true).toStrictEqual(true) });
`

func TestImportedRowEnrollment(t *testing.T) {
	t.Parallel()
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
				t.Parallel()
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

func TestSuiteChangePreservesRegistration(t *testing.T) {
	t.Parallel()
	const call = "check('w',()=>{expect(true).toStrictEqual(true)});"
	const helper = "export function suite(name,fn){fn()} export {test as check} from 'vitest';"
	const suite = "export { describe as suite, test as check } from 'vitest';"
	const header = "import {suite,check} from './runner'; import {expect} from 'vitest';\n"
	const body = "suite('A',()=>{" + call + "});"
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			t.Parallel()
			path := "w.test." + ext
			files := func(module, source string) map[string]string {
				return map[string]string{"runner." + ext: module, path: header + source}
			}
			repo := newIdentityRepo(t, files(helper, body))
			if len(findingIDs(repo.scan(engine.Options{}), "GCONST")) != 1 {
				t.Fatal("expected existing check")
			}
			for _, tail := range []string{"", " // ordinary comment", "\nexport const n=7;"} {
				repo.replace(files(suite, body+tail))
				r := repo.scan(engine.Options{Paths: []string{path}, Base: "HEAD"})
				if len(r.Groups) != 1 || r.Groups[0].Change != "moved" || r.Groups[0].AmbiguousBase || len(gatedRules(r)) != 0 {
					t.Errorf("suite creation changed the assertion: %v, %v", r.Groups, gatedRules(r))
				}
			}
		})
	}
}

func TestMovingOutOfSkippedSuite(t *testing.T) {
	t.Parallel()
	const pre = "import {describe,test,expect} from 'vitest';\n"
	const call = "test('w',()=>{expect(true).toStrictEqual(true)});"
	const path = "w.test.ts"
	for _, tc := range []struct {
		name, outer, call, change string
		gates                     int
	}{
		{"active", "describe", call, "moved", 0},
		{"activated", "describe.skip", call, "modified", 1},
		{"weakened", "describe", strings.Replace(call, "expect(true)", "expect(read())", 1), "added", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := newIdentityRepo(t, map[string]string{path: pre + tc.outer + "('A',()=>{" + tc.call + "});"})
			repo.replace(map[string]string{path: pre + call})
			for _, direct := range []bool{false, true} {
				r := repo.scan(engine.Options{Base: "HEAD", Direct: direct})
				if direct && tc.gates == 0 {
					if r.Run.Tests != 0 {
						t.Error("pure move selected directly")
					}
				} else if len(r.Groups) != 1 || r.Groups[0].Change != tc.change || len(gatedRules(r)) != tc.gates {
					t.Errorf("direct=%t expected %s and %d gates, got %v %v", direct, tc.change, tc.gates, r.Groups, gatedRules(r))
				}
			}
		})
	}
}

func TestSubtestOwner(t *testing.T) {
	t.Parallel()
	const caller, helper = "shop_test.go", "helper_test.go"
	const header = "package shop\nimport \"testing\"\n"
	files := func(prefix, condition string) map[string]string {
		return map[string]string{
			"go.mod": "module example.test/m\n\ngo 1.24\n",
			caller:   header + "func TestShop(t *testing.T){check(t)}\n",
			helper: header + prefix + `func check(t *testing.T){
    for _,n := range []int{1,2} {
      t.Run("rate",func(t *testing.T){_ = n; if ` + condition + ` {t.Fatal()}})
    }
   }`,
		}
	}
	empty := files("", "false")
	empty[caller] = header + "func TestShop(t *testing.T){}\n"
	existing := newIdentityRepo(t, empty)
	existing.replace(files("", "false"))
	if r := existing.scan(engine.Options{Base: "HEAD", Direct: true}); len(gatedRules(r)) != 2 {
		t.Errorf("new helper invocation missed: %v", r.Groups)
	}

	repo := newIdentityRepo(t, files("", "false"))
	full := repo.scan(engine.Options{})
	ids := findingIDs(full, "GCONST")
	if full.Run.Tests != 3 || len(ids) != 2 || ids[0] == ids[1] {
		t.Fatalf("subtests: %d tests, findings %v", full.Run.Tests, ids)
	}
	for _, paths := range [][]string{{caller}, {caller, helper}} {
		r := repo.scan(engine.Options{Paths: paths})
		if r.Run.Tests != 3 || !slices.Equal(findingIDs(r, "GCONST"), ids) {
			t.Fatalf("%v: %d tests, findings %v", paths, r.Run.Tests, findingIDs(r, "GCONST"))
		}
	}
	if r := repo.scan(engine.Options{Paths: []string{helper}}); r.Run.Tests != 0 {
		t.Fatal("the helper cannot register a subtest on its own")
	}
	for _, g := range full.Groups {
		if g.Declaration.Path != helper {
			t.Errorf("%s: wrong declaration %v", g.Test, g.Declaration)
		}
		w, err := engine.ExplainRule(repo.plan, engine.Options{Dir: repo.dir}, "GCONST", caller+"::"+g.Test)
		if err != nil {
			t.Fatal(err)
		}
		if len(w.Bindings) != 1 || !w.Bindings[0].Emitted || w.Bindings[0].FindingID != g.Findings[0].ID {
			t.Errorf("different finding for %s: %v", g.Test, w.Bindings)
		}
	}

	for _, direct := range []bool{false, true} {
		o := engine.Options{Base: "HEAD", Paths: []string{caller}, Direct: direct}
		repo.replace(files("// context\n", "false"))
		if r := repo.scan(o); r.Run.Tests != 0 {
			t.Errorf("direct=%t: helper layout selected %d tests", direct, r.Run.Tests)
		}
		repo.replace(files("// context\n", "2 != 2"))
		r := repo.scan(o)
		if len(gatedRules(r)) != 2 {
			t.Fatalf("direct=%t: missed changed assertions: %v", direct, r.Groups)
		}
		for _, g := range r.Groups {
			if g.Declaration.Path != helper || g.Change != "modified" {
				t.Errorf("direct=%t: %s in %s was %s", direct, g.Test, g.Declaration.Path, g.Change)
			}
		}
		moved := files("", "false")
		moved["other_test.go"] = moved[helper]
		delete(moved, helper)
		repo.replace(moved)
		shifted := repo.scan(o)
		if len(gatedRules(shifted)) != 0 || direct && len(shifted.Groups) != 0 || !direct && len(shifted.Groups) != 2 {
			t.Fatalf("direct=%t: moved helper: %v", direct, shifted.Groups)
		}
		for _, g := range shifted.Groups {
			if g.Change != "moved" {
				t.Errorf("helper move: %s", g.Change)
			}
		}
		extracted := files("", "false")
		extracted[caller] += strings.TrimPrefix(extracted[helper], header)
		delete(extracted, helper)
		repo.replace(extracted)
		r = repo.scan(o)
		if len(gatedRules(r)) != 0 || !direct && len(r.Groups) != 2 {
			t.Fatalf("direct=%t: inlined helper: %v", direct, r.Groups)
		}
		for _, g := range r.Groups {
			if !g.AmbiguousBase {
				t.Errorf("unproven helper transfer: %s", g.Change)
			}
		}
		more := files("", "false")
		more[caller] += "func TestNew(t *testing.T){check(t)}\n"
		repo.replace(more)
		r = repo.scan(o)
		if len(gatedRules(r)) != 2 || len(r.Groups) != 2 {
			t.Fatalf("direct=%t: new caller: %v", direct, r.Groups)
		}
		for _, g := range r.Groups {
			if g.Change != "added" || !strings.HasPrefix(g.Test, "TestNew/") {
				t.Errorf("direct=%t: %s was %s", direct, g.Test, g.Change)
			}
		}
	}
}

func TestDirectSelectionAcrossFiles(t *testing.T) {
	t.Parallel()
	const header = "package shop\nimport \"testing\"\n"
	const callers = `func TestShop(t *testing.T){ t.Run("unit", checkUnit) }
func TestOther(t *testing.T){ checkUnit(t) }`
	const rate = `import pytest
from flags import SLOW
@pytest.mark.skipif(SLOW, reason='time')
def test_rate():
    assert True
`
	files := map[string]string{
		"go.mod":         "module example.org/shop\n\ngo 1.24\n",
		"shop_test.go":   header + callers,
		"helper_test.go": header + `func checkUnit(t *testing.T){ if t.Name()=="" {t.Fatal()} }`,
		"flags.py":       "SLOW = True\n",
		"test_rate.py":   rate,
	}
	repo := newIdentityRepo(t, files)
	files["helper_test.go"] = header + "func checkUnit(t *testing.T){ if false {t.Fatal()} }"
	files["flags.py"] = "SLOW = False\n"
	repo.replace(files)
	for _, tc := range []struct {
		paths  []string
		direct bool
		want   []string
	}{
		{nil, false, []string{"TestOther:dependency", "TestShop/unit:modified", "test_rate:modified"}},
		{nil, true, []string{"TestShop/unit:modified", "test_rate:modified"}},
		{[]string{"shop_test.go"}, true, []string{"TestShop/unit:modified"}},
		{[]string{"test_rate.py"}, true, []string{"test_rate:modified"}},
	} {
		r := repo.scan(engine.Options{Base: "HEAD", Direct: tc.direct, Paths: tc.paths})
		var got []string
		for _, g := range r.Groups {
			got = append(got, g.Test+":"+g.Change)
		}
		slices.Sort(got)
		if !slices.Equal(got, tc.want) || len(gatedRules(r)) != len(tc.want) {
			t.Errorf("direct=%t paths=%v: got %v with gates %v, want %v", tc.direct, tc.paths, got, gatedRules(r), tc.want)
		}
	}
}

func TestSubtestInRecoveredCaller(t *testing.T) {
	t.Parallel()
	const header = "package shop\nimport \"testing\"\n"
	const helper = "helper_test.go"
	const check = header + `func check(t *testing.T){t.Run("unit",func(t *testing.T){if t.Name()=="" {t.Fatal()}})}`
	files := map[string]string{
		"go.mod":       "module example.org/shop\n\ngo 1.24\n",
		"shop_test.go": header + "func TestShop(t *testing.T){check(t)}\nvar broken =\n",
		helper:         check,
	}
	repo := newIdentityRepo(t, files)
	for _, direct := range []bool{false, true} {
		o := engine.Options{Base: "HEAD", Direct: direct, Paths: []string{"shop_test.go"}}
		files[helper] = check + "\n// unchanged registration\n"
		repo.replace(files)
		if r := repo.scan(o); r.Run.Tests != 0 || len(r.Run.Warnings) == 0 {
			t.Fatalf("direct=%t: layout changed selection or lost the parse warning: %+v", direct, r.Run)
		}
		files[helper] = strings.Replace(check, `t.Name()==""`, "false", 1)
		repo.replace(files)
		r := repo.scan(o)
		if len(gatedRules(r)) != 1 || len(r.Groups) != 1 || r.Groups[0].Change != "modified" || r.Groups[0].Declaration.Path != helper {
			t.Fatalf("direct=%t: expected a modified gated subtest in its helper, got %v", direct, r.Groups)
		}
	}
}

func TestNestedHelperEnrollment(t *testing.T) {
	t.Parallel()
	const header = "package shop\nimport \"testing\"\n"
	file := func(caller, other, helper, rows string) map[string]string {
		return map[string]string{
			"go.mod":         "module example.test/m\n\ngo 1.24\n",
			"shop_test.go":   header + "func TestShop(t *testing.T){" + caller + "}\n" + other,
			"helper_test.go": header + "func check(t *testing.T){" + helper + "}",
			"rows.go":        "package shop\nvar rows=[]int{" + rows + "}",
		}
	}
	const leaf = `t.Run("rate", func(t *testing.T){if false {t.Fatal()}})`
	const nested = `t.Run("outer", func(t *testing.T){` + leaf + `})`
	const caller = `t.Run("mid", func(t *testing.T){check(t)})`
	const table = "for _,n:=range rows { _=n;" + leaf + "}"
	const other = "func TestOther(t *testing.T){}"
	for _, tc := range []struct {
		name, prior, now, sibling, helper, change string
	}{
		{"new", "", "", other + "\nfunc TestNew(t *testing.T){check(t)}", nested, "added"},
		{"existing", "", "check(t)", other, nested, "added"},
		{"import", caller, caller, other, table, "dependency"},
		{"sibling", caller, caller, "func TestOther(t *testing.T){_=3}", table, "dependency"},
		{"caller", caller, "_=3;" + caller, other, table, "dependency"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := newIdentityRepo(t, file(tc.prior, other, tc.helper, "1,2"))
			rows := "1,2"
			if tc.helper == table {
				rows += ",3"
			}
			repo.replace(file(tc.now, tc.sibling, tc.helper, rows))
			for _, direct := range []bool{false, true} {
				r := repo.scan(engine.Options{Base: "HEAD", Direct: direct})
				gates := gatedRules(r)
				if direct && tc.change == "dependency" {
					if len(gates) != 0 || len(r.Groups) != 0 {
						t.Errorf("imported row selected directly: %v", r.Groups)
					}
				} else if len(r.Groups) != 1 || r.Groups[0].Change != tc.change || r.Groups[0].Declaration.Path != "helper_test.go" || !slices.Equal(gates, []string{"GCONST"}) {
					t.Errorf("direct=%t want %s with one gated helper check, got %v %v", direct, tc.change, r.Groups, gates)
				}
			}
		})
	}
	const loop = "for _,n:=range rows { _=n;" + caller + "}"
	const twice = caller + ";" + caller
	for _, tc := range []struct {
		name, prior, now, before, after, helper, change string
	}{
		{"known parent", "", loop, "1,2", "1,2", nested, "added"},
		{"empty parent", "", loop, "", "", nested, ""},
		{"opaque parent", "", loop, "1", "1", nested, "ambiguous"},
		{"duplicate parents", twice, caller, "1,2", "1,2,3", table, "ambiguous"},
		{"added row", caller, caller, "1,2", "1,2,3", table, "dependency"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			before, after := file(tc.prior, other, tc.helper, tc.before), file(tc.now, other, tc.helper, tc.after)
			if tc.name == "opaque parent" {
				after["rows.go"] = "package shop\nfunc load() []int { return []int{1} }; var rows = load()"
			}
			repo := newIdentityRepo(t, before)
			for _, prefix := range []string{"", "// extra context\n"} {
				after["helper_test.go"] = prefix + header + "func check(t *testing.T){" + tc.helper + "}"
				repo.replace(after)
				for _, direct := range []bool{false, true} {
					r := repo.scan(engine.Options{Base: "HEAD", Direct: direct})
					if tc.change == "" {
						if len(r.Groups) != 0 || r.Run.Checks != 0 {
							t.Errorf("empty parent %q direct=%t: %v", prefix, direct, r.Groups)
						}
						continue
					}
					if direct && tc.change != "added" {
						if len(r.Groups) != 0 {
							t.Errorf("helper %q selected directly: %v", prefix, r.Groups)
						}
						continue
					}
					gates := gatedRules(r)
					if len(r.Groups) == 0 || (tc.change == "ambiguous" && len(gates) != 0) || (tc.change != "ambiguous" && !slices.Equal(gates, []string{"GCONST"})) {
						t.Errorf("helper %q direct=%t: %v gates=%v", prefix, direct, r.Groups, gates)
					}
					for _, g := range r.Groups {
						if g.Change != tc.change {
							t.Errorf("helper %q direct=%t: %s was %s, want %s", prefix, direct, g.Test, g.Change, tc.change)
						}
					}
				}
			}
		})
	}
}

func TestEnrollmentLocation(t *testing.T) {
	t.Parallel()
	const path = "case.test.ts"
	const expect = "import {expect} from 'vitest';\n"
	const missing = "import {it} from './missing'; it('third',()=>{});\n"
	const before = "import {test} from 'vitest'; import {noop as other} from './helper';\n"
	const after = "import {test as other} from 'vitest'; import {noop as test} from './helper';\n"
	for _, title := range []string{"reads", "writes"} {
		for _, extra := range []string{"", missing} {
			statements := fmt.Sprintf(`test("reads",()=>{expect(true).toStrictEqual(true)});
other(%q,()=>{expect(true).toStrictEqual(true)});`, title)
			files := func(imports string) map[string]string {
				return map[string]string{
					path: expect + imports + extra + statements, "helper.ts": "export function noop(name,fn){}",
				}
			}
			repo := newIdentityRepo(t, files(before))
			repo.replace(files(after + "// layout\n"))
			r := repo.scan(engine.Options{Base: "HEAD"})
			if len(gatedRules(r)) != 1 || len(r.Groups) != 1 || r.Groups[0].Change != "dependency" {
				t.Errorf("title %s, sibling %q: expected one dependency, got %v", title, extra, r.Groups)
			}
			if r := repo.scan(engine.Options{Base: "HEAD", Direct: true}); r.Run.Tests != 0 {
				t.Error("unchanged call selected directly")
			}
		}
	}
}

func TestMovingRegisteredRows(t *testing.T) {
	t.Parallel()
	const path = "rows.test.ts"
	const imports = "import {describe,test,expect} from 'vitest';\n"
	suite := func(name, rows string) string {
		return fmt.Sprintf(`describe(%q,()=>{test.each(%s)("reads",value=>{expect(true).toStrictEqual(true)})});`, name, rows)
	}
	files := func(body string) map[string]string { return map[string]string{path: imports + body} }
	for _, rows := range []string{"[[1]]", "[[1],[2]]"} {
		repo := newIdentityRepo(t, files(suite("A", rows)))
		for _, tc := range []struct{ code, change string }{
			{suite("B", rows), "moved"},
			{suite("B", rows) + suite("C", rows), "ambiguous"},
			{suite("B", "[[9]]"), "added"},
		} {
			repo.replace(files(tc.code))
			r := repo.scan(engine.Options{Base: "HEAD"})
			want := repo.scan(engine.Options{}).Run.Tests
			if want == 0 || len(r.Groups) != want {
				t.Fatalf("%s: expected %d groups, got %v", tc.code, want, r.Groups)
			}
			for _, g := range r.Groups {
				if g.Change != tc.change || g.AmbiguousBase != (tc.change == "ambiguous") {
					t.Errorf("%s: %s got %s, want %s", tc.code, g.Test, g.Change, tc.change)
				}
			}
			if (len(gatedRules(r)) > 0) != (tc.change == "added") {
				t.Errorf("%s: unexpected blockers %v", tc.code, gatedRules(r))
			}
		}
	}
}

func TestImportedRowStorageChange(t *testing.T) {
	t.Parallel()
	files := func(use string) map[string]string {
		return map[string]string{
			"example.test.ts": "import './edit';\n" + importedRowTest,
			"table.ts":        "export const cases = [[1], [2]];",
			"edit.ts":         "import {cases} from './table';" + use,
		}
	}
	known, open := files("const sample=cases[0]"), files("cases[0][0]=compute(1)")
	for _, tc := range []struct {
		before, after map[string]string
		count         int
	}{{known, open, 1}, {open, known, 2}} {
		repo := newIdentityRepo(t, tc.before)
		repo.replace(tc.after)
		for _, base := range []string{"", "HEAD"} {
			r := repo.scan(engine.Options{Base: base})
			if r.Run.Tests != tc.count || len(findingIDs(r, "GCONST")) != tc.count {
				t.Fatalf("expected independent check on %d tests with base %q, got %d tests and %d groups", tc.count, base, r.Run.Tests, len(r.Groups))
			}
			if base != "" && (len(r.GateFindings(true)) > 0 || slices.ContainsFunc(r.Groups, func(g *engine.Group) bool { return !g.AmbiguousBase })) {
				t.Fatal("a change in row availability proved a new or continuing registration")
			}
		}
	}
}

// The same helper can be called at live and excluded sites in one parent.
// Its checks must belong to the registered child only.
func TestSubtestEmptyIteration(t *testing.T) {
	t.Parallel()
	const header = "package shop\nimport \"testing\"\n"
	const child = `t.Run("child",func(t *testing.T){if false {t.Fatal()}})`
	const peer = `t.Run("peer",func(t *testing.T){if false {t.Fatal()}})`
	local := func(over string) string {
		return "call:=func(t *testing.T){for _,n:=range " + over + "{_=n;" + child + "}};" + `t.Run("live",func(t *testing.T){call(t)})`
	}
	for _, tc := range []struct {
		name, data, body, finding string
		extra                     int
	}{
		{"direct", "", "for range []int{} {" + child + "}", "", 0},
		{"stored", "var rows=[]int{}", "for i:=range rows{_=i; check(t)}", "", 0},
		{"zero array", "type Rows [0]int;var rows=Rows{}", "for range rows{check(t)}", "", 0},
		{"implicit elements", "type Rows [1]int;var rows=Rows{}", "for range rows{check(t)}", "TestShop/child", 0},
		{"changed", "var rows=[]int{}", "rows=append(rows,1);for range rows{check(t)}", "TestShop/child", 0},
		{"escaped", "var rows=[]int{};func fill(p *[]int){*p=append(*p,1)}", "fill(&rows);for range rows{check(t)}", "TestShop/child", 0},
		{"same helper", "", "for range []int{} {check(t)};check(t)", "TestShop/child", 0},
		{"live first", "", "check(t);for range []int{} {check(t)}", "TestShop/child", 0},
		{"outer closure empty", "var rows=[]int{}", local("rows"), "", 1},
		{"outer closure live", "var rows=[]int{1}", local("rows"), "TestShop/live/child[0]", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newIdentityRepo(t, map[string]string{
				"go.mod":         "module shop\n\ngo 1.24\n",
				"shop_test.go":   header + "func TestShop(t *testing.T){" + tc.body + ";" + peer + "}\n",
				"helper_test.go": header + "func check(t *testing.T){" + child + "}\n",
				"rows.go":        "package shop\n" + tc.data + "\n",
			}).scan(engine.Options{})
			want := []string{"TestShop/peer"}
			if tc.finding != "" {
				want = append(want, tc.finding)
			}
			var names []string
			for _, g := range r.Groups {
				names = append(names, g.Test)
			}
			slices.Sort(names)
			slices.Sort(want)
			if len(r.Run.Errors) != 0 || r.Run.Tests != 1+tc.extra+len(want) || r.Run.Checks != len(want) || !slices.Equal(names, want) || len(findingIDs(r, "GCONST")) != len(want) {
				t.Fatalf("tests=%d checks=%d findings=%v errors=%v", r.Run.Tests, r.Run.Checks, names, r.Run.Errors)
			}
		})
	}
}

func TestSubtestRegistrationAcrossHelpers(t *testing.T) {
	t.Parallel()
	const header = "package shop\nimport \"testing\"\n"
	const child = `t.Run("rate",func(t *testing.T){if false {t.Fatal()}})`
	const first = `t.Run("one",func(t *testing.T){call(t)})`
	const second = `t.Run("two",func(t *testing.T){call(t)})`
	for _, tc := range []struct{ name, through, body, direct string }{
		{"local", child, first + ";" + second + ";verify(t)", "TestShop/rate"},
		{"helper", "verify(t)", first + ";" + second + ";verify(t)", "TestShop/rate"},
		{"nearer first", "verify(t)", `t.Run("one",func(t *testing.T){verify(t);call(t)});` + second, "TestShop/one/rate"},
		{"nearer last", "verify(t)", `t.Run("one",func(t *testing.T){call(t);verify(t)});` + second, "TestShop/one/rate"},
	} {
		for _, table := range []string{"[]int{}", "[]int{1}"} {
			t.Run(tc.name+table, func(t *testing.T) {
				t.Parallel()
				r := newIdentityRepo(t, map[string]string{
					"go.mod":         "module shop\n\ngo 1.24\n",
					"shop_test.go":   header + "func TestShop(t *testing.T){check(t)}\n",
					"helper_test.go": header + "func verify(t *testing.T){" + child + "}\nfunc check(t *testing.T){call:=func(t *testing.T){for range " + table + "{" + tc.through + "}};" + tc.body + "}\n",
				}).scan(engine.Options{})
				// The direct call and the loop can both register one/rate.
				want := []string{tc.direct}
				if table == "[]int{1}" {
					first := "TestShop/one/rate"
					if tc.direct == first {
						first += " #2"
					}
					want = append(want, first, "TestShop/two/rate")
				}
				slices.Sort(want)
				var got []string
				for _, g := range r.Groups {
					got = append(got, g.Test)
				}
				slices.Sort(got)
				if !slices.Equal(got, want) || r.Run.Tests != 3+len(want) || r.Run.Checks != len(want) || len(r.Run.Errors) > 0 {
					t.Fatalf("tests=%d checks=%d groups=%v want %v errors=%v", r.Run.Tests, r.Run.Checks, got, want, r.Run.Errors)
				}
			})
		}
	}
}
