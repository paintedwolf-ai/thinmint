package cliinterface_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/internal/cli"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/cliinterface"
)

func TestInterfaceFamilyInvariantsExist(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"cli-is-closed-set",
		"formats-agree-on-findings",
		"no-autoload-from-scanned-repo",
		"target-examples-and-exit-codes",
	} {
		_ = snibtest.Rule(t, cliinterface.Family, name)
	}
}

func TestInterfaceFailsOnMissingAnchor(t *testing.T) {
	t.Parallel()
	c := snibtest.Fixture(t, invariants.Layout, "", map[string]string{
		"internal/cli/other.go": "package cli\n\nvar Other int\n",
	})
	defer c.Close()
	rule := snibtest.Bare(snibtest.Rule(t, cliinterface.Family, "cli-is-closed-set"))
	snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.MissesAnchor, 0)
}

func TestSeededUndocumentedFlagsBothDirections(t *testing.T) {
	t.Parallel()

	spec := []string{"changed", "format", "rules-file"}
	impl := []string{"changed", "format", "rules-file"}

	// Exact match passes.
	if errs := cliinterface.CheckFlagBidirectionalParity(spec, impl); len(errs) != 0 {
		t.Fatalf("expected matching flags to pass, got %v", errs)
	}

	// Direction 1: undocumented flag added to main.go (missing from cli spec) fails.
	implExtra := append([]string{}, impl...)
	implExtra = append(implExtra, "secret-debug")
	if errs := cliinterface.CheckFlagBidirectionalParity(spec, implExtra); len(errs) == 0 {
		t.Fatal("expected undocumented flag in main.go to fail CheckFlagBidirectionalParity")
	}

	// Direction 2: documented flag in cli spec absent from main.go fails.
	specExtra := append([]string{}, spec...)
	specExtra = append(specExtra, "phantom-flag")
	if errs := cliinterface.CheckFlagBidirectionalParity(specExtra, impl); len(errs) == 0 {
		t.Fatal("expected documented flag missing from main.go to fail CheckFlagBidirectionalParity")
	}

	// Removed flag reappearing fails.
	if errs := cliinterface.CheckFlagBidirectionalParity([]string{"at"}, []string{"at"}); len(errs) == 0 {
		t.Fatal("expected removed flag --at to fail CheckFlagBidirectionalParity")
	}
}

func TestSeededIndependentCommandSurfaceInventory(t *testing.T) {
	t.Parallel()

	// 1. Clean matching surface passes.
	expected := []string{"explain", "facts", "frameworks", "languages", "predicates", "rules", "scan", "version"}
	helpText := "thinmint · No relation to the cookie\n\n" +
		"thinmint scan [options]\n" +
		"thinmint explain [options]\n" +
		"thinmint facts [options]\n" +
		"thinmint rules\n" +
		"thinmint predicates\n" +
		"thinmint frameworks\n" +
		"thinmint languages\n" +
		"thinmint version\n"
	helpCmds := cliinterface.ParseTopLevelHelpCommands(helpText)
	mainSrc := `package main
func run(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" || args[0] == "-h" { return nil }
	cmd := args[0]
	if cmd == "version" { return nil }
	if cmd == "frameworks" { return nil }
	if cmd == "facts" { return nil }
	if cmd == "languages" { return nil }
	if cmd == "rules" || cmd == "predicates" { return nil }
	if cmd == "explain" { return nil }
	return nil
}
`
	fset := token.NewFileSet()
	astFile, err := parser.ParseFile(fset, "main.go", mainSrc, 0)
	if err != nil {
		t.Fatal(err)
	}
	mainCmds := cliinterface.ExtractMainCommands(astFile)
	if errs := cliinterface.CheckCommandSurfaceParity(expected, expected, mainCmds, helpCmds); len(errs) != 0 {
		t.Fatalf("expected clean surface to pass, got %v", errs)
	}

	// 2. Hidden command dispatched in main.go before cli.Lookup fails even when cli.Commands and --help are untouched.
	hiddenSrc := `package main
func run(args []string) error {
	if args[0] == "secret" { return nil }
	cmd := args[0]
	switch cmd {
	case "debug":
		return nil
	}
	return nil
}
`
	hiddenAST, err := parser.ParseFile(fset, "main.go", hiddenSrc, 0)
	if err != nil {
		t.Fatal(err)
	}
	hiddenMain := cliinterface.ExtractMainCommands(hiddenAST)
	if !slices.Contains(hiddenMain, "secret") || !slices.Contains(hiddenMain, "debug") {
		t.Fatalf("ExtractMainCommands missed hidden commands: %v", hiddenMain)
	}
	if errs := cliinterface.CheckCommandSurfaceParity(expected, expected, hiddenMain, helpCmds); len(errs) < 2 {
		t.Fatalf("expected >= 2 errors for hidden main.go commands, got %v", errs)
	}

	// 3. Uncontracted command added simultaneously to cli.Commands, main.go, and --help fails against ExpectedCommands.
	extraSpec := append(append([]string{}, expected...), "bench")
	extraHelp := cliinterface.ParseTopLevelHelpCommands(helpText + "thinmint bench\n")
	extraMain := append(append([]string{}, mainCmds...), "bench")
	if errs := cliinterface.CheckCommandSurfaceParity(expected, extraSpec, extraMain, extraHelp); len(errs) < 3 {
		t.Fatalf("expected uncontracted command across spec/main/help to fail, got %v", errs)
	}

	// 4. Contracted command missing from cli.Commands or --help fails.
	missingSpec := expected[:len(expected)-1]
	if errs := cliinterface.CheckCommandSurfaceParity(expected, missingSpec, mainCmds, helpCmds); len(errs) == 0 {
		t.Fatal("expected missing contracted command in cli.Commands to fail")
	}

	// 5. ExtractMainFlags catches non-String/Bool/Int FlagSet methods (Duration, Float64Var, Var).
	flagSrc := `package main
import "flag"
func run() {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	_ = fs.Duration("timeout", 0, "timeout")
	var ratio float64
	fs.Float64Var(&ratio, "ratio", 0, "ratio")
}
`
	flagAST, err := parser.ParseFile(fset, "main.go", flagSrc, 0)
	if err != nil {
		t.Fatal(err)
	}
	gotFlags := cliinterface.ExtractMainFlags(flagAST)
	if !slices.Equal(gotFlags, []string{"ratio", "timeout"}) {
		t.Fatalf("ExtractMainFlags = %v, want [ratio timeout]", gotFlags)
	}
}

