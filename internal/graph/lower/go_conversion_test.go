package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestGoPredeclaredConversions(t *testing.T) {
	for _, tc := range []struct {
		name        string
		expr        string
		wantArgKind string
		wantArgRaw  string
	}{
		{"bool literal", "bool(false)", "bool", "false"},
		{"uint literal", "uint(1)", "number", "1"},
		{"int64 parameter", "int64(x)", "number", "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "package p\nimport \"testing\"\nfunc TestConv(t *testing.T) {\n\tx := 1\n\t_ = " + tc.expr + "\n}\n"
			g := branchTest(t, "go", "conv_test.go", src)
			if len(g.Unknowns) != 0 {
				t.Fatalf("%s: unexpected unknowns: %+v", tc.expr, g.Unknowns)
			}
			var conv *graph.Value
			for _, v := range g.Values {
				if v.Kind == "conversion" && v.Raw == tc.expr {
					conv = v
					break
				}
			}
			if conv == nil || len(conv.Args) != 1 || conv.Args[0] == nil {
				t.Fatalf("%s: expected conversion value with 1 arg, got %+v", tc.expr, g.Values)
			}
			arg := conv.Args[0]
			if arg.Kind != tc.wantArgKind || arg.Raw != tc.wantArgRaw {
				t.Fatalf("%s: conversion arg = (%q, %q), want (%q, %q)", tc.expr, arg.Kind, arg.Raw, tc.wantArgKind, tc.wantArgRaw)
			}
		})
	}
}

func TestGoPredeclaredConversionControls(t *testing.T) {
	t.Run("local function named uint", func(t *testing.T) {
		src := `package p
import "testing"
func uint(x int) int { return x + 1 }
func TestShadowFn(t *testing.T) {
	_ = uint(1)
}
`
		g := branchTest(t, "go", "conv_test.go", src)
		if len(g.Unknowns) != 0 {
			t.Fatalf("local function uint produced unexpected unknowns: %+v", g.Unknowns)
		}
		if slices.ContainsFunc(g.Values, func(v *graph.Value) bool { return v.Kind == "conversion" }) {
			t.Fatalf("local function uint must not lower as conversion: %+v", g.Values)
		}
		if !slices.ContainsFunc(g.Operations, func(op *graph.Operation) bool {
			return op.Name == "uint" && op.Target != ""
		}) {
			t.Fatalf("local function uint did not run as a resolved operation: %+v", g.Operations)
		}
	})

	t.Run("shadowed bool binding", func(t *testing.T) {
		src := `package p
import "testing"
func TestShadowVar(t *testing.T) {
	bool := func(x int) int { return x }
	_ = bool(1)
}
`
		g := branchTest(t, "go", "conv_test.go", src)
		if slices.ContainsFunc(g.Values, func(v *graph.Value) bool { return v.Kind == "conversion" }) {
			t.Fatalf("shadowed bool variable must not lower as conversion: %+v", g.Values)
		}
	})

	for _, tc := range []struct {
		name string
		body string
	}{
		{"zero args", "_ = uint()"},
		{"two args", "_ = uint(1, 2)"},
		{"spread arg", "var args []int\n\t_ = uint(args...)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "package p\nimport \"testing\"\nfunc TestInvalidConv(t *testing.T) {\n\t" + tc.body + "\n}\n"
			g := branchTest(t, "go", "conv_test.go", src)
			if slices.ContainsFunc(g.Values, func(v *graph.Value) bool { return v.Kind == "conversion" }) {
				t.Fatalf("%s must not lower as conversion: %+v", tc.name, g.Values)
			}
			if !slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool { return u.Reason == "unresolved call" }) {
				t.Fatalf("%s: expected unresolved call unknown, got %+v", tc.name, g.Unknowns)
			}
		})
	}
}

func TestNonGoBuiltinsDoNotUseGoConversionPath(t *testing.T) {
	g := branchTest(t, "py", "test_conv.py", "def test_int(x):\n    y = int(x)\n    assert y\n")
	if slices.ContainsFunc(g.Values, func(v *graph.Value) bool { return v.Kind == "conversion" }) {
		t.Fatalf("python int(x) must not lower as Go conversion: %+v", g.Values)
	}
	if !slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool { return u.Reason == "unresolved call" }) {
		t.Fatalf("python int(x) should remain unresolved without a builtin row, got %+v", g.Unknowns)
	}
}
