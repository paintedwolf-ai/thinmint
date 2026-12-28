package conformance_test

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func checkRetainedNumericScalar(t *testing.T, held, live *graph.Value, wantRaw string, literal bool) {
	t.Helper()
	if held == live {
		t.Errorf("setup replaced the registered input: held=%+v, live=%+v", held, live)
	}
	if literal {
		if held.Unknown || held.Kind != "number" || held.Raw != wantRaw {
			t.Errorf("lost the literal: %+v", held)
		}
		return
	}
	if !held.Unknown && held.Kind != "id" && held.Kind != "member" && (held.Kind != "number" || held.Raw != wantRaw) {
		t.Errorf("conflicting known retained scalar: held=%+v, want numeric %s", held, wantRaw)
	}
}

func TestRegistrationInputs(t *testing.T) {
	beforeSetup := func(t *testing.T, g *graph.Test, literal bool) {
		t.Helper()
		if g.Failed() || len(g.Parameters) != 1 || len(g.Checks) != 2 || len(g.Checks[0].Operands) != 2 || len(g.Checks[1].Operands) != 2 {
			t.Fatalf("expected the row followed by a fresh read: %+v", g)
		}
		held, live := g.Parameters[0].Value, g.Checks[1].Operands[0]
		if g.Checks[0].Operands[0] != held {
			t.Errorf("check did not observe registered input: got=%+v, held=%+v", g.Checks[0].Operands[0], held)
		}
		checkRetainedNumericScalar(t, held, live, "3", literal)
		if live.Unknown || live.Kind != "number" || live.Raw != "5" {
			t.Errorf("body missed the setup write: %+v", live)
		}
	}
	for _, head := range []string{"@patch('rates.LIMIT',5)\n", "@pytest.fixture(autouse=True)\ndef setup(monkeypatch): monkeypatch.setattr(rates,'LIMIT',5)\n"} {
		for _, cell := range []string{"rates.LIMIT", "3"} {
			src := "import pytest, rates\nfrom unittest.mock import patch\n" + head + "@pytest.mark.parametrize('limit',[" + cell + "])\ndef test_limit(limit):\n    assert limit == 3\n    assert rates.LIMIT == 5\n"
			beforeSetup(t, lowered(t, map[string]string{"rates.py": "LIMIT = 3\n", "test_rates.py": src}), cell == "3")
		}
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			for _, cell := range []string{"rate", "3"} {
				src := "import {it,expect,beforeEach} from 'vitest';let rate=3;beforeEach(()=>{rate=5});it.each([[" + cell + "]])('given',got=>{expect(got).toBe(3);expect(rate).toBe(5)})"
				beforeSetup(t, lowered(t, map[string]string{"rates.test." + ext: src}), cell == "3")
			}
		})
	}
}

func TestRegistrationCallAndMutation(t *testing.T) {
	const setup = "import pytest, rates\n"
	files := func(src string) map[string]string {
		return map[string]string{"rates.py": "box = [3]\ndef read(): return 3\n", "test_rates.py": setup + src}
	}
	g := lowered(t, files("@pytest.mark.parametrize('limit',[rates.read()])\ndef test_limit(limit):\n    assert limit == rates.read()\n"))
	if g.Failed() || len(g.Parameters) != 1 || len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 || len(g.Operations) != 1 {
		t.Fatalf("only the body call should run: %+v", g)
	}
	checked := g.Checks[0].Operands
	if !g.Parameters[0].Value.Unknown || checked[0] != g.Parameters[0].Value || checked[1].Origin != g.Operations[0] || g.Operations[0].Name != "rates.read" || g.Operations[0].Line != 4 {
		t.Fatalf("wrong call attributed to the test: %+v", checked)
	}
	g = lowered(t, files("@pytest.fixture(autouse=True)\ndef setup(): rates.box[0] = 5\n@pytest.mark.parametrize('box',[rates.box])\ndef test_limit(box):\n    assert box[0] == 5\n"))
	if g.Failed() || len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 {
		t.Fatalf("missing check through the saved reference: %+v", g)
	}
	if v := g.Checks[0].Operands[0]; v.Unknown || v.Kind != "number" || v.Raw != "5" {
		t.Fatalf("setup changed the contents of the same object: %+v", v)
	}
}

