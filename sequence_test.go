package main

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thin/internal/engine"
)

func sequencePairs() []rulePair {
	pair := func(id, source, guard string) rulePair {
		weak := "def test_example():\n    result = " + source + "\n"
		return rulePair{id, "test_" + id + ".py", "", weak, weak + "    " + guard + "\n"}
	}
	return []rulePair{
		pair("T680", "process([1,2])\n    assert result[0] == 1", "assert result[1] == 2"),
		pair("T681", "process([1,2])\n    assert len(result) == 2", "assert 2 in result"),
		pair("T682", "process([1,2])\n    assert 1 in result\n    assert 2 in result", "assert result[0] == 1"),
		pair("T683", "process([1,2])\n    assert 3 not in result", "assert len(result) > 0"),
		pair("T684", "combine([1],[2])\n    assert 2 in result", "assert 1 in result"),
	}
}

func TestSequenceReplay(t *testing.T) {
	files := map[string]string{
		"list.go": `package p
func ids() []int{return []int{1,2}}`,
		"list_test.go": `package p
func TestFirst(t *testing.T){x:=process([]int{1,2});if x[0]!=1{t.Fatal()}}
func TestBoth(t *testing.T){x:=process([]int{1,2});if x[0]!=1 || x[1]!=2{t.Fatal()}}
func TestCount(t *testing.T){x:=ids();if len(x)!=2{t.Fatal()}}
func TestSecond(t *testing.T){x:=ids();if len(x)!=2 || x[1]!=2{t.Fatal()}}
func TestMap(t *testing.T){x:=process(map[string]int{"x":1,"y":2});if len(x)!=2{t.Fatal()}}`,
		"list.rs": `#[test] fn first(){let x=process([1,2]); assert_eq!(x[0],1);}
#[test] fn both(){let x=process([1,2]);assert_eq!(x[0],1); assert_eq!(x[1],2);}
#[test] fn repeat(){let x=process([1;2]);assert_eq!(x[0],1);}`,
		"test_list.py": `def test_first():
    xs=process([1,2])
    assert xs[0]==1
def test_both():
    xs=process([1,2])
    ys=xs
    assert xs[0]==1
    assert ys[1]==2
def test_mutate():
    xs=process([1,2])
    xs[0]=1
    assert xs[0]==1
def test_map():
    xs=process({"x":1,"y":2})
    assert len(xs)==2
def test_copy():
    xs=combine(["x"],["y"])
    assert "y" in xs
def test_order():
    xs=process([1,2])
    assert 1 in xs
    assert 2 in xs
def test_empty():
    xs=process([1,2])
    assert 4 not in xs
`,
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		files["list.test."+ext] = `it("first",()=>{const x=process([1,2]);expect(x[0]).toBe(1)})
 it("both",()=>{const x=process([1,2]);expect(x[0]).toBe(1);expect(x[1]).toBe(2)})
 it("hole",()=>{const x=process([1,,2]);expect(x[0]).toBe(1)})
 it("size",()=>{const x=process([1,2]);expect(x).toHaveLength(2)})`
	}
	scanRevisions(t, files, files)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Scan(p, engine.Options{Severity: "low", Rules: []string{"T680", "T681", "T682", "T683", "T684"}})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Witness == nil {
				t.Fatal("missing sequence witness")
			}
			var nums []int
			switch g.Test {
			case "TestFirst", "first", "test_first":
				if json.Unmarshal([]byte(f.Witness.Value), &nums) != nil || !slices.Equal(nums, []int{1}) && !slices.Equal(nums, []int{1, 1}) {
					t.Errorf("bad first-element witness: %+v", f.Witness)
				}
				if f.Rule.ID == "T680" {
					seen[g.Language]++
				}
			case "TestCount":
				if f.Rule.ID == "T681" {
					seen["typed"]++
				}
			case "size":
				if f.Rule.ID == "T681" && json.Unmarshal([]byte(f.Witness.Value), &nums) == nil && slices.Equal(nums, []int{1, 1}) {
					seen["size"]++
				}
			case "test_order":
				if f.Rule.ID == "T682" && json.Unmarshal([]byte(f.Witness.Value), &nums) == nil && slices.Equal(nums, []int{2, 1}) {
					seen["order"]++
				}
			case "test_copy":
				var items []string
				if f.Rule.ID == "T684" && json.Unmarshal([]byte(f.Witness.Value), &items) == nil && slices.Equal(items, []string{"y"}) {
					seen["copy"]++
				}
			case "test_empty":
				if f.Rule.ID == "T683" && json.Unmarshal([]byte(f.Witness.Value), &nums) == nil && nums != nil && len(nums) == 0 {
					seen["empty"]++
				}
			default:
				t.Errorf("unexpected %s in %s %s", f.Rule.ID, g.Language, g.Test)
			}
		}
	}
	for _, label := range []string{"go", "py", "rs", "js", "ts", "tsx", "typed", "copy", "order", "empty", "size"} {
		want := 1
		if label == "size" {
			want = 3
		}
		if seen[label] != want {
			t.Errorf("missing %s in %v", label, seen)
		}
	}
}
