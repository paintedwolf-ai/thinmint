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
