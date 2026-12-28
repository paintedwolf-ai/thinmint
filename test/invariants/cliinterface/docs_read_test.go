package cliinterface_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/internal/cli"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/cliinterface"
)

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
			"docs/guide.md":        baseFiles["README.md"],
		}
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		attachTable(c)
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Fails, 0)
	})

	t.Run("docs guide carrying sole valid command passes", func(t *testing.T) {
		t.Parallel()
		files := map[string]string{
			"internal/cli/spec.go": baseFiles["internal/cli/spec.go"],
			"main.go":              baseFiles["main.go"],
			"README.md":            "`thinmint explain` `thinmint scan --format json` `thinmint frameworks` `thinmint languages` `thinmint predicates` `thinmint facts` `thinmint rules`",
			"docs/guide.md":        "Check version with `thinmint version`.\n",
		}
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		attachTable(c)
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("readable docs guide violation fails", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", snibtest.With(baseFiles, map[string]string{
			"docs/guide.md": "Run `thinmint scan --bogus-flag`.\n",
		}))
		defer c.Close()
		attachTable(c)
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 2)
	})

	t.Run("docs subcommand wrong flag fails in both placements while valid controls pass", func(t *testing.T) {
		t.Parallel()
		attachRulesTable := func(c *snib.Corpus) {
			formats := []string{"text", "json", "sarif", "markdown"}
			invariants.Part(c, "command table", func() ([]cli.CommandSpec, error) {
				return []cli.CommandSpec{
					{Name: "scan", Formats: formats, Flags: []cli.FlagSpec{{Name: "format", Usage: "output"}}},
					{Name: "explain", Formats: formats},
					{Name: "facts"},
					{Name: "frameworks"},
					{Name: "languages"},
					{Name: "predicates"},
					{Name: "rules", Formats: []string{"text", "json"}, Flags: []cli.FlagSpec{{Name: "format", Usage: "text or json"}, {Name: "by", Usage: "ordering"}}},
					{Name: "version"},
				}, nil
			})
		}
		mainWithBy := "package main\nimport \"flag\"\nfunc main(){flag.String(\"format\",\"\",\"output\");flag.String(\"by\",\"\",\"ordering\")}\n"
		for name, tc := range map[string]struct {
			guide string
			want  snibtest.Outcome
			n     int
		}{
			"valid neighboring invocations": {"Run `thinmint rules test --format json` and `thinmint rules --by question reference`.\n", snibtest.Passes, 0},
			"subcommand before wrong flag":  {"Run `thinmint rules test --format json`, `thinmint rules --by question reference`, and `thinmint rules reference --format json`.\n", snibtest.Violates, 1},
			"wrong flag before subcommand":  {"Run `thinmint rules test --format json`, `thinmint rules --by question reference`, and `thinmint rules --format json reference`.\n", snibtest.Violates, 1},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				files := snibtest.With(baseFiles, map[string]string{"main.go": mainWithBy, "docs/guide.md": tc.guide})
				c := snibtest.Fixture(t, invariants.Layout, "", files)
				defer c.Close()
				attachRulesTable(c)
				snibtest.Expect(t, invariants.Evaluate(c, rule), tc.want, tc.n)
			})
		}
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

