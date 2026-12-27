package lower

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestExpectedFailureRegionCalls(t *testing.T) {
	for _, surface := range []string{"go", "py", "rs", "js", "ts", "tsx"} {
		file, src := regionCalls(surface)
		for _, live := range []bool{true, false} {
			guard := "false"
			if live {
				guard = "true"
			}
			t.Run(surface+"/"+guard, func(t *testing.T) {
				if surface == "py" {
					guard = strings.ToUpper(guard[:1]) + guard[1:]
				}
				g := branchTest(t, surface, file, strings.Replace(src, "GUARD", guard, 1))
				var region *graph.Region
				for _, r := range g.Regions {
					if r.Kind == "expected_failure" {
						region = r
					}
				}
				if region == nil {
					t.Fatalf("missing expected failure region: %v", g.Reasons)
				}
				for _, name := range []string{"prepare", "submit"} {
					i := slices.IndexFunc(g.Operations, func(op *graph.Operation) bool { return op.Name == name })
					if i < 0 {
						t.Fatalf("missing source call %s", name)
					}
					if slices.Contains(region.Operations, g.Operations[i]) != live {
						t.Errorf("call %s in expected failure region, want %t", name, live)
					}
				}
			})
		}
	}
}

func regionCalls(surface string) (string, string) {
	switch surface {
	case "go":
		return "item_test.go", `package p
import ("testing"; "github.com/stretchr/testify/assert")
func prepare() int { return 2 }
func submit(n int) { panic(n) }
func TestSubmit(t *testing.T) {
 assert.Panics(t, func(){ if GUARD { submit(prepare()) }; panic(0) })
}`
	case "py":
		return "test_item.py", `import pytest
def prepare():
    return 2
def submit(n):
    raise ValueError(n)
def test_submit():
    with pytest.raises(Exception):
        if GUARD:
            submit(prepare())
        raise RuntimeError()
`
	case "rs":
		return "src/lib.rs", `fn prepare()->i32 { 2 }
fn submit(n:i32){ panic!("{}",n) }
#[test]
#[should_panic]
fn submit_item(){
    if GUARD { submit(prepare()); }
    panic!("empty");
}`
	default:
		return "item.test." + surface, `import { expect, test } from 'vitest'
function prepare(){ return 2 }
function submit(n=0){ throw new Error(String(n)) }
test("submit", () => {
  expect(() => {
    if (GUARD) submit(prepare())
    throw new Error("empty")
  }).toThrow()
})`
	}
}
