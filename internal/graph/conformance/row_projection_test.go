package conformance_test

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestRowProjectionEvidence(t *testing.T) {
	p := *pairPlan(t)
	for _, tc := range []struct{ name, body, want string }{
		{"value", `if row.value!="ok"{ t.Fatal() }`, "clear"},
		{"sibling", `if row.label==""{ t.Fatal() }`, "unknown"},
		{"size only", `if len(row.value)!=2{ t.Fatal() }`, "unknown"},
		{"first only", `if row.value!="ok"{ t.Fatal() };break`, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"prod.go": `package p
func compute(x int) string { return "ok" }`,
				"a_test.go": `package p
import "testing"
type Row struct { value, label string }
func TestResult(t *testing.T) {
	got:=compute(1)
	if len(got)!=2{ t.Fatal() }
	for _,row:=range []Row{{value:"ok",label:"A"},{value:got,label:"B"}}{
		` + tc.body + `
	}
}`,
			}
			got, detail, _ := answer(p, pair{Surface: "go", Rule: "T703"}, &pairCase{Expect: tc.want, files: files})
			if got != tc.want {
				t.Fatalf("expected %s, got %s (%s)", tc.want, got, detail)
			}
		})
	}
}

func TestRowCallbackArguments(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, typed := range []bool{false, true} {
			if typed && ext == "js" {
				continue
			}
			name, param, imports := ext, "ctx", ""
			if typed {
				name += "/typed"
				param += ": TestContext"
				imports = ", type TestContext"
			}
			t.Run(name, func(t *testing.T) {
				observe := func(registration string) *graph.Test {
					return lowered(t, map[string]string{"rates.test." + ext: "import { test, expect" + imports + " } from 'vitest';\ntest." + registration + "('runs', (item, " + param + ") => { if(ctx) expect(item).toEqual(ctx) })"})
				}
				actual := func(g *graph.Test) *graph.Value {
					t.Helper()
					if len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 {
						t.Fatal("missing comparison")
					}
					return g.Checks[0].Operands[1]
				}
				for _, rows := range []string{"[[1]]", "[{rate:1}]"} {
					missing := observe("each(" + rows + ")")
					if len(missing.Unknowns) != 1 || missing.Unknowns[0].Site.Line != 2 || len(missing.Paths) != 2 {
						t.Fatalf("each(%s) supplied a context or lost the missing input", rows)
					}
					if len(missing.Paths[0].Checks)+len(missing.Paths[1].Checks) != 1 || actual(missing).AlwaysTruthy() {
						t.Errorf("each(%s) should leave check reachability open", rows)
					}
					whole := observe("for(" + rows + ")")
					if !actual(whole).TruthByConstruction() || len(whole.Unknowns) != 0 || len(whole.Paths) != 1 || len(whole.Paths[0].Checks) != 1 || !whole.Paths[0].IsSuccessful() {
						t.Errorf("for(%s) lost the context after the row", rows)
					}
				}
				unread := observe("for(externalRows)")
				if !actual(unread).TruthByConstruction() || len(unread.Unknowns) == 0 || len(unread.Paths) != 1 || len(unread.Paths[0].Checks) != 1 {
					t.Error("an unread whole row still precedes the context")
				}
				for _, method := range []string{"for", "each"} {
					src := "import { test, expect" + imports + " } from 'vitest';\ntest." + method + "(externalRows)('runs', (" + param + ") => { if (!ctx) expect(1).toEqual(ctx) })"
					row := lowered(t, map[string]string{"rates.test." + ext: src})
					if actual(row).AlwaysTruthy() || len(row.Unknowns) == 0 || len(row.Paths) != 2 || len(row.Paths[0].Checks)+len(row.Paths[1].Checks) != 1 {
						t.Errorf("%s: the runner cannot supply the unread row", method)
					}
				}
				g := observe("each([[1, false]])")
				if len(g.Parameters) != 2 || actual(g) != g.Parameters[1].Value || actual(g).Raw != "false" || len(g.Paths) != 1 || len(g.Paths[0].Checks) != 0 {
					t.Error("the second operand must be the supplied false cell")
				}
			})
		}
	}
}

