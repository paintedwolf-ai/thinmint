package engine

import (
	"errors"
	"os"
	"reflect"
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
