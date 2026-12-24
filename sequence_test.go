package main

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestSequenceReplay(t *testing.T) {
	files := map[string]string{
		"list.go": `package p
func process(xs []int) []int{return xs}
func processMap(xs map[string]int) map[string]int{return xs}
func ids() []int{return []int{1,2}}
func total(xs []int) (int, error){return len(xs), nil}`,
		"list_test.go": `package p
import "testing"
func TestSize(t *testing.T){x:=process([]int{1,2});if len(x)!=2{t.Fatal()}}
func TestReversed(t *testing.T){x:=process([]int{1,2});if 2!=len(x){t.Fatal()}}
func TestReversedCount(t *testing.T){x:=ids();if 2!=len(x){t.Fatal()}}
func TestReversedSecond(t *testing.T){x:=ids();if 2!=len(x) || x[1]!=2{t.Fatal()}}
func TestOpaque(t *testing.T){x:=opaque([]int{1,2});if len(x)!=2{t.Fatal()}}
func TestCount(t *testing.T){x:=ids();if len(x)!=2{t.Fatal()}}
func TestSecond(t *testing.T){x:=ids();if len(x)!=2 || x[1]!=2{t.Fatal()}}
func TestMap(t *testing.T){x:=processMap(map[string]int{"x":1,"y":2});if len(x)!=2{t.Fatal()}}
func TestDiscardedScalar(t *testing.T){_, err := total([]int{1,2}); if err != nil { t.Fatal(err) }}
func TestUncheckedScalar(t *testing.T){_ = process([]int{1,2})}
func TestUnknownHelper(t *testing.T){x := process([]int{1,2}); verify(x); if len(x)!=2{t.Fatal()}}`,
		"list.rs": `fn process(xs: [i32; 2]) -> [i32; 2] { xs }
#[test] fn size(){let x=process([1,2]); assert_eq!(x.len(),2);}
 #[test] fn opaque_case(){let x=opaque([1,2]); assert_eq!(x.len(),2);}
 #[test] fn both(){let x=process([1,2]);assert_eq!(x[0],1); assert_eq!(x[1],2);}
 #[test] fn repeat(){let x=process([1;2]);assert_eq!(x.len(),2);}`,
		"prod.py": `def process(xs):
    return xs
`,
		"test_list.py": `from prod import process
def test_size():
    xs=process([1,2])
    assert len(xs)==2
def test_reversed():
    xs=process([1,2])
    assert 2==len(xs)
def test_reversed_second():
    xs=process([1,2])
    assert 2==len(xs)
    assert xs[1]==2
def test_opaque():
    xs=opaque([1,2])
    assert len(xs)==2
def test_both():
    xs=process([1,2])
    ys=xs
    assert len(xs)==2
    assert ys[1]==2
def test_mutate():
    xs=process([1,2])
    xs.append(3)
    assert len(xs)==2
def test_equal():
    assert len(process([1,1]))==2
`,
	}
	files["prod_js.js"] = "export function process(xs) { return xs; }\n"
	files["prod_ts.ts"] = "export function process(xs: number[]) { return xs; }\n"
	for _, ext := range []string{"js", "ts", "tsx"} {
		imp := `import { process } from "./prod_ts";`
		if ext == "js" {
			imp = `import { process } from "./prod_js.js";`
		}
		files["list.test."+ext] = imp + `
it("size",()=>{const x=process([1,2]);expect(x).toHaveLength(2)})
it("opaque",()=>{const x=opaque([1,2]);expect(x).toHaveLength(2)})
it("both",()=>{const x=process([1,2]);expect(x).toHaveLength(2);expect(x[1]).toBe(2)})
it("hole",()=>{const x=process([1,,2]);expect(x).toHaveLength(3)})`
	}
	r := scanRevisions(t, map[string]string{"README": "base"}, files, "T681")
	seen := map[string]int{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Witness == nil {
				t.Fatal(g.Test)
			}
			switch g.Test {
			case "TestCount", "TestReversedCount":
				seen[g.Test]++
			case "TestSize", "test_size", "TestReversed", "test_reversed":
				var nums []int
				if json.Unmarshal([]byte(f.Witness.Value), &nums) != nil || !slices.Equal(nums, []int{1, 1}) {
					t.Errorf("unexpected witness %+v", f.Witness)
				}
				seen[g.Test]++
			default:
				t.Errorf("unexpected %s in %s", g.Test, g.Language)
			}
		}
	}
	for _, name := range []string{"TestSize", "test_size", "TestReversed", "test_reversed", "TestCount", "TestReversedCount"} {
		if seen[name] != 1 {
			t.Errorf("missing %s in %v", name, seen)
		}
	}
	requireUnsupportedSurfaces(t, r.Run.Unsupported, "rs", "js", "ts", "tsx")
}