func TestRegistrationDuringFileSetup(t *testing.T) {
	const start = "import pytest\nrate=3\nbox=[3]\ndef enabled(): return True\n"
	const write = "if not enabled():\n    pytest.skip('off', allow_module_level=True)\nelse:\n    rate=5\n    box[0]=5\n"
	const test = "@pytest.mark.parametrize('saved,items',[(rate,box)])\ndef test_rate(saved,items):\n    assert saved > 0\n    assert rate == 5\n    assert items[0] == 5\n"
	for name, src := range map[string]string{"before": start + write + test, "after": start + test + write} {
		t.Run(name, func(t *testing.T) {
			g := lowered(t, python(src))
			if g.Failed() || len(g.Checks) != 3 {
				t.Fatalf("expected three comparisons: %+v", g)
			}
			for i, c := range g.Checks {
				if len(c.Operands) != 2 {
					t.Fatalf("missing comparison operands at %d", i)
				}
				got := c.Operands[0]
				if i == 0 && name == "after" {
					checkRetainedNumericScalar(t, got, g.Checks[1].Operands[0], "3", false)
				} else if got.Kind != "number" || got.Unknown || got.Raw != "5" {
					t.Errorf("missing file write for operand %d: %+v", i, got)
				}
			}
		})
	}
}

func TestRegistrationArgumentExposure(t *testing.T) {
	const start = "import pytest\nbox=[3]\nother=[3]\ndef mutate(b): b[0]=5; return 1\ndef use(f):return f()\n"
	for expr, want := range map[string]bool{"mutate(box)": true, "use(lambda: mutate(box))": true, "lambda x=mutate(box): x": true, "mutate(other)": false, "lambda: mutate(box)": false} {
		t.Run(expr, func(t *testing.T) {
			g := lowered(t, python(start+"@pytest.mark.parametrize('box,value',[(box,"+expr+")])\ndef test_limit(box,value):\n    assert box[0] > 0\n    assert value is not None\n"))
			if g.Failed() || len(g.Parameters) != 2 || len(g.Operations) != 0 || len(g.Checks) != 2 {
				t.Fatalf("unexpected registration effects: %+v", g)
			}
			exposed := false
			for _, u := range g.Unknowns {
				if u.MayCheck || u.MayExit {
					t.Fatalf("registration changed test control flow: %+v", u)
				}
				for _, v := range u.Reach {
					exposed = exposed || v == g.Parameters[0].Value
				}
			}
			if exposed != want {
				t.Errorf("registration reaches box = %t, want %t", exposed, want)
			}
		})
	}
}

func TestRegistrationInsideFileSetup(t *testing.T) {
	const start = "import pytest, rates\ndef enabled(): return True\nif not enabled():\n    pytest.skip('off', allow_module_level=True)\nelse:\n    rate=3\n"
	const branch = "if not enabled():\n    pytest.skip('off', allow_module_level=True)\nelse:\n"
	const write = "    rate=5\n"
	for _, expr := range []string{"rate", "rates.read()", "7"} {
		for _, after := range []bool{false, true} {
			reg := "    @pytest.mark.parametrize('saved',[" + expr + "])\n    def test_rate(saved):\n        assert saved > 0\n"
			block := write + reg
			if after {
				block = reg + write
			}
			g := lowered(t, map[string]string{"rates.py": "def read(): return 3\n", "test_rates.py": start + branch + block})
			if g.Failed() || len(g.Parameters) != 1 || len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 {
				t.Fatalf("%s, write after %t: missing row or check", expr, after)
			}
			input := g.Parameters[0].Value
			for _, op := range g.Operations {
				if op.Name == "rates.read" {
					t.Error("registration invoked the input as a test operation")
				}
			}
			if g.Checks[0].Operands[0] != input {
				t.Errorf("%s, write after %t: check missed registered input: %+v", expr, after, input)
			}
			if expr == "7" {
				if input.Unknown || input.Kind != "number" || input.Raw != "7" {
					t.Errorf("literal lost: %+v", input)
				}
				continue
			}
			if !input.Unknown {
				t.Errorf("%s, write after %t: used an unproved input: %+v", expr, after, input)
			}
			uncertain := false
			for _, u := range g.Unknowns {
				if u.Site.Line == 7 && u.Jumps && u.MayExit {
					uncertain = true
				}
			}
			if !uncertain {
				t.Errorf("%s: omitted possible module skip", expr)
			}
		}
	}
}

