package main

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// A path or a base limits which tests are reported, not what is known of the
// project. LIMIT looks constant unless the file that sets it is read as well.
func TestAPartialScanKnowsTheWholeProject(t *testing.T) {
	const (
		shop   = "LIMIT = 2\n"
		sets   = "import shop\n\ndef widen():\n    shop.LIMIT = 9\n"
		reads  = "import shop\n\ndef narrow():\n    return shop.LIMIT\n"
		before = "import shop\n\ndef test_limit():\n    assert 1 < shop.LIMIT\n"
		after  = "import shop\n\ndef test_limit():\n    assert 0 < shop.LIMIT\n"
	)
	for name, c := range map[string]struct {
		other string
		found bool // T405, a check of constants
	}{"another file sets it": {sets, false}, "another file reads it": {reads, true}} {
		for scan, o := range map[string]engine.Options{
			"whole":   {},
			"path":    {Paths: []string{"tests"}},
			"changed": {Base: "HEAD"},
			"direct":  {Base: "HEAD", Direct: true},
		} {
			t.Run(name+", "+scan, func(t *testing.T) {
				scanRevisions(t, map[string]string{"shop.py": shop, "other.py": c.other, "tests/test_limit.py": before}, map[string]string{"tests/test_limit.py": after})
				r := scanCurrent(t, o)
				found := slices.ContainsFunc(r.Groups, func(g *engine.Group) bool {
					return slices.ContainsFunc(g.Findings, func(f engine.Finding) bool { return f.Rule.ID == "T405" })
				})
				if r.Run.Tests != 1 || found != c.found {
					t.Errorf("%d tests, called constant: %t, want %t", r.Run.Tests, found, c.found)
				}
			})
		}
	}
}

// Source that was not read is mentioned, unless Git ignores it.
func TestUntrackedSourceIsNamed(t *testing.T) {
	const suffix = "not tracked by Git, so "
	for name, c := range map[string]struct {
		files []string
		want  string
	}{
		"none":            {nil, ""},
		"one":             {[]string{"other.py"}, "other.py: "},
		"two":             {[]string{"b.py", "a.go"}, "a.go and b.py: "},
		"four":            {[]string{"d.py", "c.py", "b.py", "a.py"}, "a.py, b.py and 2 more files: "},
		"ignored":         {[]string{"build/gen.py"}, ""},
		"no source":       {[]string{"notes.txt"}, ""},
		"in an own place": {[]string{"vendor/lib.py"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			initFactTestRepo(t, map[string]string{".gitignore": "build/\n", "test_a.py": "def test_a():\n    assert total(1) == 2\n"})
			for _, f := range c.files {
				if dir, _, nested := strings.Cut(f, "/"); nested {
					if err := os.MkdirAll(dir, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(f, []byte("x = 1\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			r := scanCurrent(t, engine.Options{})
			at := slices.IndexFunc(r.Run.Warnings, func(w string) bool { return strings.Contains(w, suffix) })
			if (at >= 0) != (c.want != "") || at >= 0 && !strings.HasPrefix(r.Run.Warnings[at], c.want+suffix) {
				t.Errorf("warnings %q, want one that starts with %q", r.Run.Warnings, c.want)
			}
		})
	}
}

// Nothing is claimed about code that is in the project and was not read.
func TestCodeThatIsNotReadStaysOpen(t *testing.T) {
	const test = " import total\n\ndef test_total():\n    assert total(1) == 2\n"
	for name, c := range map[string]struct {
		files map[string]string
		link  string // to lib.py
		want  query.Truth
	}{
		"read":                  {map[string]string{"lib.py": "def total(n):\n    return n + 1\n", "test_a.py": "from lib" + test}, "", query.True},
		"in vendor":             {map[string]string{"vendor/lib.py": "def total(n):\n    return n + 1\n", "test_a.py": "from vendor.lib" + test}, "", query.Unknown},
		"in vendor, by its dot": {map[string]string{"p/__init__.py": "", "p/vendor/lib.py": "def total(n):\n    return n + 1\n", "p/test_a.py": "from .vendor.lib" + test}, "", query.Unknown},
		"through a link":        {map[string]string{"lib.py": "def total(n):\n    return n + 1\n", "test_a.py": "from linked" + test}, "linked.py", query.Unknown},
	} {
		t.Run(name, func(t *testing.T) {
			initFactTestRepo(t, c.files)
			if c.link != "" {
				if err := os.Symlink("lib.py", c.link); err != nil {
					t.Skip(err)
				}
				if out, err := exec.Command("git", "add", c.link).CombinedOutput(); err != nil {
					t.Fatalf("%v: %s", err, out)
				}
			}
			target := "test_a.py::test_total"
			if _, nested := c.files["p/test_a.py"]; nested {
				target = "p/" + target
			}
			rep, err := engine.InspectFacts(engine.Options{}, target, "Test", "calls_resolved")
			if err != nil {
				t.Fatal(err)
			}
			got, ok := findEntityFact(rep, "Test", "calls_resolved", "")
			if !ok || got != c.want {
				t.Errorf("all calls resolved: %s, want %s", got, c.want)
			}
		})
	}
}