func TestSeededCommandFlagAssignmentAndUndocumentedSpecFlag(t *testing.T) {
	t.Parallel()

	helpScan := cliinterface.ParseHelpFlags(`Usage of scan:
  -changed string
        compare with a Git revision
  -format string
        text, json or sarif (default "text")
`)
	helpVersion := cliinterface.ParseHelpFlags("thinmint: version takes no arguments\n")

	baseSpec := map[string][]cli.FlagSpec{
		"scan": {
			{Name: "changed", Kind: "string", Usage: "compare with a Git revision"},
			{Name: "format", Kind: "string", Default: "text", Usage: "text, json or sarif"},
		},
		"version": nil,
	}
	baseHelp := map[string]map[string]string{
		"scan":    helpScan,
		"version": helpVersion,
	}
	baseImpl := []string{"changed", "format"}

	// Valid control passes.
	if errs := cliinterface.CheckCommandFlagParity(baseSpec, baseHelp, baseImpl); len(errs) != 0 {
		t.Fatalf("expected matching per-command flags and docs to pass, got %v", errs)
	}

	// Seeded violation (a): flag assigned to the WRONG command even though the
	// global union of flags across commands still matches main.go.
	wrongCmdSpec := map[string][]cli.FlagSpec{
		"scan": {
			{Name: "changed", Kind: "string", Usage: "compare with a Git revision"},
		},
		"version": {
			{Name: "format", Kind: "string", Default: "text", Usage: "text, json or sarif"},
		},
	}
	if errs := cliinterface.CheckCommandFlagParity(wrongCmdSpec, baseHelp, baseImpl); len(errs) == 0 {
		t.Fatal("expected flag assigned to wrong command to fail CheckCommandFlagParity")
	}

	// Seeded violation (b): flag present in BOTH spec.go AND main.go (and --help),
	// yet undocumented (empty usage description, even with a default value).
	undocSpec := map[string][]cli.FlagSpec{
		"scan": {
			{Name: "changed", Kind: "string", Usage: "compare with a Git revision"},
			{Name: "format", Kind: "string", Default: "text", Usage: "text, json or sarif"},
			{Name: "secret", Kind: "string", Default: "1", Usage: ""},
		},
		"version": nil,
	}
	undocHelp := map[string]map[string]string{
		"scan": cliinterface.ParseHelpFlags(`Usage of scan:
  -changed string
        compare with a Git revision
  -format string
        text, json or sarif (default "text")
  -secret string
        (default "1")
`),
		"version": helpVersion,
	}
	undocImpl := []string{"changed", "format", "secret"}
	if errs := cliinterface.CheckCommandFlagParity(undocSpec, undocHelp, undocImpl); len(errs) == 0 {
		t.Fatal("expected undocumented flag present in both spec.go and main.go to fail CheckCommandFlagParity")
	}
}

