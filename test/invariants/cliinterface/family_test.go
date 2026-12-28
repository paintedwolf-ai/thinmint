package cliinterface_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/internal/cli"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/cliinterface"
)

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
	if errs := cliinterface.CheckCommandSurfaceParity(expected, expected, helpCmds); len(errs) != 0 {
		t.Fatalf("expected clean surface to pass, got %v", errs)
	}

	// 2. Uncontracted command added simultaneously to cli.Commands AND --help fails against ExpectedCommands.
	extraSpec := append(append([]string{}, expected...), "bench")
	extraHelp := cliinterface.ParseTopLevelHelpCommands(helpText + "thinmint bench\n")
	if errs := cliinterface.CheckCommandSurfaceParity(expected, extraSpec, extraHelp); len(errs) < 2 {
		t.Fatalf("expected uncontracted command across spec and help to fail, got %v", errs)
	}

	// 3. Negative control: simultaneous deletion of a contracted command from BOTH cli.Commands AND --help fails.
	missingBothSpec := expected[:len(expected)-1] // drops "version"
	missingBothHelp := cliinterface.ParseTopLevelHelpCommands(
		"thinmint scan\nthinmint explain\nthinmint facts\nthinmint rules\nthinmint predicates\nthinmint frameworks\nthinmint languages\n",
	)
	if errs := cliinterface.CheckCommandSurfaceParity(expected, missingBothSpec, missingBothHelp); len(errs) < 2 {
		t.Fatalf("expected simultaneous deletion from spec and help to fail, got %v", errs)
	}

	// 4. Reject an extra command on either surface alone.
	if errs := cliinterface.CheckCommandSurfaceParity(expected, extraSpec, helpCmds); len(errs) == 0 {
		t.Fatal("accepted an extra command in the spec")
	}
	if errs := cliinterface.CheckCommandSurfaceParity(expected, expected, extraHelp); len(errs) == 0 {
		t.Fatal("accepted an extra command in help")
	}

	// 5. ExtractMainFlags catches non-String/Bool/Int FlagSet methods (Duration, Float64Var).
	fset := token.NewFileSet()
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
			{Name: "changed", Usage: "compare with a Git revision"},
			{Name: "format", Usage: "text, json or sarif"},
		},
		"version": nil,
	}
	baseHelp := map[string]map[string]string{
		"scan":    helpScan,
		"version": helpVersion,
	}

	// Valid control passes.
	if errs := cliinterface.CheckCommandFlagParity(baseSpec, baseHelp); len(errs) != 0 {
		t.Fatalf("expected matching per-command flags and docs to pass, got %v", errs)
	}

	// Seeded violation (a): flag assigned to the WRONG command even though the
	// global union of flags across commands still matches main.go.
	wrongCmdSpec := map[string][]cli.FlagSpec{
		"scan": {
			{Name: "changed", Usage: "compare with a Git revision"},
		},
		"version": {
			{Name: "format", Usage: "text, json or sarif"},
		},
	}
	if errs := cliinterface.CheckCommandFlagParity(wrongCmdSpec, baseHelp); len(errs) == 0 {
		t.Fatal("expected flag assigned to wrong command to fail CheckCommandFlagParity")
	}

	// Seeded violation (b): flag present in BOTH spec.go AND main.go (and --help),
	// yet undocumented (empty usage description, even with a default value).
	undocSpec := map[string][]cli.FlagSpec{
		"scan": {
			{Name: "changed", Usage: "compare with a Git revision"},
			{Name: "format", Usage: "text, json or sarif"},
			{Name: "secret", Usage: ""},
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
	if errs := cliinterface.CheckCommandFlagParity(undocSpec, undocHelp); len(errs) == 0 {
		t.Fatal("expected undocumented flag present in both spec.go and main.go to fail CheckCommandFlagParity")
	}
}

func TestSeededIndependentDocCLIParity(t *testing.T) {
	t.Parallel()

	baseSpec := map[string][]cli.FlagSpec{
		"scan": {
			{Name: "changed", Usage: "compare with a Git revision"},
			{Name: "format", Usage: "text, json or sarif"},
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

	extraDocs := map[string]string{"README.md": docs["README.md"] + "Run `thinmint bench`.\n"}
	if errs := cliinterface.CheckDocCLIParity(baseSpec, cliinterface.ExtractDocCLI(extraDocs)); len(errs) == 0 {
		t.Fatal("accepted a documented command absent from the spec")
	}

	// Seeded violation 1: flag present in BOTH spec.go AND main.go (with valid usage)
	// yet omitted from README.md/docs/ fails independent doc check.
	extraFlagSpec := map[string][]cli.FlagSpec{
		"scan": {
			{Name: "changed", Usage: "compare with a Git revision"},
			{Name: "format", Usage: "text, json or sarif"},
			{Name: "secret-mode", Usage: "hidden mode"},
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

func TestClosedSet(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, cliinterface.Family, "cli-is-closed-set"))
	baseMain := `package main
import "flag"
func main(){flag.String("format","","output")}
`
	baseReadme := "`thinmint explain` `thinmint scan --format json` `thinmint frameworks` `thinmint languages` `thinmint predicates` `thinmint facts` `thinmint rules` `thinmint version`"
	baseCmds := func() []cli.CommandSpec {
		formats := []string{"text", "json", "sarif", "markdown"}
		return []cli.CommandSpec{
			{Name: "scan", Formats: formats, Flags: []cli.FlagSpec{{Name: "format", Usage: "output"}}},
			{Name: "explain", Formats: formats},
			{Name: "facts"},
			{Name: "frameworks"},
			{Name: "languages"},
			{Name: "predicates"},
			{Name: "rules"},
			{Name: "version"},
		}
	}

	for name, tc := range map[string]struct {
		mainSrc string
		readme  string
		mutate  func([]cli.CommandSpec) []cli.CommandSpec
		want    snibtest.Outcome
		finding string
		key     string
	}{
		"clean": {
			mainSrc: baseMain,
			readme:  baseReadme,
			want:    snibtest.Passes,
		},
		"scan formats drift": {
			mainSrc: baseMain,
			readme:  baseReadme,
			mutate: func(cmds []cli.CommandSpec) []cli.CommandSpec {
				cmds[0].Formats = cmds[0].Formats[:2]
				return cmds
			},
			want:    snibtest.Violates,
			finding: "format_mismatch",
			key:     "scan:formats",
		},
		"extra command": {
			mainSrc: baseMain,
			readme:  baseReadme + " `thinmint bench`",
			mutate: func(cmds []cli.CommandSpec) []cli.CommandSpec {
				return append(cmds, cli.CommandSpec{Name: "bench"})
			},
			want:    snibtest.Violates,
			finding: "command_mismatch",
			key:     "commands",
		},
		"extra flag in main": {
			mainSrc: `package main
import "flag"
func main(){flag.String("format","","output"); flag.Bool("secret",false,"hidden")}
`,
			readme:  baseReadme,
			want:    snibtest.Violates,
			finding: "flag_mismatch",
			key:     "flags",
		},
		"undocumented flag in readme": {
			mainSrc: baseMain,
			readme:  baseReadme + " `--bogus-flag`",
			want:    snibtest.Violates,
			finding: "doc_mismatch",
			key:     "documentation",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := snibtest.Fixture(t, invariants.Layout, "", map[string]string{
				"internal/cli/spec.go": "package cli\n\nvar Commands int\n",
				"main.go":              tc.mainSrc,
				"README.md":            tc.readme,
				"docs/guide.md":        "# Guide\n",
			})
			defer c.Close()
			invariants.Part(c, "command table", func() ([]cli.CommandSpec, error) {
				cmds := baseCmds()
				if tc.mutate != nil {
					cmds = tc.mutate(cmds)
				}
				return cmds, nil
			})
			result := invariants.Evaluate(c, rule)
			if tc.want == snibtest.Passes {
				snibtest.Expect(t, result, snibtest.Passes, 0)
				return
			}
			snibtest.Expect(t, result, snibtest.Violates, 1)
			snibtest.ExpectSite(t, result.Violations, "internal/cli/spec.go", 3, 5, invariants.ID{Call: "cli_surface", Finding: tc.finding, Key: tc.key})
		})
	}
}

func TestReadRepoCLIDocsFailsOnUnreadableDoc(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, cliinterface.Family, "cli-is-closed-set"))
	baseFiles := map[string]string{
		"internal/cli/spec.go": "package cli\n\nvar Commands int\n",
		"main.go": `package main
import "flag"
func main(){flag.String("format","","output")}
`,
		"README.md": "`thinmint explain` `thinmint scan --format json` `thinmint frameworks` `thinmint languages` `thinmint predicates` `thinmint facts` `thinmint rules` `thinmint version`",
	}
	attachTable := func(c *snib.Corpus) {
		formats := []string{"text", "json", "sarif", "markdown"}
		invariants.Part(c, "command table", func() ([]cli.CommandSpec, error) {
			return []cli.CommandSpec{
				{Name: "scan", Formats: formats, Flags: []cli.FlagSpec{{Name: "format", Usage: "output"}}},
				{Name: "explain", Formats: formats},
				{Name: "facts"},
				{Name: "frameworks"},
				{Name: "languages"},
				{Name: "predicates"},
				{Name: "rules"},
				{Name: "version"},
			}, nil
		})
	}

	t.Run("missing README.md fails", func(t *testing.T) {
		t.Parallel()
		files := map[string]string{
			"internal/cli/spec.go": baseFiles["internal/cli/spec.go"],
			"main.go":              baseFiles["main.go"],
			"docs/guide.md":        "# Guide\n",
		}
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		attachTable(c)
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Fails, 0)
	})

	t.Run("missing docs directory fails", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", baseFiles)
		defer c.Close()
		attachTable(c)
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Fails, 0)
	})

	t.Run("docs path is not a directory", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", snibtest.With(baseFiles, map[string]string{
			"docs": "not a directory\n",
		}))
		defer c.Close()
		attachTable(c)
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Fails, 0)
	})

	t.Run("unreadable markdown file in docs", func(t *testing.T) {
		t.Parallel()
		if os.Geteuid() == 0 {
			t.Skip("root ignores file mode 0000")
		}
		c := snibtest.Fixture(t, invariants.Layout, "", snibtest.With(baseFiles, map[string]string{
			"docs/broken.md": "Run `thinmint scan --bogus-flag`.\n",
		}))
		defer c.Close()
		broken := filepath.Join(c.Root(), "docs", "broken.md")
		if err := os.Chmod(broken, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(broken, 0o644) })
		attachTable(c)
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Fails, 0)
	})
}
