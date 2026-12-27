package query

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

func TestPackReadLimits(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lim := docload.DefaultLimits()
	names := make([]string, lim.MaxModules)
	part := lim.MaxBundle / len(names)
	module := func(i, size int) {
		t.Helper()
		body := strings.ReplaceAll(predYAML, "scope.", fmt.Sprintf("group%d.", i))
		write(names[i], body+strings.Repeat(" ", size-len(body)))
	}
	for i := range names {
		names[i] = fmt.Sprintf("part%d.yaml", i)
		module(i, part)
	}
	manifest := func() {
		write("pack.yaml", "schema: "+PackSchemaVersion+"\nname: team\nvocabulary: "+VocabularyVersion+"\nmodules:\n- "+strings.Join(names, "\n- ")+"\n")
	}
	manifest()
	// The manifest itself is separate from the declared modules' budget.
	sources, pack, err := Load(dir)
	if err != nil || pack == nil || !slices.Equal(pack.Modules, names) || len(sources) != len(names) {
		t.Fatalf("at both limits: %d modules, %v", len(sources), err)
	}
	for i, src := range sources {
		if filepath.Base(src.Name) != names[i] || len(src.Data) != part {
			t.Fatalf("module %d: %s, %d bytes", i, src.Name, len(src.Data))
		}
	}
	reject := func(reason string) {
		t.Helper()
		if got, pack, err := Load(dir); err == nil || got != nil || pack != nil {
			t.Fatalf("%s: %d modules, pack %v, error %v", reason, len(got), pack, err)
		}
	}
	module(0, part+1)
	reject("one byte over")
	module(0, part/2)
	names = append(names, "extra.yaml")
	module(len(names)-1, part/2)
	manifest()
	reject("one module over")
}
