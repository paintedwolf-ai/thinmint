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

import "os/exec"

func gitCommand(args ...string) *exec.Cmd {
	return exec.Command("git", args...)
}

func git(args ...string) (string, error) {
	b, err := gitCommand(args...).Output()
	return string(b), err
}

func listTracked() (string, error) {
	return git("ls-files", "-z")
}
`,
	"internal/query/load.go": `package query

func Load(path string) error { return nil }
`,
	"internal/graph/frameworks/load.go": `package frameworks

func Load(path string) error { return nil }
`,
	"internal/engine/helper_test.go": `package engine

import "os"

func writeTemp(p string) error { return os.WriteFile(p, []byte("ok"), 0o600) }
`,
}

func TestProcessesGoThroughGitDoor(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, readonly.Family, "processes-go-through-the-git-door"))

	t.Run("clean tree passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanTree)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("exec.Command outside door fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/build.go": "package engine\n\nimport \"os/exec\"\n\nfunc runBuild() { _ = exec.Command(\"go\", \"build\") }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/build.go", 5, "")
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/mutate.go", 3, "")
		if !strings.Contains(res.Violations[0].Message, `"checkout"`) {
			t.Fatalf("expected checkout violation, got %q", res.Violations[0])
		}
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
		if !strings.Contains(res.Violations[0].Message, "internal/engine/fetch.go") {
			t.Fatalf("expected violation at internal/engine/fetch.go, got %q", res.Violations[0])
		}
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/write.go", 5, "")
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/filewrite.go", 5, "")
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/writeval.go", 5, "")
	})
}

func TestNoPolicyFromScannedTree(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, readonly.Family, "no-policy-from-scanned-tree"))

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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/autoload.go", 5, "")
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/judge.go", 3, "")
	})
}
