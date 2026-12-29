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
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func TestScanStorageAcrossRevisions(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	testgit.IsolateProcess(t)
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
		{"commit", "-qm", "base"},
	} {
		testgit.Run(t, dir, args...)
	}
	check := func(o Options, bytes, current int) {
		t.Helper()
		p := &query.Plan{}
		o.Severity = "low"
		want, err := Scan(p, o)
		if err != nil {
			t.Fatal(err)
		}
		// The report counts working files even when storage includes the base.
		if want.Run.Files != current || want.Run.Support != current || want.Run.Tests != 0 {
			t.Fatalf("unexpected module coverage for %+v: %+v", o, want.Run)
		}
		if r, err := scan(p, o, syntax.NewStorage(uint64(bytes-1), syntax.ArrayLimit), graph.FileLimit); r != nil || !errors.Is(err, syntax.ErrStorageLimit) {
			t.Fatalf("below %d bytes: report=%t error=%v", bytes, r != nil, err)
		}
		if r, err := scan(p, o, syntax.NewStorage(uint64(bytes), syntax.ArrayLimit), graph.FileLimit); err != nil || !reflect.DeepEqual(r.Run, want.Run) {
			t.Fatalf("at %d bytes: run changed or failed: %v", bytes, err)
		}
	}
	for _, workers := range []int{1, 6} {
		write("go.mod", original)
		check(Options{Workers: workers, Base: "HEAD"}, len(original), 1)
		write("go.mod", edited)
		check(Options{Workers: workers}, len(edited), 1)
		for _, direct := range []bool{false, true} {
			check(Options{Workers: workers, Base: "HEAD", Direct: direct}, len(edited)+len(original), 1)
		}
	}

	// Settling a named directory may probe source outside the index.
	write("test_untracked.py", "def test_ok(): assert True\n")
	for _, name := range []string{".", "test_untracked.py"} {
		o := Options{Paths: []string{name}, Severity: "low", Workers: 1}
		r, err := scan(&query.Plan{}, o, syntax.NewStorage(uint64(len(edited)), syntax.ArrayLimit), graph.FileLimit)
		if r != nil || !errors.Is(err, syntax.ErrStorageLimit) {
			t.Errorf("selection %s: report=%t error=%v", name, r != nil, err)
		}
	}
	// A working-only support file outside the request still counts.
	const settings = "[pytest]\n"
	write("pytest.ini", settings)
	testgit.Run(t, dir, "add", "pytest.ini")
	check(Options{Base: "HEAD", Paths: []string{"go.mod"}, Workers: 1}, len(edited)+len(original)+len(settings), 2)
}

