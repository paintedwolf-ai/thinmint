package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestT409GoTypeSwitchControls(t *testing.T) {
	scanSingle := func(t *testing.T, files map[string]string) *engine.Report {
		t.Helper()
		dir, _ := stageFixtureDir(t, nil, files)
		t.Chdir(dir)
		plan := bundledPlanForTests(t)
		return mustScan(t, plan, engine.Options{Severity: "low", Rules: []string{"T409"}, Workers: 2})
	}
	countFindings := func(rep *engine.Report) int {
		n := 0
		for _, g := range rep.Groups {
			n += len(g.Findings)
		}
		return n
	}

	t.Run("type_switch_return_default_errorf_quiet", func(t *testing.T) {
		rep := scanSingle(t, map[string]string{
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
		if n := countFindings(rep); n != 0 {
			t.Fatalf("expected T409 quiet on type switch with return + default Errorf, got %d findings: %+v", n, rep.Groups)
		}
	})

	t.Run("type_switch_wanted_type_in_failing_arm_quiet", func(t *testing.T) {
		rep := scanSingle(t, map[string]string{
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
		if n := countFindings(rep); n != 0 {
			t.Fatalf("expected T409 quiet on type switch with named failing arm, got %d findings: %+v", n, rep.Groups)
		}
	})

	t.Run("value_switch_return_default_errorf_quiet", func(t *testing.T) {
		rep := scanSingle(t, map[string]string{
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
		if n := countFindings(rep); n != 0 {
			t.Fatalf("expected T409 quiet on value switch with return + default Errorf, got %d findings: %+v", n, rep.Groups)
		}
	})

	t.Run("default_before_failing_arm_return_quiet", func(t *testing.T) {
		rep := scanSingle(t, map[string]string{
			"go.mod": "module example.com/demo\n\ngo 1.22\n",
			"demo_test.go": `package demo

import "testing"

func pick() int { return 1 }

func TestDefaultBeforeFailingArm(t *testing.T) {
	v := pick()
	switch v {
	default:
		return
	case 2:
		t.Errorf("unexpected 2")
	}
}
`,
		})
		if n := countFindings(rep); n != 0 {
			t.Fatalf("expected T409 quiet with default return before failing arm, got %d findings: %+v", n, rep.Groups)
		}
	})

	t.Run("partial_return_in_earlier_arm_default_fails_quiet", func(t *testing.T) {
		rep := scanSingle(t, map[string]string{
			"go.mod": "module example.com/demo\n\ngo 1.22\n",
			"demo_test.go": `package demo

import "testing"

type nilRenderer struct{}

func makeRenderer() any { return &nilRenderer{} }
func flag() bool        { return true }

func TestPartialReturnEarlierArm(t *testing.T) {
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
		})
		if n := countFindings(rep); n != 0 {
			t.Fatalf("expected T409 quiet when earlier arm partially returns and default fails, got %d findings: %+v", n, rep.Groups)
		}
	})

	t.Run("check_after_unconditional_return_still_reported", func(t *testing.T) {
		rep := scanSingle(t, map[string]string{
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
		if n := countFindings(rep); n == 0 {
			t.Fatalf("expected T409 reported for check after unconditional return, got 0 findings")
		}
	})

	t.Run("py_match_return_default_fail_quiet", func(t *testing.T) {
		rep := scanSingle(t, map[string]string{
			"test_m.py": "def pick():\n    return 1\n\ndef test_match():\n    v = pick()\n    match v:\n        case 1:\n            return\n        case _:\n            assert False, v\n",
		})
		if n := countFindings(rep); n != 0 {
			t.Fatalf("expected T409 quiet on Python match with return + failing wildcard, got %d findings: %+v", n, rep.Groups)
		}
	})

	t.Run("rs_match_return_default_panic_quiet", func(t *testing.T) {
		rep := scanSingle(t, map[string]string{
			"Cargo.toml": "[package]\nname = \"demo\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
			"tests/m.rs": "fn pick() -> i32 { 1 }\n\n#[test]\nfn match_default() {\n    let v = pick();\n    match v {\n        1 => return,\n        _ => panic!(\"unexpected {}\", v),\n    }\n}\n",
		})
		if n := countFindings(rep); n != 0 {
			t.Fatalf("expected T409 quiet on Rust match with return + failing wildcard, got %d findings: %+v", n, rep.Groups)
		}
	})

	t.Run("js_switch_return_default_throw_quiet", func(t *testing.T) {
		rep := scanSingle(t, map[string]string{
			"package.json":   "{\"name\":\"demo\"}\n",
			"test/s.test.js": "function pick() { return 1; }\n\ntest('switch', () => {\n  const v = pick();\n  switch (v) {\n    case 1:\n      return;\n    default:\n      throw new Error('unexpected');\n  }\n});\n",
		})
		if n := countFindings(rep); n != 0 {
			t.Fatalf("expected T409 quiet on JS switch with return + failing default, got %d findings: %+v", n, rep.Groups)
		}
	})
}
