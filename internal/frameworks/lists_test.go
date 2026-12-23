package frameworks

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// list is what a framework itself offers under one binding, taken from its source.
type list struct {
	Bind    Binding  `doc:"bind,required"`
	Has     []string `doc:"has,required"` // the names with a row
	Without []struct {
		Because string   `doc:"because,required"`
		Names   []string `doc:"names,required"`
	} `doc:"without"` // the names without one
}

type lists struct {
	Framework string   `doc:"framework,required"`
	Surface   string   `doc:"surface,required"`
	Versions  []string `doc:"versions,required"`
	Lists     []list   `doc:"lists,required"`
}

// TestListsOfTheFrameworks holds the tables against the names that a framework has.
// Each name has a row or a reason why not, and no row is for a name that is not there.
func TestListsOfTheFrameworks(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("testdata/lists/*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no lists: %v", err)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		n, err := docload.Decode(docload.Source{Name: file, Data: data})
		if err != nil {
			t.Fatal(err)
		}
		var l lists
		if err := docload.Into(n, &l); err != nil {
			t.Fatal(err)
		}
		listed := func(b Binding) *list {
			i := slices.IndexFunc(l.Lists, func(x list) bool { return reflect.DeepEqual(x.Bind, b) })
			if i < 0 {
				return nil
			}
			return &l.Lists[i]
		}
		for _, x := range l.Lists {
			rows := map[string]bool{}
			for _, table := range Builtin().on(l.Surface) {
				if slices.ContainsFunc(table.Bind, func(b Binding) bool { return reflect.DeepEqual(b, x.Bind) }) {
					for name := range table.Checks {
						rows[name] = true
					}
				}
			}
			for _, name := range x.Has {
				if !rows[name] {
					t.Errorf("%s %+v: no row for %s", file, x.Bind, name)
				}
			}
			for _, group := range x.Without {
				for _, name := range group.Names {
					if rows[name] {
						t.Errorf("%s %+v: %s has a row", file, x.Bind, name)
					}
				}
			}
		}
		for _, table := range Builtin().on(l.Surface) {
			if table.Framework != l.Framework || slices.ContainsFunc(table.Bind, func(b Binding) bool { return listed(b) == nil }) {
				continue
			}
			for name := range table.Checks {
				if !slices.ContainsFunc(table.Bind, func(b Binding) bool { return slices.Contains(listed(b).Has, name) }) {
					t.Errorf("%s: a row for %s, which %s does not have", file, name, table.Framework)
				}
			}
		}
	}
}
