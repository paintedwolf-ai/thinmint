// Package cliinterface holds invariants over thinmint's CLI command table,
// output format agreement, exit status contract, and policy-loading isolation.
package cliinterface

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/token"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/cli"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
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
		case "String", "Bool", "Int", "Int64", "Uint", "Uint64", "Float64", "Duration", "Func", "BoolFunc":
			nameIdx = 0
		case "StringVar", "BoolVar", "IntVar", "Int64Var", "UintVar", "Uint64Var", "Float64Var", "DurationVar", "TextVar", "Var":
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

var (
	inlineCodeSpanRe = regexp.MustCompile("`([^`\n]+)`")
	identTokenRe     = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	longFlagTokenRe  = regexp.MustCompile(`^--([a-z][a-z0-9-]*)(?:=.*)?$`)
)

// DocCLI holds commands, flags, and explicit (command, flag) invocation pairs
// extracted from repository Markdown documentation independently of generated
// CLI help.
type DocCLI struct {
	Commands []string
	Flags    []string
	CmdFlags map[string][]string
}

// ExtractDocCLI extracts documented `thinmint <cmd>` commands, explicit
// `(command, flag)` pairs from `thinmint <cmd> ...` invocations, and standalone
// `--<flag>` references from inline code spans across repository Markdown docs.
// Options belonging to unrelated tools (e.g. `git diff --check`) are ignored.
func ExtractDocCLI(docs map[string]string) DocCLI {
	cmdSet := map[string]bool{}
	flagSet := map[string]bool{}
	cmdFlagSet := map[string]map[string]bool{}
	for _, body := range docs {
		for _, span := range inlineCodeSpanRe.FindAllStringSubmatch(body, -1) {
			code := strings.TrimSpace(span[1])
			if strings.HasPrefix(code, "thinmint ") {
				toks := strings.Fields(code)
				if len(toks) < 2 || !identTokenRe.MatchString(toks[1]) {
					continue
				}
				cmd := toks[1]
				cmdSet[cmd] = true
				for _, tok := range toks[2:] {
					m := longFlagTokenRe.FindStringSubmatch(tok)
					if len(m) == 2 && m[1] != "help" {
						flagSet[m[1]] = true
						if cmdFlagSet[cmd] == nil {
							cmdFlagSet[cmd] = map[string]bool{}
						}
						cmdFlagSet[cmd][m[1]] = true
					}
				}
			} else if strings.HasPrefix(code, "--") {
				toks := strings.Fields(code)
				if len(toks) == 0 {
					continue
				}
				if m := longFlagTokenRe.FindStringSubmatch(toks[0]); len(m) == 2 && m[1] != "help" {
					flagSet[m[1]] = true
				}
			}
		}
	}
	var out DocCLI
	out.CmdFlags = map[string][]string{}
	for c := range cmdSet {
		out.Commands = append(out.Commands, c)
	}
	for f := range flagSet {
		out.Flags = append(out.Flags, f)
	}
	for cmd, fset := range cmdFlagSet {
		var fs []string
		for f := range fset {
			fs = append(fs, f)
		}
		slices.Sort(fs)
		out.CmdFlags[cmd] = fs
	}
	slices.Sort(out.Commands)
	slices.Sort(out.Flags)
	return out
}

