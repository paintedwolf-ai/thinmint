package readonly_test

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/readonly"
)

var cleanTree = map[string]string{
	"internal/engine/repository.go": `package engine

import (
	"os"
	"os/exec"
)

func gitCommand(subcmd string, args ...string) *exec.Cmd {
	full := append([]string{"--no-pager", "--no-replace-objects", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", subcmd}, args...)
	c := exec.Command("git", full...)
	c.Env = append(os.Environ(), "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0")
	return c
}

func git(subcmd string, args ...string) (string, error) {
	b, err := gitCommand(subcmd, args...).Output()
	return string(b), err
}

func listTracked() (string, error) {
	return git("ls-files", "-z")
}
`,
	"internal/docload/load.go": `package docload

func Load(path string) error { return nil }
func LoadWithLimits(path string) error { return nil }
`,
	"internal/query/load.go": `package query

import "example.com/fixture/internal/docload"

func LoadModules(path string) error { return docload.Load(path) }
`,
	"internal/query/pack.go": `package query

func Load(path string) error { return LoadModules(path) }
func loadPack(path string) error { return LoadModules(path) }
func packModule(path string) error { return LoadModules(path) }
`,
	"internal/graph/frameworks/frameworks.go": `package frameworks

import "example.com/fixture/internal/docload"

func Load(path string) error { return docload.Load(path) }
`,
	"internal/engine/helper_test.go": `package engine

import "os"

func writeTemp(p string) error { return os.WriteFile(p, []byte("ok"), 0o600) }
`,
}

