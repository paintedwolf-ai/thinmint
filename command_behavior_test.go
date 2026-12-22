package main

import (
	"github.com/paintedwolf-ai/thinmint/internal/cli"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/test/invariants/cliinterface"

	"encoding/json"
	"fmt"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const weakDualSameRulePy = `def compute():
    return 42

def test_first_tautology():
    x = compute()
    assert True

def test_second_tautology():
    y = compute()
    assert True
`

const targetProdPy = `def totals(n):
    if n > 0:
        return [1, 2]
    return [3, 4]
`

const targetExamplesPy = `from prod import totals

def test_bare_comparison():
    items = totals(1)
    items == [1, 2]

def test_size_only():
    items = totals(1)
    assert len(items) == 2
`

const validExplicitRuleYAML = `schema: thinmint.rules/v1
rules:
  - id: E901
    title: Explicit test rule
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [check_operator, item, inert]
    witness: source_span
    risk: Bare comparison cannot fail the test.
    advice: Wrap the comparison in assert.
`

const invalidSchemaRuleYAML = `schema: thinmint.rules/v1
rules:
  - id: E902
    title: Missing required claim class
    scope: test
    severity: low
    select:
      from: test.checks
      as: item
      where:
        fact: [check_operator, item, inert]
    witness: source_span
    risk: Missing claim must fail schema validation.
    advice: Add a claim class.
`

func TestCommandBehavior(t *testing.T) {
	bin := buildThinmintBinary(t)
	t.Run("formats-agree-on-findings", func(t *testing.T) {

		dir := initGitFixture(t, map[string]string{"test_dual.py": weakDualSameRulePy})

		cmdJSON := exec.Command(bin, "scan", "--format", "json")
		cmdJSON.Dir = dir
		rawJSON, err := cmdJSON.Output()
		if err := err; err != nil {
			t.Fatal(err)
		}
		var jRep engine.Report
		if err := json.Unmarshal(rawJSON, &jRep); err != nil {
			t.Fatal(err)
		}

		cmdSARIF := exec.Command(bin, "scan", "--format", "sarif")
		cmdSARIF.Dir = dir
		rawSARIF, err := cmdSARIF.Output()
		if err := err; err != nil {
			t.Fatal(err)
		}
		var sRep SARIFReport
		if err := json.Unmarshal(rawSARIF, &sRep); err != nil {
			t.Fatal(err)
		}

		if len(jRep.Groups) == 0 {
			t.Fatal("empty selection:", "dual same-rule finding groups")
		}
		for _, msg := range CheckFormatAgreement(jRep, sRep, dir) {
			t.Errorf("%s", msg)
		}
	})
	t.Run("no-autoload-from-scanned-repo", func(t *testing.T) {

		dir := initGitFixture(t, map[string]string{
			"prod.py":        targetProdPy,
			"test_target.py": targetExamplesPy,
			".thinmint.yaml": "not: [valid: yaml",
			"rules.yaml":     "not: [valid: yaml",
		})
		// Default scan ignores malformed policy files in scanned repo.
		cmd := exec.Command(bin, "scan", "--format", "json")
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("thinmint failed when scanned repo contained invalid policy files: %v\n%s", err, string(out))
		}

		// Explicit valid --rules-file loads and scans cleanly (exit 0).
		policyDir, err := os.MkdirTemp(t.TempDir(), "policy-")
		if err := err; err != nil {
			t.Fatal(err)
		}
		validPolicy := filepath.Join(policyDir, "valid.yaml")
		invalidPolicy := filepath.Join(policyDir, "invalid.yaml")
		if err := os.WriteFile(validPolicy, []byte(validExplicitRuleYAML), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(invalidPolicy, []byte(invalidSchemaRuleYAML), 0o644); err != nil {
			t.Fatal(err)
		}

		cmdValid := exec.Command(bin, "scan", "--format", "json", "--rules-file", validPolicy)
		cmdValid.Dir = dir
		rawValid, err := cmdValid.Output()
		if err != nil {
			t.Errorf("explicit valid --rules-file failed: %v", err)
		} else {
			var rep engine.Report
			if err := json.Unmarshal(rawValid, &rep); err != nil {
				t.Fatal(err)
			}
			sawE901 := false
			for _, g := range rep.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == "E901" {
						sawE901 = true
					}
				}
			}
			if !sawE901 {
				t.Errorf("explicit valid --rules-file did not emit E901 on bare comparison")
			}
		}

		// Explicit schema-invalid --rules-file fails with exit 2.
		cmdInvalid := exec.Command(bin, "scan", "--format", "json", "--rules-file", invalidPolicy)
		cmdInvalid.Dir = dir
		err = cmdInvalid.Run()
		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 2 {
			t.Errorf("explicit schema-invalid --rules-file exit = %v, want exit 2", err)
		}

		// thinmint rules validate enforces schema (0 on valid, 2 on invalid).
		if out, err := exec.Command(bin, "rules", "validate", validPolicy).CombinedOutput(); err != nil {
			t.Errorf("rules validate valid.yaml failed: %v\n%s", err, string(out))
		}
		err = exec.Command(bin, "rules", "validate", invalidPolicy).Run()
		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 2 {
			t.Errorf("rules validate invalid.yaml exit = %v, want exit 2", err)
		}
	})
	t.Run("target-examples-and-exit-codes", func(t *testing.T) {

		dir := initGitFixture(t, map[string]string{
			"prod.py":        targetProdPy,
			"test_target.py": targetExamplesPy,
		})

		// Invalid format exits 2.
		bad := exec.Command(bin, "scan", "--format", "html")
		bad.Dir = dir
		err := bad.Run()
		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 2 {
			t.Errorf("invalid format exit code = %v, want 2", err)
		}

		// Target-state examples: inert bare comparison (cannot_fail) and
		// size-only check (admits) exit 0 without --gate and fire distinct
		// bundled rules.
		plan := bundledPlanForTests(t)
		bundled := map[string]bool{}
		for _, rule := range plan.Rules {
			bundled[rule.ID] = true
		}
		cmd := exec.Command(bin, "scan", "--format", "json")
		cmd.Dir = dir
		raw, err := cmd.Output()
		if err := err; err != nil {
			t.Fatal(err)
		}
		var rep engine.Report
		if err := json.Unmarshal(raw, &rep); err != nil {
			t.Fatal(err)
		}

		var bareRule, sizeRule string
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				if g.Test == "test_bare_comparison" && bundled[f.Rule.ID] && f.Rule.Claim == "cannot_fail" {
					bareRule = f.Rule.ID
				}
				if g.Test == "test_size_only" && bundled[f.Rule.ID] && f.Rule.Claim == "admits" {
					sizeRule = f.Rule.ID
				}
			}
		}
		if bareRule == "" {
			t.Errorf("target example test_bare_comparison did not produce a bundled cannot_fail finding")
		}
		if sizeRule == "" {
			t.Errorf("target example test_size_only did not produce a bundled admits finding")
		}
		if bareRule != "" && bareRule == sizeRule {
			t.Errorf("target examples produced identical rule ID %q for cannot_fail and admits", bareRule)
		}

		// --gate exit contract with explicit custom policy (gate: true vs advisory gate: false).
		gatedPolicy := filepath.Join(t.TempDir(), "gated.yaml")
		advisoryPolicy := filepath.Join(t.TempDir(), "advisory.yaml")
		const policyTemplate = `schema: thinmint.rules/v1
rules:
  - id: P900
    title: Constant check
    scope: test
    severity: high
    claim: cannot_fail
    gate: %s
    select:
      from: test.checks
      as: item
      where:
        fact: [check_operator, item, inert]
    witness: source_span
    risk: Constant check cannot fail.
    advice: Check the production value.
`
		if err := os.WriteFile(gatedPolicy, []byte(fmt.Sprintf(policyTemplate, "true")), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(advisoryPolicy, []byte(fmt.Sprintf(policyTemplate, "false")), 0o644); err != nil {
			t.Fatal(err)
		}

		// 1. Gated rule (gate: true) on a matching test exits 1.
		gateFail := exec.Command(bin, "scan", "--rules-file", gatedPolicy, "--gate", "--format", "json")
		gateFail.Dir = dir
		err = gateFail.Run()
		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 {
			t.Errorf("scan --gate with gate:true rule exit = %v, want exit 1", err)
		}

		// 2. Identical advisory control (gate: false) on the same test exits 0.
		gateAdvisory := exec.Command(bin, "scan", "--rules-file", advisoryPolicy, "--gate", "--format", "json")
		gateAdvisory.Dir = dir
		if out, err := gateAdvisory.CombinedOutput(); err != nil {
			t.Errorf("scan --gate with advisory (gate:false) rule failed: %v\n%s", err, string(out))
		}

		// 3. Gated rule on a clean repo exits 0.
		cleanDir := initGitFixture(t, map[string]string{
			"prod.py":       targetProdPy,
			"test_clean.py": "from prod import compute\ndef test_strong():\n    assert compute(1) == 2\n",
		})
		gateClean := exec.Command(bin, "scan", "--rules-file", gatedPolicy, "--gate", "--format", "json")
		gateClean.Dir = cleanDir
		if out, err := gateClean.CombinedOutput(); err != nil {
			t.Errorf("scan --gate on clean repo failed: %v\n%s", err, string(out))
		}

		// 4. --gate exits 2 on operational error (non-git directory).
		nonGit := t.TempDir()
		gateErr := exec.Command(bin, "scan", "--rules-file", gatedPolicy, "--gate", "--format", "json")
		gateErr.Dir = nonGit
		err = gateErr.Run()
		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 2 {
			t.Errorf("scan --gate outside git repo exit = %v, want exit 2", err)
		}
	})
}

