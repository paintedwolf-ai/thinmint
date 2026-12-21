package graph

import (
	"fmt"
	"slices"
	"testing"
)

func extents(t *Test) []Extent {
	var out []Extent
	for _, u := range t.Unknowns {
		out = append(out, u.Extent)
	}
	return out
}

func operationNamed(t *Test, name string) *Operation {
	for _, op := range t.Operations {
		if op.Name == name {
			return op
		}
	}
	return nil
}

// Opaque calls that receive only the handle and literals reach nothing the
// checks read. The path lists both as assumptions.
func TestCallUnknownsDoNotReachUnrelatedValues(t *testing.T) {
	x := one(t, "scope_test.go", `package p
import "testing"
func TestScope(t *testing.T) {
	note(t, "start")
	setup()
	got := f(1)
	if got != 2 {
		t.Fatal("bad")
	}
}`)
	if !slices.Equal(extents(x), []Extent{CallExtent, CallExtent}) || x.Widest() != CallExtent {
		t.Fatalf("unknowns %v (%v)", extents(x), x.Reasons)
	}
	got := x.Checks[0].Operands[0]
	if x.Reached(got) {
		t.Fatal("an unrelated call reached got")
	}
	note, setup := operationNamed(x, "note"), operationNamed(x, "setup")
	if len(x.Paths) == 0 {
		t.Fatal("no paths for a declaration with only call unknowns")
	}
	for _, p := range x.Paths {
		if !slices.Equal(p.Assumptions, []*Operation{note, setup}) || p.Construct {
			t.Fatalf("assumptions %v construct %v", p.Assumptions, p.Construct)
		}
	}
}

// Passing a value to an opaque call reaches it. The control passes a
// literal instead.
func TestCallUnknownReachesItsArguments(t *testing.T) {
	const src = `package p
import "testing"
func TestScope(t *testing.T) {
	got := f(1)
	helper(t, %s)
	if got != 2 {
		t.Fatal("bad")
	}
}`
	for arg, want := range map[string]bool{"got": true, "2": false} {
		x := one(t, "scope_test.go", fmt.Sprintf(src, arg))
		if got := x.Checks[0].Operands[0]; x.Reached(got) != want {
			t.Fatalf("helper(t, %s): reached %v", arg, !want)
		}
	}
}

// An address reaches the storage, and a later result computed from it
// depends on a reached value.
func TestAddressReachesLaterReads(t *testing.T) {
	x := one(t, "scope_test.go", `package p
import "testing"
func TestScope(t *testing.T) {
	cfg := load()
	prepare(&cfg)
	out := compute(cfg)
	other := compute(2)
	if out != 2 || other != 3 {
		t.Fatal("bad")
	}
}`)
	var out, other *Value
	for _, v := range x.Values {
		if v.Kind == "call" && v.Name == "compute" {
			if len(v.Args) == 1 && v.Args[0].Kind == "number" {
				other = v
			} else {
				out = v
			}
		}
	}
	if out == nil || other == nil {
		t.Fatal("missing compute calls")
	}
	if !x.Reached(out) || x.Reached(other) {
		t.Fatalf("reached out=%v other=%v", x.Reached(out), x.Reached(other))
	}
}

// A method call reaches its receiver and values later read from it.
func TestMethodUnknownReachesReceiver(t *testing.T) {
	const src = `import { test, expect } from "vitest";
test("scope", () => {
  const box = make();
  const free = make();
  %s.mutate();
  expect(box.size).toBe(1);
});`
	for receiver, want := range map[string]bool{"box": true, "free": false} {
		x := one(t, "scope.test.ts", fmt.Sprintf(src, receiver))
		if x.Widest() != CallExtent {
			t.Fatalf("%s: unknowns %v (%v)", receiver, extents(x), x.Reasons)
		}
		if got := x.Checks[0].Operands[0]; x.Reached(got) != want {
			t.Fatalf("%s.mutate(): reached %v", receiver, !want)
		}
	}
}

// Context managers, unsupported control and captured assignment have wider
// extents. Their paths are unknown from the construct onward.
func TestWiderExtents(t *testing.T) {
	cases := []struct {
		name, path, src string
		want            Extent
	}{
		{"context manager", "test_scope.py", "def test_scope():\n    with opened() as handle:\n        assert handle.read() == 1\n", ConstructExtent},
		{"unsupported control", "scope_test.go", "package p\nimport \"testing\"\nfunc TestScope(t *testing.T) {\n\tgo run()\n\tif f(1) != 2 { t.Fatal(\"bad\") }\n}", ConstructExtent},
		{"captured assignment", "scope.test.js", "import { test, expect } from \"vitest\";\ntest(\"scope\", () => {\n  let seen = 0;\n  const done = each(() => { seen = 1; });\n  expect(seen).toBe(1);\n});", VariableExtent},
		{"parse loss", "scope_test.go", "package p\nimport \"testing\"\nfunc TestScope(t *testing.T) {\n\tp := new(int64(3))\n\tif *p != 3 { t.Fatal(\"bad\") }\n}", DeclarationExtent},
		{"shadowed handle", "scope_test.go", "package p\nimport \"testing\"\nfunc TestScope(t *testing.T) {\n\tt = other()\n\tt.Parallel()\n\tif f(1) != 2 { t.Fatal(\"bad\") }\n}", DeclarationExtent},
	}
	for _, c := range cases {
		x := one(t, c.path, c.src)
		if x.Widest() != c.want {
			t.Fatalf("%s: widest %v, unknowns %v (%v)", c.name, x.Widest(), extents(x), x.Reasons)
		}
		switch c.want {
		case VariableExtent:
			if !x.Reached(x.Checks[0].Operands[0]) {
				t.Fatalf("%s: the later read is not reached", c.name)
			}
		case ConstructExtent:
			if len(x.Paths) == 0 || !slices.ContainsFunc(x.Paths, func(p *Path) bool { return p.Construct && !x.IsPathSuccessful(p) }) {
				t.Fatalf("%s: paths %v", c.name, x.Paths)
			}
		case DeclarationExtent:
			if len(x.Paths) != 0 {
				t.Fatalf("%s: a declaration unknown still built paths", c.name)
			}
		}
	}
}
