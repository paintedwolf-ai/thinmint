// Package cliinterface compares CLI declarations, implementation and documentation.
package cliinterface

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/cli"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

var removedFlags = map[string]bool{
	"at":         true,
	"redact":     true,
	"compiler":   true,
	"typescript": true,
}

// FlagRegistration describes one flag registered on package flag or *flag.FlagSet.
// AmbiguousArity is set when the same flag name is registered as both boolean
// and value-taking across flag registrations in main.go; callers must reject
// ambiguity rather than silently combining arities.
type FlagRegistration struct {
	Name           string
	IsBool         bool
	AmbiguousArity bool
}

func flagRegistrationSpec(sel *ast.SelectorExpr, info *types.Info) (nameIdx int, isBool bool, ok bool) {
	switch sel.Sel.Name {
	case "Bool", "BoolFunc":
		nameIdx, isBool = 0, true
	case "BoolVar":
		nameIdx, isBool = 1, true
	case "String", "Int", "Int64", "Uint", "Uint64", "Float64", "Duration", "Func":
		nameIdx = 0
	case "StringVar", "IntVar", "Int64Var", "UintVar", "Uint64Var", "Float64Var", "DurationVar", "TextVar", "Var":
		nameIdx = 1
	default:
		return 0, false, false
	}
	if info == nil {
		return nameIdx, isBool, true
	}
	fn, ok := info.Uses[sel.Sel].(*types.Func)
	if !ok || fn.Pkg() == nil || fn.Pkg().Path() != "flag" {
		return 0, false, false
	}
	if sig, ok := fn.Type().(*types.Signature); ok && sig.Recv() != nil {
		recv := types.Unalias(sig.Recv().Type())
		if ptr, ok := recv.(*types.Pointer); ok {
			recv = types.Unalias(ptr.Elem())
		}
		named, ok := recv.(*types.Named)
		if !ok || named.Obj().Pkg() == nil || named.Obj().Pkg().Path() != "flag" || named.Obj().Name() != "FlagSet" {
			return 0, false, false
		}
	}
	return nameIdx, isBool, true
}