func TestProcessesGoThroughGitDoor(t *testing.T) {
	t.Parallel()
	rule := snibtest.Rule(t, readonly.Family, "processes-go-through-the-git-door")

	t.Run("clean tree passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanTree)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	for _, tc := range []struct {
		name, body string
		want       snibtest.Outcome
	}{
		{"known verb", `const verb = "ls-" + "files"; git(verb)`, snibtest.Passes},
		{"dynamic verb", `verb := "ls-" + "files"; git(verb)`, snibtest.Violates},
		{"direct call", `git("ls-files")`, snibtest.Passes},
		{"git value", `run := git; run("ls-files")`, snibtest.Violates},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const file = "internal/engine/probe.go"
			c := snibtest.Fixture(t, invariants.Layout, "", snibtest.With(cleanTree, map[string]string{file: "package engine\nfunc scan(){ " + tc.body + " }\n"}))
			defer c.Close()
			res := invariants.Evaluate(c, rule)
			snibtest.Expect(t, res, tc.want, 1)
			if tc.want == snibtest.Violates {
				snibtest.ExpectSite(t, res.Violations, file, 2, file+":scan")
			}
		})
	}

	t.Run("exec.Command outside door fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/build.go": "package engine\n\nimport \"os/exec\"\n\nfunc runBuild() { _ = exec.Command(\"go\", \"build\") }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/build.go", 5, "internal/engine/build.go:runBuild:process")
	})

	t.Run("aliased and dot imports are caught", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/alias.go": "package engine\n\nimport run \"os/exec\"\n\nfunc a() { _ = run.Command(\"sh\") }\n",
			"internal/engine/dot.go":   "package engine\n\nimport . \"os/exec\"\n\nfunc b() { _ = Command(\"sh\") }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 2)
	})

	t.Run("mutating git subcommand fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/mutate.go": "package engine\n\nfunc bad() { _, _ = git(\"checkout\", \"HEAD\") }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/mutate.go", 3, "internal/engine/mutate.go:bad:checkout")
	})

	t.Run("gitCommand shell wrapping fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/repository.go": `package engine

import (
	"os"
	"os/exec"
)

func gitCommand(subcmd string, args ...string) *exec.Cmd {
	full := append([]string{"--no-pager", "--no-replace-objects", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", subcmd}, args...)
	c := exec.Command("sh", full...)
	c.Env = append(os.Environ(), "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0")
	return c
}

func git(subcmd string, args ...string) (string, error) {
	b, err := gitCommand(subcmd, args...).Output()
	return string(b), err
}
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/repository.go", 10, "internal/engine/repository.go:gitCommand")
	})

	for _, tc := range []struct {
		name, from, to string
		line           int
		fn             string
	}{
		{"dynamic executable", `exec.Command("git",`, `exec.Command(subcmd,`, 10, "gitCommand"},
		{"indirect call", `c := exec.Command(`, `_ = exec.Command; c := exec.Command(`, 10, "gitCommand"},
		{"reassigned verb", `b, err := gitCommand`, "subcmd = \"checkout\"\n\tb, err := gitCommand", 17, "git"},
		{"mutated argument", `b, err := gitCommand`, "args[0] = \"--textconv\"\n\tb, err := gitCommand", 17, "git"},
		{"address taken", `b, err := gitCommand`, "_ = &subcmd\n\tb, err := gitCommand", 17, "git"},
		{"replacement verb", `gitCommand(subcmd, args...)`, `gitCommand("checkout", args...)`, 16, "git"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const file = "internal/engine/repository.go"
			files := snibtest.With(cleanTree, map[string]string{file: strings.Replace(cleanTree[file], tc.from, tc.to, 1)})
			c := snibtest.Fixture(t, invariants.Layout, "", files)
			defer c.Close()
			res := invariants.Evaluate(c, rule)
			snibtest.Expect(t, res, snibtest.Violates, 1)
			snibtest.ExpectSite(t, res.Violations, file, tc.line, file+":"+tc.fn)
		})
	}
	t.Run("git textconv flag fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/textconv.go": "package engine\n\nfunc bad() { _, _ = git(\"cat-file\", \"--textconv\", \"HEAD:a.go\") }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/textconv.go", 3, "internal/engine/textconv.go:bad:--textconv")
	})

	t.Run("build-tagged os/exec import fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/hidden_tag.go": "//go:build nonexistenttag\n\npackage engine\n\nimport _ \"os/exec\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})
}

func TestNoNetworkImports(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, readonly.Family, "no-network-imports"))

	t.Run("clean tree passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanTree)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("seeded network import fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/fetch.go": "package engine\n\nimport _ \"net/http\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/fetch.go", 3, "internal/engine/fetch.go:net/http")
	})
}

func TestNoFilesystemWrites(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, readonly.Family, "no-filesystem-writes"))

	t.Run("clean tree with test-file write passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanTree)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("production write fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/write.go": "package engine\n\nimport \"os\"\n\nfunc save() { _ = os.WriteFile(\"x\", nil, 0o600) }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/write.go", 5, "internal/engine/write.go:save:WriteFile")
	})

	t.Run("os.File write method fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/filewrite.go": "package engine\n\nimport \"os\"\n\nfunc trunc(f *os.File) { _ = f.Truncate(0) }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/filewrite.go", 5, "internal/engine/filewrite.go:trunc:Truncate")
	})

	t.Run("forbidden write function taken as a value fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/writeval.go": "package engine\n\nimport \"os\"\n\nfunc leak() { var fn = os.Create; _ = fn }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/writeval.go", 5, "internal/engine/writeval.go:leak:Create")
	})
}

func TestNoPolicyFromScannedTree(t *testing.T) {
	t.Parallel()
	rule := snibtest.Rule(t, readonly.Family, "no-policy-from-scanned-tree")

	t.Run("clean tree passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanTree)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("engine calling query.Load fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/autoload.go": "package engine\n\nimport \"example.com/fixture/internal/query\"\n\nfunc autoload() { _ = query.Load(\".thinmint.yaml\") }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/autoload.go", 5, "internal/engine/autoload.go:autoload")
	})

	t.Run("engine calling docload.Load or LoadWithLimits fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/autoload.go": "package engine\n\nimport \"example.com/fixture/internal/docload\"\n\nfunc autoload() {\n\t_ = docload.Load(\".thinmint.yaml\")\n\t_ = docload.LoadWithLimits(\".thinmint.yaml\")\n}\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 2)
	})

	t.Run("engine calling query.LoadModules fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/automodules.go": "package engine\n\nimport \"example.com/fixture/internal/query\"\n\nfunc automodules() { _ = query.LoadModules(\".thinmint-pack\") }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/automodules.go", 5, "internal/engine/automodules.go:automodules")
	})
}

func TestNoModelClients(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, readonly.Family, "no-model-clients"))

	t.Run("clean tree passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanTree)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("seeded model client import fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/judge.go": "package engine\n\nimport _ \"github.com/openai/openai-go\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/judge.go", 3, "internal/engine/judge.go:github.com/openai/openai-go")
	})
}
