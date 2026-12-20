// Package cliinterface holds invariants over thinmint's CLI command table,
// output format agreement, exit status contract, and policy-loading isolation.
package cliinterface

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

var removedFlags = map[string]bool{
	"at":         true,
	"redact":     true,
	"compiler":   true,
	"typescript": true,
}

var removedCommands = map[string]bool{
	"inventory": true,
	"eval":      true,
}

// SARIFReport is the typed subset of SARIF 2.1.0 validated by SI09 invariants.
type SARIFReport struct {
	Version string     `json:"version"`
	Runs    []SARIFRun `json:"runs"`
}

// SARIFRun is one run entry in a SARIF 2.1.0 report.
type SARIFRun struct {
	Tool struct {
		Driver struct {
			Name  string `json:"name"`
			Rules []struct {
				ID   string `json:"id"`
				Help struct {
					Text string `json:"text"`
				} `json:"help"`
			} `json:"rules"`
		} `json:"driver"`
	} `json:"tool"`
	Results []SARIFResult `json:"results"`
}

// SARIFResult is one result entry in a SARIF 2.1.0 report.
type SARIFResult struct {
	RuleID  string `json:"ruleId"`
	Message struct {
		Text string `json:"text"`
	} `json:"message"`
	Locations []struct {
		PhysicalLocation struct {
			ArtifactLocation struct {
				URI string `json:"uri"`
			} `json:"artifactLocation"`
			Region struct {
				StartLine int `json:"startLine"`
			} `json:"region"`
		} `json:"physicalLocation"`
	} `json:"locations"`
	PartialFingerprints map[string]string `json:"partialFingerprints"`
	Properties          struct {
		Claim string `json:"claim"`
		Test  string `json:"test"`
	} `json:"properties"`
}

func initGitFixture(r *invariants.Run, files map[string]string) string {
	dir, err := os.MkdirTemp(r.Scratch(), "cli-fixture-")
	r.Must(err)
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			r.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-q")
	for rel, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		r.Must(os.MkdirAll(filepath.Dir(full), 0o755))
		r.Must(os.WriteFile(full, []byte(body), 0o644))
	}
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")
	return dir
}

// ExtractMainFlags walks a parsed main.go AST and returns all flag names
// registered on flag.FlagSet.
func ExtractMainFlags(file *ast.File) []string {
	seen := map[string]bool{}
	var out []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		var nameIdx int
		switch sel.Sel.Name {
		case "String", "Bool", "Int", "Func":
			nameIdx = 0
		case "StringVar", "BoolVar", "IntVar":
			nameIdx = 1
		default:
			return true
		}
		if len(call.Args) <= nameIdx {
			return true
		}
		lit, ok := call.Args[nameIdx].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		name, err := strconv.Unquote(lit.Value)
		if err != nil || name == "" || seen[name] {
			return true
		}
		seen[name] = true
		out = append(out, name)
		return true
	})
	slices.Sort(out)
	return out
}

// CheckFlagBidirectionalParity detects undocumented flags in BOTH directions:
// flags implemented in main.go but absent from cli.CommonFlags, and flags
// declared in cli.CommonFlags but absent from main.go, as well as removed flags.
func CheckFlagBidirectionalParity(specFlags, implFlags []string) []string {
	var errs []string
	specSet := map[string]bool{}
	for _, f := range specFlags {
		specSet[f] = true
		if removedFlags[f] {
			errs = append(errs, fmt.Sprintf("removed flag --%s present in CLI spec", f))
		}
	}
	implSet := map[string]bool{}
	for _, f := range implFlags {
		implSet[f] = true
		if removedFlags[f] {
			errs = append(errs, fmt.Sprintf("removed flag --%s present in CLI implementation", f))
		}
	}
	for _, f := range implFlags {
		if !specSet[f] {
			errs = append(errs, fmt.Sprintf("undocumented flag --%s registered in main.go but missing from cli spec", f))
		}
	}
	for _, f := range specFlags {
		if !implSet[f] {
			errs = append(errs, fmt.Sprintf("documented flag --%s in cli spec is not registered in main.go", f))
		}
	}
	return errs
}

