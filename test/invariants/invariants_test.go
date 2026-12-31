package invariants_test

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/architecture"
	"github.com/paintedwolf-ai/thinmint/test/invariants/readonly"
)

var families = map[string]invariants.Family{
	"readonly":     readonly.Family,
	"architecture": architecture.Family,
}

func TestMain(m *testing.M) {
	code := m.Run()
	if corpus, err := invariants.Shared(); err == nil {
		maxTypeChecks := int64(max(1, len(invariants.Layout.Contexts)))
		if stats := corpus.Stats(); stats.GoParses > 1 || stats.TypeChecks > maxTypeChecks {
			println("invariants: Go corpus loaded more than once:", stats.GoParses, "parses,", stats.TypeChecks, "type-checks")
			code = 1
		}
		if err := corpus.Close(); err != nil {
			println("invariants:", err.Error())
			code = 1
		}
	}
	os.Exit(code)
}

func TestInvariants(t *testing.T) {
	corpus, err := invariants.Shared()
	if err != nil {
		t.Fatalf("invariants.Shared failed: %v", err)
	}
	snibtest.Check(t, corpus, slices.Collect(maps.Values(families))...)
}

var cardOwnerPattern = regexp.MustCompile(`^(permanent|(FC|LC|SI|RC|RM|WB|FM|RL|DR|WE|YP)[0-9]{2}):\s+\S`)

func TestEveryExemptionHasCardOwner(t *testing.T) {
	for _, family := range families {
		for _, rule := range family.Invariants {
			for _, ex := range rule.Exempt {
				if !cardOwnerPattern.MatchString(ex.Reason) {
					t.Errorf("%s/%s exemption %q reason %q must start with '<CARD>:' or 'permanent:'", family.Name, rule.Name, ex.Key, ex.Reason)
				}
			}
		}
	}
}

func TestEveryFamilyRegistered(t *testing.T) {
	root, err := snib.FindRoot("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	invDir := filepath.Join(root, "test", "invariants")
	entries, err := os.ReadDir(invDir)
	if err != nil {
		t.Fatal(err)
	}
	onDisk := make(map[string]bool)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		files, err := os.ReadDir(filepath.Join(invDir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if !file.IsDir() && strings.HasSuffix(file.Name(), ".go") && !strings.HasSuffix(file.Name(), "_test.go") {
				onDisk[entry.Name()] = true
				break
			}
		}
	}
	if len(onDisk) == 0 {
		t.Fatal("discovered 0 family packages under test/invariants")
	}
	for name := range onDisk {
		if _, ok := families[name]; !ok {
			t.Errorf("family directory test/invariants/%s is not registered in families", name)
		}
	}
	for name := range families {
		if !onDisk[name] {
			t.Errorf("registered family %q has no non-test .go file under test/invariants/%s", name, name)
		}
	}
}