func TestApprovedCommands(t *testing.T) {
	bin := buildThinmintBinary(t)
	specByCmd := map[string][]cli.FlagSpec{}
	helpByCmd := map[string]map[string]string{}
	var specCmds []string
	for _, cmd := range cli.Commands {
		specByCmd[cmd.Name] = cmd.Flags
		specCmds = append(specCmds, cmd.Name)
		helpOut, err := exec.Command(bin, cmd.Name, "--help").CombinedOutput()
		if len(cmd.Flags) > 0 && err != nil {
			t.Errorf("thinmint %s --help failed: %v\n%s", cmd.Name, err, string(helpOut))
		}
		helpByCmd[cmd.Name] = cliinterface.ParseHelpFlags(string(helpOut))
	}

	for _, msg := range cliinterface.CheckCommandFlagParity(specByCmd, helpByCmd) {
		t.Error(msg)
	}
	topHelpOut, err := exec.Command(bin, "--help").CombinedOutput()
	if err != nil {
		t.Errorf("thinmint --help failed: %v\n%s", err, string(topHelpOut))
	}
	topHelpCmds := cliinterface.ParseTopLevelHelpCommands(string(topHelpOut))
	for _, msg := range cliinterface.CheckCommandSurfaceParity(cliinterface.ExpectedCommands, specCmds, topHelpCmds) {
		t.Errorf("%s", msg)
	}

	// Exercise every approved top-level command on the built binary against
	// an inert fixture with command-specific structural assertions so dead
	// or swapped command handlers fail even if listed in cli.Commands and --help.
	plan := bundledPlanForTests(t)
	fwSet := frameworks.Builtin()
	wantProbe := CommandProbeExpectations{
		LanguagesMarkdown: graph.CapabilityMatrixMarkdown(fwSet),
		CatalogDigest:     plan.Digest,
	}
	if len(plan.Predicates) > 0 {
		wantProbe.SamplePredicate = plan.Predicates[0].Name
	}
	if len(fwSet.Tables) > 0 {
		wantProbe.SampleFramework = fwSet.Tables[0].Framework
	}
	probeDir := initGitFixture(t, map[string]string{
		"prod.py":        targetProdPy,
		"test_target.py": targetExamplesPy,
	})
	for _, msg := range ProbeApprovedCommands(bin, probeDir, wantProbe) {
		t.Errorf("%s", msg)
	}

}
