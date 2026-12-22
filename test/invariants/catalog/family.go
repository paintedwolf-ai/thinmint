// Package catalog holds invariants over thinmint's compiled bundled rule and
// predicate catalog.
package catalog

import (
	"encoding/json"
	"strings"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"go.yaml.in/yaml/v4"
)

var forbiddenHeuristicSubstrings = []string{
	"comment",
	"source_length",
	"line_count",
	"assertion_count",
	"coverage",
	"author",
	"keyword",
}

func catalogSite(span query.Span, key string) snib.InputSite {
	return snib.InputSite{File: span.File, Line: span.Line, Key: key}
}

// Family is the catalog invariant table.
var Family = invariants.Family{
	Name: "catalog",
	Invariants: []invariants.Invariant{
		{
			Name:  "unique-ids-and-resolved-references",
			Claim: "Bundled rules and predicates have unique identities and resolved references, so each catalog entry has one meaning.",
			Anchors: []invariants.Anchor{
				invariants.Dir("rules"),
				invariants.Dir("predicates"),
			},
			Check: func(r *invariants.Run) {
				plan := invariants.Catalog(r.Corpus)
				r.Expect(len(plan.Rules), "bundled rules")
				r.Expect(len(plan.Predicates), "bundled predicates")

				seenRules := map[string]bool{}
				for _, rule := range plan.Rules {
					if strings.TrimSpace(rule.ID) == "" {
						r.ReportInput(catalogSite(rule.Span, "rule:missing-id"), "rule at %s:%d has empty ID", rule.Span.File, rule.Span.Line)
						continue
					}
					if seenRules[rule.ID] {
						r.ReportInput(catalogSite(rule.Span, "rule:"+rule.ID), "duplicate rule ID %s", rule.ID)
					}
					seenRules[rule.ID] = true
				}

				seenPreds := map[string]bool{}
				for _, pred := range plan.Predicates {
					if strings.TrimSpace(pred.Name) == "" {
						r.ReportInput(catalogSite(pred.Span, "predicate:missing-name"), "predicate at %s:%d has empty name", pred.Span.File, pred.Span.Line)
						continue
					}
					if seenPreds[pred.Name] {
						r.ReportInput(catalogSite(pred.Span, "predicate:"+pred.Name), "duplicate predicate name %s", pred.Name)
					}
					seenPreds[pred.Name] = true
				}
			},
		},
		{
			Name:  "yaml-and-json-normalize-identically",
			Claim: "YAML and JSON catalogs compile to identical plans, so syntax cannot change rule meaning.",
			Anchors: []invariants.Anchor{
				invariants.Dir("rules"),
				invariants.Dir("predicates"),
			},
			Check: func(r *invariants.Run) {
				orig := invariants.Catalog(r.Corpus)
				r.Expect(len(orig.Rules), "compiled rules")
				var jsonSources []query.Source
				for _, dir := range []string{"predicates", "rules"} {
					for _, f := range r.Tree(dir, ".yaml", ".yml", ".json") {
						var doc any
						if err := yaml.Unmarshal(f.Bytes(), &doc); err != nil {
							r.Fatalf("unmarshal %s/%s: %v", dir, f.Rel, err)
						}
						rawJSON, err := json.Marshal(doc)
						if err != nil {
							r.Fatalf("marshal %s/%s to JSON: %v", dir, f.Rel, err)
						}
						jsonSources = append(jsonSources, query.Source{
							Name: dir + "/" + f.Rel,
							Data: rawJSON,
						})
					}
				}
				r.Expect(len(jsonSources), "catalog files converted to JSON")
				recompiled, err := query.Compile(jsonSources, invariants.Registry(r.Corpus))
				if err != nil {
					r.Fatalf("compile JSON-normalized catalog: %v", err)
				}
				if orig.Digest != recompiled.Digest {
					r.ReportInput(catalogSite(orig.Rules[0].Span, "catalog:json:digest"), "YAML digest %s != JSON-normalized digest %s", orig.Digest, recompiled.Digest)
				}
				if len(orig.Rules) != len(recompiled.Rules) {
					r.ReportInput(catalogSite(orig.Rules[0].Span, "catalog:json:rules"), "YAML rules %d != JSON rules %d", len(orig.Rules), len(recompiled.Rules))
				}
				if len(orig.Predicates) != len(recompiled.Predicates) {
					r.ReportInput(catalogSite(orig.Rules[0].Span, "catalog:json:predicates"), "YAML predicates %d != JSON predicates %d", len(orig.Predicates), len(recompiled.Predicates))
				}
			},
		},
		{
			Name:  "rules-carry-required-metadata",
			Claim: "Every bundled rule declares its scope, severity, title, risk and advice, so reports carry complete guidance.",
			Anchors: []invariants.Anchor{
				invariants.Dir("rules"),
			},
			Check: func(r *invariants.Run) {
				plan := invariants.Catalog(r.Corpus)
				r.Expect(len(plan.Rules), "bundled rules")
				for _, rule := range plan.Rules {
					if strings.TrimSpace(rule.Title) == "" {
						r.ReportInput(catalogSite(rule.Span, rule.ID+":title"), "%s: missing title", rule.ID)
					}
					if strings.TrimSpace(rule.Risk) == "" {
						r.ReportInput(catalogSite(rule.Span, rule.ID+":risk"), "%s: missing risk", rule.ID)
					}
					if strings.TrimSpace(rule.Advice) == "" {
						r.ReportInput(catalogSite(rule.Span, rule.ID+":advice"), "%s: missing advice", rule.ID)
					}
					if strings.TrimSpace(rule.Scope) == "" {
						r.ReportInput(catalogSite(rule.Span, rule.ID+":scope"), "%s: missing scope", rule.ID)
					}
					if strings.TrimSpace(rule.Severity) == "" {
						r.ReportInput(catalogSite(rule.Span, rule.ID+":severity"), "%s: missing severity", rule.ID)
					}
				}
			},
		},
		{
			Name:  "no-heuristic-fact-names",
			Claim: "Registered facts exclude heuristic signals, so predicates depend on semantic evidence.",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/engine", "Registry"),
			},
			Check: func(r *invariants.Run) {
				reg := invariants.Registry(r.Corpus)
				r.Expect(len(reg.Facts), "registered facts")
				for name := range reg.Facts {
					lower := strings.ToLower(name)
					for _, sub := range forbiddenHeuristicSubstrings {
						if strings.Contains(lower, sub) {
							r.ReportAt(r.FuncDecl("internal/engine", "Registry").Pos(), "fact:"+name, "fact %q contains forbidden heuristic term %q", name, sub)
						}
					}
				}
			},
		},
		{
			Name:  "every-fact-explicitly-classified",
			Claim: "Every registered fact has an explicit classification, so unsupported inference cannot enter by default.",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/engine", "Registry"),
			},
			Check: func(r *invariants.Run) {
				reg := invariants.Registry(r.Corpus)
				r.Expect(len(reg.Facts), "registered facts")
				for name := range reg.Facts {
					meta, ok := reg.FactDocs[name]
					if !ok {
						r.ReportAt(r.FuncDecl("internal/engine", "Registry").Pos(), "fact:"+name, "fact %q has no FactDocs entry", name)
						continue
					}
					switch meta.Class {
					case "primitive", "derivable", "replay":
					default:
						r.ReportAt(r.FuncDecl("internal/engine", "Registry").Pos(), "fact:"+name, "fact %q has unclassified or invalid class %q", name, meta.Class)
					}
				}
				for name := range reg.FactDocs {
					if _, ok := reg.Facts[name]; !ok {
						r.ReportAt(r.FuncDecl("internal/engine", "Registry").Pos(), "fact:"+name, "FactDocs entry %q is not registered in Facts", name)
					}
				}
			},
		},
	},
}
