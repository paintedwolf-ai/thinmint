package cliinterface

import (
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/types"
	"io"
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

func typedMainFile(r *invariants.Run) (*ast.File, *types.Info) {
	for _, prog := range r.Corpus.Programs() {
		for _, pkgPath := range prog.Order {
			pkg := prog.Packages[pkgPath]
			for i, f := range pkg.Files {
				if f.Rel == "main.go" {
					return pkg.Syntax()[i], pkg.Info
				}
			}
		}
	}
	return r.GoFile("main.go").Syntax(), nil
}

func buildInvocationFlagSet(name string, flags []cli.FlagSpec, boolFlags map[string]bool) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	for _, fl := range flags {
		if boolFlags[fl.Name] {
			fs.Bool(fl.Name, false, "")
		} else {
			fs.String(fl.Name, "", "")
		}
	}
	return fs
}

func isUnknownFlagParseError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "flag provided but not defined:")
}

// CheckDocInvocationOptions parses each documented `thinmint <cmd> ...` inline
// invocation with stdlib flag.NewFlagSet (using typed boolean arity from
// main.go) and validates visited flags against cli.CommandSpec.Options on the
// effective positional arguments.
func CheckDocInvocationOptions(cmds []cli.CommandSpec, doc DocCLI, boolFlags map[string]bool) []string {
	byName := make(map[string]cli.CommandSpec, len(cmds))
	for _, c := range cmds {
		byName[c.Name] = c
	}
	seen := map[string]bool{}
	var errs []string
	recordErr := func(msg string) {
		if !seen[msg] {
			seen[msg] = true
			errs = append(errs, msg)
		}
	}
	recordDisallowed := func(inv DocInvocation, allowed map[string]bool, fs *flag.FlagSet) {
		fs.Visit(func(f *flag.Flag) {
			if allowed[f.Name] {
				return
			}
			recordErr(fmt.Sprintf("documented invocation `thinmint %s %s` uses --%s, which is not accepted for its target", inv.Command, strings.Join(inv.Args, " "), f.Name))
		})
	}
	recordParseErr := func(inv DocInvocation, err error) {
		if err == nil || errors.Is(err, flag.ErrHelp) || isUnknownFlagParseError(err) {
			return
		}
		recordErr(fmt.Sprintf("documented invocation `thinmint %s %s` fails flag parsing: %v", inv.Command, strings.Join(inv.Args, " "), err))
	}

	for _, inv := range doc.Invocations {
		spec, ok := byName[inv.Command]
		if !ok || len(inv.Args) == 0 {
			continue
		}
		fs := buildInvocationFlagSet(spec.Name, spec.Flags, boolFlags)
		if err := fs.Parse(inv.Args); err != nil {
			recordParseErr(inv, err)
			continue
		}
		rest := fs.Args()
		allowed := map[string]bool{}
		for _, fl := range spec.Options(rest) {
			allowed[fl.Name] = true
		}
		recordDisallowed(inv, allowed, fs)
		if spec.Name == "rules" && len(rest) > 0 && (rest[0] == "test" || rest[0] == "reference" || rest[0] == "schema" || rest[0] == "validate") {
			sub := buildInvocationFlagSet("rules "+rest[0], spec.Flags, boolFlags)
			if err := sub.Parse(rest[1:]); err != nil {
				recordParseErr(inv, err)
				continue
			}
			recordDisallowed(inv, allowed, sub)
		}
	}
	slices.Sort(errs)
	return errs
}
