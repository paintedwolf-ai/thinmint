package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRC08WitnessCausesAndTextOutput(t *testing.T) {
	t.Parallel()
	t.Run("truth of a pending call and its consumption", func(t *testing.T) {
		t.Parallel()
		r := lossScan(t, nil, map[string]string{
			"app.py": "async def fetch_total(x):\n    if x < 0: raise ValueError()\n    return x + 1\n",
			"test_app.py": `from app import fetch_total
import pytest

def test_coro():
    assert fetch_total(1)

@pytest.mark.asyncio
async def test_later():
    pending = fetch_total(1)
    assert pending
    assert await pending == 2

@pytest.mark.asyncio
async def test_already_used():
    pending = fetch_total(-1)
    with pytest.raises(ValueError):
        await pending
    assert pending

@pytest.mark.asyncio
async def test_relayed():
    pending = fetch_total(-1)
    def relay():
        return pending
    with pytest.raises(ValueError):
        await relay()
    assert pending

@pytest.mark.asyncio
async def test_result():
    assert await fetch_total(1)
`,
		})
		want := map[string]bool{"test_coro": true, "test_later": true, "test_already_used": true, "test_relayed": true}
		for _, g := range r.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID != "T405" {
					continue
				}
				if !want[g.Test] || f.Witness == nil || f.Witness.Cause != "async_handle" {
					t.Fatalf("%s: unexpected constant %+v", g.Test, f.Witness)
				}
				if f.AdviceVariant != "async_handle" || f.Witness.CallName != "fetch_total" {
					t.Fatalf("%s: advice %q, evidence %+v", g.Test, f.AdviceVariant, f.Witness)
				}
				delete(want, g.Test)
			}
		}
		if len(want) != 0 || r.Run.Tests != 5 {
			t.Fatalf("tests=%d, missing %v", r.Run.Tests, want)
		}
	})

	t.Run("T703 length-only check shows concrete alternative", func(t *testing.T) {
		t.Parallel()
		r := lossScan(t, nil, map[string]string{
			"app.py":      "def normalize(xs):\n    return [x for x in xs]\n",
			"test_app.py": "from app import normalize\n\ndef test_len():\n    assert len(normalize(['B', 'a'])) == 2\n",
		})
		if !hasRule(r, "T703") {
			t.Fatalf("expected T703, got groups=%d", len(r.Groups))
		}
		var found bool
		for _, g := range r.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T703" && f.Witness != nil && strings.Contains(f.Witness.Value, `["", ""]`) {
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("expected T703 witness to include [\"\", \"\"], got %+v", r.Groups)
		}
	})

	t.Run("default text gives the risk unless the witness has specific assumptions", func(t *testing.T) {
		t.Parallel()
		r := lossScan(t, nil, map[string]string{
			"app.py":      "def compute(x):\n    return x + 1\n",
			"test_app.py": "from app import compute\n\ndef test_total():\n    total = compute(1)\n    return\n    assert total == 2\n",
		})
		if len(r.Groups) != 1 || len(r.Groups[0].Findings) != 1 {
			t.Fatalf("expected a single finding: %+v", r.Groups)
		}
		f := r.Groups[0].Findings[0]
		if f.Witness == nil || f.Witness.Assumptions != "" || f.Rule.Risk == "" {
			t.Fatalf("expected a risk without additional assumptions: %+v", f)
		}
		check := func(want, omit string) {
			t.Helper()
			var buf bytes.Buffer
			writeText(&buf, r, false, nil)
			if out := buf.String(); !strings.Contains(out, want) || strings.Contains(out, omit) {
				t.Fatalf("expected %q without %q in %s", want, omit, out)
			}
		}
		const assumption = "The input is a positive integer."
		check(f.Rule.Risk, assumption)
		f.Witness.Assumptions = assumption
		check(f.Witness.Assumptions, f.Rule.Risk)
	})
}

func TestTruthByConstruction(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			t.Parallel()
			r := lossScan(t, nil, map[string]string{
				"api." + ext: `export default async function load(n = 0) { return n }
export async function factory() { return load }
export function* keys() { yield 1 }
export function size() { return 1 }
export class Box {}
export class Broken { constructor() { throw new Error() } }`,
				"api.test." + ext: `import {test, expect} from 'vitest';
import load, * as api from './api';
test('alias', () => { const entry = load; expect(entry).toBeTruthy() });
test('member', () => { expect(api.size).toBeTruthy() });
test('result', async () => { expect(await api.factory()).toBeTruthy() });
test('local', () => { const entry = () => false; expect(entry).toBeTruthy() });
test('pending', () => { const value = load(api.size()); expect(value).toBeTruthy() });
test('constructed', () => { expect(new api.Box()).toBeTruthy() });
test('iterator', () => { expect(api.keys()).toBeTruthy() });
test('broken', () => { expect(new api.Broken()).toBeTruthy() });`,
			})
			want := map[string]string{"alias": "", "member": "", "result": "", "local": "default", "pending": "async_handle", "constructed": "default", "iterator": "default", "broken": ""}
			if len(r.Diagnostics) != len(want) {
				t.Fatalf("discovery: %+v", r.Diagnostics)
			}
			for _, d := range r.Diagnostics {
				if _, ok := want[d.Test]; !ok || d.Checks != 1 || d.Skipped {
					t.Fatalf("missing assertion: %+v", d)
				}
			}
			for _, g := range r.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == "T405" {
						if want[g.Test] == "" || f.AdviceVariant != want[g.Test] || f.Witness == nil {
							t.Fatalf("%s: unexpected constant evidence %+v", g.Test, f)
						}
						delete(want, g.Test)
					}
				}
			}
			for name, advice := range want {
				if advice != "" {
					t.Errorf("%s: missing constant", name)
				}
			}
		})
	}
}

func TestHandlerTruthProtection(t *testing.T) {
	t.Parallel()
	r := lossScan(t, nil, map[string]string{
		"api.py": "def size(): return 1\nasync def fetch(x): return x\n",
		"test_api.py": `from api import fetch, size

def test_export():
    try:
        assert False
    except AssertionError:
        assert fetch

def test_handle():
    try:
        assert False
    except AssertionError:
        assert fetch(size())
`,
	})
	seen := map[string]bool{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T405" || f.Rule.ID == "T624" {
				if g.Test != "test_handle" {
					t.Errorf("misclassified export: %+v", f)
				}
				seen[f.Rule.ID] = true
			}
		}
	}
	if len(r.Diagnostics) != 2 || len(seen) != 2 {
		t.Fatalf("checks %+v, reported %v", r.Diagnostics, seen)
	}
}