func TestRegistrationRowEligibility(t *testing.T) {
	const start = "import pytest, vendorlib\n@pytest.mark.parametrize('a', ["
	const end = "])\n@pytest.mark.parametrize('b', [2])\ndef test_pair(a,b): assert a == b\n"
	for _, c := range []struct {
		item    string
		maySkip bool
	}{
		{"pytest.param(1, marks=pytest.mark.skip)", true},
		{"pytest.param(vendorlib.value())", false},
		{"vendorlib.value()", false},
	} {
		r, err := readCore(python(start + c.item + ", 3" + end))
		if err != nil {
			t.Fatal(err)
		}
		rows := r.all()
		if len(rows) != 2 {
			t.Fatalf("%s: got %d rows", c.item, len(rows))
		}
		for i, row := range rows {
			if row.Failed() || row.Skipped || len(row.Checks) != 1 || len(row.Operations) != 0 || len(row.Parameters) != 2 {
				t.Fatalf("%s row %d: expected only the body check: %+v", c.item, i, row)
			}
			if row.MaySkip != (i == 0 && c.maySkip) {
				t.Errorf("%s row %d: unexpected skip uncertainty %t", c.item, i, row.MaySkip)
			}
			if row.Parameters[0].Value.Unknown != (i == 0) {
				t.Errorf("%s row %d: wrong input certainty", c.item, i)
			}
		}
	}
}