func TestSeededIndependentDocCLIParity(t *testing.T) {
	t.Parallel()

	baseSpec := map[string][]cli.FlagSpec{
		"scan": {
			{Name: "changed", Kind: "string", Usage: "compare with a Git revision"},
			{Name: "format", Kind: "string", Default: "text", Usage: "text, json or sarif"},
		},
		"version": nil,
	}

	// Matching docs with an unrelated tool's option (`git diff --check`) pass
	// without misinterpreting `--check` as a thinmint flag.
	docs := map[string]string{
		"README.md": "Run `thinmint scan --format json --changed HEAD` or `thinmint version`. Verify diffs with `git diff --check`.\n",
	}
	docCLI := cliinterface.ExtractDocCLI(docs)
	if errs := cliinterface.CheckDocCLIParity(baseSpec, docCLI); len(errs) != 0 {
		t.Fatalf("expected matching README docs (with unrelated git flag) to pass, got %v", errs)
	}

	// Seeded violation 1: flag present in BOTH spec.go AND main.go (with valid usage)
	// yet omitted from README.md/docs/ fails independent doc check.
	extraFlagSpec := map[string][]cli.FlagSpec{
		"scan": {
			{Name: "changed", Kind: "string", Usage: "compare with a Git revision"},
			{Name: "format", Kind: "string", Default: "text", Usage: "text, json or sarif"},
			{Name: "secret-mode", Kind: "bool", Usage: "hidden mode"},
		},
		"version": nil,
	}
	if errs := cliinterface.CheckDocCLIParity(extraFlagSpec, docCLI); len(errs) == 0 {
		t.Fatal("expected flag present in spec/code but absent from README.md/docs/ to fail CheckDocCLIParity")
	}

	// Seeded violation 2: stale or removed flag still documented in README.md/docs/ fails.
	staleDocs := map[string]string{
		"README.md": "Run `thinmint scan --format json --changed HEAD --at HEAD` or `thinmint version`.\n",
	}
	if errs := cliinterface.CheckDocCLIParity(baseSpec, cliinterface.ExtractDocCLI(staleDocs)); len(errs) == 0 {
		t.Fatal("expected removed flag --at documented in README.md to fail CheckDocCLIParity")
	}

	// Seeded violation 3: command in spec.go absent from README.md/docs/ fails.
	extraCmdSpec := map[string][]cli.FlagSpec{
		"scan":      baseSpec["scan"],
		"secretcmd": nil,
		"version":   nil,
	}
	if errs := cliinterface.CheckDocCLIParity(extraCmdSpec, docCLI); len(errs) == 0 {
		t.Fatal("expected command in spec.go absent from README.md/docs/ to fail CheckDocCLIParity")
	}

	// Seeded violation 4: documented invocation pairs a VALID command (`version`)
	// with a VALID flag from another command (`--format`) that `version` does not accept.
	wrongPairDocs := map[string]string{
		"README.md": "Run `thinmint scan --changed HEAD` or `thinmint version --format json`.\n",
	}
	if errs := cliinterface.CheckDocCLIParity(baseSpec, cliinterface.ExtractDocCLI(wrongPairDocs)); len(errs) == 0 {
		t.Fatal("expected wrong-command documented invocation `thinmint version --format json` to fail CheckDocCLIParity")
	}
}

