package conformance_test

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestRegistrationInputs(t *testing.T) {
	beforeSetup := func(t *testing.T, g *graph.Test, literal bool) {
		t.Helper()
		if g.Failed() || len(g.Parameters) != 1 || len(g.Checks) != 2 || len(g.Checks[0].Operands) != 2 || len(g.Checks[1].Operands) != 2 {
			t.Fatalf("expected the row followed by a fresh read: %+v", g)
		}
		held, live := g.Parameters[0].Value, g.Checks[1].Operands[0]
		if g.Checks[0].Operands[0] != held || held == live || held.Kind == "number" && held.Raw != "3" {
			t.Errorf("setup replaced the registered input: held=%+v, live=%+v", held, live)
		}
		if live.Unknown || live.Kind != "number" || live.Raw != "5" {
			t.Errorf("body missed the setup write: %+v", live)
		}
		if literal && (held.Unknown || held.Kind != "number" || held.Raw != "3") {
			t.Errorf("lost the literal: %+v", held)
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
					if got == g.Checks[1].Operands[0] || got.Kind == "number" && got.Raw != "3" {
						t.Errorf("a later statement replaced the input: %+v", got)
					}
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
			if expr == "7" {
				if input.Unknown || input.Raw != "7" {
					t.Errorf("literal lost: %+v", input)
				}
				continue
			}
			for _, op := range g.Operations {
				if op.Name == "rates.read" {
					t.Error("registration invoked the input as a test operation")
				}
			}
			if !input.Unknown || g.Checks[0].Operands[0] != input {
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
