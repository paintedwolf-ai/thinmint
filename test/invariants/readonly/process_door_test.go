package readonly_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/readonly"
	"go.yaml.in/yaml/v4"
)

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
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 2)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/alias.go", 5, 20, invariants.ID{Call: "git_door_exec", Finding: "reference", Key: "internal/engine/alias.go:a:os/exec.Command"})
		snibtest.ExpectSite(t, res.Violations, "internal/engine/dot.go", 5, 16, invariants.ID{Call: "git_door_exec", Finding: "reference", Key: "internal/engine/dot.go:b:os/exec.Command"})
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
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 4)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/direct_cmd.go", 7, 24, invariants.ID{Call: "cmd_boundary", Finding: "construction", Key: "internal/engine/direct_cmd.go:byLit:os/exec.Cmd"})
		snibtest.ExpectSite(t, res.Violations, "internal/engine/direct_cmd.go", 8, 22, invariants.ID{Call: "cmd_boundary", Finding: "construction", Key: "internal/engine/direct_cmd.go:byNew:os/exec.Cmd"})
		snibtest.ExpectSite(t, res.Violations, "internal/engine/direct_cmd.go", 9, 22, invariants.ID{Call: "cmd_boundary", Finding: "construction", Key: "internal/engine/direct_cmd.go:byVar:os/exec.Cmd"})
		snibtest.ExpectSite(t, res.Violations, "internal/engine/direct_cmd.go", 10, 23, invariants.ID{Call: "cmd_boundary", Finding: "construction", Key: "internal/engine/direct_cmd.go:byAlias:os/exec.Cmd"})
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
		resBad := invariants.Evaluate(cBad, rule)
		snibtest.Expect(t, resBad, snibtest.Violates, 4)
		for _, s := range []struct {
			line  int
			field string
		}{
			{5, "Path"}, {6, "Args"}, {7, "Env"}, {8, "Dir"},
		} {
			snibtest.ExpectSite(t, resBad.Violations, "internal/engine/mutate_cmd.go", s.line, 2, invariants.ID{Call: "cmd_boundary", Finding: "cmd_mutation", Key: "internal/engine/mutate_cmd.go:hijack:Cmd." + s.field})
		}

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

	t.Run("expanded literal and appended forbidden flags fail while dynamic operands after separators pass", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name      string
			src       string
			wantLine  int
			wantCol   int
			wantFlag  string
			wantCount int
		}{
			{
				name:      "inline literal slice",
				src:       "package engine\n\nfunc bad() { _, _ = git(\"cat-file\", []string{\"--textconv\", \"HEAD:a.go\"}...) }\n",
				wantLine:  3,
				wantCol:   46,
				wantFlag:  "--textconv",
				wantCount: 1,
			},
			{
				name:      "local slice literal",
				src:       "package engine\n\nfunc bad() {\n\targs := []string{\"-p\", \"--filters\", \"HEAD:a.go\"}\n\t_, _ = git(\"cat-file\", args...)\n}\n",
				wantLine:  4,
				wantCol:   25,
				wantFlag:  "--filters",
				wantCount: 1,
			},
			{
				name:      "appended forbidden option before separator",
				src:       "package engine\n\nfunc bad(commit, path string) {\n\targs := []string{\"-lz\", commit}\n\targs = append(args, \"--textconv=1\")\n\tif path != \"\" {\n\t\targs = append(args, \"--\", path)\n\t}\n\t_, _ = git(\"ls-tree\", args...)\n}\n",
				wantLine:  5,
				wantCol:   22,
				wantFlag:  "--textconv=1",
				wantCount: 1,
			},
			{
				name:      "replacing separated slice with forbidden option fails",
				src:       "package engine\n\nfunc bad() {\n\targs := []string{\"--\", \"a.go\"}\n\targs = []string{\"--textconv\", \"HEAD:a.go\"}\n\t_, _ = git(\"cat-file\", args...)\n}\n",
				wantLine:  5,
				wantCol:   18,
				wantFlag:  "--textconv",
				wantCount: 1,
			},
			{
				name:      "replacing forbidden slice with clean literal passes",
				src:       "package engine\n\nfunc ok() {\n\targs := []string{\"--textconv\", \"HEAD:a.go\"}\n\targs = []string{\"-p\", \"HEAD:a.go\"}\n\t_, _ = git(\"cat-file\", args...)\n}\n",
				wantCount: 0,
			},
			{
				name:      "conditional separator only governs its branch",
				src:       "package engine\n\nfunc bad(path string) {\n\targs := []string{\"-lz\"}\n\tif path != \"\" {\n\t\targs = append(args, \"--\", path)\n\t}\n\targs = append(args, \"--filters\")\n\t_, _ = git(\"ls-tree\", args...)\n}\n",
				wantLine:  8,
				wantCol:   22,
				wantFlag:  "--filters",
				wantCount: 1,
			},
			{
				name:      "conditional forbidden flag before later outer separator still fails",
				src:       "package engine\n\nfunc bad(cond bool, path string) {\n\targs := []string{\"-lz\"}\n\tif cond {\n\t\targs = append(args, \"--textconv\")\n\t}\n\targs = append(args, \"--\", path)\n\t_, _ = git(\"ls-tree\", args...)\n}\n",
				wantLine:  6,
				wantCol:   23,
				wantFlag:  "--textconv",
				wantCount: 1,
			},
			{
				name:      "sequential appends inside one branch preserve branch separator",
				src:       "package engine\n\nfunc ok(path string) {\n\targs := []string{\"-lz\"}\n\tif path != \"\" {\n\t\targs = append(args, \"--\")\n\t\targs = append(args, \"--textconv\", path)\n\t}\n\t_, _ = git(\"ls-tree\", args...)\n}\n",
				wantCount: 0,
			},
			{
				name:      "reassignment clearing separator in one arm exposes later forbidden flag",
				src:       "package engine\n\nfunc bad(cond bool) {\n\targs := []string{\"-lz\", \"--\"}\n\tif cond {\n\t\targs = []string{\"-lz\"}\n\t}\n\targs = append(args, \"--textconv\")\n\t_, _ = git(\"ls-tree\", args...)\n}\n",
				wantLine:  8,
				wantCol:   22,
				wantFlag:  "--textconv",
				wantCount: 1,
			},
			{
				name:      "separator introduced on both arms protects later operand",
				src:       "package engine\n\nfunc ok(cond bool) {\n\targs := []string{\"-lz\"}\n\tif cond {\n\t\targs = append(args, \"--\")\n\t} else {\n\t\targs = append(args, \"--full-tree\", \"--\")\n\t}\n\targs = append(args, \"--textconv\")\n\t_, _ = git(\"ls-tree\", args...)\n}\n",
				wantCount: 0,
			},
			{
				name:      "discarded flag replaced unconditionally within same branch passes",
				src:       "package engine\n\nfunc ok(cond bool) {\n\targs := []string{\"-p\", \"HEAD:a.go\"}\n\tif cond {\n\t\targs = append(args, \"--textconv\")\n\t\targs = []string{\"-p\", \"HEAD:b.go\"}\n\t}\n\t_, _ = git(\"cat-file\", args...)\n}\n",
				wantCount: 0,
			},
			{
				name:      "unrelated closure separator does not mask outer forbidden option",
				src:       "package engine\n\nfunc bad() {\n\targs := []string{\"-p\"}\n\t_ = func() { args = append(args, \"--\", \"a.go\") }\n\targs = append(args, \"--textconv\")\n\t_, _ = git(\"cat-file\", args...)\n}\n",
				wantLine:  6,
				wantCol:   22,
				wantFlag:  "--textconv",
				wantCount: 1,
			},
			{
				name:      "legal operands and dynamic paths after separator",
				src:       "package engine\n\nfunc ok(commit, path, rev string) {\n\targs := []string{\"-lz\", \"--full-tree\", commit}\n\tif path != \"\" {\n\t\targs = append(args, \"--\", path, \"--textconv\")\n\t}\n\t_, _ = git(\"ls-tree\", args...)\n\t_, _ = git(\"rev-parse\", \"--verify\", \"--end-of-options\", rev, \"--textconv\")\n\t_, _ = git(\"ls-files\", \"--others\", \"--\", \"--filters\")\n}\n",
				wantCount: 0,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				files := snibtest.With(cleanTree, map[string]string{
					"internal/engine/expanded_args.go": tc.src,
				})
				c := snibtest.Fixture(t, invariants.Layout, "", files)
				defer c.Close()
				res := invariants.Evaluate(c, rule)
				if tc.wantCount == 0 {
					snibtest.Expect(t, res, snibtest.Passes, 0)
					return
				}
				snibtest.Expect(t, res, snibtest.Violates, tc.wantCount)
				snibtest.ExpectSite(t, res.Violations, "internal/engine/expanded_args.go", tc.wantLine, tc.wantCol, invariants.ID{
					Call:    "git_door",
					Finding: "forbidden_flag",
					Key:     "internal/engine/expanded_args.go:bad:" + tc.wantFlag,
				})
			})
		}
	})

	t.Run("shared file resolving to different declaration across build contexts is caught", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/shared_git.go":   "package engine\n\nfunc probe() { _, _ = git(platformVerb) }\n",
			"internal/engine/verb_unix.go":    "//go:build !windows\n\npackage engine\n\nconst platformVerb = \"ls-files\"\n",
			"internal/engine/verb_windows.go": "//go:build windows\n\npackage engine\n\nconst platformVerb = \"checkout\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/shared_git.go", 3, 27, invariants.ID{Call: "git_door", Finding: "disallowed_subcommand", Key: "internal/engine/shared_git.go:probe:checkout"})
	})

	t.Run("all configured release and windows contexts participate independently", func(t *testing.T) {
		t.Parallel()
		raw, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "release.yml"))
		if err != nil {
			t.Fatalf("read release.yml: %v", err)
		}
		var wf struct {
			Jobs struct {
				Build struct {
					Strategy struct {
						Matrix struct {
							Include []struct {
								GOOS   string `yaml:"goos"`
								GOARCH string `yaml:"goarch"`
							} `yaml:"include"`
						} `yaml:"matrix"`
					} `yaml:"strategy"`
				} `yaml:"build"`
			} `yaml:"jobs"`
		}
		if err := yaml.Unmarshal(raw, &wf); err != nil {
			t.Fatalf("parse release.yml: %v", err)
		}
		if len(wf.Jobs.Build.Strategy.Matrix.Include) == 0 {
			t.Fatal("release.yml build matrix include is empty")
		}
		haveCtx := map[[2]string]bool{}
		for _, ctx := range invariants.Layout.Contexts {
			haveCtx[[2]string{ctx.GOOS, ctx.GOARCH}] = true
		}
		for _, entry := range wf.Jobs.Build.Strategy.Matrix.Include {
			if !haveCtx[[2]string{entry.GOOS, entry.GOARCH}] {
				t.Errorf("invariants.Layout.Contexts missing release matrix target %s/%s", entry.GOOS, entry.GOARCH)
			}
		}
		if !haveCtx[[2]string{"windows", "amd64"}] {
			t.Errorf("invariants.Layout.Contexts missing required windows/amd64 context")
		}

		extra := map[string]string{}
		for _, ctx := range invariants.Layout.Contexts {
			file := "internal/engine/ctx_" + ctx.GOOS + "_" + ctx.GOARCH + ".go"
			extra[file] = "//go:build " + ctx.GOOS + " && " + ctx.GOARCH + "\n\npackage engine\n\nimport \"os/exec\"\n\nfunc ctxRun() {\n\t_ = exec.Command(\"sh\")\n\t_ = &exec.Cmd{Path: \"sh\"}\n}\n"
		}
		c := snibtest.Fixture(t, invariants.Layout, "", snibtest.With(cleanTree, extra))
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 2*len(invariants.Layout.Contexts))
		for _, ctx := range invariants.Layout.Contexts {
			file := "internal/engine/ctx_" + ctx.GOOS + "_" + ctx.GOARCH + ".go"
			snibtest.ExpectSite(t, res.Violations, file, 8, 11, invariants.ID{Call: "git_door_exec", Finding: "reference", Key: file + ":ctxRun:os/exec.Command"})
			snibtest.ExpectSite(t, res.Violations, file, 9, 7, invariants.ID{Call: "cmd_boundary", Finding: "construction", Key: file + ":ctxRun:os/exec.Cmd"})
		}
	})

	t.Run("windows build-tagged os.StartProcess and exec.Command violate", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/engine/win_proc.go": "//go:build windows\n\npackage engine\n\nimport (\n\t\"os\"\n\t\"os/exec\"\n)\n\nfunc winProc() {\n\t_, _ = os.StartProcess(\"cmd\", nil, nil)\n\t_ = exec.Command(\"cmd\")\n}\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 2)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/win_proc.go", 11, 12, invariants.ID{Call: "git_door_exec", Finding: "reference", Key: "internal/engine/win_proc.go:winProc:os.StartProcess"})
		snibtest.ExpectSite(t, res.Violations, "internal/engine/win_proc.go", 12, 11, invariants.ID{Call: "git_door_exec", Finding: "reference", Key: "internal/engine/win_proc.go:winProc:os/exec.Command"})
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

	t.Run("three-parameter git door checks forwarding order and flags after dir", func(t *testing.T) {
		t.Parallel()
		const repoFile = "internal/engine/repository.go"
		const threeParamRepo = `package engine

import "os/exec"

func gitCommand(subcmd, dir string, args ...string) *exec.Cmd {
	full := append([]string{"--no-pager", subcmd}, args...)
	c := exec.Command("git", full...)
	if dir != "" {
		c.Dir = dir
	}
	return c
}

func git(subcmd, dir string, args ...string) (string, error) {
	b, err := gitCommand(subcmd, dir, args...).Output()
	return string(b), err
}
`
		// 1. Valid 3-parameter forwarding passes (even with a clean call passing "--" as dir).
		okFiles := snibtest.With(cleanTree, map[string]string{
			repoFile:                    threeParamRepo,
			"internal/engine/caller.go": "package engine\n\nfunc ok() { _, _ = git(\"cat-file\", \"--\", \"-p\", \"HEAD:a.go\") }\n",
		})
		cOK := snibtest.Fixture(t, invariants.Layout, "", okFiles)
		defer cOK.Close()
		snibtest.Expect(t, invariants.Evaluate(cOK, rule), snibtest.Passes, 0)

		// 2. Swapping verb and directory parameters in git -> gitCommand fails.
		swappedFiles := snibtest.With(cleanTree, map[string]string{
			repoFile: strings.Replace(threeParamRepo, "gitCommand(subcmd, dir, args...)", "gitCommand(dir, subcmd, args...)", 1),
		})
		cSwap := snibtest.Fixture(t, invariants.Layout, "", swappedFiles)
		defer cSwap.Close()
		resSwap := invariants.Evaluate(cSwap, rule)
		snibtest.Expect(t, resSwap, snibtest.Violates, 1)
		snibtest.ExpectSite(t, resSwap.Violations, repoFile, 15, 12, invariants.ID{Call: "git_door", Finding: "invalid_forward", Key: repoFile + ":git"})

		// 3. A forbidden flag after dir (even when dir is constant "--") still fails.
		flagFiles := snibtest.With(cleanTree, map[string]string{
			repoFile:                      threeParamRepo,
			"internal/engine/bad_flag.go": "package engine\n\nfunc bad() { _, _ = git(\"cat-file\", \"--\", \"--textconv\", \"HEAD:a.go\") }\n",
		})
		cFlag := snibtest.Fixture(t, invariants.Layout, "", flagFiles)
		defer cFlag.Close()
		resFlag := invariants.Evaluate(cFlag, rule)
		snibtest.Expect(t, resFlag, snibtest.Violates, 1)
		snibtest.ExpectSite(t, resFlag.Violations, "internal/engine/bad_flag.go", 3, 43, invariants.ID{Call: "git_door", Finding: "forbidden_flag", Key: "internal/engine/bad_flag.go:bad:--textconv"})
	})
}