func TestArrayTableSecondPositionalOperandLowering(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			t.Parallel()
			r, err := readCore(map[string]string{
				"prod." + ext: "export function compute(n) { return n + 1 }",
				"pair.test." + ext: `import {test, expect} from 'vitest'
import {compute} from './prod'
test.each([[1, 2], [1, 9]])('pair', (x, y) => {
  expect(compute(x)).toBe(y)
})
`,
			})
			if err != nil {
				t.Fatal(err)
			}
			all := r.all()
			if len(all) != 2 {
				t.Fatalf("got %d lowered tests, want 2", len(all))
			}
			if all[0].Name == all[1].Name {
				t.Errorf("second-column-only change collided row identities: %q == %q", all[0].Name, all[1].Name)
			}
			want := [][2]string{{"1", "2"}, {"1", "9"}}
			for i, g := range all {
				if g.Failed() || len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 {
					t.Fatalf("row %d: failed=%t checks=%d", i, g.Failed(), len(g.Checks))
				}
				if slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool { return u.Extent == graph.DeclarationExtent }) {
					t.Errorf("row %d: valid table unexpectedly recorded DeclarationExtent unknown: %+v", i, g.Unknowns)
				}
				first := g.Checks[0].Operands[0]
				second := g.Checks[0].Operands[1]
				if first.Origin == nil || first.Origin.Name != "compute" || len(first.Origin.Arguments) != 1 || first.Origin.Arguments[0].Raw != want[i][0] {
					t.Errorf("row %d: first positional arg = %+v, want compute(%s)", i, first.Origin, want[i][0])
				}
				if second.Unknown || second.Raw != want[i][1] {
					t.Errorf("row %d: second positional operand = (kind=%q raw=%q unknown=%t), want %s", i, second.Kind, second.Raw, second.Unknown, want[i][1])
				}
			}
		})
	}
}

func TestArrayTableDeclarationGapExtentAtLowering(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			name, body string
		}{
			{"unknown-row", "test.each([[2], make()])('hidden', x => { expect(x).toBeGreaterThan(0) })"},
			{"variadic-param", "test.each([1])('rest', (...x) => { expect(x).toBeDefined() })"},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				g := lowered(t, map[string]string{
					"gap.test." + ext: "import {test, expect} from 'vitest'\nimport {make} from 'settings'\n" + tc.body + "\n",
				})
				if g.Failed() {
					t.Fatalf("unexpected lowering failure")
				}
				if len(g.Checks) != 1 {
					t.Fatalf("expected 1 retained body check, got %d", len(g.Checks))
				}
				hasDeclGap := slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool {
					return u.Extent == graph.DeclarationExtent && !u.MayExit && !u.Jumps
				})
				if !hasDeclGap {
					t.Errorf("expected non-exiting DeclarationExtent unknown at lowering boundary, got unknowns=%+v", g.Unknowns)
				}
				on, known := g.OnModeledPath(g.Checks[0])
				if !on || !known {
					t.Errorf("row-only declaration uncertainty must preserve OnModeledPath for retained check: on=%v known=%v unknowns=%+v", on, known, g.Unknowns)
				}
			})
		}

		// Control: an actual non-row declaration gap (external beforeEach hook)
		// marks DeclarationExtent with MayExit=true and disables OnModeledPath.
		t.Run(ext+"/body-control-loss-control", func(t *testing.T) {
			t.Parallel()
			g := lowered(t, map[string]string{
				"loss.test." + ext: "import {test, expect, beforeEach} from 'vitest'\nimport {make} from 'settings'\nbeforeEach(make)\ntest('loss', () => {\n  expect(1).toBe(1)\n})\n",
			})
			if len(g.Checks) != 1 {
				t.Fatalf("expected 1 retained check alongside external hook gap, got %d (unknowns=%+v)", len(g.Checks), g.Unknowns)
			}
			hasControlLoss := slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool {
				return u.Extent == graph.DeclarationExtent && (u.MayExit || u.Jumps)
			})
			if !hasControlLoss {
				t.Errorf("expected exiting/jumping DeclarationExtent unknown for external hook gap, got unknowns=%+v", g.Unknowns)
			}
			on, known := g.OnModeledPath(g.Checks[0])
			if on || known {
				t.Errorf("non-row declaration control loss must disable OnModeledPath: on=%v known=%v unknowns=%+v", on, known, g.Unknowns)
			}
		})
	}
}

