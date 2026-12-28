package readonly_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/snib"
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
		col        int
		id         invariants.ID
	}{
		{"known verb", `const verb = "ls-" + "files"; git(verb)`, snibtest.Passes, 0, invariants.ID{}},
		{"dynamic verb", `verb := "ls-" + "files"; git(verb)`, snibtest.Violates, 43, invariants.ID{Call: "string_value", Finding: "not_constant", Key: "internal/engine/probe.go:scan"}},
		{"direct call", `git("ls-files")`, snibtest.Passes, 0, invariants.ID{}},
		{"git value", `run := git; run("ls-files")`, snibtest.Violates, 21, invariants.ID{Call: "calls_to", Finding: "value_use", Key: "internal/engine/probe.go:scan"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const file = "internal/engine/probe.go"
			c := snibtest.Fixture(t, invariants.Layout, "", snibtest.With(cleanTree, map[string]string{file: "package engine\nfunc scan(){ " + tc.body + " }\n"}))
			defer c.Close()
			res := invariants.Evaluate(c, rule)
			snibtest.Expect(t, res, tc.want, 1)
			if tc.want == snibtest.Violates {
				snibtest.ExpectSite(t, res.Violations, file, 2, tc.col, tc.id)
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/build.go", 5, 28, invariants.ID{Call: "git_door_exec", Finding: "reference", Key: "internal/engine/build.go:runBuild:os/exec.Command"})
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

	t.Run("direct os/exec.Cmd construction fails including new, var, and alias", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/direct_cmd.go": `package engine

import "os/exec"

type cmdAlias = exec.Cmd

func byLit()   { _ = (&exec.Cmd{Path: "/bin/sh"}).Run() }
func byNew()   { _ = new(exec.Cmd) }
func byVar()   { var c exec.Cmd; _ = c }
func byAlias() { _ = &cmdAlias{Path: "/bin/sh"} }
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 4)
	})

	t.Run("mutating Cmd execution fields outside gitCommand fails while I/O fields pass", func(t *testing.T) {
		t.Parallel()
		badFiles := snibtest.With(cleanTree, map[string]string{
			"internal/engine/mutate_cmd.go": `package engine

func hijack() {
	c := gitCommand("cat-file")
	c.Path = "/bin/sh"
	c.Args = []string{"sh", "-c", "true"}
	c.Env = nil
	c.Dir = "/tmp"
	_ = c.Run()
}
`,
		})
		cBad := snibtest.Fixture(t, invariants.Layout, "", badFiles)
		defer cBad.Close()
		snibtest.Expect(t, invariants.Evaluate(cBad, rule), snibtest.Violates, 4)

		// Legitimate use of gitCommand results (I/O plumbing and lifecycle methods) passes.
		goodFiles := snibtest.With(cleanTree, map[string]string{
			"internal/engine/legit_cmd.go": `package engine

import (
	"bytes"
	"os/exec"
)

func capture(cmd *exec.Cmd) error {
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Wait()
}
`,
		})
		cGood := snibtest.Fixture(t, invariants.Layout, "", goodFiles)
		defer cGood.Close()
		snibtest.Expect(t, invariants.Evaluate(cGood, rule), snibtest.Passes, 0)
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/mutate.go", 3, 25, invariants.ID{Call: "git_door", Finding: "disallowed_subcommand", Key: "internal/engine/mutate.go:bad:checkout"})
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/repository.go", 10, 20, invariants.ID{Call: "git_door", Finding: "non_git_executable", Key: "internal/engine/repository.go:gitCommand"})
	})

	t.Run("gitCommand using os.StartProcess instead of os/exec.Command fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/repository.go": `package engine

import (
	"os"
	"os/exec"
)

func gitCommand(subcmd string, args ...string) *exec.Cmd {
	_, _ = os.StartProcess("git", args, nil)
	return nil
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/repository.go", 9, 9, invariants.ID{Call: "git_door", Finding: "wrong_exec_api", Key: "internal/engine/repository.go:gitCommand"})
	})

	for _, tc := range []struct {
		name, from, to string
		line, col      int
		call, finding  string
		fn             string
	}{
		{"dynamic executable", `exec.Command("git",`, `exec.Command(subcmd,`, 10, 20, "string_value", "not_constant", "gitCommand"},
		{"indirect call", `c := exec.Command(`, `_ = exec.Command; c := exec.Command(`, 10, 11, "calls_to", "value_use", "gitCommand"},
		{"reassigned verb", `b, err := gitCommand`, "subcmd = \"checkout\"\n\tb, err := gitCommand", 17, 12, "git_door", "invalid_forward", "git"},
		{"mutated argument", `b, err := gitCommand`, "args[0] = \"--textconv\"\n\tb, err := gitCommand", 17, 12, "git_door", "invalid_forward", "git"},
		{"address taken", `b, err := gitCommand`, "_ = &subcmd\n\tb, err := gitCommand", 17, 12, "git_door", "invalid_forward", "git"},
		{"replacement verb", `gitCommand(subcmd, args...)`, `gitCommand("checkout", args...)`, 16, 12, "git_door", "invalid_forward", "git"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const file = "internal/engine/repository.go"
			files := snibtest.With(cleanTree, map[string]string{file: strings.Replace(cleanTree[file], tc.from, tc.to, 1)})
			c := snibtest.Fixture(t, invariants.Layout, "", files)
			defer c.Close()
			res := invariants.Evaluate(c, rule)
			snibtest.Expect(t, res, snibtest.Violates, 1)
			snibtest.ExpectSite(t, res.Violations, file, tc.line, tc.col, invariants.ID{Call: tc.call, Finding: tc.finding, Key: file + ":" + tc.fn})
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/textconv.go", 3, 37, invariants.ID{Call: "git_door", Finding: "forbidden_flag", Key: "internal/engine/textconv.go:bad:--textconv"})
	})

	t.Run("windows build-tagged os.StartProcess and exec.Command violate", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/win_proc.go": "//go:build windows\n\npackage engine\n\nimport (\n\t\"os\"\n\t\"os/exec\"\n)\n\nfunc winProc() {\n\t_, _ = os.StartProcess(\"cmd\", nil, nil)\n\t_ = exec.Command(\"cmd\")\n}\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 2)
	})

	t.Run("unsupported build tag fails closed as unexamined unless accounted in Layout.Unexamined", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/hidden_tag.go": "//go:build nonexistenttag\n\npackage engine\n\nimport _ \"os/exec\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Fails, 0)
		if !slices.Contains(res.Unexamined, "internal/engine/hidden_tag.go") {
			t.Fatalf("Unexamined = %v, want internal/engine/hidden_tag.go", res.Unexamined)
		}

		accounted := invariants.Layout
		accounted.Unexamined = []snib.UnexaminedFile{
			{File: "internal/engine/hidden_tag.go", Reason: "fixture control for explicit unexamined accounting"},
		}
		cOK := snibtest.Fixture(t, accounted, "", files)
		defer cOK.Close()
		resOK := invariants.Evaluate(cOK, rule)
		snibtest.Expect(t, resOK, snibtest.Passes, 0)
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