func TestDocInvocationEffectiveOptionsAndTypedArity(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, cliinterface.Family, "cli-is-closed-set"))
	baseMain := `package main
import "flag"
type unrelated struct{}
func (unrelated) Bool(string, bool, string) *bool { return nil }
func main() {
	var fs flag.FlagSet
	fs.String("rules-file", "", "")
	fs.String("frameworks-file", "", "")
	fs.String("acknowledged", "", "")
	fs.Bool("gate", false, "")
	fs.String("format", "", "")
	fs.String("entity", "", "")
	fs.String("fact", "", "")
	fs.Bool("diff", false, "")
	fs.String("by", "", "")
	fs.Int("workers", 0, "")
	fs.Int("limit", 0, "")
	fs.Bool("direct", false, "")
	fs.String("changed", "", "")
	fs.String("severity", "", "")
	fs.String("rule", "", "")
	// Unrelated same-named Bool methods must not confer boolean semantics on value flags.
	unrelated{}.Bool("changed", false, "")
	unrelated{}.Bool("rule", false, "")
}
`
	baseReadme := "`thinmint scan --rules-file r --frameworks-file f --acknowledged a --gate --format json --workers 2 --limit 1 --direct --changed HEAD --severity high --rule T1` " +
		"`thinmint explain --limit 1 FINDING_1` " +
		"`thinmint facts --entity e --fact f --diff a.py::t1` " +
		"`thinmint rules --by question reference` " +
		"`thinmint rules --format json test` " +
		"`thinmint predicates` `thinmint frameworks` `thinmint languages` `thinmint version`"

	attachRealTable := func(c *snib.Corpus) {
		invariants.Part(c, "command table", func() ([]cli.CommandSpec, error) {
			return cli.Commands, nil
		})
	}

	for name, tc := range map[string]struct {
		guide string
		want  snibtest.Outcome
		n     int
	}{
		"rules default valid rules-file": {
			guide: "Run `thinmint rules --rules-file bundle.yaml`.\n",
			want:  snibtest.Passes,
			n:     0,
		},
		"rules default rejects format": {
			guide: "Run `thinmint rules --format json`.\n",
			want:  snibtest.Violates,
			n:     1,
		},
		"rules default rejects equals format": {
			guide: "Run `thinmint rules --format=json`.\n",
			want:  snibtest.Violates,
			n:     1,
		},
		"rules test near-valid control accepts format": {
			guide: "Run `thinmint rules --format json test` and `thinmint rules test --format=json`.\n",
			want:  snibtest.Passes,
			n:     0,
		},
		"rules schema alone and with help pass": {
			guide: "Run `thinmint rules schema` and `thinmint rules schema --help`.\n",
			want:  snibtest.Passes,
			n:     0,
		},
		"rules schema rejects trailing format flag": {
			guide: "Run `thinmint rules schema --format json`.\n",
			want:  snibtest.Violates,
			n:     1,
		},
		"rules schema rejects trailing equals format flag": {
			guide: "Run `thinmint rules schema --format=json`.\n",
			want:  snibtest.Violates,
			n:     1,
		},
		"rules validate rejects trailing rules-file flag": {
			guide: "Run `thinmint rules validate --rules-file bundle.yaml`.\n",
			want:  snibtest.Violates,
			n:     1,
		},
		"rules reference missing allowed --by value reports parse error": {
			guide: "Run `thinmint rules reference --by`.\n",
			want:  snibtest.Violates,
			n:     1,
		},
		"rules reference rejects unsupported --format flag without value": {
			guide: "Run `thinmint rules reference --format`.\n",
			want:  snibtest.Violates,
			n:     1,
		},
		"rules reference --help passes as valid subcommand help": {
			guide: "Run `thinmint rules reference --help`.\n",
			want:  snibtest.Passes,
			n:     0,
		},
		"rules schema --help fails because schema has no help subcommand": {
			guide: "Run `thinmint rules schema --help`.\n",
			want:  snibtest.Violates,
			n:     1,
		},
		"rules validate --help passes as a single literal path": {
			guide: "Run `thinmint rules validate --help`.\n",
			want:  snibtest.Passes,
			n:     0,
		},
		"rules validate rejects extra positional tail": {
			guide: "Run `thinmint rules validate a.yaml b.yaml`.\n",
			want:  snibtest.Violates,
			n:     1,
		},
		"rules validate rejects extra tail after literal --help": {
			guide: "Run `thinmint rules validate --help extra`.\n",
			want:  snibtest.Violates,
			n:     1,
		},
		"malformed numeric flag value on scan and explain fails": {
			guide: "Run `thinmint scan --workers abc` and `thinmint explain --limit nope F123`.\n",
			want:  snibtest.Violates,
			n:     2,
		},
		"valid numeric flag values pass": {
			guide: "Run `thinmint scan --workers 2 --limit 20`.\n",
			want:  snibtest.Passes,
			n:     0,
		},
		"quoted dashed operands after -- and as flag values pass": {
			guide: "Run `thinmint scan -- \"--not-a-flag\"`, `thinmint scan --changed \"--rev\"`, and `thinmint explain --rule \"--custom-id\" file.py::test_a`.\n",
			want:  snibtest.Passes,
			n:     0,
		},
		"quoted dashed token in option position fails as unknown option": {
			guide: "Run `thinmint scan \"--bogus-flag\"`.\n",
			want:  snibtest.Violates,
			n:     1,
		},
		"rules test accepts quoted rules-file path with spaces and dashed path values": {
			guide: "Run `thinmint rules --format json --rules-file \"my rules.yaml\" test` and `thinmint rules test --rules-file ./a-b/rules.yaml --format json`.\n",
			want:  snibtest.Passes,
			n:     0,
		},
		"explain declaration with quoted path containing spaces rejects limit": {
			guide: "Run `thinmint explain --limit 1 --rule T123 \"my dir/file.py::test_a\"`.\n",
			want:  snibtest.Violates,
			n:     1,
		},
		"explain declaration with quoted path containing spaces passes without limit": {
			guide: "Run `thinmint explain --rule T123 \"my dir/file.py::test_a\"`.\n",
			want:  snibtest.Passes,
			n:     0,
		},
		"explain declaration rejects limit": {
			guide: "Run `thinmint explain --limit 1 --rule T123 file.py::test_a`.\n",
			want:  snibtest.Violates,
			n:     1,
		},
		"explain declaration rejects equals limit": {
			guide: "Run `thinmint explain --limit=1 --rule=T123 file.py::test_a`.\n",
			want:  snibtest.Violates,
			n:     1,
		},
		"explain declaration rejects bool direct": {
			guide: "Run `thinmint explain --direct --rule T123 file.py::test_a`.\n",
			want:  snibtest.Violates,
			n:     1,
		},
		"explain declaration near-valid control without limit": {
			guide: "Run `thinmint explain --rule T-123 a-b/file.py::test_a` and `thinmint explain --rule=T-123 a-b/file.py::test_a`.\n",
			want:  snibtest.Passes,
			n:     0,
		},
		"explain finding ID rejects rule": {
			guide: "Run `thinmint explain --rule T123 F1234`.\n",
			want:  snibtest.Violates,
			n:     1,
		},
		"explain finding ID near-valid control with bool direct and dashed values": {
			guide: "Run `thinmint explain --changed origin/main-v1 --direct F-123` and `thinmint explain --limit 1 F-123`.\n",
			want:  snibtest.Passes,
			n:     0,
		},
		"unrelated Bool method does not make value flag boolean": {
			guide: "Run `thinmint explain --changed file.py::test_a --limit 1 FINDING_1`.\n",
			want:  snibtest.Passes,
			n:     0,
		},
		"unrelated Bool method cannot hide invalid rule flag on finding ID": {
			guide: "Run `thinmint explain --rule file.py::test_a FINDING_1`.\n",
			want:  snibtest.Violates,
			n:     1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{
				"internal/cli/spec.go": "package cli\n\nvar Commands int\n",
				"main.go":              baseMain,
				"README.md":            baseReadme,
				"docs/guide.md":        tc.guide,
			}
			c := snibtest.Fixture(t, invariants.Layout, "", files)
			defer c.Close()
			attachRealTable(c)
			snibtest.Expect(t, invariants.Evaluate(c, rule), tc.want, tc.n)
		})
	}

	t.Run("conflicting boolean and value arity across genuine FlagSets violates instead of silently combining", func(t *testing.T) {
		t.Parallel()
		conflictingMain := strings.Replace(
			baseMain,
			`fs.String("rule", "", "")`,
			"fs.Func(\"rule\", \"\", func(string) error { return nil })\n\tother := flag.NewFlagSet(\"other\", flag.ContinueOnError)\n\tother.Bool(\"rule\", false, \"\")",
			1,
		)
		files := map[string]string{
			"internal/cli/spec.go": "package cli\n\nvar Commands int\n",
			"main.go":              conflictingMain,
			"README.md":            baseReadme,
			"docs/guide.md":        "Run `thinmint explain --rule file.py::test_a FINDING_1`.\n",
		}
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		attachRealTable(c)
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 2)
		snibtest.ExpectSite(t, res.Violations, "internal/cli/spec.go", 3, 5, invariants.ID{
			Call:    "cli_surface",
			Finding: "ambiguous_flag_arity",
			Key:     "flag:rule",
		})
	})
}