func TestHeldRowArguments(t *testing.T) {
	plan := *pairPlan(t)
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			for _, method := range []string{"each", "for"} {
				for _, head := range []string{"test." + method + "([0,1])", "const run = test." + method + "([0,1]); run"} {
					src := "import {test,expect} from 'vitest'; " + head + "('present', n => { expect(n).toBeTruthy() })"
					files := map[string]string{"rates.test." + ext: src}
					got, detail, r := answer(plan, pair{Surface: ext, Rule: "T405"}, &pairCase{Expect: "clear", files: files})
					if got != "clear" || len(r.all()) != 2 {
						t.Fatalf("%s: expected two rows without a finding, got %s (%s)", head, got, detail)
					}
					for i, g := range r.all() {
						if len(g.Parameters) != 1 || len(g.Checks) != 1 || len(g.Checks[0].Operands) != 1 {
							t.Fatalf("%s: missing checked row %d", head, i)
						}
						cell := g.Parameters[0].Value
						if cell != g.Checks[0].Operands[0] || cell.Raw != []string{"0", "1"}[i] {
							t.Errorf("%s: wrong input to check %d", head, i)
						}
					}
				}
			}
		})
	}
}

func TestIndirectTableInputs(t *testing.T) {
	p := *pairPlan(t)
	const path = "test_rates.py"
	for _, tc := range []struct {
		option string
		direct bool
	}{
		{"", true}, {", False", true}, {", indirect=False", true},
		{", indirect=True", false}, {", ['x']", false},
		{", indirect=['x']", false}, {", indirect=('x',)", false},
		{", indirect=names", false}, {", indirect=load()", false},
	} {
		t.Run(tc.option, func(t *testing.T) {
			source := `import pytest
names = ['x']
@pytest.fixture
def x(request): return False
@pytest.fixture
def y(request): return request.param
@pytest.mark.parametrize('x,y', [(True,7), (True,8)]` + tc.option + `)
def test_x(x,y): assert x
@pytest.mark.parametrize('z',[1,2])
def test_peer(z): assert z == 1
`
			want, count := "unknown", 3
			if tc.direct {
				want, count = "clear", 4
			}
			files := map[string]string{path: source}
			got, detail, r := answer(p, pair{Surface: "py", Rule: "T405"}, &pairCase{Expect: want, files: files})
			if got != want || r == nil || len(r.tests[path]) != count {
				t.Fatalf("expected %s with %d cases, got %s (%s)", want, count, got, detail)
			}
			for i, g := range r.tests[path] {
				if len(g.Checks) != 1 || len(g.Checks[0].Operands) == 0 {
					t.Fatalf("%s lost its check", g.Name)
				}
				v := g.Checks[0].Operands[0]
				if i >= count-2 {
					if len(g.Parameters) != 1 || v.Raw != []string{"1", "2"}[i-count+2] {
						t.Errorf("%s lost its independent input", g.Name)
					}
				} else if tc.direct {
					if len(g.Parameters) != 2 || v.Kind != "bool" || v.Raw != "true" {
						t.Errorf("%s lost direct bindings", g.Name)
					}
				} else if len(g.Parameters) != 0 || v.Kind == "bool" || len(g.Unknowns) == 0 {
					t.Errorf("%s fixture result was treated as a direct cell", g.Name)
				}
			}
		})
	}
}

func TestUnreadRowInputs(t *testing.T) {
	const head = `import pytest
from service import load, columns
@pytest.fixture
def db(request): return request.param
@pytest.fixture
def mode(): return "fast"
@pytest.fixture
def other(): return "real"
@pytest.fixture(autouse=True)
def setup(mode): assert mode
`
	opaque := lowered(t, python(head+"@pytest.mark.parametrize(columns(), [7])\ndef test_read(other): assert other == 'real'\n"))
	if opaque.RowKind != graph.UnidentifiedRows || len(opaque.Checks) != 1 || len(opaque.Checks[0].Operands) != 2 || opaque.Checks[0].Operands[0].Raw == `"real"` {
		t.Fatal("unknown names may replace either the setup or the fixture used by the body")
	}
	for _, tc := range []struct {
		mark string
		mode bool
	}{
		{"@pytest.mark.parametrize('db,mode', [('a','')], indirect=['db'])", false},
		{"@pytest.mark.parametrize(argnames=('db','mode'), argvalues=load())", false},
		{"@pytest.mark.parametrize('db', load())\n@pytest.mark.parametrize('mode', [''])", false},
		{"@pytest.mark.parametrize('db', load())", true},
	} {
		t.Run(tc.mark, func(t *testing.T) {
			g := lowered(t, python(head+tc.mark+"\ndef test_read(db,mode,other): assert other == 'real'\n"))
			if g.RowKind != graph.UnidentifiedRows || len(g.Unknowns) == 0 || len(g.Checks) != 2 ||
				len(g.Checks[0].Operands) != 1 || len(g.Checks[1].Operands) != 2 {
				t.Fatal("expected the setup and body checks with unresolved rows")
			}
			mode, other := g.Checks[0].Operands[0], g.Checks[1].Operands[0]
			if (mode.Raw == `"fast"`) != tc.mode || !tc.mode && mode.AlwaysTruthy() {
				t.Errorf("wrong source for the setup argument: %s %s", mode.Kind, mode.Raw)
			}
			if other.Raw != `"real"` {
				t.Errorf("wrong source for the body argument: %s %s", other.Kind, other.Raw)
			}
		})
	}
}

