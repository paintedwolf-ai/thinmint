package engine

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
)

func loadSingleTest(t *testing.T, files map[string]string, testPath string) *graph.Test {
	t.Helper()
	idx := index.New(nil, nil)
	for p, body := range files {
		if err := idx.Add(p, []byte(body)); err != nil {
			t.Fatalf("idx.Add(%s): %v", p, err)
		}
	}
	tests, err := idx.Open().Tests(testPath, graph.FileLimit)
	if err != nil {
		t.Fatalf("Tests(%s): %v", testPath, err)
	}
	if len(tests) != 1 {
		t.Fatalf("expected 1 test in %s, got %d", testPath, len(tests))
	}
	return tests[0]
}

func TestBranchArmExitPathFacts(t *testing.T) {
	t.Run("default_after_return_arm_is_on_modeled_path", func(t *testing.T) {
		tc := loadSingleTest(t, map[string]string{
			"go.mod": "module example.com/demo\n\ngo 1.22\n",
			"demo_test.go": `package demo

import "testing"

type nilRenderer struct{}

func makeRenderer() any { return &nilRenderer{} }

func TestTypeSwitch(t *testing.T) {
	r := makeRenderer()
	switch r.(type) {
	case *nilRenderer:
		return
	default:
		t.Errorf("expected *nilRenderer, got %T", r)
	}
}
`,
		}, "demo_test.go")
		if len(tc.Checks) != 1 {
			t.Fatalf("expected 1 check, got %d", len(tc.Checks))
		}
		onPath, known := tc.OnModeledPath(tc.Checks[0])
		if !onPath || !known {
			t.Fatalf("expected default check on modeled path (true, true), got (%v, %v)", onPath, known)
		}
	})

	t.Run("failing_arm_after_default_return_is_on_modeled_path", func(t *testing.T) {
		tc := loadSingleTest(t, map[string]string{
			"go.mod": "module example.com/demo\n\ngo 1.22\n",
			"demo_test.go": `package demo

import "testing"

func pick() int { return 1 }

func TestDefaultFirst(t *testing.T) {
	v := pick()
	switch v {
	default:
		return
	case 2:
		t.Errorf("unexpected 2")
	}
}
`,
		}, "demo_test.go")
		if len(tc.Checks) != 1 {
			t.Fatalf("expected 1 check, got %d", len(tc.Checks))
		}
		onPath, known := tc.OnModeledPath(tc.Checks[0])
		if !onPath || !known {
			t.Fatalf("expected failing arm check after default return on modeled path (true, true), got (%v, %v)", onPath, known)
		}
	})

	t.Run("normal_else_if_does_not_record_on_earlier_if_return", func(t *testing.T) {
		tc := loadSingleTest(t, map[string]string{
			"go.mod": "module example.com/demo\n\ngo 1.22\n",
			"demo_test.go": `package demo

import "testing"

func fetch() (int, error) { return 1, nil }

func TestIfReturnThenElseIf(t *testing.T) {
	got, err := fetch()
	if err != nil {
		return
	} else if got != 1 {
		t.Errorf("got %d", got)
	}
}
`,
		}, "demo_test.go")
		if len(tc.Checks) != 1 {
			t.Fatalf("expected 1 check, got %d", len(tc.Checks))
		}
		chk := tc.Checks[0]
		returnWithoutCheck := false
		for _, p := range tc.Paths {
			hasReturn := slices.ContainsFunc(p.Exits, func(ex *graph.Exit) bool { return ex != nil && ex.Kind == "return" })
			if hasReturn && !slices.Contains(p.Checks, chk) {
				returnWithoutCheck = true
			}
		}
		if !returnWithoutCheck {
			t.Fatalf("expected earlier if-return path to remain without else-if check (paths=%d)", len(tc.Paths))
		}
	})

	t.Run("normal_case_does_not_record_on_earlier_case_return", func(t *testing.T) {
		tc := loadSingleTest(t, map[string]string{
			"go.mod": "module example.com/demo\n\ngo 1.22\n",
			"demo_test.go": `package demo

import "testing"

func pick() int { return 1 }

func TestSwitchCaseReturnThenCase(t *testing.T) {
	v := pick()
	switch v {
	case 1:
		return
	case 2:
		t.Errorf("unexpected 2")
	}
}
`,
		}, "demo_test.go")
		if len(tc.Checks) != 1 {
			t.Fatalf("expected 1 check, got %d", len(tc.Checks))
		}
		chk := tc.Checks[0]
		returnWithoutCheck := false
		for _, p := range tc.Paths {
			hasReturn := slices.ContainsFunc(p.Exits, func(ex *graph.Exit) bool { return ex != nil && ex.Kind == "return" })
			if hasReturn && !slices.Contains(p.Checks, chk) {
				returnWithoutCheck = true
			}
		}
		if !returnWithoutCheck {
			t.Fatalf("expected earlier case-return path to remain without second case check (paths=%d)", len(tc.Paths))
		}
	})

	t.Run("partial_return_in_earlier_arm_records_default_check", func(t *testing.T) {
		tc := loadSingleTest(t, map[string]string{
			"go.mod": "module example.com/demo\n\ngo 1.22\n",
			"demo_test.go": `package demo

import "testing"

type nilRenderer struct{}

func makeRenderer() any { return &nilRenderer{} }
func flag() bool        { return true }

func TestPartialReturn(t *testing.T) {
	r := makeRenderer()
	switch r.(type) {
	case *nilRenderer:
		if flag() {
			return
		}
	default:
		t.Errorf("expected *nilRenderer, got %T", r)
	}
}
`,
		}, "demo_test.go")
		if len(tc.Checks) != 1 {
			t.Fatalf("expected 1 check, got %d", len(tc.Checks))
		}
		onPath, known := tc.OnModeledPath(tc.Checks[0])
		if !onPath || !known {
			t.Fatalf("expected default check on modeled path for partial return arm (true, true), got (%v, %v)", onPath, known)
		}
		for _, p := range tc.Paths {
			if slices.ContainsFunc(p.Exits, func(ex *graph.Exit) bool { return ex != nil && ex.Kind == "return" }) {
				if !slices.Contains(p.Checks, tc.Checks[0]) {
					t.Fatalf("expected default check recorded on partial return path")
				}
			}
		}
	})
}
