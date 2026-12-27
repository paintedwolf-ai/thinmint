package main

import (
	"fmt"
	"io"
	"runtime/debug"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// writeVersion prints one "key value" line per fact so scripts can compare builds.
func writeVersion(w io.Writer, info *debug.BuildInfo, catalog string) error {
	module, revision, modified := "unknown", "unknown", false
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
	}
	if modified {
		revision += " modified"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "module %s\nrevision %s\ncatalog %s\n", module, revision, catalog)
	for _, source := range syntax.GrammarSources() {
		fmt.Fprintln(&b, "grammar", source)
	}
	_, err := io.WriteString(w, b.String())
	return err
}
