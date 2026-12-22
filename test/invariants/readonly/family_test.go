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

func Load(path string) error { return docload.Load(path) }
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
		if !strings.Contains(res.Violations[0], "internal/engine/build.go:5:") {
			t.Fatalf("expected violation at internal/engine/build.go:5, got %q", res.Violations[0])
		}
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
		if !strings.Contains(res.Violations[0], `"checkout"`) {
			t.Fatalf("expected checkout violation, got %q", res.Violations[0])
		}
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
		if !strings.Contains(res.Violations[0], `literal "git"`) {
			t.Fatalf("expected literal git violation, got %q", res.Violations[0])
		}
	})

	t.Run("gitCommand missing hardening flag fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/repository.go": `package engine

import (
	"os"
	"os/exec"
)

func gitCommand(subcmd string, args ...string) *exec.Cmd {
	full := append([]string{"--no-pager", "--no-replace-objects", "-c", "core.fsmonitor=false", subcmd}, args...)
	c := exec.Command("git", full...)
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
		if !strings.Contains(res.Violations[0], "core.hooksPath=/dev/null") {
			t.Fatalf("expected core.hooksPath violation, got %q", res.Violations[0])
		}
	})

	t.Run("git textconv flag fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/textconv.go": "package engine\n\nfunc bad() { _, _ = git(\"cat-file\", \"--textconv\", \"HEAD:a.go\") }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		if !strings.Contains(res.Violations[0], "--textconv") {
			t.Fatalf("expected --textconv violation, got %q", res.Violations[0])
		}
	})

	t.Run("unused literals in gitCommand do not satisfy hardening", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/repository.go": `package engine

import "os/exec"

func gitCommand(subcmd string, args ...string) *exec.Cmd {
	_ = []string{"--no-pager", "--no-replace-objects", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null"}
	_ = []string{"GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0"}
	c := exec.Command("git", append([]string{subcmd}, args...)...)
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
		if res.Violations == nil || len(res.Violations) < 7 {
			t.Fatalf("expected violations for all 7 unattached hardening flags/configs/envs, got %v", res.Violations)
		}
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
		if !strings.Contains(res.Violations[0], "internal/engine/fetch.go") {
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
		if !strings.Contains(res.Violations[0], "internal/engine/write.go:5:") {
			t.Fatalf("expected violation at internal/engine/write.go:5, got %q", res.Violations[0])
		}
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
		if !strings.Contains(res.Violations[0], "internal/engine/autoload.go:5:") {
			t.Fatalf("expected violation at internal/engine/autoload.go:5, got %q", res.Violations[0])
		}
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
		if !strings.Contains(res.Violations[0], "internal/engine/judge.go:3:") {
			t.Fatalf("expected violation at internal/engine/judge.go:3, got %q", res.Violations[0])
		}
	})
}
