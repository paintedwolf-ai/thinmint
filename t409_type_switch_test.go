package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestT409GoTypeSwitchControls(t *testing.T) {
	t.Run("type_switch_return_default_errorf_quiet", func(t *testing.T) {
		dir, _ := stageFixtureDir(t, nil, map[string]string{
			"go.mod": "module example.com/demo\n\ngo 1.22\n",
			"demo_test.go": `package demo

import "testing"

type nilRenderer struct{}

func makeRenderer() any { return &nilRenderer{} }

func TestTypeSwitchDefault(t *testing.T) {
	r := makeRenderer()
	switch r.(type) {
	case *nilRenderer:
		return
	default:
		t.Errorf("expected *nilRenderer, got %T", r)
	}
}
`,
		})
		t.Chdir(dir)
		plan := bundledPlanForTests(t)
		rep := mustScan(t, plan, engine.Options{Severity: "low", Rules: []string{"T409"}, Workers: 2})
		for _, g := range rep.Groups {
			if len(g.Findings) > 0 {
				t.Fatalf("expected T409 quiet on type switch with return + default Errorf, got %+v", g.Findings)
			}
		}
	})

	t.Run("type_switch_wanted_type_in_failing_arm_quiet", func(t *testing.T) {
		dir, _ := stageFixtureDir(t, nil, map[string]string{
			"go.mod": "module example.com/demo\n\ngo 1.22\n",
			"demo_test.go": `package demo

import "testing"

type nilRenderer struct{}
type otherRenderer struct{}

func makeRenderer() any { return &nilRenderer{} }

func TestTypeSwitchNamedArm(t *testing.T) {
	r := makeRenderer()
	switch r.(type) {
	case *nilRenderer:
		return
	case *otherRenderer:
		t.Errorf("unexpected *otherRenderer")
	}
}
`,
		})
		t.Chdir(dir)
		plan := bundledPlanForTests(t)
		rep := mustScan(t, plan, engine.Options{Severity: "low", Rules: []string{"T409"}, Workers: 2})
		for _, g := range rep.Groups {
			if len(g.Findings) > 0 {
				t.Fatalf("expected T409 quiet on type switch with named failing arm, got %+v", g.Findings)
			}
		}
	})

	t.Run("value_switch_return_default_errorf_quiet", func(t *testing.T) {
		dir, _ := stageFixtureDir(t, nil, map[string]string{
			"go.mod": "module example.com/demo\n\ngo 1.22\n",
			"demo_test.go": `package demo

import "testing"

func pick() int { return 1 }

func TestValueSwitchDefault(t *testing.T) {
	v := pick()
	switch v {
	case 1:
		return
	default:
		t.Errorf("expected 1, got %d", v)
	}
}
`,
		})
		t.Chdir(dir)
		plan := bundledPlanForTests(t)
		rep := mustScan(t, plan, engine.Options{Severity: "low", Rules: []string{"T409"}, Workers: 2})
		for _, g := range rep.Groups {
			if len(g.Findings) > 0 {
				t.Fatalf("expected T409 quiet on value switch with return + default Errorf, got %+v", g.Findings)
			}
		}
	})

	t.Run("check_after_unconditional_return_still_reported", func(t *testing.T) {
		dir, _ := stageFixtureDir(t, nil, map[string]string{
			"go.mod": "module example.com/demo\n\ngo 1.22\n",
			"demo_test.go": `package demo

import "testing"

type nilRenderer struct{}

func makeRenderer() any { return &nilRenderer{} }

func TestAfterUnconditionalReturn(t *testing.T) {
	return
	r := makeRenderer()
	if r == nil {
		t.Errorf("expected non-nil renderer")
	}
}
`,
		})
		t.Chdir(dir)
		plan := bundledPlanForTests(t)
		rep := mustScan(t, plan, engine.Options{Severity: "low", Rules: []string{"T409"}, Workers: 2})
		found := 0
		for _, g := range rep.Groups {
			found += len(g.Findings)
		}
		if found == 0 {
			t.Fatalf("expected T409 reported for type switch after unconditional return, got 0 findings")
		}
	})
}