func TestSelectionChargesOneProbeForMissingSource(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	testgit.IsolateProcess(t)
	if err := os.Mkdir("vendor", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("suite", 0700); err != nil {
		t.Fatal(err)
	}
	const missing, production = "suite/test_missing.py", "util.py"
	const excluded, untracked = "vendor/test_other.py", "test_local.py"
	// Whitespace costs source bytes without adding nodes. The larger allowance
	// fits the small peer and one probe, but not two copies of the source.
	const pad = 32 << 10
	const peer = "def test_peer(): assert True\n"
	for _, path := range []string{missing, excluded, untracked, "suite/test_peer.py", production} {
		source := peer
		if path == production {
			source = "value = 1" + strings.Repeat(" ", pad) + "\n"
		} else if path != "suite/test_peer.py" {
			source = "def test_large(): assert True" + strings.Repeat(" ", pad) + "\n"
		}
		if err := os.WriteFile(path, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	testgit.Run(t, dir, "init", "-q")
	testgit.Run(t, dir, "add", missing, excluded, "suite/test_peer.py", production)
	testgit.Run(t, dir, "commit", "-qm", "base")
	if err := os.WriteFile("suite/test_peer.py", []byte(peer+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{missing, production} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		path, gap string
		tests     int
	}{
		{missing, missing, 0},
		{"suite", missing, 1},
		{production, "", 0},
		{excluded, excluded, 0},
		{untracked, untracked, 0},
	} {
		o := Options{Paths: []string{tc.path}, Severity: "low", Workers: 1}
		if r, err := scan(&query.Plan{}, o, syntax.NewStorage(pad, syntax.ArrayLimit), graph.FileLimit); r != nil || !errors.Is(err, syntax.ErrStorageLimit) {
			t.Errorf("%s: first probe refusal: report=%t error=%v", tc.path, r != nil, err)
		}
		r, err := scan(&query.Plan{}, o, syntax.NewStorage(pad+pad/2, syntax.ArrayLimit), graph.FileLimit)
		if err != nil {
			t.Fatalf("%s: %v", tc.path, err)
		}
		if tc.tests > 0 && !r.Run.UncommittedTestChanges {
			t.Errorf("%s: missed the modified peer", tc.path)
		}
		u := r.Run.UnanalyzedPaths
		if tc.gap == "" {
			if !slices.Equal(r.Run.SelectionNotices.WithoutTests, []string{production}) || len(u) != 0 || len(r.Run.PossibleTests) != 0 || r.Run.Incomplete(true) || r.Run.Tests != 0 {
				t.Errorf("production: unexpected selection %+v", r.Run)
			}
			continue
		}
		if r.Run.Tests != tc.tests || len(u) != 1 || u[0].Path != tc.gap || u[0].Reason == "" || !r.Run.Incomplete(true) || r.Run.Incomplete(false) {
			t.Errorf("%s: selected %d tests, gaps %+v, errors %+v", tc.path, r.Run.Tests, u, r.Run.Errors)
		}
	}
}

func TestFileGraphRefusalAcrossRevisions(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	testgit.IsolateProcess(t)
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
		testgit.Run(t, dir, "add", ".")
		testgit.Run(t, dir, "commit", "-qm", "base")
	}
	testgit.Run(t, dir, "init", "-q")
	p := &query.Plan{}
	check := func(o Options, base bool) {
		t.Helper()
		for _, workers := range []int{1, 6} {
			o.Severity, o.Workers = "low", workers
			r, err := scan(p, o, newScanStorage(), 8<<10)
			if err != nil || r == nil {
				t.Fatalf("%+v base=%v report=%t error=%v", o, base, r != nil, err)
			}
			if len(r.Run.Errors) != 0 || len(r.Run.PossibleTests) != 0 {
				t.Fatalf("%+v base=%v errors=%+v possible=%+v", o, base, r.Run.Errors, r.Run.PossibleTests)
			}
			idx := slices.IndexFunc(r.Run.UnanalyzedPaths, func(u Unanalyzed) bool {
				body := strings.TrimPrefix(u.Reason, inBase)
				return u.Path == "test_a.py" &&
					!strings.HasPrefix(body, "test_a.py: ") &&
					strings.Contains(body, "limit") &&
					strings.HasPrefix(u.Reason, inBase) == base &&
					strings.Count(u.Reason, inBase) <= 1
			})
			if idx < 0 {
				t.Fatalf("%+v base=%v missing refusal for test_a.py in %+v", o, base, r.Run.UnanalyzedPaths)
			}
			if r.Run.Incomplete(false) || !r.Run.Incomplete(true) {
				t.Fatalf("%+v base=%v unexpected incomplete: false=%v true=%v", o, base, r.Run.Incomplete(false), r.Run.Incomplete(true))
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

	testgit.Run(t, dir, "rm", "-fq", "test_a.py")
	if err := os.WriteFile("test_new.py", []byte("def test_added(): assert True\n"), 0600); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, dir, "add", "test_new.py")
	opts = Options{Severity: "low", Workers: 1, Base: "HEAD", Paths: []string{"test_new.py"}}
	r, err := scan(p, opts, newScanStorage(), 8<<10)
	if err != nil || r == nil || len(r.Run.Errors) != 0 ||
		!slices.ContainsFunc(r.Run.UnanalyzedPaths, func(u Unanalyzed) bool {
			return u.Path == "test_a.py" && strings.HasPrefix(u.Reason, inBase)
		}) {
		t.Fatalf("removed unselected base refusal hiding unpaired test: report=%t err=%v errors=%+v unanalyzed=%+v", r != nil, err, r.Run.Errors, r.Run.UnanalyzedPaths)
	}
}

func TestRefusalStopsFileDispatch(t *testing.T) {
	calls := 0
	err := runFiles([]int{1, 3, 5}, 1, func(i int) error { calls++; return graph.ErrFileLimit })
	if !errors.Is(err, graph.ErrFileLimit) || calls != 1 {
		t.Fatalf("%d calls, %v", calls, err)
	}
}
