package readonly_test

import (
	"slices"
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
func LoadFile(path string) error { return nil }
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
	"internal/frameworks/load.go": `package frameworks

import "example.com/fixture/internal/docload"

func Load(path string) error { return docload.Load(path) }
func Extended(path string) error { return docload.Load(path) }
`,
	"internal/graph/graph.go": `package graph
`,
	"internal/index/index.go": `package index
`,
	"internal/engine/helper_test.go": `package engine

import "os"

func writeTemp(p string) error { return os.WriteFile(p, []byte("ok"), 0o600) }
`,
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/fetch.go", 3, 8, invariants.ID{Call: "network_imports", Finding: "forbidden_import", Key: "internal/engine/fetch.go:net/http"})
	})
}

func TestNoFilesystemWrites(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, readonly.Family, "no-filesystem-writes"))

	t.Run("clean tree with test-file write and stdout write passes", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/stdout.go": "package engine\n\nimport \"os\"\n\nfunc report() { _, _ = os.Stdout.Write([]byte(\"ok\")) }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/write.go", 5, 22, invariants.ID{Call: "filesystem_writes", Finding: "reference", Key: "internal/engine/write.go:save:os.WriteFile"})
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/filewrite.go", 5, 32, invariants.ID{Call: "filesystem_writes", Finding: "reference", Key: "internal/engine/filewrite.go:trunc:(os.File).Truncate"})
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/writeval.go", 5, 27, invariants.ID{Call: "filesystem_writes", Finding: "reference", Key: "internal/engine/writeval.go:leak:os.Create"})
	})

	t.Run("Go 1.26 CopyFS, Chtimes, Lchown, and Root mutators fail", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/mutators.go": `package engine

import (
	"io/fs"
	"os"
	"time"
)

func mutate(src fs.FS, r *os.Root) {
	_ = os.CopyFS("dst", src)
	_ = os.Chtimes("x", time.Time{}, time.Time{})
	_ = os.Lchown("x", 0, 0)
	_ = r.Chtimes("x", time.Time{}, time.Time{})
	_ = r.Lchown("x", 0, 0)
}
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 5)
	})

	t.Run("shared file resolving to os.File.Truncate only in one build context violates", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/shared_clip.go":    "package engine\n\nfunc clip(t *platformTarget) { _ = t.Truncate(0) }\n",
			"internal/engine/target_unix.go":    "//go:build !windows\n\npackage engine\n\ntype platformTarget struct{}\n\nfunc (*platformTarget) Truncate(int64) error { return nil }\n",
			"internal/engine/target_windows.go": "//go:build windows\n\npackage engine\n\nimport \"os\"\n\ntype platformTarget = os.File\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/shared_clip.go", 3, 38, invariants.ID{Call: "filesystem_writes", Finding: "reference", Key: "internal/engine/shared_clip.go:clip:(os.File).Truncate"})
	})

	t.Run("windows build-tagged write violates and unsupported tag fails closed", func(t *testing.T) {
		t.Parallel()
		winFiles := snibtest.With(cleanTree, map[string]string{
			"internal/engine/win_write.go": "//go:build windows\n\npackage engine\n\nimport \"os\"\n\nfunc save() { _ = os.WriteFile(\"x\", nil, 0o600) }\n",
		})
		cWin := snibtest.Fixture(t, invariants.Layout, "", winFiles)
		defer cWin.Close()
		resWin := invariants.Evaluate(cWin, rule)
		snibtest.Expect(t, resWin, snibtest.Violates, 1)
		snibtest.ExpectSite(t, resWin.Violations, "internal/engine/win_write.go", 7, 22, invariants.ID{Call: "filesystem_writes", Finding: "reference", Key: "internal/engine/win_write.go:save:os.WriteFile"})

		customFiles := snibtest.With(cleanTree, map[string]string{
			"internal/engine/custom_write.go": "//go:build never_enabled\n\npackage engine\n\nimport \"os\"\n\nfunc save() { _ = os.WriteFile(\"x\", nil, 0o600) }\n",
		})
		cCustom := snibtest.Fixture(t, invariants.Layout, "", customFiles)
		defer cCustom.Close()
		resCustom := invariants.Evaluate(cCustom, rule)
		snibtest.Expect(t, resCustom, snibtest.Fails, 0)
		if !slices.Contains(resCustom.Unexamined, "internal/engine/custom_write.go") {
			t.Fatalf("Unexamined = %v, want internal/engine/custom_write.go", resCustom.Unexamined)
		}
	})

	t.Run("all configured release and windows contexts reject forbidden write references", func(t *testing.T) {
		t.Parallel()
		extra := map[string]string{}
		for _, ctx := range invariants.Layout.Contexts {
			file := "internal/engine/write_ctx_" + ctx.GOOS + "_" + ctx.GOARCH + ".go"
			extra[file] = "//go:build " + ctx.GOOS + " && " + ctx.GOARCH + "\n\npackage engine\n\nimport \"os\"\n\nfunc ctxWrite() {\n\t_, _ = os.Stdout.Write([]byte(\"ok\"))\n\t_ = os.WriteFile(\"x\", nil, 0o600)\n}\n"
		}
		c := snibtest.Fixture(t, invariants.Layout, "", snibtest.With(cleanTree, extra))
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, len(invariants.Layout.Contexts))
		for _, ctx := range invariants.Layout.Contexts {
			file := "internal/engine/write_ctx_" + ctx.GOOS + "_" + ctx.GOARCH + ".go"
			snibtest.ExpectSite(t, res.Violations, file, 9, 9, invariants.ID{
				Call:    "filesystem_writes",
				Finding: "reference",
				Key:     file + ":ctxWrite:os.WriteFile",
			})
		}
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/autoload.go", 5, 29, invariants.ID{Call: "policy_loaders", Finding: "reference", Key: "internal/engine/autoload.go:autoload:example.com/fixture/internal/query.Load"})
	})

	t.Run("engine calling document file or bundle loaders fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/autoload.go": "package engine\n\nimport \"example.com/fixture/internal/docload\"\n\nfunc autoload() {\n\t_ = docload.Load(\".thinmint.yaml\")\n\t_ = docload.LoadWithLimits(\".thinmint.yaml\")\n\t_ = docload.LoadFile(\".thinmint.yaml\")\n}\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 3)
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/automodules.go", 5, 32, invariants.ID{Call: "policy_loaders", Finding: "reference", Key: "internal/engine/automodules.go:automodules:example.com/fixture/internal/query.LoadModules"})
	})

	t.Run("engine calling frameworks.Extended fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/autofw.go": "package engine\n\nimport \"example.com/fixture/internal/frameworks\"\n\nfunc autofw() { _ = frameworks.Extended(\".thinmint/frameworks.yaml\") }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/autofw.go", 5, 32, invariants.ID{Call: "policy_loaders", Finding: "reference", Key: "internal/engine/autofw.go:autofw:example.com/fixture/internal/frameworks.Extended"})
	})

	t.Run("index calling frameworks.Extended fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/index/index.go": "package index\n\nimport \"example.com/fixture/internal/frameworks\"\n\nfunc autoload() { _ = frameworks.Extended(\".thinmint/frameworks.yaml\") }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/index/index.go", 5, 34, invariants.ID{Call: "policy_loaders", Finding: "reference", Key: "internal/index/index.go:autoload:example.com/fixture/internal/frameworks.Extended"})
	})

	t.Run("windows build-tagged policy load violates and unsupported tag fails closed", func(t *testing.T) {
		t.Parallel()
		winFiles := snibtest.With(cleanTree, map[string]string{
			"internal/engine/win_policy.go": "//go:build windows\n\npackage engine\n\nimport \"example.com/fixture/internal/docload\"\n\nfunc autoload() { _ = docload.Load(\".thinmint.yaml\") }\n",
		})
		cWin := snibtest.Fixture(t, invariants.Layout, "", winFiles)
		defer cWin.Close()
		snibtest.Expect(t, invariants.Evaluate(cWin, rule), snibtest.Violates, 1)

		customFiles := snibtest.With(cleanTree, map[string]string{
			"internal/engine/custom_policy.go": "//go:build never_enabled\n\npackage engine\n\nimport \"example.com/fixture/internal/docload\"\n\nfunc autoload() { _ = docload.Load(\".thinmint.yaml\") }\n",
		})
		cCustom := snibtest.Fixture(t, invariants.Layout, "", customFiles)
		defer cCustom.Close()
		resCustom := invariants.Evaluate(cCustom, rule)
		snibtest.Expect(t, resCustom, snibtest.Fails, 0)
		if !slices.Contains(resCustom.Unexamined, "internal/engine/custom_policy.go") {
			t.Fatalf("Unexamined = %v, want internal/engine/custom_policy.go", resCustom.Unexamined)
		}
	})
}
