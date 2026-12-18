package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewRoundTrip(t *testing.T) {
	d := t.TempDir()
	save := func(file string, v any) string {
		t.Helper()
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Join(d, file)
		if err = os.WriteFile(name, data, 0600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	save("units.jsonl", map[string]any{"path": "a_test.go", "line": 1, "declaration": "TestA", "source_hash": strings.Repeat("a", 64), "language": "go", "tier": "low", "rules": []string{"R"}})
	plan := save("plan.json", map[string]any{"catalog": strings.Repeat("c", 64), "projects": []any{map[string]any{"inventory": "units.jsonl", "repository": "sample", "revision": "abc", "lineage": "sample", "split": "development"}}})
	var out bytes.Buffer
	if err := run([]string{"blind", plan}, &out); err != nil {
		t.Fatal(err)
	}
	var row map[string]any
	if err := json.Unmarshal(out.Bytes(), &row); err != nil {
		t.Fatal(err)
	}
	row["label"] = "intentional"
	row["context"] = "input preservation"
	row["distinction"] = "retains whitespace"
	row["rationale"] = "the original text is required"
	row["reviewer"] = "first"
	a := save("a.jsonl", row)
	row["reviewer"] = "second"
	b := save("b.jsonl", row)
	out.Reset()
	if err := run([]string{"score", plan, a, b}, &out); err != nil {
		t.Fatal(err)
	}
	var summary struct {
		Cases     int
		Agreement float64 `json:"reviewer_agreement"`
		Matrix    []struct{ Labels map[string]int }
	}
	if err := json.Unmarshal(out.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	if summary.Cases != 1 || summary.Agreement != 1 || len(summary.Matrix) != 2 || summary.Matrix[0].Labels["intentional"] != 1 {
		t.Fatal(summary)
	}
}

func TestPairsCommandReadsReportsBesidePairs(t *testing.T) {
	d := t.TempDir()
	write := func(name, data string) string {
		t.Helper()
		p := filepath.Join(d, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("reports/p.json", `{"run":{"tests":2},"groups":[{"test":"TestA","declaration":{"path":"a_test.go"},"findings":[{"binding_key":"k","rule":{"id":"T621"}}]}]}`)
	write("reports/c.json", `{"run":{"tests":2},"groups":[]}`)
	pairs := write("pairs.jsonl", `{"lineage":"l","repository":"r","language":"go","commit":"c","parent":"p","path":"a_test.go","declaration":"TestA","delta":{"retained":1,"added":1,"removed":0,"sources_changed":true,"complete":true},"before":"reports/p.json","after":"reports/c.json"}`+"\n")
	var out bytes.Buffer
	if err := run([]string{"pairs", pairs}, &out); err != nil {
		t.Fatal(err)
	}
	var scores struct {
		Pairs    int
		Surfaces []struct {
			Language string
			Matched  int
			Burden   struct{ Mean float64 } `json:"groups_per_100"`
		}
	}
	if err := json.Unmarshal(out.Bytes(), &scores); err != nil {
		t.Fatal(err)
	}
	if scores.Pairs != 1 || len(scores.Surfaces) != 2 || scores.Surfaces[0].Matched != 1 || scores.Surfaces[0].Burden.Mean != 50 {
		t.Fatalf("unexpected scores %s", out.Bytes())
	}
	write("pairs-extra.jsonl", strings.Replace(string(must(os.ReadFile(pairs))), `"lineage"`, `"unknown":1,"lineage"`, 1))
	if err := run([]string{"pairs", filepath.Join(d, "pairs-extra.jsonl")}, &out); err == nil {
		t.Error("unknown pair fields must be rejected")
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}