func TestRowsOutsideCallback(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, body := range []string{
			"for (const n of load()) { test('a', ctx => { if(ctx) expect(ctx).toBeTruthy() }) }",
			"describe.each(load())('group', n => { test('a', ctx => { if(ctx) expect(ctx).toBeTruthy() }) })",
		} {
			g := lowered(t, map[string]string{"rate.test." + ext: "import {test,describe,expect} from 'vitest'; " + body})
			if g.RowKind != graph.UnidentifiedRows || len(g.Unknowns) == 0 || len(g.Checks) != 1 ||
				len(g.Checks[0].Operands) == 0 || !g.Checks[0].Operands[0].TruthByConstruction() {
				t.Errorf("%s %s: outer rows displaced the test context", ext, body)
			}
		}
	}
}

func TestRowProviderSetup(t *testing.T) {
	for _, request := range []struct{ how, fixture, ask string }{
		{"automatic", "(autouse=True)", ""}, {"requested", "", "@pytest.mark.usefixtures('mode')\n"},
	} {
		head := "import pytest\nfrom service import ready, columns\n@pytest.fixture" + request.fixture + "\ndef mode():\n    assert ready()\n    return 3\n" + request.ask
		t.Run(request.how+"/unknown", func(t *testing.T) {
			g := lowered(t, python(head+"@pytest.mark.parametrize(columns(), [7])\ndef test_mode(tmp_path): assert tmp_path == 7\n"))
			if g.RowKind != graph.UnidentifiedRows || len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 || g.Checks[0].Operands[0].Raw == "7" {
				t.Fatal("unknown names must not imply setup ran or supplied a cell")
			}
			for _, u := range g.Unknowns {
				at := u.Site.Line == 3 || u.Site.Line == 4
				if request.ask != "" {
					at = u.Site.Line == 7
				}
				if at && u.Extent == graph.DeclarationExtent && u.MayCheck && u.MayExit && u.Reason != "" {
					return
				}
			}
			t.Error("missing possible setup check and exit at the fixture or its request")
		})
		for _, tc := range []struct {
			name, column string
			checks       int
		}{
			{"replaced", "mode", 1}, {"independent", "level", 2},
		} {
			t.Run(request.how+"/"+tc.name, func(t *testing.T) {
				g := lowered(t, python(head+"@pytest.mark.parametrize('"+tc.column+"', [7])\ndef test_mode("+tc.column+"): assert "+tc.column+" == 7\n"))
				if len(g.Parameters) != 1 || len(g.Checks) != tc.checks {
					t.Fatalf("expected one cell and %d checks, got %d cells and %d checks", tc.checks, len(g.Parameters), len(g.Checks))
				}
				check := g.Checks[tc.checks-1]
				if len(check.Operands) != 2 || check.Operands[0] != g.Parameters[0].Value || check.Operands[0].Raw != "7" {
					t.Error("the table must supply the checked input")
				}
			})
		}
	}
}

func TestRowProviderEffects(t *testing.T) {
	const before = `import pytest
from service import columns, cases
@pytest.fixture
def db(request):
    if not request.param:
        pytest.skip()
    return request.param
`
	for _, tc := range []struct {
		table string
		setup bool
	}{
		{"'db', cases()", false},
		{"'db', cases(), indirect=True", true},
		{"'db', cases(), indirect=['db']", true},
		{"columns(), cases()", true},
	} {
		t.Run(tc.table, func(t *testing.T) {
			g := lowered(t, python(before+"@pytest.mark.parametrize("+tc.table+")\ndef test_db(db): assert db\n"))
			if g.RowKind != graph.UnidentifiedRows || len(g.Checks) != 1 {
				t.Fatal("unread rows must retain the body check")
			}
			var open, exits bool
			for _, u := range g.Unknowns {
				if u.Site.Line == 8 && u.Extent == graph.DeclarationExtent && u.Reason != "" && u.MayCheck {
					open = true
					exits = exits || u.MayExit
				}
			}
			if !open || exits != tc.setup {
				t.Errorf("at table: unresolved=%t, possible exit=%t, want setup=%t", open, exits, tc.setup)
			}
		})
	}
}
