package frameworks

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// listed is what a framework itself offers at one version, in
// testdata/names/<framework>.yaml.
type listed struct {
	Framework string    `doc:"framework,required"`
	Version   string    `doc:"version,required"`
	Source    string    `doc:"source,required"` // what the lists are made from
	Lists     []offered `doc:"lists,required"`
}

// offered is the names of one part of a framework, which the tables cover together.
type offered struct {
	Tables  []string          `doc:"tables,required"`
	Command string            `doc:"command,required"` // it prints the names
	Names   string            `doc:"names,required"`
	Without map[string]string `doc:"without"` // the reason why some names have no row, and those names
}

// TestNames compares the tables with the names that a framework offers, in both
// directions: a new name has no row, and a row can be for a name that is gone.
func TestNames(t *testing.T) {
	t.Parallel()
	sources, err := docload.Load("testdata/names")
	if err != nil {
		t.Fatal(err)
	}
	wantTables := map[string][]string{
		"go-cmp.yaml":              {"go-cmp"},
		"hypothesis.yaml":          {"hypothesis"},
		"jest-matchers.yaml":       {"jest-matchers"},
		"numpy-testing.yaml":       {"numpy-testing"},
		"pytest-mock.yaml":         {"pytest-mock"},
		"pytest.yaml":              {"pytest", "pytest-approx", "pytest-monkeypatch", "pytest-raises"},
		"testify-methods.yaml":     {"testify-methods"},
		"testify-mock-values.yaml": {"testify_mock_values"},
		"testify-mock.yaml":        {"testify_expected", "testify_mock", "testify_mock_arguments", "testify_mock_package"},
		"testify-suite.yaml":       {"testify_suite"},
		"testify.yaml":             {"testify"},
		"unittest-mock.yaml":       {"unittest-mock", "unittest-mock-any", "unittest-mock-checks", "unittest-mock-patch", "unittest-patch"},
		"vitest-doubles.yaml":      {"vitest-doubles"},
		"vitest-matchers.yaml":     {"vitest-matchers"},
	}
	var gotFiles []string
	for _, src := range sources {
		gotFiles = append(gotFiles, filepath.Base(src.Name))
	}
	slices.Sort(gotFiles)
	wantFiles := make([]string, 0, len(wantTables))
	for f := range wantTables {
		wantFiles = append(wantFiles, f)
	}
	slices.Sort(wantFiles)
	if !slices.Equal(gotFiles, wantFiles) {
		t.Fatalf("bundled name files = %v, want %v", gotFiles, wantFiles)
	}
	for _, src := range sources {
		base := filepath.Base(src.Name)
		doc, err := docload.Decode(src)
		if err != nil {
			t.Fatal(err)
		}
		var l listed
		if err := docload.Into(doc, &l); err != nil {
			t.Error(err)
			continue
		}
		var listedTables []string
		for _, o := range l.Lists {
			listedTables = append(listedTables, o.Tables...)
			for _, fault := range o.faults(l.Framework, Builtin().Tables()) {
				t.Errorf("%s, %s %s: %s", base, l.Framework, l.Version, fault)
			}
		}
		slices.Sort(listedTables)
		if !slices.Equal(listedTables, wantTables[base]) {
			t.Errorf("%s tables = %v, want %v", base, listedTables, wantTables[base])
		}
	}
}

// faults compares the list with the rows of its tables.
func (o offered) faults(framework string, tables []*Table) []string {
	var out []string
	rows, names, without := map[string]bool{}, strings.Fields(o.Names), map[string]bool{}
	for _, name := range o.Tables {
		at := slices.IndexFunc(tables, func(t *Table) bool { return t.Name == name && t.Framework == framework })
		if at < 0 {
			out = append(out, "there is no table "+name)
			continue
		}
		for row := range tables[at].Checks {
			rows[row] = true
		}
	}
	for reason, left := range o.Without {
		for _, name := range strings.Fields(left) {
			without[name] = true
			switch {
			case !slices.Contains(names, name):
				out = append(out, name+" is not in the list, but has a reason to have no row: "+reason)
			case rows[name]:
				out = append(out, name+" has a row, and a reason to have none: "+reason)
			}
		}
	}
	for _, name := range names {
		if !rows[name] && !without[name] {
			out = append(out, name+" has no row and no reason for that")
		}
	}
	for row := range rows {
		if !slices.Contains(names, row) {
			out = append(out, row+" has a row, and the framework does not have it")
		}
	}
	slices.Sort(out)
	return out
}

func TestNamesThatDiffer(t *testing.T) {
	t.Parallel()
	table := &Table{Framework: "f", Name: "t", Checks: map[string][]*CheckRow{"eq": nil, "gone": nil}}
	o := offered{Tables: []string{"t"}, Names: "eq added helper", Without: map[string]string{"no check": "helper old"}}
	want := []string{
		"added has no row and no reason for that",
		"gone has a row, and the framework does not have it",
		"old is not in the list, but has a reason to have no row: no check",
	}
	if got := o.faults("f", []*Table{table}); !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	o = offered{Tables: []string{"t"}, Names: "eq gone helper", Without: map[string]string{"no check": "helper"}}
	if got := o.faults("f", []*Table{table}); got != nil {
		t.Errorf("got %q", got)
	}
}
