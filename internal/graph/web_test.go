package graph

import (
	"slices"
	"testing"
)

func TestTapeCallbackRoles(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		path := "suite.test." + ext
		for _, importer := range []string{"const run=require('tape');", "import run from 'tape';"} {
			x := one(t, path, importer+`const suite=run; suite('roles', handle=>{
     const check=handle; check.plan(5)
     const value=read()
     check.equal(value,1,'message')
     handle.deepEqual(value,list,'diagnostic')
     check.ok(value,'message')
     check.notOk(value.error,'message')
     check.throws(()=>lookup(),TypeError,'diagnostic')
   })`)
			if x.Framework != "tape" || x.Incomplete() || len(x.Checks) != 5 {
				t.Fatalf("%s: %+v", path, x)
			}
			for i, kind := range []string{"equal", "equal", "truthy", "falsy", "throws"} {
				c := x.Checks[i]
				if c.Kind != kind || len(c.Operands) != []int{2, 2, 1, 1, 2}[i] {
					t.Errorf("%s: %+v", path, c)
				}
				if i < 4 && !depends(c.Operands[0], x.Checks[0].Operands[0]) {
					t.Errorf("lost dependency %s: %+v", path, c)
				}
			}
		}
		for _, tt := range []struct {
			body       string
			checks     int
			incomplete bool
		}{
			{"a.equal(1,2);a.end()", 1, false},
			{"a.plan(2);a.ok(1)", 1, true},
			{"a.plan(1)", 0, true},
			{"a.plan(1);expect(x).toBe(1)", 1, true},
			{"{const {a}=fake();a.ok(1)}a.end()", 0, true},
			{"a.end()", 0, false},
			{"a=fake();a.ok(1);a.end()", 0, true},
			{"{const a=fake();a.ok(1)}a.end()", 0, true},
			{"later(()=>a.ok(1));a.end()", 0, true},
		} {
			x := one(t, path, "const run=require('tape');run('test',a=>{"+tt.body+"})")
			if len(x.Checks) != tt.checks || x.Incomplete() != tt.incomplete {
				t.Errorf("%s %s: %+v", path, tt.body, x)
			}
		}
	}
}

func TestSettledMatcher(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		path := "suite.test." + ext
		for _, tt := range []struct{ stmt, exit, kind string }{
			{"return check(p).rejects.toThrow(TypeError)", "rejects", "throws"},
			{"await check(p).resolves.toEqual(1)", "resolves", "equal"},
			{"return await check(p).resolves.not.toBe(1)", "resolves", "not_equal"},
			{"check(p).rejects.toThrow()", "", ""},
			{"const ignored=check(p).resolves.toEqual(1)", "", ""},
			{"const check=other;check(p).toEqual(1)", "", ""},
			{"check(p).toMatchCustom()", "", "condition"},
		} {
			x := one(t, path, "import {expect as check} from 'vitest'; it('async',async()=>{const p=fetchValue();"+tt.stmt+"})")
			if tt.exit == "" {
				if !x.Incomplete() || tt.kind == "" && len(x.Checks) != 0 {
					t.Errorf("%s %s: %+v", path, tt.stmt, x)
				}
				continue
			}
			if len(x.Checks) != 1 || x.Incomplete() {
				t.Fatalf("%s %s: %+v", path, tt.stmt, x)
			}
			c := x.Checks[0]
			if c.Kind != tt.kind || c.Operands[0].Name != tt.exit || !depends(c.Operands[0], x.Operations[0].Results[0]) {
				t.Errorf("%s %s: %+v", path, tt.stmt, c)
			}
		}
		x := one(t, path, `import {expect as verify} from "@jest/globals";
   it('x',async()=>{const check=verify; const item=await read(); check(item.name).toEqual('x')})`)
		if len(x.Checks) != 1 || x.Incomplete() || !depends(x.Checks[0].Operands[0], x.Operations[0].Results[0]) {
			t.Errorf("%s: %+v", path, x)
		}
	}
}

func TestRenderedBinding(t *testing.T) {
	prefix := `import {render as mount, screen as dom} from "@testing-library/react";`
	x := one(t, "suite.test.tsx", prefix+`it('view',()=>{
   mount(<List/>)
   const rows=dom.getAllByRole('row')
   expect(rows).toHaveLength(2)
   expect(rows[0].textContent).toBe('first')
 })`)
	if x.Incomplete() || len(x.Checks) != 2 || len(x.Operations) < 2 {
		t.Fatal(x)
	}
	count, payload := x.Checks[0], x.Checks[1]
	if count.Kind != "length" || payload.Kind != "equal" || payload.Operands[0].Name != "textContent" || !depends(payload.Operands[0], count.Operands[0]) || !depends(count.Operands[0], x.Operations[0].Results[0]) {
		t.Fatal(count, payload)
	}
	y := one(t, "suite.test.tsx", prefix+`it('view',()=>{const view=mount(<List/>);view.rerender(<Other/>);expect(view.getAllByRole('row')).toHaveLength(2)})`)
	z := one(t, "suite.test.tsx", prefix+`it('view',()=>{mount(<List/>);mount(<Other/>);expect(dom.getAllByRole('row')).toHaveLength(2)})`)
	if !z.Incomplete() {
		t.Fatal(z)
	}
	if !y.Incomplete() {
		t.Fatal(y)
	}
}

func TestWebSuiteHookScope(t *testing.T) {
	xs := tests(t, map[string]string{"a.test.js": `describe("a",()=>{it("inside",()=>{expect(1).toBe(1)});beforeEach(()=>setup())});
 describe("b",()=>{it("other",()=>{expect(1).toBe(1)})})`})
	if len(xs) != 2 {
		t.Fatal(xs)
	}
	for _, x := range xs {
		if slices.Contains(x.Reasons, "fixture hook") != (x.Name == "inside") {
			t.Fatal(x)
		}
	}
}
