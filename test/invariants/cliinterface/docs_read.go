package cliinterface

import (
	"fmt"
	"go/ast"
	"go/types"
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

type typedASTFile struct {
	syn  *ast.File
	info *types.Info
}

func typedBinderFiles(r *invariants.Run) []typedASTFile {
	var files []typedASTFile
	seen := map[string]bool{}
	for _, prog := range r.Corpus.Programs() {
		for _, pkgPath := range prog.Order {
			pkg := prog.Packages[pkgPath]
			for i, f := range pkg.Files {
				if f.Rel == "main.go" || f.Rel == "internal/cli/parse.go" {
					if !seen[f.Rel] {
						seen[f.Rel] = true
						files = append(files, typedASTFile{syn: pkg.Syntax()[i], info: pkg.Info})
					}
				}
			}
		}
	}
	if !seen["main.go"] {
		files = append(files, typedASTFile{syn: r.GoFile("main.go").Syntax()})
	}
	return files
}

func unknownFlagName(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	const prefix = "flag provided but not defined: -"
	msg := err.Error()
	idx := strings.Index(msg, prefix)
	if idx < 0 {
		return "", false
	}
	name := strings.TrimSpace(msg[idx+len(prefix):])
	name = strings.TrimPrefix(name, "-")
	return name, name != ""
}

// CheckDocInvocationOptions validates each documented `thinmint <cmd> ...` inline
// invocation through the shared pure cli.ParseWith and cli.ValidateTarget functions,
// avoiding any parallel CLI grammar.
func CheckDocInvocationOptions(cmds []cli.CommandSpec, doc DocCLI, _ map[string]bool) []string {
	byName := make(map[string]cli.CommandSpec, len(cmds))
	for _, c := range cmds {
		byName[c.Name] = c
	}
	cmdFlagsReportedByParity := make(map[string]map[string]bool, len(doc.CmdFlags))
	for cmd, fls := range doc.CmdFlags {
		m := make(map[string]bool, len(fls))
		for _, fl := range fls {
			m[fl] = true
		}
		cmdFlagsReportedByParity[cmd] = m
	}

	seen := map[string]bool{}
	var errs []string
	recordErr := func(msg string) {
		if !seen[msg] {
			seen[msg] = true
			errs = append(errs, msg)
		}
	}

	for _, inv := range doc.Invocations {
		if _, ok := byName[inv.Command]; !ok || len(inv.Args) == 0 {
			continue
		}
		argv := make([]string, 0, 1+len(inv.Args))
		argv = append(argv, inv.Command)
		argv = append(argv, inv.Args...)
		parsed, err := cli.ParseWith(cmds, argv)
		if err != nil {
			if name, ok := unknownFlagName(err); ok && parsed.SubcommandName == "" && cmdFlagsReportedByParity[inv.Command][name] {
				// Top-level unquoted unknown flags are already reported by CheckDocCLIParity.
				continue
			}
			recordErr(fmt.Sprintf("documented invocation `thinmint %s %s` fails CLI preparation: %v", inv.Command, strings.Join(inv.Args, " "), err))
			continue
		}
		if err := cli.ValidateTarget(parsed); err != nil {
			recordErr(fmt.Sprintf("documented invocation `thinmint %s %s` has invalid target arguments: %v", inv.Command, strings.Join(inv.Args, " "), err))
		}
	}
	slices.Sort(errs)
	return errs
}
