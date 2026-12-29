package docload

import (
	"strings"
	"testing"
)

func TestDecodeSourceLocationsAndLimits(t *testing.T) {
	// Source locations are accurate for decoded YAML and JSON.
	for _, src := range []Source{
		{Name: "a.yaml", Data: []byte("schema: demo/v1\nitems:\n  - name: alpha\n    count: 2\n")},
		{Name: "b.json", Data: []byte("{\n  \"schema\": \"demo/v1\",\n  \"items\": [\n    {\"name\": \"beta\", \"count\": 3}\n  ]\n}\n")},
	} {
		node, err := Decode(src)
		if err != nil {
			t.Fatalf("Decode %s: %v", src.Name, err)
		}
		items, ok := node.Field("items")
		if !ok || !items.IsList() || len(items.Items()) != 1 {
			t.Fatalf("%s: unexpected items %+v", src.Name, items)
		}
		nameNode, ok := items.Items()[0].Field("name")
		if !ok || nameNode.Line <= 1 || nameNode.Column <= 1 || nameNode.File != src.Name {
			t.Fatalf("%s: expected accurate source location, got %+v", src.Name, nameNode)
		}
	}

	// Duplicate key rejected with source location.
	_, err := Decode(Source{Name: "dup.yaml", Data: []byte("a: 1\na: 2\n")})
	if err == nil || !strings.Contains(err.Error(), "dup.yaml:2:") || !strings.Contains(err.Error(), "duplicate key") {
		t.Fatalf("expected source-located duplicate key error, got %v", err)
	}

	// Depth bound enforced.
	lim := DefaultLimits()
	lim.MaxDepth = 2
	_, err = DecodeWithLimits(Source{Name: "deep.json", Data: []byte(`{"a":{"b":{"c":1}}}`)}, lim)
	if err == nil || !strings.Contains(err.Error(), "depth or node budget") {
		t.Fatalf("expected depth limit error, got %v", err)
	}

	// Node budget enforced.
	lim = DefaultLimits()
	lim.MaxNodes = 3
	_, err = DecodeWithLimits(Source{Name: "wide.yaml", Data: []byte("[1, 2, 3, 4]\n")}, lim)
	if err == nil || !strings.Contains(err.Error(), "depth or node budget") {
		t.Fatalf("expected node budget error, got %v", err)
	}

	// File size bound enforced: exactly MaxFile accepted, one byte more refused.
	lim = DefaultLimits()
	lim.MaxFile = 16
	exact := "a: " + strings.Repeat("x", lim.MaxFile-3)
	if _, err := DecodeWithLimits(Source{Name: "exact.yaml", Data: []byte(exact)}, lim); err != nil {
		t.Fatalf("exact MaxFile (%d bytes): unexpected error %v", len(exact), err)
	}
	over := exact + "x"
	if _, err := DecodeWithLimits(Source{Name: "over.yaml", Data: []byte(over)}, lim); err == nil || !strings.Contains(err.Error(), "size") {
		t.Fatalf("MaxFile+1 (%d bytes): got %v, want size error", len(over), err)
	}
}

func TestWordThatIsABooleanElsewhereNeedsQuotes(t *testing.T) {
	for _, word := range []string{"y", "N", "Yes", "no", "on", "OFF"} {
		_, err := Decode(Source{Name: "rule.yaml", Data: []byte("from: a\nas: " + word + "\n")})
		if err == nil || !strings.Contains(err.Error(), "rule.yaml:2:5") || !strings.Contains(err.Error(), "\""+word+"\" is a boolean") {
			t.Errorf("%s: got %v, want an error at the word that names it", word, err)
		}
		node, err := Decode(Source{Name: "rule.yaml", Data: []byte("from: a\nas: \"" + word + "\"\n")})
		if err != nil {
			t.Errorf("%s in quotes: %v", word, err)
			continue
		}
		if as, _ := node.Field("as"); as == nil || as.Scalar != word {
			t.Errorf("%s in quotes: got %+v", word, as)
		}
	}
	if _, err := Decode(Source{Name: "rule.yaml", Data: []byte("as: yet\n")}); err != nil {
		t.Errorf("a longer word: %v", err)
	}
}

func TestInputLimitsPaired(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, file string
		bad, good  string
		wantReason string
	}{
		{
			name:       "unpaired surrogate",
			file:       "s.json",
			bad:        `{"a":"\ud800"}`,
			good:       `{"a":"\ud83d\ude00"}`,
			wantReason: "unpaired surrogate",
		},
		{
			name:       "scalar over 16384 bytes",
			file:       "len.yaml",
			bad:        "a: " + strings.Repeat("x", 16385) + "\n",
			good:       "a: " + strings.Repeat("x", 16384) + "\n",
			wantReason: "oversized or interpolated scalar",
		},
		{
			name:       "scalar with interpolation marker",
			file:       "interp.yaml",
			bad:        "a: \"${HOME}\"\n",
			good:       "a: \"$ {HOME}\"\n",
			wantReason: "oversized or interpolated scalar",
		},
		{
			name:       "YAML directive",
			file:       "dir.yaml",
			bad:        "%YAML 1.2\n---\na: 1\n",
			good:       "# YAML 1.2\na: 1\n",
			wantReason: "directive",
		},
		{
			name:       "YAML anchor",
			file:       "anchor.yaml",
			bad:        "a: &x 1\n",
			good:       "a: 1\n",
			wantReason: "anchor",
		},
		{
			name:       "YAML alias",
			file:       "alias.yaml",
			bad:        "a: *x\n",
			good:       "a: \"*x\"\n",
			wantReason: "alias",
		},
		{
			name:       "YAML tag",
			file:       "tag.yaml",
			bad:        "a: !!str 1\n",
			good:       "a: \"1\"\n",
			wantReason: "tag",
		},
		{
			name:       "YAML merge key",
			file:       "merge.yaml",
			bad:        "<<: {a: 1}\n",
			good:       "\"<<\": {a: 1}\n",
			wantReason: "merge",
		},
		{
			name:       "YAML non-string key",
			file:       "numkey.yaml",
			bad:        "1: a\n",
			good:       "\"1\": a\n",
			wantReason: "string key",
		},
		{
			name:       "unquoted timestamp",
			file:       "ts.yaml",
			bad:        "at: 2024-01-02\n",
			good:       "at: \"2024-01-02\"\n",
			wantReason: "timestamp",
		},
		{
			name:       "non-lowercase boolean",
			file:       "bool.yaml",
			bad:        "ok: True\n",
			good:       "ok: true\n",
			wantReason: "lowercase boolean",
		},
		{
			name:       "trailing JSON",
			file:       "trail.json",
			bad:        `{"a":1} {"b":2}`,
			good:       `{"a":1}`,
			wantReason: "trailing JSON",
		},
		{
			name:       "second YAML document",
			file:       "multi.yaml",
			bad:        "a: 1\n---\nb: 2\n",
			good:       "a: 1\n",
			wantReason: "one YAML document",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := Decode(Source{Name: tc.file, Data: []byte(tc.bad)}); err == nil || !strings.Contains(err.Error(), tc.wantReason) {
				t.Errorf("bad input: got %v, want error containing %q", err, tc.wantReason)
			}
			if _, err := Decode(Source{Name: tc.file, Data: []byte(tc.good)}); err != nil {
				t.Errorf("good input: unexpected error %v", err)
			}
		})
	}
}
