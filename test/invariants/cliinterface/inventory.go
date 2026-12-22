package cliinterface

import (
	"fmt"
	"go/ast"
	"go/token"
	"slices"
	"strconv"
	"strings"
)

// ExpectedCommands is the independent closed-set contract of top-level thinmint
// CLI commands, maintained outside internal/cli so adding or removing a command
// in both internal/cli/spec.go and main.go cannot pass silently.
var ExpectedCommands = []string{
	"explain",
	"facts",
	"frameworks",
	"languages",
	"predicates",
	"rules",
	"scan",
	"version",
}

var helpAliases = map[string]bool{
	"help":   true,
	"--help": true,
	"-h":     true,
}

func isCmdDispatchExpr(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name == "cmd"
	case *ast.IndexExpr:
		id, ok := x.X.(*ast.Ident)
		lit, litOK := x.Index.(*ast.BasicLit)
		return ok && id.Name == "args" && litOK && lit.Kind == token.INT && lit.Value == "0"
	default:
		return false
	}
}

func unquoteStringLit(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	v, err := strconv.Unquote(lit.Value)
	if err != nil || v == "" {
		return "", false
	}
	return v, true
}

// ExtractMainCommands walks func run(...) in a parsed main.go AST and returns
// every top-level command string dispatched via `cmd == "..."`, `args[0] == "..."`,
// or `switch cmd { case "...": }` (excluding help aliases).
func ExtractMainCommands(file *ast.File) []string {
	seen := map[string]bool{}
	var out []string
	record := func(name string) {
		if name == "" || helpAliases[name] || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, name)
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "run" || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.BinaryExpr:
				if node.Op != token.EQL && node.Op != token.NEQ {
					return true
				}
				if isCmdDispatchExpr(node.X) {
					if v, ok := unquoteStringLit(node.Y); ok {
						record(v)
					}
				} else if isCmdDispatchExpr(node.Y) {
					if v, ok := unquoteStringLit(node.X); ok {
						record(v)
					}
				}
			case *ast.SwitchStmt:
				if !isCmdDispatchExpr(node.Tag) || node.Body == nil {
					return true
				}
				for _, stmt := range node.Body.List {
					cc, ok := stmt.(*ast.CaseClause)
					if !ok {
						continue
					}
					for _, expr := range cc.List {
						if v, ok := unquoteStringLit(expr); ok {
							record(v)
						}
					}
				}
			}
			return true
		})
	}
	slices.Sort(out)
	return out
}

// ParseTopLevelHelpCommands parses top-level `thinmint --help` output and
// returns the sorted unique command names advertised on `thinmint <cmd> ...`
// usage lines.
func ParseTopLevelHelpCommands(helpText string) []string {
	seen := map[string]bool{}
	var out []string
	for _, rawLine := range strings.Split(helpText, "\n") {
		line := strings.TrimSpace(rawLine)
		if !strings.HasPrefix(line, "thinmint ") {
			continue
		}
		toks := strings.Fields(line)
		if len(toks) < 2 || !identTokenRe.MatchString(toks[1]) {
			continue
		}
		if !seen[toks[1]] {
			seen[toks[1]] = true
			out = append(out, toks[1])
		}
	}
	slices.Sort(out)
	return out
}

// CheckCommandSurfaceParity independently verifies the closed command set
// across four sources: the independent contract (expected), internal/cli's
// Commands table (specCmds), main.go's AST dispatch (mainCmds), and the built
// binary's top-level `thinmint --help` output (helpCmds).
func CheckCommandSurfaceParity(expected, specCmds, mainCmds, helpCmds []string) []string {
	var errs []string
	expSet := map[string]bool{}
	for _, c := range expected {
		expSet[c] = true
	}
	specSet := map[string]bool{}
	for _, c := range specCmds {
		specSet[c] = true
		if removedCommands[c] {
			errs = append(errs, fmt.Sprintf("removed command %q present in cli.Commands", c))
		} else if !expSet[c] {
			errs = append(errs, fmt.Sprintf("uncontracted command %q present in cli.Commands (not in ExpectedCommands)", c))
		}
	}
	for _, c := range expected {
		if !specSet[c] {
			errs = append(errs, fmt.Sprintf("contracted command %q missing from cli.Commands", c))
		}
	}

	for _, c := range mainCmds {
		if removedCommands[c] {
			errs = append(errs, fmt.Sprintf("removed command %q dispatched in main.go", c))
		} else if !expSet[c] {
			errs = append(errs, fmt.Sprintf("undocumented command %q dispatched in main.go", c))
		}
	}

	helpSet := map[string]bool{}
	for _, c := range helpCmds {
		helpSet[c] = true
		if removedCommands[c] {
			errs = append(errs, fmt.Sprintf("removed command %q advertised in thinmint --help", c))
		} else if !expSet[c] {
			errs = append(errs, fmt.Sprintf("uncontracted command %q advertised in thinmint --help", c))
		}
	}
	for _, c := range expected {
		if !helpSet[c] {
			errs = append(errs, fmt.Sprintf("contracted command %q missing from thinmint --help", c))
		}
	}
	return errs
}