func TestSeededCrossFormatIdentityAndFieldDrift(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sample_test.py"), []byte("def test_a():\n    assert True\ndef test_b():\n    assert True\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	validJSON := engine.Report{
		Groups: []*engine.Group{
			{
				Test: "test_a",
				Findings: []engine.Finding{{
					ID:   "fp-a",
					Span: graph.Span{Path: "sample_test.py", Line: 2},
					Rule: query.Rule{ID: "T405", Claim: "cannot_fail", Advice: "Check the computed result."},
				}},
			},
			{
				Test: "test_b",
				Findings: []engine.Finding{{
					ID:   "fp-b",
					Span: graph.Span{Path: "sample_test.py", Line: 4},
					Rule: query.Rule{ID: "T405", Claim: "cannot_fail", Advice: "Check the computed result."},
				}},
			},
		},
	}

	makeSARIF := func(fpA, fpB, claimA, version string) cliinterface.SARIFReport {
		var s cliinterface.SARIFReport
		s.Version = version
		var run cliinterface.SARIFRun
		run.Tool.Driver.Name = "thinmint"
		run.Tool.Driver.Rules = append(run.Tool.Driver.Rules, struct {
			ID   string `json:"id"`
			Help struct {
				Text string `json:"text"`
			} `json:"help"`
		}{
			ID: "T405",
			Help: struct {
				Text string `json:"text"`
			}{Text: "Check the computed result."},
		})
		addRes := func(fp, claim string, line int) {
			var res cliinterface.SARIFResult
			res.RuleID = "T405"
			res.Message.Text = "Always true."
			res.PartialFingerprints = map[string]string{"thinmint/v1": fp}
			res.Properties.Claim = claim
			res.Locations = append(res.Locations, struct {
				PhysicalLocation struct {
					ArtifactLocation struct {
						URI string `json:"uri"`
					} `json:"artifactLocation"`
					Region struct {
						StartLine int `json:"startLine"`
					} `json:"region"`
				} `json:"physicalLocation"`
			}{})
			res.Locations[0].PhysicalLocation.ArtifactLocation.URI = "./sample_test.py"
			res.Locations[0].PhysicalLocation.Region.StartLine = line
			run.Results = append(run.Results, res)
		}
		addRes(fpA, claimA, 2)
		addRes(fpB, "cannot_fail", 4)
		s.Runs = []cliinterface.SARIFRun{run}
		return s
	}

	// Valid control passes.
	if errs := cliinterface.CheckFormatAgreement(validJSON, makeSARIF("fp-a", "fp-b", "cannot_fail", "2.1.0"), dir); len(errs) != 0 {
		t.Fatalf("expected valid JSON/SARIF agreement to pass, got %v", errs)
	}

	// Reordering complete SARIF results (each carrying its own fingerprint + site) passes.
	reordered := makeSARIF("fp-a", "fp-b", "cannot_fail", "2.1.0")
	reordered.Runs[0].Results[0], reordered.Runs[0].Results[1] = reordered.Runs[0].Results[1], reordered.Runs[0].Results[0]
	if errs := cliinterface.CheckFormatAgreement(validJSON, reordered, dir); len(errs) != 0 {
		t.Fatalf("expected reordered complete SARIF results to pass, got %v", errs)
	}

	// Seeded violation 1: swapping ONLY the two fingerprints across sites
	// (fp-b at line 2, fp-a at line 4) fails.
	if errs := cliinterface.CheckFormatAgreement(validJSON, makeSARIF("fp-b", "fp-a", "cannot_fail", "2.1.0"), dir); len(errs) == 0 {
		t.Fatal("expected swapping fingerprints across sites to fail CheckFormatAgreement")
	}

	// Seeded violation 2: claim class mismatch between JSON and SARIF fails.
	if errs := cliinterface.CheckFormatAgreement(validJSON, makeSARIF("fp-a", "fp-b", "admits", "2.1.0"), dir); len(errs) == 0 {
		t.Fatal("expected claim class drift across formats to fail")
	}

	// Seeded violation 3: out-of-bounds span line (line 5 on a 4-line file ending
	// in a trailing newline) fails even when JSON and SARIF agree on the span.
	badSpan := validJSON
	badSpan.Groups = []*engine.Group{
		{
			Test: "test_a",
			Findings: []engine.Finding{{
				ID:   "fp-a",
				Span: graph.Span{Path: "sample_test.py", Line: 5},
				Rule: query.Rule{ID: "T405", Claim: "cannot_fail", Advice: "Check the computed result."},
			}},
		},
		validJSON.Groups[1],
	}
	badSpanSARIF := makeSARIF("fp-a", "fp-b", "cannot_fail", "2.1.0")
	badSpanSARIF.Runs[0].Results[0].Locations[0].PhysicalLocation.Region.StartLine = 5
	if errs := cliinterface.CheckFormatAgreement(badSpan, badSpanSARIF, dir); len(errs) == 0 {
		t.Fatal("expected out-of-bounds span line (trailing newline off-by-one) to fail")
	}

	// Seeded violation 4: unfilled placeholder in advice fails.
	badAdvice := validJSON
	badAdvice.Groups = []*engine.Group{{
		Test: "test_a",
		Findings: []engine.Finding{{
			ID:   "fp-a",
			Span: graph.Span{Path: "sample_test.py", Line: 2},
			Rule: query.Rule{ID: "T405", Claim: "cannot_fail", Advice: "Replace {{placeholder}}."},
		}},
	}}
	if errs := cliinterface.CheckFormatAgreement(badAdvice, makeSARIF("fp-a", "fp-b", "cannot_fail", "2.1.0"), dir); len(errs) == 0 {
		t.Fatal("expected unfilled advice placeholder to fail")
	}
}
