package docload

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMixedYAMLAndJSONBundleWithLocations(t *testing.T) {
	dir := t.TempDir()
	yamlBody := "schema: demo/v1\nitems:\n  - name: alpha\n    count: 2\n"
	jsonBody := "{\n  \"schema\": \"demo/v1\",\n  \"items\": [\n    {\"name\": \"beta\", \"count\": 3}\n  ]\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(yamlBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.json"), []byte(jsonBody), 0o644); err != nil {
		t.Fatal(err)
	}
	sources, err := Load(dir)
	if err != nil {
		t.Fatalf("Load mixed bundle: %v", err)
	}
	if len(sources) != 2 {
		t.Fatalf("expected 2 sources, got %d", len(sources))
	}
	for _, src := range sources {
		node, err := Decode(src)
		if err != nil {
			t.Fatalf("Decode %s: %v", src.Name, err)
		}
		items, ok := node.Field("items")
		if !ok || !items.IsList() || len(items.Items()) != 1 {
			t.Fatalf("%s: unexpected items %+v", src.Name, items)
		}
		entry := items.Items()[0]
		nameNode, ok := entry.Field("name")
		if !ok {
			t.Fatalf("%s: missing name", src.Name)
		}
		if nameNode.Line <= 1 || nameNode.Column <= 1 || nameNode.File != src.Name {
			t.Fatalf("%s: expected accurate source location, got %+v", src.Name, nameNode.Span)
		}
	}
}

func TestResourceBoundsAndSymlinks(t *testing.T) {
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

	// File size bound enforced.
	dir := t.TempDir()
	big := filepath.Join(dir, "big.yaml")
	if err := os.WriteFile(big, []byte("a: "+strings.Repeat("x", 64)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lim = DefaultLimits()
	lim.MaxFile = 32
	if _, err := LoadWithLimits(big, lim); err == nil {
		t.Fatalf("expected MaxFile error")
	}

	// Symlink rejected.
	linkDir := t.TempDir()
	if err := os.Symlink(big, filepath.Join(linkDir, "link.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(linkDir); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink error, got %v", err)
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
