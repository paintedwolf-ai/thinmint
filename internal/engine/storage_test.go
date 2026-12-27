package engine

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

func TestScanStorageAcrossRevisions(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const original = "module shop\n"
	const edited = "module cart\n"
	write("go.mod", original)
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "go.mod"},
		{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.org", "commit", "-qm", "base"},
	} {
		if _, err := git(args[0], args[1:]...); err != nil {
			t.Fatal(err)
		}
	}
	check := func(o Options, bytes int) {
		t.Helper()
		p := &query.Plan{}
		o.Severity = "low"
		want, err := Scan(p, o)
		if err != nil {
			t.Fatal(err)
		}
		if r, err := scan(p, o, syntax.NewStorage(uint64(bytes-1)), graph.FileLimit); r != nil || !errors.Is(err, syntax.ErrStorageLimit) {
			t.Fatalf("below %d bytes: report=%t error=%v", bytes, r != nil, err)
		}
		if r, err := scan(p, o, syntax.NewStorage(uint64(bytes)), graph.FileLimit); err != nil || !reflect.DeepEqual(r.Run, want.Run) {
			t.Fatalf("at %d bytes: run changed or failed: %v", bytes, err)
		}
	}
	for _, workers := range []int{1, 6} {
		write("go.mod", original)
		check(Options{Workers: workers, Base: "HEAD"}, len(original))
		write("go.mod", edited)
		check(Options{Workers: workers}, len(edited))
		for _, direct := range []bool{false, true} {
			check(Options{Workers: workers, Base: "HEAD", Direct: direct}, len(edited)+len(original))
		}
	}

	// Settling a named directory may probe source outside the index.
	write("test_untracked.py", "def test_ok(): assert True\n")
	for _, name := range []string{".", "test_untracked.py"} {
		o := Options{Paths: []string{name}, Severity: "low", Workers: 1}
		r, err := scan(&query.Plan{}, o, syntax.NewStorage(uint64(len(edited))), graph.FileLimit)
		if r != nil || !errors.Is(err, syntax.ErrStorageLimit) {
			t.Errorf("selection %s: report=%t error=%v", name, r != nil, err)
		}
	}
}

func TestFileGraphRefusalAcrossRevisions(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	write := func(n int) {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "def test_%d(): assert True\n", i)
		}
		for _, path := range []string{"test_a.py", "test_b.py"} {
			if err := os.WriteFile(path, []byte(b.String()), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	commit := func() {
		for _, args := range [][]string{{"add", "."}, {"-c", "user.name=Fixture", "-c", "user.email=fixture@example.org", "commit", "-qm", "base"}} {
			if _, err := git(args[0], args[1:]...); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := git("init", "-q"); err != nil {
		t.Fatal(err)
	}
	p := &query.Plan{}
	check := func(o Options, base bool) {
		t.Helper()
		for _, workers := range []int{1, 6} {
			o.Severity, o.Workers = "low", workers
			r, err := scan(p, o, newScanStorage(), 8<<10)
			if r != nil || !errors.Is(err, graph.ErrFileLimit) || !strings.Contains(err.Error(), "test_a.py") || strings.HasPrefix(err.Error(), inBase) != base || strings.Count(err.Error(), inBase) > 1 {
				t.Fatalf("%+v base=%v report=%t error=%v", o, base, r != nil, err)
			}
			if retry, err := Scan(p, o); err != nil || retry == nil || len(retry.Run.Errors) > 0 {
				t.Fatalf("retry failed: %v", err)
			}
		}
	}
	write(1)
	commit()
	write(24)
	check(Options{}, false)
	check(Options{Base: "HEAD"}, false)

	// One unrelated syntax error forces coverage to inspect a selected file.
	// It should not force unrelated base files through lowering.
	path := "test_a.py"
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, "x = )\n"...), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("test_small.py", []byte("def test_small(): assert True\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check(Options{Paths: []string{path}}, false)
	commit()
	write(1)
	if err := os.WriteFile("test_small.py", []byte("def test_small(): assert False\n"), 0600); err != nil {
		t.Fatal(err)
	}
	opts := Options{Severity: "low", Workers: 1, Base: "HEAD", Direct: true, Paths: []string{"test_small.py"}}
	if r, err := scan(p, opts, newScanStorage(), 8<<10); err != nil || r == nil || !slices.ContainsFunc(r.Run.Warnings, func(w string) bool { return strings.Contains(w, path) }) {
		t.Fatalf("missing discovery diagnostic or unrelated refusal: %v", err)
	}

	check(Options{Base: "HEAD"}, true)
	check(Options{Base: "HEAD", Direct: true}, true)

	if _, err := git("rm", "-fq", "test_a.py"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("test_new.py", []byte("def test_added(): assert True\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := git("add", "test_new.py"); err != nil {
		t.Fatal(err)
	}
	check(Options{Base: "HEAD", Paths: []string{"test_new.py"}}, true)
}

func TestRefusalStopsFileDispatch(t *testing.T) {
	calls := 0
	err := runFiles([]int{1, 3, 5}, 1, func(i int) error { calls++; return graph.ErrFileLimit })
	if !errors.Is(err, graph.ErrFileLimit) || calls != 1 {
		t.Fatalf("%d calls, %v", calls, err)
	}
}

func TestDeferredCompanionRefusal(t *testing.T) {
	current := &snapshot{selected: map[string]bool{"companion.py": true}, lower: func(string) ([]*graph.Test, error) { return nil, graph.ErrFileLimit }}
	r := newReport("")
	r.Groups = []*Group{{Findings: []Finding{{iterationTarget: "target"}}}}
	if err := r.analyzeFiles(&query.Plan{}, Options{Direct: true, Workers: 1}, current, &snapshot{}); !errors.Is(err, graph.ErrFileLimit) {
		t.Fatal(err)
	}
}
