package main

import (
	"fmt"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestRegistrationInLocalFunction(t *testing.T) {
	t.Parallel()
	const direct, nested = "TestCount/inner", "TestCount/outer/inner"
	for _, tc := range []struct {
		name, run string
		tests     int
		open      bool
		warnings  []string
	}{
		{"unused", "_ = part", 1, false, nil},
		{"direct", "part(t)", 2, false, []string{direct}},
		{"registered", `t.Run("outer", part)`, 3, false, []string{nested}},
		{"both", `part(t); t.Run("outer", part)`, 4, false, []string{direct, nested}},
		{"escaped", "submit(part)", 1, true, nil},
		{"escaped and registered", `submit(part); t.Run("outer", part)`, 3, true, []string{nested}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := func(value string) map[string]string {
				return map[string]string{
					"go.mod":   "module example.org/count\n\ngo 1.22\n",
					"count.go": "package count\nfunc total(n int) int { return n+1 }\n",
					"count_test.go": fmt.Sprintf(`package count
import "testing"
var submit func(func(*testing.T))
func TestCount(t *testing.T) {
	part := func(t *testing.T) {
		t.Run("inner", func(t *testing.T) {
			if %s != 1 { t.Fatal() }
		})
	}
	%s
}`, value, tc.run),
				}
			}
			before := files("total(0)")
			for _, base := range []string{"", "HEAD"} {
				r := scanRevisionExact(t, before, files("1"), engine.Options{Base: base, Severity: "low", Workers: 1, Paths: []string{"count_test.go"}})
				if len(r.Run.Errors) > 0 || r.Run.Tests != tc.tests || r.Run.Checks != len(tc.warnings) || (tc.open && r.Run.Unresolved == 0) {
					t.Fatalf("base %q: %+v", base, r.Run)
				}
				var got []string
				for _, g := range r.Groups {
					for _, f := range g.Findings {
						if f.Rule.ID == "T405" {
							got = append(got, g.Test)
						}
					}
				}
				slices.Sort(got)
				if !slices.Equal(got, tc.warnings) {
					t.Errorf("base %q: warnings on %v, want %v", base, got, tc.warnings)
				}
			}
		})
	}
}

func TestTemplateRegistration(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			t.Parallel()
			r := scanAllRules(t, map[string]string{
				"node.test." + ext: "import test from 'node:test';\n" +
					"function enabled(_) { return false }\n" +
					"test('tag', {skip: enabled`yes`}, () => {});\n" +
					"test('text', {skip: `yes`}, () => {});\n" +
					"test('active', {skip: false}, () => {});\n",
				"rows.test." + ext: "import {test, expect} from 'vitest';\n" +
					"test.each`input | want\n${1} | ${2}`('row', ({input,want}) => { expect(input+1).toBe(want) })",
			})
			if d := requireDiagnostic(t, r, "tag"); d.Skipped || !d.Unresolved {
				t.Errorf("a tag may return false: %+v", d)
			}
			if !requireDiagnostic(t, r, "text").Skipped || requireDiagnostic(t, r, "active").Skipped {
				t.Error("the literal skip options were not distinguished")
			}
			if d := requireDiagnostic(t, r, "row"); d.Skipped || d.Checks != 1 {
				t.Errorf("the tagged row lost the callback check: %+v", d)
			}
		})
	}
}