// CheckFormatAgreement verifies cross-format identity agreement (exact
// RuleID|FindingID|Claim multisets), SARIF 2.1.0 structural validity, and
// per-finding claim class, in-bounds file span, and filled advice without
// comparing report text snapshots.
func CheckFormatAgreement(jRep engine.Report, sRep SARIFReport, repoRoot string) []string {
	var errs []string
	var jsonKeys []string
	lineCache := map[string]int{}
	fileLines := func(rel string) (int, bool) {
		if n, ok := lineCache[rel]; ok {
			return n, true
		}
		if repoRoot == "" {
			return 0, true
		}
		raw, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(rel)))
		if err != nil {
			return 0, false
		}
		n := strings.Count(string(raw), "\n") + 1
		lineCache[rel] = n
		return n, true
	}

	for _, g := range jRep.Groups {
		for _, f := range g.Findings {
			if f.ID == "" {
				errs = append(errs, fmt.Sprintf("JSON finding %s|%s has empty ID", g.Test, f.Rule.ID))
			}
			if f.Rule.Claim != "cannot_fail" && f.Rule.Claim != "admits" {
				errs = append(errs, fmt.Sprintf("JSON finding %s has invalid claim class %q", f.ID, f.Rule.Claim))
			}
			if strings.TrimSpace(f.Rule.Advice) == "" || strings.Contains(f.Rule.Advice, "{{") || strings.Contains(f.Rule.Advice, "<TODO>") {
				errs = append(errs, fmt.Sprintf("JSON finding %s has empty or unfilled advice %q", f.ID, f.Rule.Advice))
			}
			if f.Span.Path == "" || f.Span.Line < 1 {
				errs = append(errs, fmt.Sprintf("JSON finding %s has invalid span %s:%d", f.ID, f.Span.Path, f.Span.Line))
			} else if maxLine, ok := fileLines(f.Span.Path); !ok {
				errs = append(errs, fmt.Sprintf("JSON finding %s span path %q does not exist under repo root", f.ID, f.Span.Path))
			} else if maxLine > 0 && f.Span.Line > maxLine {
				errs = append(errs, fmt.Sprintf("JSON finding %s span line %d exceeds %s line count %d", f.ID, f.Span.Line, f.Span.Path, maxLine))
			}
			jsonKeys = append(jsonKeys, fmt.Sprintf("%s|%s|%s", f.Rule.ID, f.ID, f.Rule.Claim))
		}
	}
	slices.Sort(jsonKeys)
	if len(jsonKeys) == 0 {
		errs = append(errs, "JSON report produced zero findings")
	}

	if sRep.Version != "2.1.0" {
		errs = append(errs, fmt.Sprintf("SARIF version = %q, want 2.1.0", sRep.Version))
	}
	if len(sRep.Runs) == 0 {
		errs = append(errs, "SARIF report has no runs")
		return errs
	}
	var sarifKeys []string
	for _, run := range sRep.Runs {
		if run.Tool.Driver.Name != "thinmint" {
			errs = append(errs, fmt.Sprintf("SARIF tool.driver.name = %q, want thinmint", run.Tool.Driver.Name))
		}
		declaredRules := map[string]bool{}
		for _, r := range run.Tool.Driver.Rules {
			declaredRules[r.ID] = true
			if strings.TrimSpace(r.Help.Text) == "" {
				errs = append(errs, fmt.Sprintf("SARIF driver rule %q missing help advice text", r.ID))
			}
		}
		for _, res := range run.Results {
			if !declaredRules[res.RuleID] {
				errs = append(errs, fmt.Sprintf("SARIF result ruleId %q missing from tool.driver.rules", res.RuleID))
			}
			if strings.TrimSpace(res.Message.Text) == "" {
				errs = append(errs, fmt.Sprintf("SARIF result %q has empty message.text", res.RuleID))
			}
			if len(res.Locations) == 0 || res.Locations[0].PhysicalLocation.ArtifactLocation.URI == "" || res.Locations[0].PhysicalLocation.Region.StartLine < 1 {
				errs = append(errs, fmt.Sprintf("SARIF result %q missing valid physicalLocation", res.RuleID))
			}
			fp := res.PartialFingerprints["thinmint/v1"]
			if fp == "" {
				errs = append(errs, fmt.Sprintf("SARIF result %q missing partialFingerprints[thinmint/v1]", res.RuleID))
			}
			sarifKeys = append(sarifKeys, fmt.Sprintf("%s|%s|%s", res.RuleID, fp, res.Properties.Claim))
		}
	}
	slices.Sort(sarifKeys)
	if !slices.Equal(jsonKeys, sarifKeys) {
		errs = append(errs, fmt.Sprintf("cross-format finding identity/claim drift: JSON=%v SARIF=%v", jsonKeys, sarifKeys))
	}
	return errs
}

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
        fact: [inert, item]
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
        fact: [inert, item]
    witness: source_span
    risk: Missing claim must fail schema validation.
    advice: Add a claim class.
