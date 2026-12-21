package main

import (
	"encoding/json"
	"slices"
	"testing"
)

func sequencePairs() []rulePair {
	weak := "def test_example():\n    result = process([1,2])\n    assert len(result) == 2\n"
	return []rulePair{{"T681", "test_repeat.py", "", weak, weak + "    assert 2 in result\n"}}
}

func TestSequenceReplay(t *testing.T) {
	files := map[string]string{
		"list.go": `package p
func ids() []int{return []int{1,2}}
func total(xs []int) (int, error){return len(xs), nil}`,
		"list_test.go": `package p
func TestSize(t *testing.T){x:=process([]int{1,2});if len(x)!=2{t.Fatal()}}
func TestCount(t *testing.T){x:=ids();if len(x)!=2{t.Fatal()}}
func TestSecond(t *testing.T){x:=ids();if len(x)!=2 || x[1]!=2{t.Fatal()}}
func TestMap(t *testing.T){x:=process(map[string]int{"x":1,"y":2});if len(x)!=2{t.Fatal()}}
func TestDiscardedScalar(t *testing.T){_, err := total([]int{1,2}); if err != nil { t.Fatal(err) }}
func TestUncheckedScalar(t *testing.T){_ = process([]int{1,2})}
func TestUnknownHelper(t *testing.T){x := process([]int{1,2}); verify(x); if len(x)!=2{t.Fatal()}}`,
		"list.rs": `#[test] fn size(){let x: Vec<i32> = process([1,2]); assert_eq!(x.len(),2);}
 #[test] fn both(){let x: Vec<i32> = process([1,2]);assert_eq!(x[0],1); assert_eq!(x[1],2);}
 #[test] fn repeat(){let x: Vec<i32> = process([1;2]);assert_eq!(x.len(),2);}`,
		"test_list.py": `def test_size():
    xs=process([1,2])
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
	for _, ext := range []string{"js", "ts", "tsx"} {
		files["list.test."+ext] = `it("size",()=>{const x=process([1,2]);expect(x).toHaveLength(2)})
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
			case "TestCount":
				seen["typed"]++
			case "size", "TestSize", "test_size":
				var nums []int
				if json.Unmarshal([]byte(f.Witness.Value), &nums) != nil || !slices.Equal(nums, []int{1, 1}) {
					t.Errorf("unexpected witness %+v", f.Witness)
				}
				seen[g.Language]++
			default:
				t.Errorf("unexpected %s in %s", g.Test, g.Language)
			}
		}
	}
	for _, lang := range []string{"go", "py", "rs", "js", "ts", "tsx", "typed"} {
		if seen[lang] != 1 {
			t.Errorf("missing %s in %v", lang, seen)
		}
	}
}