// ExtractMainFlagRegistrations walks a parsed main.go AST once and returns
// every registered flag name and boolean arity. When info is non-nil, only
// typed package flag functions and *flag.FlagSet methods are accepted.
func ExtractMainFlagRegistrations(file *ast.File, info *types.Info) []FlagRegistration {
	seen := map[string]int{}
	var out []FlagRegistration
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		nameIdx, isBool, ok := flagRegistrationSpec(sel, info)
		if !ok || len(call.Args) <= nameIdx {
			return true
		}
		lit, ok := call.Args[nameIdx].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		name, err := strconv.Unquote(lit.Value)
		if err != nil || name == "" {
			return true
		}
		if idx, exists := seen[name]; exists {
			if out[idx].IsBool != isBool {
				out[idx].AmbiguousArity = true
			}
			return true
		}
		seen[name] = len(out)
		out = append(out, FlagRegistration{Name: name, IsBool: isBool})
		return true
	})
	slices.SortFunc(out, func(a, b FlagRegistration) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// ExtractMainFlags walks a parsed main.go AST and returns all flag names
// registered on flag.FlagSet.
func ExtractMainFlags(file *ast.File) []string {
	regs := ExtractMainFlagRegistrations(file, nil)
	out := make([]string, len(regs))
	for i, reg := range regs {
		out[i] = reg.Name
	}
	return out
}

var (
	inlineCodeSpanRe = regexp.MustCompile("`([^`\n]+)`")
	identTokenRe     = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	longFlagTokenRe  = regexp.MustCompile(`^--([a-z][a-z0-9-]*)(?:=.*)?$`)
)

// DocInvocation holds one documented `thinmint <cmd> ...` inline invocation.
type DocInvocation struct {
	Command string
	Args    []string
}

// DocCLI holds commands, flags, explicit (command, flag) invocation pairs, and
// raw inline invocations extracted from repository Markdown documentation.
type DocCLI struct {
	Commands    []string
	Flags       []string
	CmdFlags    map[string][]string
	Invocations []DocInvocation
}

type docToken struct {
	text   string
	quoted bool
}

// splitDocInvocationTokens splits an inline documented `thinmint ...` example
// into words, preserving literal single- or double-quoted path arguments
// containing spaces and recording whether each token was quoted. Grammar limit:
// this is not a shell parser (no backslash escaping, variable expansion, or
// command substitution).
func splitDocInvocationTokens(code string) []docToken {
	var toks []docToken
	var cur strings.Builder
	inToken := false
	quotedToken := false
	var quote byte
	for i := 0; i < len(code); i++ {
		ch := code[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
			continue
		}
		switch ch {
		case ' ', '\t':
			if inToken {
				toks = append(toks, docToken{text: cur.String(), quoted: quotedToken})
				cur.Reset()
				inToken = false
				quotedToken = false
			}
		case '"', '\'':
			quote = ch
			inToken = true
			quotedToken = true
		default:
			cur.WriteByte(ch)
			inToken = true
		}
	}
	if inToken {
		toks = append(toks, docToken{text: cur.String(), quoted: quotedToken})
	}
	return toks
}

// ExtractDocCLI extracts documented `thinmint <cmd>` commands, explicit
// `(command, flag)` pairs from `thinmint <cmd> ...` invocations, and standalone
// `--<flag>` references from inline code spans across repository Markdown docs.
// Options belonging to unrelated tools (e.g. `git diff --check`) are ignored.
func ExtractDocCLI(docs map[string]string) DocCLI {
	cmdSet := map[string]bool{}
	flagSet := map[string]bool{}
	cmdFlagSet := map[string]map[string]bool{}
	var invocations []DocInvocation
	docKeys := make([]string, 0, len(docs))
	for k := range docs {
		docKeys = append(docKeys, k)
	}
	slices.Sort(docKeys)
	for _, k := range docKeys {
		body := docs[k]
		for _, span := range inlineCodeSpanRe.FindAllStringSubmatch(body, -1) {
			code := strings.TrimSpace(span[1])
			if strings.HasPrefix(code, "thinmint ") {
				toks := splitDocInvocationTokens(code)
				if len(toks) < 2 || toks[1].quoted || !identTokenRe.MatchString(toks[1].text) {
					continue
				}
				cmd := toks[1].text
				cmdSet[cmd] = true
				args := make([]string, len(toks)-2)
				for i, tok := range toks[2:] {
					args[i] = tok.text
				}
				invocations = append(invocations, DocInvocation{Command: cmd, Args: args})
				for _, tok := range toks[2:] {
					if !tok.quoted && tok.text == "--" {
						break
					}
					if tok.quoted {
						continue
					}
					m := longFlagTokenRe.FindStringSubmatch(tok.text)
					if len(m) == 2 && m[1] != "help" {
						flagSet[m[1]] = true
						if cmdFlagSet[cmd] == nil {
							cmdFlagSet[cmd] = map[string]bool{}
						}
						cmdFlagSet[cmd][m[1]] = true
					}
				}
			} else if strings.HasPrefix(code, "--") {
				toks := strings.Fields(code)
				if len(toks) == 0 {
					continue
				}
				if m := longFlagTokenRe.FindStringSubmatch(toks[0]); len(m) == 2 && m[1] != "help" {
					flagSet[m[1]] = true
				}
			}
		}
	}
	var out DocCLI
	out.CmdFlags = map[string][]string{}
	out.Invocations = invocations
	for c := range cmdSet {
		out.Commands = append(out.Commands, c)
	}
	for f := range flagSet {
		out.Flags = append(out.Flags, f)
	}
	for cmd, fset := range cmdFlagSet {
		var fs []string
		for f := range fset {
			fs = append(fs, f)
		}
		slices.Sort(fs)
		out.CmdFlags[cmd] = fs
	}
	slices.Sort(out.Commands)
	slices.Sort(out.Flags)
	return out
}

// CheckDocCLIParity compares documented commands, flags, and explicit
// `(command, flag)` invocations in README.md and docs/*.md against the typed
// per-command CLI spec independently of generated `--help` output.
func CheckDocCLIParity(specByCmd map[string][]cli.FlagSpec, doc DocCLI) []string {
	var errs []string
	specCmdSet := map[string]bool{}
	specFlagSet := map[string]bool{}
	specCmdFlagSet := map[string]map[string]bool{}
	var specCmds, specFlags []string
	for cmd, fls := range specByCmd {
		specCmdSet[cmd] = true
		specCmds = append(specCmds, cmd)
		specCmdFlagSet[cmd] = map[string]bool{}
		for _, fl := range fls {
			specCmdFlagSet[cmd][fl.Name] = true
			if !specFlagSet[fl.Name] {
				specFlagSet[fl.Name] = true
				specFlags = append(specFlags, fl.Name)
			}
		}
	}
	slices.Sort(specCmds)
	slices.Sort(specFlags)

	docCmdSet := map[string]bool{}
	for _, c := range doc.Commands {
		docCmdSet[c] = true
	}
	for _, c := range specCmds {
		if !docCmdSet[c] {
			errs = append(errs, fmt.Sprintf("command %q in cli spec is not documented in README.md or docs/", c))
		}
	}
	for _, c := range doc.Commands {
		if !specCmdSet[c] {
			errs = append(errs, fmt.Sprintf("documented command %q in README.md or docs/ is absent from cli spec", c))
		}
	}

	docFlagSet := map[string]bool{}
	for _, f := range doc.Flags {
		docFlagSet[f] = true
	}
	for _, f := range specFlags {
		if !docFlagSet[f] {
			errs = append(errs, fmt.Sprintf("flag --%s in cli spec is not documented in README.md or docs/", f))
		}
	}
	for _, f := range doc.Flags {
		if removedFlags[f] {
			errs = append(errs, fmt.Sprintf("removed flag --%s is still documented in README.md or docs/", f))
		} else if !specFlagSet[f] {
			errs = append(errs, fmt.Sprintf("documented flag --%s in README.md or docs/ is absent from cli spec", f))
		}
	}

	var docPairCmds []string
	for cmd := range doc.CmdFlags {
		docPairCmds = append(docPairCmds, cmd)
	}
	slices.Sort(docPairCmds)
	for _, cmd := range docPairCmds {
		allowed, ok := specCmdFlagSet[cmd]
		if !ok {
			continue
		}
		for _, fl := range doc.CmdFlags[cmd] {
			if !allowed[fl] {
				errs = append(errs, fmt.Sprintf("documented invocation `thinmint %s --%s` uses a flag not accepted by command %q", cmd, fl, cmd))
			}
		}
	}
	return errs
}

// ParseHelpFlags parses Go flag.FlagSet.PrintDefaults output into a map from
// flag name to its documented usage text (with trailing "(default ...)"
// annotations stripped so flags with empty usage descriptions remain empty).
func ParseHelpFlags(helpText string) map[string]string {
	out := map[string]string{}
	var current string
	var lines []string
	flush := func() {
		if current == "" {
			return
		}
		text := strings.TrimSpace(strings.Join(lines, " "))
		if idx := strings.LastIndex(text, "(default "); idx >= 0 && strings.HasSuffix(text, ")") {
			text = strings.TrimSpace(text[:idx])
		}
		out[current] = text
		current = ""
		lines = nil
	}
	for _, rawLine := range strings.Split(helpText, "\n") {
		if strings.HasPrefix(rawLine, "  -") {
			flush()
			rest := strings.TrimPrefix(rawLine, "  -")
			rest = strings.TrimPrefix(rest, "-")
			fields := strings.Fields(rest)
			if len(fields) == 0 {
				continue
			}
			current = fields[0]
			continue
		}
		if current != "" {
			if strings.HasPrefix(rawLine, "\t") || strings.HasPrefix(rawLine, "    ") {
				lines = append(lines, strings.TrimSpace(rawLine))
			} else if strings.TrimSpace(rawLine) != "" {
				flush()
			}
		}
	}
	flush()
	return out
}

// CheckCommandFlagParity compares per-command flags declared in cli.Commands
// against each command's rendered `--help` documentation. It catches:
//   - flags assigned to the wrong command (even when the global union matches)
//   - flags present in both spec.go and main.go that lack usage documentation
//   - undocumented flags in main.go or --help, missing flags, and removed flags
func CheckCommandFlagParity(
	specByCmd map[string][]cli.FlagSpec,
	helpByCmd map[string]map[string]string,
) []string {
	var errs []string
	var cmdNames []string
	for cmd := range specByCmd {
		cmdNames = append(cmdNames, cmd)
	}
	slices.Sort(cmdNames)

	for _, cmd := range cmdNames {
		specFlags := specByCmd[cmd]
		helpFlags := helpByCmd[cmd]
		cmdSpecSet := map[string]bool{}
		for _, fl := range specFlags {
			cmdSpecSet[fl.Name] = true
			if removedFlags[fl.Name] {
				errs = append(errs, fmt.Sprintf("command %q: removed flag --%s present in cli spec", cmd, fl.Name))
			}
			wantUsage := strings.TrimSpace(fl.Usage)
			if wantUsage == "" {
				errs = append(errs, fmt.Sprintf("command %q: flag --%s has empty usage documentation in cli spec", cmd, fl.Name))
			}
			helpUsage, ok := helpFlags[fl.Name]
			if !ok {
				errs = append(errs, fmt.Sprintf("command %q: flag --%s declared in cli spec is missing from thinmint %s --help", cmd, fl.Name, cmd))
				continue
			}
			if strings.TrimSpace(helpUsage) == "" {
				errs = append(errs, fmt.Sprintf("command %q: flag --%s has empty usage documentation in thinmint %s --help", cmd, fl.Name, cmd))
			} else if wantUsage != "" && !strings.Contains(helpUsage, wantUsage) {
				errs = append(errs, fmt.Sprintf("command %q: flag --%s help usage %q does not match cli spec usage %q", cmd, fl.Name, helpUsage, wantUsage))
			}
		}

		var helpNames []string
		for name := range helpFlags {
			helpNames = append(helpNames, name)
		}
		slices.Sort(helpNames)
		for _, name := range helpNames {
			if removedFlags[name] {
				errs = append(errs, fmt.Sprintf("command %q: removed flag --%s present in thinmint %s --help", cmd, name, cmd))
			}
			if !cmdSpecSet[name] {
				errs = append(errs, fmt.Sprintf("command %q: undocumented flag --%s accepted by thinmint %s --help is missing from cli spec", cmd, name, cmd))
			}
		}
	}

	for cmd := range helpByCmd {
		if _, ok := specByCmd[cmd]; !ok {
			errs = append(errs, fmt.Sprintf("undocumented command %q present in CLI help output", cmd))
		}
	}

	return errs
}

// CheckFlagBidirectionalParity detects undocumented flags in BOTH directions:
// flags implemented in main.go but absent from cli.Commands, and flags
// declared in cli.Commands but absent from main.go, as well as removed flags.
func CheckFlagBidirectionalParity(specFlags, implFlags []string) []string {
	var errs []string
	specSet := map[string]bool{}
	for _, f := range specFlags {
		specSet[f] = true
		if removedFlags[f] {
			errs = append(errs, fmt.Sprintf("removed flag --%s present in CLI spec", f))
		}
	}
	implSet := map[string]bool{}
	for _, f := range implFlags {
		implSet[f] = true
		if removedFlags[f] {
			errs = append(errs, fmt.Sprintf("removed flag --%s present in CLI implementation", f))
		}
	}
	for _, f := range implFlags {
		if !specSet[f] {
			errs = append(errs, fmt.Sprintf("undocumented flag --%s registered in main.go but missing from cli spec", f))
		}
	}
	for _, f := range specFlags {
		if !implSet[f] {
			errs = append(errs, fmt.Sprintf("documented flag --%s in cli spec is not registered in main.go", f))
		}
	}
	return errs
}

// Family is the CLI and report interface invariant table.
var Family = invariants.Family{
	Name: "interface",
	Invariants: []invariants.Invariant{
		{
			Name:  "cli-is-closed-set",
			Claim: "CLI registrations and documentation agree with the command table, so undocumented flags cannot ship.",
			Anchors: []invariants.Anchor{
				invariants.Decl("internal/cli", "Commands"),
				invariants.GoPath("main.go"),
			},
			Check: func(r *invariants.Run) {
				cmds := invariants.Commands(r.Corpus)
				r.Expect(len(cmds), "CLI commands")
				pos := r.Declaration("internal/cli", "Commands").Pos
				wantFormats := []string{"text", "json", "sarif", "markdown"}
				specByCmd := map[string][]cli.FlagSpec{}
				var names, flags []string
				for _, cmd := range cmds {
					names = append(names, cmd.Name)
					specByCmd[cmd.Name] = cmd.Flags
					for _, fl := range cmd.Flags {
						flags = append(flags, fl.Name)
					}
					if (cmd.Name == "scan" || cmd.Name == "explain") && !slices.Equal(cmd.Formats, wantFormats) {
						r.ReportAt(pos, invariants.ID{Call: "cli_surface", Finding: "format_mismatch", Key: cmd.Name + ":formats"}, "command %q formats = %v, want %v", cmd.Name, cmd.Formats, wantFormats)
					}
				}
				slices.Sort(names)
				if !slices.Equal(names, ExpectedCommands) {
					r.ReportAt(pos, invariants.ID{Call: "cli_surface", Finding: "command_mismatch", Key: "commands"}, "commands %v, want %v", names, ExpectedCommands)
				}
				type aritySeen struct{ sawBool, sawValue bool }
				byFlag := map[string]aritySeen{}
				for _, bf := range typedBinderFiles(r) {
					for _, reg := range ExtractMainFlagRegistrations(bf.syn, bf.info) {
						s := byFlag[reg.Name]
						if reg.AmbiguousArity {
							s.sawBool = true
							s.sawValue = true
						} else if reg.IsBool {
							s.sawBool = true
						} else {
							s.sawValue = true
						}
						byFlag[reg.Name] = s
					}
				}
				var implFlags []string
				boolFlags := make(map[string]bool, len(byFlag))
				for name, s := range byFlag {
					implFlags = append(implFlags, name)
					if s.sawBool && s.sawValue {
						r.ReportAt(pos, invariants.ID{Call: "cli_surface", Finding: "ambiguous_flag_arity", Key: "flag:" + name}, "flag --%s is registered with conflicting boolean and value arities", name)
						continue
					}
					if s.sawBool {
						boolFlags[name] = true
					}
				}
				slices.Sort(implFlags)
				r.Expect(len(implFlags), "CLI flags registered in main.go")
				for _, msg := range CheckFlagBidirectionalParity(flags, implFlags) {
					r.ReportAt(pos, invariants.ID{Call: "cli_surface", Finding: "flag_mismatch", Key: "flags"}, "%s", msg)
				}

				docCLI := ExtractDocCLI(readRepoCLIDocs(r))
				r.Expect(len(docCLI.Commands), "documented CLI commands in README.md/docs")
				r.Expect(len(docCLI.Flags), "documented CLI flags in README.md/docs")
				for _, msg := range CheckDocCLIParity(specByCmd, docCLI) {
					r.ReportAt(pos, invariants.ID{Call: "cli_surface", Finding: "doc_mismatch", Key: "documentation"}, "%s", msg)
				}
				for _, msg := range CheckDocInvocationOptions(cmds, docCLI, boolFlags) {
					r.ReportAt(pos, invariants.ID{Call: "cli_surface", Finding: "doc_mismatch", Key: "documentation"}, "%s", msg)
				}
			},
		},
	},
}