`

// Family is the CLI and report interface invariant table.
var Family = invariants.Family{
	Name: "interface",
	Invariants: []invariants.Invariant{
		{
			Name: "cli-is-closed-set",
			Anchors: []invariants.Anchor{
				invariants.Decl("internal/cli", "Commands"),
				invariants.GoPath("main.go"),
			},
			Check: func(r *invariants.Run) {
				cmds := invariants.Commands(r.Corpus)
				r.Expect(len(cmds), "CLI commands")
				wantFormats := []string{"text", "json", "sarif"}
				specFlagSet := map[string]bool{}
				var specFlags []string
				for _, cmd := range cmds {
					if removedCommands[cmd.Name] {
						r.Report("removed command %q reappeared in cli.Commands", cmd.Name)
					}
					for _, fl := range cmd.Flags {
						if !specFlagSet[fl.Name] {
							specFlagSet[fl.Name] = true
							specFlags = append(specFlags, fl.Name)
						}
					}
					if cmd.Name == "scan" || cmd.Name == "explain" {
						if !slices.Equal(cmd.Formats, wantFormats) {
							r.Report("command %q formats = %v, want %v", cmd.Name, cmd.Formats, wantFormats)
						}
					}
				}
				slices.Sort(specFlags)

				mainFile := r.GoFile("main.go")
				if mainFile == nil {
					return
				}
				implFlags := ExtractMainFlags(mainFile.Syntax())
				r.Expect(len(implFlags), "CLI flags registered in main.go")
				for _, msg := range CheckFlagBidirectionalParity(specFlags, implFlags) {
					r.Report("%s", msg)
				}
			},
		},
		{
			Name: "formats-agree-on-findings",
			Anchors: []invariants.Anchor{
				invariants.GoPath("main.go"),
				invariants.GoPath("output_views.go"),
			},
			Check: func(r *invariants.Run) {
				bin := invariants.Binary(r.Corpus)
				dir := initGitFixture(r, map[string]string{"test_dual.py": weakDualSameRulePy})

				cmdJSON := exec.Command(bin, "scan", "--format", "json")
				cmdJSON.Dir = dir
				rawJSON, err := cmdJSON.Output()
				r.Must(err)
				var jRep engine.Report
				r.Must(json.Unmarshal(rawJSON, &jRep))

				cmdSARIF := exec.Command(bin, "scan", "--format", "sarif")
				cmdSARIF.Dir = dir
				rawSARIF, err := cmdSARIF.Output()
				r.Must(err)
				var sRep SARIFReport
				r.Must(json.Unmarshal(rawSARIF, &sRep))

				r.Expect(len(jRep.Groups), "dual same-rule finding groups")
				for _, msg := range CheckFormatAgreement(jRep, sRep, dir) {
					r.Report("%s", msg)
				}
			},
		},
		{
			Name: "no-autoload-from-scanned-repo",
			Anchors: []invariants.Anchor{
				invariants.GoPath("main.go"),
			},
			Check: func(r *invariants.Run) {
				bin := invariants.Binary(r.Corpus)
				dir := initGitFixture(r, map[string]string{
					"prod.py":        targetProdPy,
					"test_target.py": targetExamplesPy,
					".thinmint.yaml": "not: [valid: yaml",
					"rules.yaml":     "not: [valid: yaml",
				})
				// Default scan ignores malformed policy files in scanned repo.
				cmd := exec.Command(bin, "scan", "--format", "json")
				cmd.Dir = dir
				if out, err := cmd.CombinedOutput(); err != nil {
					r.Report("thinmint failed when scanned repo contained invalid policy files: %v\n%s", err, string(out))
				}

				// Explicit valid --rules-file loads and scans cleanly (exit 0).
				policyDir, err := os.MkdirTemp(r.Scratch(), "policy-")
				r.Must(err)
				validPolicy := filepath.Join(policyDir, "valid.yaml")
				invalidPolicy := filepath.Join(policyDir, "invalid.yaml")
				r.Must(os.WriteFile(validPolicy, []byte(validExplicitRuleYAML), 0o644))
				r.Must(os.WriteFile(invalidPolicy, []byte(invalidSchemaRuleYAML), 0o644))

				cmdValid := exec.Command(bin, "scan", "--format", "json", "--rules-file", validPolicy)
				cmdValid.Dir = dir
				rawValid, err := cmdValid.Output()
				if err != nil {
					r.Report("explicit valid --rules-file failed: %v", err)
				} else {
					var rep engine.Report
					r.Must(json.Unmarshal(rawValid, &rep))
					sawE901 := false
					for _, g := range rep.Groups {
						for _, f := range g.Findings {
							if f.Rule.ID == "E901" {
								sawE901 = true
							}
						}
					}
					if !sawE901 {
						r.Report("explicit valid --rules-file did not emit E901 on bare comparison")
					}
				}

				// Explicit schema-invalid --rules-file fails with exit 2.
				cmdInvalid := exec.Command(bin, "scan", "--format", "json", "--rules-file", invalidPolicy)
				cmdInvalid.Dir = dir
				err = cmdInvalid.Run()
				if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 2 {
					r.Report("explicit schema-invalid --rules-file exit = %v, want exit 2", err)
				}

				// thinmint rules validate enforces schema (0 on valid, 2 on invalid).
				if out, err := exec.Command(bin, "rules", "validate", validPolicy).CombinedOutput(); err != nil {
					r.Report("rules validate valid.yaml failed: %v\n%s", err, string(out))
				}
				err = exec.Command(bin, "rules", "validate", invalidPolicy).Run()
				if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 2 {
					r.Report("rules validate invalid.yaml exit = %v, want exit 2", err)
				}
			},
		},
		{
			Name: "target-examples-and-exit-codes",
			Anchors: []invariants.Anchor{
				invariants.GoPath("main.go"),
			},
			Check: func(r *invariants.Run) {
				bin := invariants.Binary(r.Corpus)
				dir := initGitFixture(r, map[string]string{
					"prod.py":        targetProdPy,
					"test_target.py": targetExamplesPy,
				})

				// Invalid format exits 2.
				bad := exec.Command(bin, "scan", "--format", "html")
				bad.Dir = dir
				err := bad.Run()
				if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 2 {
					r.Report("invalid format exit code = %v, want 2", err)
				}

				// Target-state examples: T408 (cannot_fail) and T703 (admits) exit 0 without --gate.
				cmd := exec.Command(bin, "scan", "--format", "json")
				cmd.Dir = dir
				raw, err := cmd.Output()
				r.Must(err)
				var rep engine.Report
				r.Must(json.Unmarshal(raw, &rep))

				var sawT408CannotFail, sawT703Admits bool
				for _, g := range rep.Groups {
					for _, f := range g.Findings {
						if g.Test == "test_bare_comparison" && f.Rule.ID == "T408" && f.Rule.Claim == "cannot_fail" {
							sawT408CannotFail = true
						}
						if g.Test == "test_size_only" && f.Rule.ID == "T703" && f.Rule.Claim == "admits" {
							sawT703Admits = true
						}
					}
				}
				if !sawT408CannotFail {
					r.Report("target example test_bare_comparison did not produce T408 with claim cannot_fail")
				}
				if !sawT703Admits {
					r.Report("target example test_size_only did not produce T703 with claim admits")
				}
			},
		},
	},
}
