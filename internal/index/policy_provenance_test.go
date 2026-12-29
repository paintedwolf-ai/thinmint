package index

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// TestNilFrameworksIgnoresPlantedWorkingTreeFiles verifies that index entry
// points given a nil *frameworks.Set use only built-in tables and ignore
// convention files planted in the working tree, while explicitly passing the
// same file via frameworks.Extended activates it.
func TestNilFrameworksIgnoresPlantedWorkingTreeFiles(t *testing.T) {
	const plantedTable = "framework: soup\nsurfaces: [go]\nsettings:\n- {file: soup.toml, sections: [soup]}\nbind: [{import: example.com/soup}]\nnames:\n  It: {registers: test, by: call, title: [{argument: 0}], body: [{argument: 1}]}\n"
	dir := t.TempDir()
	plantedHidden := filepath.Join(dir, ".thinmint", "frameworks.yaml")
	plantedRoot := filepath.Join(dir, "frameworks.yaml")
	if err := os.MkdirAll(filepath.Dir(plantedHidden), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{plantedHidden, plantedRoot} {
		if err := os.WriteFile(p, []byte(plantedTable), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)

	explicitSet, err := frameworks.Extended(plantedHidden)
	if err != nil {
		t.Fatalf("frameworks.Extended(planted) failed: %v", err)
	}

	// Reads(path, nil) must ignore planted tables; explicit set recognizes soup.toml.
	if Reads("soup.toml", nil) {
		t.Fatal("Reads(\"soup.toml\", nil) unexpectedly used planted framework table")
	}
	if !Reads("soup.toml", explicitSet) {
		t.Fatal("Reads(\"soup.toml\", explicitSet) did not recognize configured file")
	}

	// New and NewWithStorage with nil set must ignore planted tables when lowering.
	const src = "package shop\n\nimport \"example.com/soup\"\n\nfunc init() {\n\tsoup.It(\"custom\", func() {})\n}\n"
	tracked := map[string]bool{"shop_test.go": true}

	for name, idx := range map[string]*Index{
		"New":            New(tracked, nil),
		"NewWithStorage": NewWithStorage(tracked, nil, syntax.NewStorage(syntax.StorageLimit, syntax.ArrayLimit)),
	} {
		if err := idx.Add("shop_test.go", []byte(src)); err != nil {
			t.Fatalf("%s.Add: %v", name, err)
		}
		tests, err := idx.Open().Tests("shop_test.go", graph.FileLimit)
		if err != nil {
			t.Fatalf("%s.Tests: %v", name, err)
		}
		if len(tests) != 0 {
			t.Fatalf("%s with nil frameworks unexpectedly discovered %d test(s) from planted table", name, len(tests))
		}
	}

	explicitIdx := NewWithStorage(tracked, explicitSet, syntax.NewStorage(syntax.StorageLimit, syntax.ArrayLimit))
	if err := explicitIdx.Add("shop_test.go", []byte(src)); err != nil {
		t.Fatalf("explicitIdx.Add: %v", err)
	}
	explicitTests, err := explicitIdx.Open().Tests("shop_test.go", graph.FileLimit)
	if err != nil {
		t.Fatalf("explicitIdx.Tests: %v", err)
	}
	if len(explicitTests) != 1 || explicitTests[0].Name != "custom" {
		t.Fatalf("explicit frameworks discovered %+v, want 1 test named \"custom\"", explicitTests)
	}
}
