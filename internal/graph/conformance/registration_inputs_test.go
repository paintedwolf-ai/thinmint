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
