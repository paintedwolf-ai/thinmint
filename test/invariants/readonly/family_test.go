package readonly_test

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/readonly"
)

var cleanTree = map[string]string{
	"go.mod": "module example.com/fixture\n\ngo 1.26.12\n",
	"internal/core/git.go": `package core

import "os/exec"

func gitCommand(subcmd, dir string, args ...string) *exec.Cmd {
	return exec.Command("git", subcmd)
}
`,
	"internal/core/helper_test.go": `package core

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

	t.Run("net/url and go/build/constraint imports pass", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/core/clean_imports.go": "package core\n\nimport (\n\t_ \"go/build/constraint\"\n\t_ \"net/url\"\n)\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("seeded network import fails", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name string
			path string
			src  string
			line int
			col  int
			key  string
		}{
			{
				name: "exact net",
				path: "internal/core/dial.go",
				src:  "package core\n\nimport _ \"net\"\n",
				line: 3, col: 8,
				key: "internal/core/dial.go:net",
			},
			{
				name: "net/http subpackage",
				path: "internal/core/fetch.go",
				src:  "package core\n\nimport _ \"net/http\"\n",
				line: 3, col: 8,
				key: "internal/core/fetch.go:net/http",
			},
			{
				name: "nested net/http/httptest subpackage",
				path: "internal/core/fake.go",
				src:  "package core\n\nimport _ \"net/http/httptest\"\n",
				line: 3, col: 8,
				key: "internal/core/fake.go:net/http/httptest",
			},
			{
				name: "crypto/tls",
				path: "internal/core/tls.go",
				src:  "package core\n\nimport _ \"crypto/tls\"\n",
				line: 3, col: 8,
				key: "internal/core/tls.go:crypto/tls",
			},
			{
				name: "single-platform file",
				path: "internal/core/darwin_net.go",
				src:  "//go:build darwin && arm64\n\npackage core\n\nimport _ \"net/rpc\"\n",
				line: 5, col: 8,
				key: "internal/core/darwin_net.go:net/rpc",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				files := snibtest.With(cleanTree, map[string]string{tc.path: tc.src})
				c := snibtest.Fixture(t, invariants.Layout, "", files)
				defer c.Close()
				res := invariants.Evaluate(c, rule)
				snibtest.Expect(t, res, snibtest.Violates, 1)
				snibtest.ExpectSite(t, res.Violations, tc.path, tc.line, tc.col, invariants.ID{Call: "network_imports", Finding: "forbidden_import", Key: tc.key})
			})
		}
	})
}

func TestNoFilesystemWrites(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, readonly.Family, "no-filesystem-writes"))

	t.Run("clean tree passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanTree)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("seeded write references fail", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name string
			path string
			src  string
			line int
			col  int
			id   invariants.ID
		}{
			{
				name: "os.WriteFile",
				path: "internal/core/write.go",
				src:  "package core\n\nimport \"os\"\n\nfunc save(p string) error { return os.WriteFile(p, nil, 0o600) }\n",
				line: 5, col: 39,
				id: invariants.ID{Call: "filesystem_writes", Finding: "reference", Key: "internal/core/write.go:save:os.WriteFile"},
			},
			{
				name: "File.Chmod",
				path: "internal/core/chmod.go",
				src:  "package core\n\nimport \"os\"\n\nfunc perm(f *os.File) error { return f.Chmod(0o600) }\n",
				line: 5, col: 40,
				id: invariants.ID{Call: "filesystem_writes", Finding: "reference", Key: "internal/core/chmod.go:perm:(os.File).Chmod"},
			},
			{
				name: "Root.WriteFile",
				path: "internal/core/rootwrite.go",
				src:  "package core\n\nimport \"os\"\n\nfunc put(r *os.Root) error { return r.WriteFile(\"x\", nil, 0o600) }\n",
				line: 5, col: 39,
				id: invariants.ID{Call: "filesystem_writes", Finding: "reference", Key: "internal/core/rootwrite.go:put:(os.Root).WriteFile"},
			},
			{
				name: "os.NewFile",
				path: "internal/core/newfile.go",
				src:  "package core\n\nimport \"os\"\n\nfunc wrap(fd uintptr) *os.File { return os.NewFile(fd, \"x\") }\n",
				line: 5, col: 44,
				id: invariants.ID{Call: "filesystem_writes", Finding: "reference", Key: "internal/core/newfile.go:wrap:os.NewFile"},
			},
			{
				name: "single-platform file",
				path: "internal/core/darwin_write.go",
				src:  "//go:build darwin && arm64\n\npackage core\n\nimport \"os\"\n\nfunc wipe(p string) error { return os.Remove(p) }\n",
				line: 7, col: 39,
				id: invariants.ID{Call: "filesystem_writes", Finding: "reference", Key: "internal/core/darwin_write.go:wipe:os.Remove"},
			},
			{
				name: "windows-only file write",
				path: "internal/core/windows_write.go",
				src:  "//go:build windows\n\npackage core\n\nimport \"os\"\n\nfunc wipe(p string) error { return os.Remove(p) }\n",
				line: 7, col: 39,
				id: invariants.ID{Call: "filesystem_writes", Finding: "reference", Key: "internal/core/windows_write.go:wipe:os.Remove"},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				files := snibtest.With(cleanTree, map[string]string{tc.path: tc.src})
				c := snibtest.Fixture(t, invariants.Layout, "", files)
				defer c.Close()
				res := invariants.Evaluate(c, rule)
				snibtest.Expect(t, res, snibtest.Violates, 1)
				snibtest.ExpectSite(t, res.Violations, tc.path, tc.line, tc.col, tc.id)
			})
		}
	})
	t.Run("uncovered platform file fails closed", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/core/freebsd_write.go": "//go:build freebsd\n\npackage core\n\nimport \"os\"\n\nfunc wipe(p string) error { return os.Remove(p) }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		if res.Err == nil {
			t.Fatal("want non-nil Err for unexamined freebsd file, got nil")
		}
		if !strings.Contains(res.Err.Error(), "internal/core/freebsd_write.go") {
			t.Fatalf("want Err naming internal/core/freebsd_write.go, got %v", res.Err)
		}
	})
}

func TestProcessesGoThroughTheGitDoor(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, readonly.Family, "processes-go-through-the-git-door"))

	t.Run("clean tree passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanTree)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("net/url and go/build/constraint imports pass", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/core/clean_imports.go": "package core\n\nimport (\n\t_ \"go/build/constraint\"\n\t_ \"net/url\"\n)\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("unauthorized process execution and imports fail", func(t *testing.T) {
		t.Parallel()
		type wantSite struct {
			line int
			col  int
			id   invariants.ID
		}
		for _, tc := range []struct {
			name  string
			path  string
			src   string
			extra map[string]string
			sites []wantSite
		}{
			{
				name: "exec.Command",
				path: "internal/core/run_other.go",
				src:  "package core\n\nimport \"os/exec\"\n\nfunc bad() { _ = exec.Command(\"echo\") }\n",
				sites: []wantSite{
					{line: 5, col: 23, id: invariants.ID{Call: "git_door_exec", Finding: "reference", Key: "internal/core/run_other.go:bad:os/exec.Command"}},
					{line: 3, col: 8, id: invariants.ID{Call: "git_door_imports", Finding: "forbidden_import", Key: "internal/core/run_other.go:os/exec"}},
				},
			},
			{
				name: "exec.CommandContext",
				path: "internal/core/run_ctx.go",
				src:  "package core\n\nimport (\n\t\"context\"\n\t\"os/exec\"\n)\n\nfunc bad(ctx context.Context) { _ = exec.CommandContext(ctx, \"echo\") }\n",
				sites: []wantSite{
					{line: 8, col: 42, id: invariants.ID{Call: "git_door_exec", Finding: "reference", Key: "internal/core/run_ctx.go:bad:os/exec.CommandContext"}},
					{line: 5, col: 2, id: invariants.ID{Call: "git_door_imports", Finding: "forbidden_import", Key: "internal/core/run_ctx.go:os/exec"}},
				},
			},
			{
				name: "os.StartProcess",
				path: "internal/core/start.go",
				src:  "package core\n\nimport \"os\"\n\nfunc bad() { _, _ = os.StartProcess(\"/bin/true\", nil, nil) }\n",
				sites: []wantSite{
					{line: 5, col: 24, id: invariants.ID{Call: "git_door_exec", Finding: "reference", Key: "internal/core/start.go:bad:os.StartProcess"}},
				},
			},
			{
				name: "os/exec import only",
				path: "internal/core/exec_imp.go",
				src:  "package core\n\nimport _ \"os/exec\"\n",
				sites: []wantSite{
					{line: 3, col: 8, id: invariants.ID{Call: "git_door_imports", Finding: "forbidden_import", Key: "internal/core/exec_imp.go:os/exec"}},
				},
			},
			{
				name: "syscall import",
				path: "internal/core/sys.go",
				src:  "package core\n\nimport _ \"syscall\"\n",
				sites: []wantSite{
					{line: 3, col: 8, id: invariants.ID{Call: "git_door_imports", Finding: "forbidden_import", Key: "internal/core/sys.go:syscall"}},
				},
			},
			{
				name: "go/build import",
				path: "internal/core/gobuild.go",
				src:  "package core\n\nimport _ \"go/build\"\n",
				sites: []wantSite{
					{line: 3, col: 8, id: invariants.ID{Call: "git_door_imports", Finding: "forbidden_import", Key: "internal/core/gobuild.go:go/build"}},
				},
			},
			{
				name: "module test subpackage import",
				path: "internal/core/usetest.go",
				src:  "package core\n\nimport _ \"example.com/fixture/test/helper\"\n",
				extra: map[string]string{
					"test/helper/helper.go": "package helper\n",
				},
				sites: []wantSite{
					{line: 3, col: 8, id: invariants.ID{Call: "git_door_imports", Finding: "forbidden_import", Key: "internal/core/usetest.go:example.com/fixture/test/helper"}},
				},
			},
			{
				name: "module internal/syntax/syntaxtest import",
				path: "internal/core/usesyntaxtest.go",
				src:  "package core\n\nimport _ \"example.com/fixture/internal/syntax/syntaxtest\"\n",
				extra: map[string]string{
					"internal/syntax/syntaxtest/helper.go": "package syntaxtest\n",
				},
				sites: []wantSite{
					{line: 3, col: 8, id: invariants.ID{Call: "git_door_imports", Finding: "forbidden_import", Key: "internal/core/usesyntaxtest.go:example.com/fixture/internal/syntax/syntaxtest"}},
				},
			},
			{
				name: "plugin import",
				path: "internal/core/plug.go",
				src:  "package core\n\nimport _ \"plugin\"\n",
				sites: []wantSite{
					{line: 3, col: 8, id: invariants.ID{Call: "git_door_imports", Finding: "forbidden_import", Key: "internal/core/plug.go:plugin"}},
				},
			},
			{
				name: "golang.org/x/sys subpackage import",
				path: "internal/core/xsys.go",
				src:  "package core\n\nimport _ \"golang.org/x/sys/unix\"\n",
				extra: map[string]string{
					"go.mod":                 "module example.com/fixture\n\ngo 1.26.12\n\nrequire golang.org/x/sys v0.0.0\n\nreplace golang.org/x/sys => ./test/xsys\n",
					"test/xsys/go.mod":       "module golang.org/x/sys\n\ngo 1.26.12\n",
					"test/xsys/unix/unix.go": "package unix\n",
				},
				sites: []wantSite{
					{line: 3, col: 8, id: invariants.ID{Call: "git_door_imports", Finding: "forbidden_import", Key: "internal/core/xsys.go:golang.org/x/sys/unix"}},
				},
			},
			{
				name: "windows-only syscall import",
				path: "internal/core/win_sys.go",
				src:  "//go:build windows\n\npackage core\n\nimport _ \"syscall\"\n",
				sites: []wantSite{
					{line: 5, col: 8, id: invariants.ID{Call: "git_door_imports", Finding: "forbidden_import", Key: "internal/core/win_sys.go:syscall"}},
				},
			},
			{
				name: "windows-only os/exec import",
				path: "internal/core/win_exec.go",
				src:  "//go:build windows\n\npackage core\n\nimport _ \"os/exec\"\n",
				sites: []wantSite{
					{line: 5, col: 8, id: invariants.ID{Call: "git_door_imports", Finding: "forbidden_import", Key: "internal/core/win_exec.go:os/exec"}},
				},
			},
			{
				name: "exec.Command in git.go outside gitCommand",
				path: "internal/core/git.go",
				src: `package core

import "os/exec"

func gitCommand(subcmd, dir string, args ...string) *exec.Cmd {
	return exec.Command("git", subcmd)
}

func other() {
	_ = exec.Command("echo")
}
`,
				sites: []wantSite{
					{line: 10, col: 11, id: invariants.ID{Call: "git_door_exec", Finding: "reference", Key: "internal/core/git.go:other:os/exec.Command"}},
				},
			},
			{
				name: "exec.Cmd composite literal in git.go outside gitCommand",
				path: "internal/core/git.go",
				src: `package core

import "os/exec"

func gitCommand(subcmd, dir string, args ...string) *exec.Cmd {
	return exec.Command("git", subcmd)
}

func other() {
	_ = &exec.Cmd{}
}
`,
				sites: []wantSite{
					{line: 10, col: 12, id: invariants.ID{Call: "git_door_cmd", Finding: "forbidden_cmd", Key: "internal/core/git.go:other:os/exec.Cmd"}},
				},
			},
			{
				name: "new(exec.Cmd) in git.go outside gitCommand",
				path: "internal/core/git.go",
				src: `package core

import "os/exec"

func gitCommand(subcmd, dir string, args ...string) *exec.Cmd {
	return exec.Command("git", subcmd)
}

func other() {
	_ = new(exec.Cmd)
}
`,
				sites: []wantSite{
					{line: 10, col: 15, id: invariants.ID{Call: "git_door_cmd", Finding: "forbidden_cmd", Key: "internal/core/git.go:other:os/exec.Cmd"}},
				},
			},
			{
				name: "named result exec.Cmd in git.go outside gitCommand",
				path: "internal/core/git.go",
				src: `package core

import "os/exec"

func gitCommand(subcmd, dir string, args ...string) *exec.Cmd {
	return exec.Command("git", subcmd)
}

func run() (c exec.Cmd, err error) {
	c.Path = "/bin/sh"
	err = c.Run()
	return
}
`,
				sites: []wantSite{
					{line: 9, col: 20, id: invariants.ID{Call: "git_door_cmd", Finding: "forbidden_cmd", Key: "internal/core/git.go:run:os/exec.Cmd"}},
				},
			},
			{
				name: "package var exec.Cmd in git.go",
				path: "internal/core/git.go",
				src: `package core

import "os/exec"

func gitCommand(subcmd, dir string, args ...string) *exec.Cmd {
	return exec.Command("git", subcmd)
}

var c = &exec.Cmd{}
`,
				sites: []wantSite{
					{line: 9, col: 15, id: invariants.ID{Call: "git_door_cmd", Finding: "forbidden_cmd", Key: "internal/core/git.go:<package>:os/exec.Cmd"}},
				},
			},
			{
				name: "method named gitCommand in git.go",
				path: "internal/core/git.go",
				src: `package core

import "os/exec"

func gitCommand(subcmd, dir string, args ...string) *exec.Cmd {
	return exec.Command("git", subcmd)
}

type S struct{}

func (s S) gitCommand() {
	_ = &exec.Cmd{}
}
`,
				sites: []wantSite{
					{line: 12, col: 12, id: invariants.ID{Call: "git_door_cmd", Finding: "forbidden_cmd", Key: "internal/core/git.go:S.gitCommand:os/exec.Cmd"}},
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				extra := map[string]string{tc.path: tc.src}
				for k, v := range tc.extra {
					extra[k] = v
				}
				files := snibtest.With(cleanTree, extra)
				c := snibtest.Fixture(t, invariants.Layout, "", files)
				defer c.Close()
				res := invariants.Evaluate(c, rule)
				snibtest.Expect(t, res, snibtest.Violates, len(tc.sites))
				for _, site := range tc.sites {
					snibtest.ExpectSite(t, res.Violations, tc.path, site.line, site.col, site.id)
				}
			})
		}
	})

	t.Run("cgo import is reported and fails closed", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanTree, map[string]string{
			"internal/core/cgo.go": "package core\n\nimport \"C\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		if res.Err == nil {
			t.Fatal("want non-nil Err for unexamined cgo file, got nil")
		}
		snibtest.ExpectSite(t, res.Violations, "internal/core/cgo.go", 3, 8, invariants.ID{Call: "git_door_imports", Finding: "forbidden_import", Key: "internal/core/cgo.go:C"})
	})
}
