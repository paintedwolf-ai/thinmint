package main

import (
	"fmt"
	"io"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// writeVersion prints one "key value" line per fact so scripts can compare builds.
func writeVersion(w io.Writer, info *debug.BuildInfo, catalog string) error {
	module, revision, modified := "unknown", "unknown", false
	var grammars []*debug.Module
	if info != nil {
		// go install module@version records the module version but no VCS settings.
		if v := info.Main.Version; v != "" && v != "(devel)" {
			module = v
		}
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				revision = s.Value
			case "vcs.modified":
				modified = s.Value == "true"
			}
		}
		modules := syntax.GrammarModules()
		for _, dep := range info.Deps {
			if slices.Contains(modules, dep.Path) {
				grammars = append(grammars, dep)
			}
		}
	}
	if modified {
		revision += " modified"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "module %s\nrevision %s\ncatalog %s\n", module, revision, catalog)
	for _, dep := range grammars {
		fmt.Fprintf(&b, "grammar %s %s", dep.Path, dep.Version)
		if r := dep.Replace; r != nil {
			fmt.Fprintf(&b, " => %s %s", r.Path, r.Version)
		}
		b.WriteString("\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}
