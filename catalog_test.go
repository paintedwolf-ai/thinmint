package main

import (
	"io/fs"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestBuiltins(t *testing.T) {
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(len(p.Rules), len(p.Predicates), p.Digest)
}

func TestCatalogIgnoresSourceOrder(t *testing.T) {
	sources := bundledSources(t)
	slices.Reverse(sources)
	p, err := query.Compile(sources, engine.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if want := bundledPlanForTests(t).Digest; p.Digest != want {
		t.Errorf("reversed sources compile to digest %s, want %s", p.Digest, want)
	}
}

func bundledSources(t *testing.T) []query.Source {
	t.Helper()
	var out []query.Source
	for _, dir := range []string{"predicates", "rules"} {
		files, err := fs.ReadDir(library, dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			data, err := library.ReadFile(dir + "/" + f.Name())
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, query.Source{Name: dir + "/" + f.Name(), Data: data, Bundled: true})
		}
	}
	return out
}