// CheckDocCLIParity compares documented commands, flags, and explicit
// `(command, flag)` invocations in README.md and docs/*.md against the typed
// per-command CLI spec independently of generated `--help` output.
func CheckDocCLIParity(specByCmd map[string][]cli.FlagSpec, doc DocCLI) []string {
	var errs []string
	specCmdSet := map[string]bool{}
	specFlagSet := map[string]bool{}
	specCmdFlagSet := map[string]map[string]bool{}
	var specCmds, specFlags []string
	for cmd, fls := range specByCmd {
		specCmdSet[cmd] = true
		specCmds = append(specCmds, cmd)
		specCmdFlagSet[cmd] = map[string]bool{}
		for _, fl := range fls {
			specCmdFlagSet[cmd][fl.Name] = true
			if !specFlagSet[fl.Name] {
				specFlagSet[fl.Name] = true
				specFlags = append(specFlags, fl.Name)
			}
		}
	}
	slices.Sort(specCmds)
	slices.Sort(specFlags)

	docCmdSet := map[string]bool{}
	for _, c := range doc.Commands {
		docCmdSet[c] = true
	}
	for _, c := range specCmds {
		if !docCmdSet[c] {
			errs = append(errs, fmt.Sprintf("command %q in cli spec is not documented in README.md or docs/", c))
		}
	}
	for _, c := range doc.Commands {
		if removedCommands[c] {
			errs = append(errs, fmt.Sprintf("removed command %q is still documented in README.md or docs/", c))
		} else if !specCmdSet[c] {
			errs = append(errs, fmt.Sprintf("documented command %q in README.md or docs/ is absent from cli spec", c))
		}
	}

	docFlagSet := map[string]bool{}
	for _, f := range doc.Flags {
		docFlagSet[f] = true
	}
	for _, f := range specFlags {
		if !docFlagSet[f] {
			errs = append(errs, fmt.Sprintf("flag --%s in cli spec is not documented in README.md or docs/", f))
		}
	}
	for _, f := range doc.Flags {
		if removedFlags[f] {
			errs = append(errs, fmt.Sprintf("removed flag --%s is still documented in README.md or docs/", f))
		} else if !specFlagSet[f] {
			errs = append(errs, fmt.Sprintf("documented flag --%s in README.md or docs/ is absent from cli spec", f))
		}
	}

	var docPairCmds []string
	for cmd := range doc.CmdFlags {
		docPairCmds = append(docPairCmds, cmd)
	}
	slices.Sort(docPairCmds)
	for _, cmd := range docPairCmds {
		allowed, ok := specCmdFlagSet[cmd]
		if !ok {
			continue
		}
		for _, fl := range doc.CmdFlags[cmd] {
			if !allowed[fl] {
				errs = append(errs, fmt.Sprintf("documented invocation `thinmint %s --%s` uses a flag not accepted by command %q", cmd, fl, cmd))
			}
		}
	}
	return errs
}

func readRepoCLIDocs(r *invariants.Run) map[string]string {
	docs := map[string]string{}
	root := r.Corpus.Root()
	readmePath := filepath.Join(root, "README.md")
	if raw, err := os.ReadFile(readmePath); err == nil {
		docs["README.md"] = string(raw)
	}
	entries, err := os.ReadDir(filepath.Join(root, "docs"))
	if err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") || e.Name() == "operators.md" {
				continue
			}
			if raw, err := os.ReadFile(filepath.Join(root, "docs", e.Name())); err == nil {
				docs[filepath.ToSlash(filepath.Join("docs", e.Name()))] = string(raw)
			}
		}
	}
	return docs
}

// ParseHelpFlags parses Go flag.FlagSet.PrintDefaults output into a map from
// flag name to its documented usage text (with trailing "(default ...)"
// annotations stripped so flags with empty usage descriptions remain empty).
func ParseHelpFlags(helpText string) map[string]string {
	out := map[string]string{}
	var current string
	var lines []string
	flush := func() {
		if current == "" {
			return
		}
		text := strings.TrimSpace(strings.Join(lines, " "))
		if idx := strings.LastIndex(text, "(default "); idx >= 0 && strings.HasSuffix(text, ")") {
			text = strings.TrimSpace(text[:idx])
		}
		out[current] = text
		current = ""
		lines = nil
	}
	for _, rawLine := range strings.Split(helpText, "\n") {
		if strings.HasPrefix(rawLine, "  -") {
			flush()
			rest := strings.TrimPrefix(rawLine, "  -")
			rest = strings.TrimPrefix(rest, "-")
			fields := strings.Fields(rest)
			if len(fields) == 0 {
				continue
			}
			current = fields[0]
			continue
		}
		if current != "" {
			if strings.HasPrefix(rawLine, "\t") || strings.HasPrefix(rawLine, "    ") {
				lines = append(lines, strings.TrimSpace(rawLine))
			} else if strings.TrimSpace(rawLine) != "" {
				flush()
			}
		}
	}
	flush()
	return out
}