func TestSiblingRowRegistrationExposure(t *testing.T) {
	t.Parallel()
	const start = "import pytest\nbox=[3]\nother=[3]\ndef mutate(b): b[0]=5; return 1\n"
	boxExposed := func(t *testing.T, g *graph.Test) bool {
		t.Helper()
		if g.Failed() || len(g.Operations) != 0 || len(g.Parameters) < 2 || len(g.Checks) != 2 {
			t.Fatalf("unexpected operations or shape: ops=%d params=%d checks=%d", len(g.Operations), len(g.Parameters), len(g.Checks))
		}
		exposed := false
		for _, u := range g.Unknowns {
			if u.MayCheck || u.MayExit {
				t.Fatalf("registration changed test control flow: %+v", u)
			}
			for _, v := range u.Reach {
				if v == g.Parameters[0].Value {
					exposed = true
				}
			}
		}
		return exposed
	}

	for _, tc := range []struct {
		name     string
		rows     string
		boxIndex int
		want     bool
	}{
		{"box_then_mutate_box", "[(box, 1), (other, mutate(box))]", 0, true},
		{"mutate_box_then_box", "[(other, mutate(box)), (box, 1)]", 1, true},
		{"box_then_mutate_other", "[(box, 1), (other, mutate(other))]", 0, false},
		{"mutate_other_then_box", "[(other, mutate(other)), (box, 1)]", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := start + "@pytest.mark.parametrize('box,value'," + tc.rows + ")\ndef test_limit(box,value):\n    assert box[0] > 0\n    assert value is not None\n"
			r, err := readCore(python(src))
			if err != nil {
				t.Fatal(err)
			}
			all := r.all()
			if len(all) != 2 {
				t.Fatalf("got %d rows, want 2", len(all))
			}
			if got := boxExposed(t, all[tc.boxIndex]); got != tc.want {
				t.Errorf("box row exposure = %t, want %t", got, tc.want)
			}
		})
	}

	t.Run("alias_in_sibling_row", func(t *testing.T) {
		t.Parallel()
		src := start +
			"def enabled(): return True\n" +
			"if not enabled():\n    pytest.skip('off', allow_module_level=True)\n" +
			"else:\n    alias = box\n" +
			"@pytest.mark.parametrize('box,value',[(box, 1), (other, mutate(alias))])\n" +
			"def test_limit(box,value):\n    assert box[0] > 0\n    assert value is not None\n"
		r, err := readCore(python(src))
		if err != nil {
			t.Fatal(err)
		}
		all := r.all()
		if len(all) != 2 {
			t.Fatalf("got %d rows, want 2", len(all))
		}
		for _, op := range all[0].Operations {
			if op.Name == "mutate" {
				t.Fatalf("registration fabricated mutate test operation: %+v", op)
			}
		}
		exposed := false
		for _, u := range all[0].Unknowns {
			if u.Extent == graph.VariableExtent {
				if u.MayCheck || u.MayExit {
					t.Fatalf("sibling registration changed test control flow: %+v", u)
				}
				for _, v := range u.Reach {
					if v == all[0].Parameters[0].Value {
						exposed = true
					}
				}
			}
		}
		if !exposed {
			t.Errorf("expected aliased sibling mutation to expose box")
		}
	})

	t.Run("cartesian_deduplicates_nonpure_site", func(t *testing.T) {
		t.Parallel()
		src := start +
			"@pytest.mark.parametrize('tag',[1, 2, 3])\n" +
			"@pytest.mark.parametrize('box,value',[(box, 1), (other, mutate(box))])\n" +
			"def test_limit(tag,box,value):\n    assert box[0] > 0\n    assert value is not None\n"
		r, err := readCore(python(src))
		if err != nil {
			t.Fatal(err)
		}
		all := r.all()
		if len(all) != 6 {
			t.Fatalf("got %d rows, want 6", len(all))
		}
		// Rows 0, 2, 4 are the (box, 1) rows across tags 1, 2, 3.
		for _, idx := range []int{0, 2, 4} {
			g := all[idx]
			if len(g.Operations) != 0 || len(g.Unknowns) != 1 {
				t.Errorf("row %d: ops=%d unknowns=%d, want ops=0 unknowns=1 (deduplicated)", idx, len(g.Operations), len(g.Unknowns))
			}
		}
	})

	t.Run("many_distinct_sites_order_independent", func(t *testing.T) {
		t.Parallel()
		const extra = "def noop(): return 1\n"
		for _, mutateFirst := range []bool{true, false} {
			var rows []string
			if mutateFirst {
				rows = append(rows, "(other, mutate(box))")
			}
			rows = append(rows, "(box, 1)")
			for range 65 {
				rows = append(rows, "(other, noop())")
			}
			if !mutateFirst {
				rows = append(rows, "(other, mutate(box))")
			}
			src := start + extra +
				"@pytest.mark.parametrize('box,value',[" + strings.Join(rows, ", ") + "])\n" +
				"def test_limit(box,value):\n    assert box[0] > 0\n    assert value is not None\n"
			r, err := readCore(python(src))
			if err != nil {
				t.Fatal(err)
			}
			boxIdx := 0
			if mutateFirst {
				boxIdx = 1
			}
			g := r.all()[boxIdx]
			if !boxExposed(t, g) && !g.Cost.Unread {
				t.Errorf("mutateFirst=%t: expected box exposure or explicit budget uncertainty across 66 distinct sites", mutateFirst)
			}
		}
	})
}
