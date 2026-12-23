package main

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// endIfWaiting ends a case whose tests are all in languages that are not supported
// yet. Before, it checks what a scan says until then: each language is named with
// the number of its files, and nothing is found. Every helper that runs a case asks
// it, so once a language is on, the expectations of its cases hold as they stand.
func endIfWaiting(t *testing.T, files map[string]string) {
	t.Helper()
	want, why := map[string]int{}, map[string]bool{}
	for path := range files {
		if u, off := language.WaitingFor(path); off {
			want[u.Name]++
			why[u.Name+": "+u.Reason] = true
		} else if _, on := language.ForPath(path); on {
			return
		}
	}
	if len(want) == 0 {
		return
	}
	scanInOwnRepository(t, files, func(r *engine.Report) {
		got := map[string]int{}
		for _, u := range r.Run.Unsupported {
			got[u.Language] = u.Files
		}
		if !maps.Equal(got, want) {
			t.Fatalf("the scan reports %v as not supported yet, want %v", got, want)
		}
		if len(r.Groups)+len(r.Diagnostics)+r.Run.Tests != 0 {
			t.Fatalf("a scan of %v finds %d tests and %d groups", want, r.Run.Tests, len(r.Groups))
		}
	})
	t.Skipf("waits for %s", strings.Join(slices.Sorted(maps.Keys(why)), "; "))
}

// supported returns the files that are not in a language that waits. The others are
// a case of their own, for endIfWaiting.
func supported(t *testing.T, files map[string]string) map[string]string {
	t.Helper()
	on, off := map[string]string{}, map[string]string{}
	for path, source := range files {
		if _, waiting := language.WaitingFor(path); waiting {
			off[path] = source
		} else {
			on[path] = source
		}
	}
	if len(off) > 0 {
		t.Run("other languages", func(t *testing.T) { endIfWaiting(t, off) })
	}
	return on
}

// whereOn returns the names of tests in a file, or none if its language waits. A
// case with files of several languages asks it for each, and the output then says
// what was left out, for which language and why.
func whereOn(t *testing.T, path string, tests ...string) []string {
	t.Helper()
	u, off := language.WaitingFor(path)
	if !off {
		return tests
	}
	t.Run("without "+path, func(t *testing.T) { t.Skipf("%v waits for %s: %s", tests, u.Name, u.Reason) })
	return nil
}

// surfacesOn returns those of the named file endings whose language is on, and
// says like whereOn which are left out.
func surfacesOn(t *testing.T, endings ...string) []string {
	t.Helper()
	return slices.DeleteFunc(slices.Clone(endings), func(ending string) bool {
		return whereOn(t, "a."+ending, ending) == nil
	})
}

func scanInOwnRepository(t *testing.T, files map[string]string, check func(*engine.Report)) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("GIT_DIR", filepath.Join(dir, ".git")) // the case may have set them for its own
	t.Setenv("GIT_WORK_TREE", dir)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(dir, ".git", "index"))
	for name, source := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "--all"}} {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.hooksPath=/dev/null"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chdir(wd); err != nil {
			t.Error(err)
		}
	}()
	r, err := engine.Scan(bundledPlanForTests(t), engine.Options{Severity: "low", Diagnostics: true})
	if err != nil {
		t.Fatal(err)
	}
	check(r)
}

// staysOpen fails unless the rule reports nothing and says that it does not know.
// It is asked of sources that call a name which nothing declares.
func staysOpen(t *testing.T, r *engine.Report, rule string) {
	t.Helper()
	open := false
	for what := range r.Run.Unknowns.Open {
		open = open || strings.HasPrefix(what, rule+": ")
	}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == rule {
				t.Errorf("%s reported in %s, though a call is not resolved", rule, g.Test)
			}
		}
	}
	if !open {
		t.Errorf("%s does not say that it is open: %v", rule, r.Run.Unknowns.Open)
	}
}