// CheckCommandFlagParity compares per-command flags declared in cli.Commands
// against each command's rendered `--help` documentation and main.go's AST
// flag registrations. It catches:
//   - flags assigned to the wrong command (even when the global union matches)
//   - flags present in both spec.go and main.go that lack usage documentation
//   - undocumented flags in main.go or --help, missing flags, and removed flags
func CheckCommandFlagParity(
	specByCmd map[string][]cli.FlagSpec,
	helpByCmd map[string]map[string]string,
	mainImplFlags []string,
) []string {
	var errs []string
	var cmdNames []string
	for cmd := range specByCmd {
		cmdNames = append(cmdNames, cmd)
	}
	slices.Sort(cmdNames)

	unionSpecSet := map[string]bool{}
	var unionSpec []string

	for _, cmd := range cmdNames {
		specFlags := specByCmd[cmd]
		helpFlags := helpByCmd[cmd]
		cmdSpecSet := map[string]bool{}
		for _, fl := range specFlags {
			cmdSpecSet[fl.Name] = true
			if !unionSpecSet[fl.Name] {
				unionSpecSet[fl.Name] = true
				unionSpec = append(unionSpec, fl.Name)
			}
			if removedFlags[fl.Name] {
				errs = append(errs, fmt.Sprintf("command %q: removed flag --%s present in cli spec", cmd, fl.Name))
			}
			wantUsage := strings.TrimSpace(fl.Usage)
			if wantUsage == "" {
				errs = append(errs, fmt.Sprintf("command %q: flag --%s has empty usage documentation in cli spec", cmd, fl.Name))
			}
			helpUsage, ok := helpFlags[fl.Name]
			if !ok {
				errs = append(errs, fmt.Sprintf("command %q: flag --%s declared in cli spec is missing from thinmint %s --help", cmd, fl.Name, cmd))
				continue
			}
			if strings.TrimSpace(helpUsage) == "" {
				errs = append(errs, fmt.Sprintf("command %q: flag --%s has empty usage documentation in thinmint %s --help", cmd, fl.Name, cmd))
			} else if wantUsage != "" && !strings.Contains(helpUsage, wantUsage) {
				errs = append(errs, fmt.Sprintf("command %q: flag --%s help usage %q does not match cli spec usage %q", cmd, fl.Name, helpUsage, wantUsage))
			}
		}

		var helpNames []string
		for name := range helpFlags {
			helpNames = append(helpNames, name)
		}
		slices.Sort(helpNames)
		for _, name := range helpNames {
			if removedFlags[name] {
				errs = append(errs, fmt.Sprintf("command %q: removed flag --%s present in thinmint %s --help", cmd, name, cmd))
			}
			if !cmdSpecSet[name] {
				errs = append(errs, fmt.Sprintf("command %q: undocumented flag --%s accepted by thinmint %s --help is missing from cli spec", cmd, name, cmd))
			}
		}
	}

	for cmd := range helpByCmd {
		if _, ok := specByCmd[cmd]; !ok {
			errs = append(errs, fmt.Sprintf("undocumented command %q present in CLI help output", cmd))
		}
	}

	slices.Sort(unionSpec)
	errs = append(errs, CheckFlagBidirectionalParity(unionSpec, mainImplFlags)...)
	return errs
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
		if len(raw) == 0 {
			lineCache[rel] = 0
			return 0, true
		}
		trimmed := strings.TrimSuffix(string(raw), "\n")
		n := strings.Count(trimmed, "\n") + 1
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
			wantURI := (&url.URL{Path: "./" + f.Span.Path}).String()
			jsonKeys = append(jsonKeys, fmt.Sprintf("%s|%s|%s|%s:%d", f.Rule.ID, f.ID, f.Rule.Claim, wantURI, f.Span.Line))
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
			var uri string
			var startLine int
			if len(res.Locations) > 0 {
				uri = res.Locations[0].PhysicalLocation.ArtifactLocation.URI
				startLine = res.Locations[0].PhysicalLocation.Region.StartLine
			}
			sarifKeys = append(sarifKeys, fmt.Sprintf("%s|%s|%s|%s:%d", res.RuleID, fp, res.Properties.Claim, uri, startLine))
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

// Family is the CLI and report interface invariant table.
var Family = invariants.Family{
	Name: "interface",
	Invariants: []invariants.Invariant{
		{
			Name:  "cli-is-closed-set",
			Claim: "CLI registrations and documentation agree with the command table, so undocumented flags cannot ship.",
			Anchors: []invariants.Anchor{
				invariants.Decl("internal/cli", "Commands"),
				invariants.GoPath("main.go"),
			},
			Check: func(r *invariants.Run) {
				cmds := invariants.Commands(r.Corpus)
				r.Expect(len(cmds), "CLI commands")
				bin := invariants.Binary(r.Corpus)
				wantFormats := []string{"text", "json", "sarif", "markdown"}
				specByCmd := map[string][]cli.FlagSpec{}
				helpByCmd := map[string]map[string]string{}
				for _, cmd := range cmds {
					if removedCommands[cmd.Name] {
						r.Report("removed command %q reappeared in cli.Commands", cmd.Name)
					}
					specByCmd[cmd.Name] = cmd.Flags
					if cmd.Name == "scan" || cmd.Name == "explain" {
						if !slices.Equal(cmd.Formats, wantFormats) {
							r.Report("command %q formats = %v, want %v", cmd.Name, cmd.Formats, wantFormats)
						}
					}
					helpOut, err := exec.Command(bin, cmd.Name, "--help").CombinedOutput()
					if len(cmd.Flags) > 0 && err != nil {
						r.Report("thinmint %s --help failed: %v\n%s", cmd.Name, err, string(helpOut))
					}
					helpByCmd[cmd.Name] = ParseHelpFlags(string(helpOut))
				}

				mainFile := r.GoFile("main.go")
				if mainFile == nil {
					return
				}
				var specCmds []string
				for _, cmd := range cmds {
					specCmds = append(specCmds, cmd.Name)
				}
				topHelpOut, err := exec.Command(bin, "--help").CombinedOutput()
				if err != nil {
					r.Report("thinmint --help failed: %v\n%s", err, string(topHelpOut))
				}
				topHelpCmds := ParseTopLevelHelpCommands(string(topHelpOut))
				for _, msg := range CheckCommandSurfaceParity(ExpectedCommands, specCmds, topHelpCmds) {
					r.Report("%s", msg)
				}

				// Exercise every approved top-level command on the built binary against
				// an inert fixture with command-specific structural assertions so dead
				// or swapped command handlers fail even if listed in cli.Commands and --help.
				plan := invariants.Catalog(r.Corpus)
				fwSet := invariants.Frameworks(r.Corpus)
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
				probeDir := initGitFixture(r, map[string]string{
					"prod.py":        targetProdPy,
					"test_target.py": targetExamplesPy,
				})
				for _, msg := range ProbeApprovedCommands(bin, probeDir, wantProbe) {
					r.Report("%s", msg)
				}

				implFlags := ExtractMainFlags(mainFile.Syntax())
				r.Expect(len(implFlags), "CLI flags registered in main.go")
				for _, msg := range CheckCommandFlagParity(specByCmd, helpByCmd, implFlags) {
					r.Report("%s", msg)
				}

				docCLI := ExtractDocCLI(readRepoCLIDocs(r))
				r.Expect(len(docCLI.Commands), "documented CLI commands in README.md/docs")
				r.Expect(len(docCLI.Flags), "documented CLI flags in README.md/docs")
				for _, msg := range CheckDocCLIParity(specByCmd, docCLI) {
					r.Report("%s", msg)
				}
			},
		},
		{
			Name:  "formats-agree-on-findings",
			Claim: "Output formats agree on which findings a scan produced.",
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
			Name:  "no-autoload-from-scanned-repo",
			Claim: "Scanning a repository cannot activate policy files from that repository.",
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
			Name:  "target-examples-and-exit-codes",
			Claim: "Examples and exit codes must agree so scripts can distinguish scan results.",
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

				// Target-state examples: inert bare comparison (cannot_fail) and
				// size-only check (admits) exit 0 without --gate and fire distinct
				// bundled rules.
				plan := invariants.Catalog(r.Corpus)
				bundled := map[string]bool{}
				for _, rule := range plan.Rules {
					bundled[rule.ID] = true
				}
				cmd := exec.Command(bin, "scan", "--format", "json")
				cmd.Dir = dir
				raw, err := cmd.Output()
				r.Must(err)
				var rep engine.Report
				r.Must(json.Unmarshal(raw, &rep))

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
					r.Report("target example test_bare_comparison did not produce a bundled cannot_fail finding")
				}
				if sizeRule == "" {
					r.Report("target example test_size_only did not produce a bundled admits finding")
				}
				if bareRule != "" && bareRule == sizeRule {
					r.Report("target examples produced identical rule ID %q for cannot_fail and admits", bareRule)
				}

				// --gate exit contract with explicit custom policy (gate: true vs advisory gate: false).
				gatedPolicy := filepath.Join(r.Scratch(), "gated.yaml")
				advisoryPolicy := filepath.Join(r.Scratch(), "advisory.yaml")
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
				r.Must(os.WriteFile(gatedPolicy, []byte(fmt.Sprintf(policyTemplate, "true")), 0o644))
				r.Must(os.WriteFile(advisoryPolicy, []byte(fmt.Sprintf(policyTemplate, "false")), 0o644))

				// 1. Gated rule (gate: true) on a matching test exits 1.
				gateFail := exec.Command(bin, "scan", "--rules-file", gatedPolicy, "--gate", "--format", "json")
				gateFail.Dir = dir
				err = gateFail.Run()
				if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 {
					r.Report("scan --gate with gate:true rule exit = %v, want exit 1", err)
				}

				// 2. Identical advisory control (gate: false) on the same test exits 0.
				gateAdvisory := exec.Command(bin, "scan", "--rules-file", advisoryPolicy, "--gate", "--format", "json")
				gateAdvisory.Dir = dir
				if out, err := gateAdvisory.CombinedOutput(); err != nil {
					r.Report("scan --gate with advisory (gate:false) rule failed: %v\n%s", err, string(out))
				}

				// 3. Gated rule on a clean repo exits 0.
				cleanDir := initGitFixture(r, map[string]string{
					"prod.py":       targetProdPy,
					"test_clean.py": "from prod import compute\ndef test_strong():\n    assert compute(1) == 2\n",
				})
				gateClean := exec.Command(bin, "scan", "--rules-file", gatedPolicy, "--gate", "--format", "json")
				gateClean.Dir = cleanDir
				if out, err := gateClean.CombinedOutput(); err != nil {
					r.Report("scan --gate on clean repo failed: %v\n%s", err, string(out))
				}

				// 4. --gate exits 2 on operational error (non-git directory).
				nonGit := r.Scratch()
				gateErr := exec.Command(bin, "scan", "--rules-file", gatedPolicy, "--gate", "--format", "json")
				gateErr.Dir = nonGit
				err = gateErr.Run()
				if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 2 {
					r.Report("scan --gate outside git repo exit = %v, want exit 2", err)
				}
			},
		},
	},
}
