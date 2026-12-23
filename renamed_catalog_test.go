package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// TestRenamedCatalogPreservesReports renames every bundled rule and requires
// the same reports, so neither the engine nor a report can treat a detector
// specially by its ID or title. One match example of every rule is scanned.
func TestRenamedCatalogPreservesReports(t *testing.T) {
	plan := bundledPlanForTests(t)
	renamed, original := renameRules(t, plan)

	base, working := map[string]string{"README": "fixture\n"}, map[string]string{}
	var exercised []string
	for _, rule := range plan.Rules {
		var surfaces []string
		for _, e := range rule.Examples {
			if e.Expect == "match" && e.Waits == "" && !slices.Contains(surfaces, e.Surface) {
				surfaces = append(surfaces, e.Surface)
			}
		}
		if len(surfaces) == 0 {
			t.Fatalf("%s has no match example", rule.ID)
		}
		surfaces = surfacesOn(t, surfaces...)
		if len(surfaces) == 0 {
			continue
		}
		exercised = append(exercised, rule.ID)
		i := slices.IndexFunc(rule.Examples, func(e query.Example) bool {
			return e.Expect == "match" && e.Waits == "" && slices.Contains(surfaces, e.Surface)
		})
		for name, body := range rule.Examples[i].Before {
			base[path.Join(rule.ID, name)] = body
		}
		for name, body := range rule.Examples[i].Files {
			working[path.Join(rule.ID, name)] = body
		}
	}
	scanRevisions(t, base, working)

	seen := map[string]bool{}
	for _, revision := range []string{"", "HEAD"} {
		scan := func(p *query.Plan) *engine.Report {
			r, err := engine.Scan(p, engine.Options{Severity: "low", Base: revision})
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		before, after := scan(plan), scan(renamed)
		for _, g := range before.Groups {
			for _, f := range g.Findings {
				seen[f.Rule.ID] = true
			}
		}
		want, got := reportLines(t, before), reportLines(t, after)
		for format := range want {
			for i, line := range got[format] {
				got[format][i] = original.Replace(line)
			}
			if !slices.Equal(want[format], got[format]) {
				t.Errorf("base %q: renaming the rules changed the %s report: %s", revision, format, firstDifference(want[format], got[format]))
			}
		}
	}
	if len(exercised) == 0 {
		t.Fatal("no rule has a match example of a language that is on")
	}
	for _, id := range exercised {
		if !seen[id] {
			t.Errorf("no finding exercises %s", id)
		}
	}
}

// renameRules compiles the bundled catalog with new IDs and titles in the same
// order and returns a replacer that restores the original ones.
func renameRules(t *testing.T, plan *query.Plan) (*query.Plan, *strings.Replacer) {
	t.Helper()
	sources := bundledSources(t)
	var restore []string
	for i, rule := range plan.Rules {
		id := fmt.Sprintf("Renamed%03d", i)
		title := "Title of " + id
		head := regexp.MustCompile(`(?m)^(- id: )` + rule.ID + `(\n(?:  .*\n)*?  title: ).*$`)
		module := &sources[slices.IndexFunc(sources, func(s query.Source) bool { return s.Name == rule.Span.File })]
		if len(head.FindAll(module.Data, -1)) != 1 {
			t.Fatalf("cannot rename %s in %s", rule.ID, rule.Span.File)
		}
		module.Data = head.ReplaceAll(module.Data, []byte("${1}"+id+"${2}"+title))
		restore = append(restore, title, rule.Title, id, rule.ID)
	}
	renamed, err := query.Compile(sources, engine.Registry())
	if err != nil {
		t.Fatal(err)
	}
	return renamed, strings.NewReplacer(restore...)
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

var generatedID = regexp.MustCompile(`\b[0-9a-f]{12,64}\b`)

func reportLines(t *testing.T, r *engine.Report) map[string][]string {
	t.Helper()
	// Generated IDs order the findings of one rule. Order them by position so
	// that two catalogs list them alike.
	for _, g := range r.Groups {
		first := map[string]int{}
		for i, f := range g.Findings {
			if _, ok := first[f.Rule.ID]; !ok {
				first[f.Rule.ID] = i
			}
		}
		slices.SortStableFunc(g.Findings, func(a, b engine.Finding) int {
			return cmp.Or(cmp.Compare(first[a.Rule.ID], first[b.Rule.ID]), cmp.Compare(a.Span.Start, b.Span.Start), cmp.Compare(a.Span.End, b.Span.End), cmp.Compare(a.Evidence, b.Evidence))
		})
	}
	var text, markdown, sarif bytes.Buffer
	writeText(&text, r, true, nil)
	if err := writeMarkdown(&markdown, r, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	if err := writeSARIF(&sarif, r, nil); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for format, body := range map[string][]byte{"text": text.Bytes(), "markdown": markdown.Bytes(), "sarif": sarif.Bytes(), "json": raw} {
		if body[0] == '{' {
			var indented bytes.Buffer
			if err := json.Indent(&indented, body, "", " "); err != nil {
				t.Fatal(err)
			}
			body = indented.Bytes()
		}
		out[format] = strings.Split(generatedID.ReplaceAllString(string(body), "ID"), "\n")
	}
	return out
}

func firstDifference(want, got []string) string {
	for i := range min(len(want), len(got)) {
		if want[i] != got[i] {
			return fmt.Sprintf("want %q, got %q", want[i], got[i])
		}
	}
	return fmt.Sprintf("want %d lines, got %d", len(want), len(got))
}
