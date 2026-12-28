package cliinterface_test

import (
	"os"
	"path/filepath"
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
