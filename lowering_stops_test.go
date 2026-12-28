package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// Repeated helper calls exhaust the node allowance without a large source file.
func rowsOverSizeLimit() string {
	return "import pytest\n@pytest.mark.parametrize('i',[1,2])\ndef test_big(i):\n    def helper(n):\n" + strings.Repeat("        n\n", 350) +
		strings.Repeat("    helper(i)\n", 310) +
		"    assert True\n"
}

func callsOverSizeLimit() string {
	return "helper:=func(n int){\n" + strings.Repeat("_ = n\n", 200) + "}\n" + strings.Repeat("helper(2)\n", 310)
}

func TestReadingStops(t *testing.T) {
	parent := "package p\nimport \"testing\"\nfunc TestBig(t *testing.T){\n t.Run(\"part\",func(t *testing.T){\n" +
		callsOverSizeLimit() + "if true != true { t.Fatal() }\n})\n}\n"
	paths := "def test_routes():\n"
	for i := range 12 {
		paths += fmt.Sprintf("    if route%d():\n        assert check%d()\n", i, i)
	}
	initFactTestRepo(t, map[string]string{"test_many.py": rowsOverSizeLimit(), "many_test.go": parent, "test_paths.py": paths})
	plan := bundledPlanForTests(t)
	scan := func(path string) engine.Run {
		return mustScan(t, plan, engine.Options{Severity: "low", Paths: []string{path}}).Run
	}
	for _, tc := range []struct {
		path     string
		warnings int
	}{{"test_many.py", 1}, {"many_test.go", 2}} {
		r := scan(tc.path)
		if r.Tests != 2 || r.Checks != 0 || r.Truncated != 2 || r.Unknowns.Causes[graph.SizeLimit] != 2 {
			t.Errorf("%s: tests %d checks %d cuts %d causes %v", tc.path, r.Tests, r.Checks, r.Truncated, r.Unknowns.Causes)
		}
		if len(r.Warnings) != tc.warnings || len(r.Cuts()) != 1 || r.NotInFull() == "" {
			t.Errorf("%s: %v, warnings %v", tc.path, r.Cuts(), r.Warnings)
		}
	}
	merged := scan("test_paths.py")
	if merged.Unknowns.Causes["path limit"] == 0 || merged.Checks != 12 || merged.Truncated != 0 || len(merged.Cuts()) != 0 || merged.NotInFull() != "" {
		t.Errorf("path merge: checks %d cuts %v causes %v", merged.Checks, merged.Cuts(), merged.Unknowns.Causes)
	}
}

func TestReadingStopFormats(t *testing.T) {
	initFactTestRepo(t, map[string]string{"test_many.py": rowsOverSizeLimit()})
	out, err := captureStdout(t, func() error { return run([]string{"scan", "--gate", "test_many.py"}) })
	if err != nil || !strings.Contains(out, "test_many.py:") || !strings.Contains(out, graph.SizeLimit) {
		t.Errorf("default gate: %v %q", err, out)
	}
	report := mustScan(t, bundledPlanForTests(t), engine.Options{Severity: "low"})
	var md strings.Builder
	if err := writeMarkdown(&md, report, nil, nil, true); err != nil {
		t.Fatal(err)
	}
	qualified := false
	for _, line := range strings.Split(md.String(), "\n") {
		if strings.HasPrefix(line, "Gate:") && strings.Contains(line, report.Run.NotInFull()) {
			qualified = true
		}
	}
	if !qualified || report.Run.NotInFull() == "" {
		t.Errorf("unqualified gate: %s", md.String())
	}
	var sarif strings.Builder
	if err := writeSARIF(&sarif, report, nil, false); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Runs []struct {
			Invocations []struct {
				Notifications []struct {
					Message struct{ Text string }
				} `json:"toolExecutionNotifications"`
			}
			Properties struct{ Analysis engine.Run }
		}
	}
	if err := json.Unmarshal([]byte(sarif.String()), &doc); err != nil {
		t.Fatal(err)
	}
	analysis := doc.Runs[0].Properties.Analysis
	if analysis.Truncated != 2 || len(analysis.Warnings) != 1 {
		t.Fatalf("serialized report: %d cuts, warnings %v", analysis.Truncated, analysis.Warnings)
	}
	for _, n := range doc.Runs[0].Invocations[0].Notifications {
		if n.Message.Text == analysis.Warnings[0] {
			return
		}
	}
	t.Error("missing stop notification")
}

func TestPendingChildGate(t *testing.T) {
	const rules = `schema: thinmint.rules/v1
rules:
- id: Local
  title: Constant check
  scope: test
  severity: high
  claim: cannot_fail
  gate: true
  select:
    from: test.checks
    as: c
    where:
      call: [check.positive_constant, c]
  risk: The assertion is true by construction.
  advice: Check an actual result.
  witness: source_span
- id: Reached
  title: Reached constant check
  scope: test
  severity: high
  claim: cannot_fail
  gate: true
  select:
    from: test.checks
    as: c
    where:
      all:
      - call: [check.positive_constant, c]
      - fact: [on_modeled_path, test, c]
  risk: A path reaches an assertion that is true by construction.
  advice: Check an actual result.
  witness: source_span
`
	path := filepath.Join(t.TempDir(), "rules.yaml")
	if err := os.WriteFile(path, []byte(rules), 0600); err != nil {
		t.Fatal(err)
	}
	plan, err := compile(path, false)
	if err != nil {
		t.Fatal(err)
	}
	source := `package p
import ("testing";"github.com/stretchr/testify/assert")
func TestFlow(t *testing.T) {
 t.Run("earlier",func(t *testing.T){ assert.True(t,true) })
` + callsOverSizeLimit() + `
 t.SkipNow()
 t.Run("later",func(t *testing.T){ assert.True(t,true) })
}
`
	base := stageFixture(t, map[string]string{"p.go": "package p\n"}, map[string]string{"flow_test.go": source})
	for _, rev := range []string{"", base} {
		r := mustScan(t, plan, engine.Options{Base: rev, Severity: "low"})
		gated := r.GateFindings(rev != "")
		if r.Run.Truncated != 1 || r.Run.Unknowns.Causes[graph.SizeLimit] != 1 || len(r.Groups) != 2 || len(gated) != 2 {
			t.Fatalf("base %q: cuts %v, groups %d, gated %d", rev, r.Run.Cuts(), len(r.Groups), len(gated))
		}
		for _, g := range r.Groups {
			switch g.Test {
			case "TestFlow/earlier":
				if g.Incomplete || len(g.Findings) != 2 {
					t.Errorf("lost the started child's evidence: %+v", g)
				}
			case "TestFlow/later":
				if !g.Incomplete || len(g.Findings) != 1 || g.Findings[0].Rule.ID != "Local" {
					t.Errorf("want only incomplete local evidence: %+v", g)
					continue
				}
				for _, f := range gated {
					if f.ID == g.Findings[0].ID {
						t.Error("gated an unconfirmed start")
					}
				}
			default:
				t.Errorf("unexpected group %s", g.Test)
			}
		}
	}
}
