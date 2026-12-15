package graph

import (
	"slices"
	"sync"
	"testing"
)

func TestTransfersAcrossAdapters(t *testing.T) {
	for path, src := range map[string]string{
		"a_test.go": `package p
func pick(x,y int) int { alias:=x; return alias }
func add(x,y int) int { return x+y }
func TestX(t *testing.T){if pick(1,2)!=add(3,4){t.Fatal()}}`,
		"test_a.py":  "def pick(x,y):\n    alias=x\n    return alias\ndef add(x,y):\n    return x+y\ndef test_x():\n    assert pick(1,2)==add(3,4)",
		"a.test.js":  `function pick(x,y){ const alias=x; return alias } const add=(x,y)=>x+y; test('x',()=>{expect(pick(1,2)).toBe(add(3,4))})`,
		"a.test.ts":  `function pick(x:number,y:number){ return x } function add(x:number,y:number){return x+y} test('x',()=>{expect(pick(1,2)).toBe(add(3,4))})`,
		"a.test.tsx": `function pick(x,y){ return x } function add(x,y){return x+y} test('x',()=>{expect(pick(1,2)).toBe(add(3,4))})`,
		"a.rs":       `fn pick(x:i32,y:i32)->i32{let alias=x;alias} fn add(x:i32,y:i32)->i32{x+y} #[test] fn x(){assert_eq!(pick(1,2),add(3,4));}`,
	} {
		t.Run(path, func(t *testing.T) {
			test := one(t, path, src)
			if len(test.Operations) != 2 {
				t.Fatalf("operations=%v", test.Operations)
			}
			for idx, op := range test.Operations {
				if op.Summary == nil || !op.Summary.Complete || len(op.Summary.Outputs) != 1 {
					t.Fatalf("%s: summary=%+v", op.Name, op.Summary)
				}
				output := op.Summary.Outputs[0]
				if output.Result != op.Results[0] || !output.Complete || !slices.Equal(output.Inputs, op.Arguments[:idx+1]) {
					t.Errorf("%s: %+v", op.Name, output)
				}
				if idx == 0 && output.Identity != op.Arguments[0] || idx == 1 && output.Identity != nil {
					t.Errorf("%s: wrong passthrough %+v", op.Name, output)
				}
			}
		})
	}
}

func TestGuardedTransfer(t *testing.T) {
	for path, src := range map[string]string{
		"lib.go": "package p\nfunc choose(ok bool,x,y int)int{if ok{return x};return y}",
		"lib.py": "def choose(ok,x,y):\n    if ok:\n        return x\n    return y",
		"lib.ts": "export function choose(ok,x,y){if(ok){return x;}else{return y;}}",
	} {
		t.Run(path, func(t *testing.T) {
			testName, testSource := "a_test.go", "package p\nfunc TestChoose(t *testing.T){if choose(true,4,7)!=4 {t.Fatal()}}"
			switch path {
			case "lib.py":
				testName, testSource = "test_a.py", "from lib import choose\ndef test_choose():\n    assert choose(True,4,7)==4"
			case "lib.ts":
				testName, testSource = "a.test.ts", `import {choose} from "./lib"; test("choose",()=>{expect(choose(true,4,7)).toBe(4)})`
			}
			ts := tests(t, map[string]string{path: src, testName: testSource})
			op := ts[0].Operations[0]
			s := op.Summary
			if s == nil || !s.Complete || !slices.Equal(s.Guards, op.Arguments[:1]) || len(s.Outputs) != 1 || !slices.Equal(s.Outputs[0].Inputs, op.Arguments) || s.Outputs[0].Identity != nil || op.Returned != nil {
				t.Fatalf("lost alternative or guard %+v", s)
			}
		})
	}
}

func TestTransfersAreCallLocal(t *testing.T) {
	var index Index
	if err := index.Add("test_shared.py", []byte(`def pair(a,b):
    return a+b
def verify(item):
    assert item==4
def update(obj):
    obj.active=True
    return True
def unrelated(x):
    return x+external
def test_calls():
    verify(pair(1,2))
    verify(pair(3,4))
    assert update(obj)
    assert unrelated(1)
`)); err != nil {
		t.Fatal(err)
	}
	lower := index.Lowerer(nil)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			test := lower("test_shared.py")[0]
			if len(test.Operations) != 6 || len(test.Checks) != 4 {
				t.Errorf("operations=%d checks=%d", len(test.Operations), len(test.Checks))
				return
			}
			for i := range 2 {
				call := test.Operations[2*i]
				helper := test.Operations[2*i+1]
				if helper.Summary == nil || !helper.Summary.Complete || len(helper.Summary.Checks) != 1 || helper.Summary.Checks[0] != test.Checks[i] || test.Checks[i].Operands[0] != call.Results[0] || call.Returned.Args[0] != call.Arguments[0] {
					t.Errorf("stale result: %+v", helper.Summary)
				}
			}
			writer := test.Operations[4]
			if writer.Summary == nil || !writer.Summary.Complete || len(writer.Summary.Effects) != 1 || writer.Summary.Effects[0].Subject != writer.Arguments[0] || writer.Pure || writer.Returned == nil || writer.Returned.Raw != "True" {
				t.Errorf("missing write: %+v", writer.Summary)
			}
			if test.Operations[5].Summary.Complete {
				t.Error("global captured as a closed result")
			}
		}()
	}
	wg.Wait()
}

func TestIndependentReturnSlots(t *testing.T) {
	test := one(t, "pair_test.go", `package p
func both(x,y int)(int,int){return x,y+1}
func TestPair(t *testing.T){ a,b:=both(1,3); if a!=1||b!=4{t.Fatal()} }`)
	call := test.Operations[0]
	if call.Summary == nil || !call.Summary.Complete || len(call.Summary.Outputs) != 2 {
		t.Fatalf("missing slot: %+v", call.Summary)
	}
	for i, out := range call.Summary.Outputs {
		if out.Result != call.Results[i] || !slices.Equal(out.Inputs, call.Arguments[i:i+1]) || (out.Identity != nil) != (i == 0) {
			t.Errorf("slot %d: %+v", i, out)
		}
	}
}
func TestOpenBranchCannotProveAnIdentity(t *testing.T) {
	files := map[string]string{
		"lib.py":    "def maybe(ok,x):\n    if ok:\n        return x\n    return dynamic(x)",
		"test_a.py": "from lib import maybe\ndef test_x():\n    assert maybe(True,4)==4",
	}
	call := tests(t, files)[0].Operations[0]
	if !call.Unknown || call.Summary != nil || call.Returned != nil {
		t.Fatalf("unresolved path was discarded: %+v", call)
	}
}
