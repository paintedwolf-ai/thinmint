package cliinterface

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/cli"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

func readRepoCLIDocs(r *invariants.Run) map[string]string {
	docs := map[string]string{}
	root := r.Corpus.Root()
	raw, err := os.ReadFile(filepath.Join(root, "README.md"))
	r.Must(err)
	docs["README.md"] = string(raw)

	entries, err := os.ReadDir(filepath.Join(root, "docs"))
	r.Must(err)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") || e.Name() == "operators.md" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, "docs", e.Name()))
		r.Must(err)
		docs[filepath.ToSlash(filepath.Join("docs", e.Name()))] = string(raw)
	}
	return docs
}

// CheckDocSubcommandParity validates documented `thinmint <cmd> <sub> --<flag>`
// invocations against each subcommand's narrowed option set from cli.CommandSpec.Options.
func CheckDocSubcommandParity(cmds []cli.CommandSpec, doc DocCLI) []string {
	byName := make(map[string]cli.CommandSpec, len(cmds))
	for _, c := range cmds {
		byName[c.Name] = c
	}
	var keys, errs []string
	for k := range doc.SubCmdFlags {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, key := range keys {
		cmdName, sub, ok := strings.Cut(key, " ")
		if !ok {
			continue
		}
		spec, ok := byName[cmdName]
		if !ok {
			continue
		}
		allowed := map[string]bool{}
		for _, fl := range spec.Options([]string{sub}) {
			allowed[fl.Name] = true
		}
		for _, fl := range doc.SubCmdFlags[key] {
			if !allowed[fl] {
				errs = append(errs, fmt.Sprintf("documented invocation `thinmint %s --%s` uses a flag not accepted by subcommand %q", key, fl, key))
			}
		}
	}
	return errs
}
