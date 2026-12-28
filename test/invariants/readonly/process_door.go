package readonly

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/snib/arch"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

var processExecTargets = []invariants.Identity{
	{Pkg: "os/exec", Name: "Command"},
	{Pkg: "os/exec", Name: "CommandContext"},
	{Pkg: "syscall", Name: "Exec"},
	{Pkg: "syscall", Name: "ForkExec"},
	{Pkg: "syscall", Name: "StartProcess"},
	{Pkg: "os", Name: "StartProcess"},
}

// forbiddenCmdMutatedFields are the os/exec.Cmd fields whose mutation outside
// gitCommand would bypass the fixed executable, hardened Git flags, restricted
// environment, or working directory even when the *exec.Cmd came from gitCommand.
// I/O plumbing fields (Stderr, Stdout, Stdin) remain legal for callers such as
// listingLimits.output.
var forbiddenCmdMutatedFields = map[string]bool{
	"Path": true,
	"Args": true,
	"Env":  true,
	"Dir":  true,
}

var allowedReadOnlyGitSubcommands = map[string]bool{
	"rev-parse": true,
	"ls-files":  true,
	"ls-tree":   true,
	"cat-file":  true,
}

var forbiddenGitFlags = map[string]bool{
	"--textconv":    true,
	"--filters":     true,
	"--ext-diff":    true,
	"--upload-pack": true,
	"-c":            true,
}

func isForbiddenGitFlag(flag string) bool {
	return forbiddenGitFlags[flag] || strings.HasPrefix(flag, "--textconv=") || strings.HasPrefix(flag, "--upload-pack=")
}

func isGitOptionSeparator(arg string) bool {
	return arg == "--" || arg == "--end-of-options"
}

func enclosingFuncBody(file *ast.File, pos token.Pos) *ast.BlockStmt {
	var body *ast.BlockStmt
	ast.Inspect(file, func(n ast.Node) bool {
		switch fn := n.(type) {
		case *ast.FuncDecl:
			if fn.Body != nil && pos >= fn.Body.Pos() && pos <= fn.Body.End() {
				body = fn.Body
			}
		case *ast.FuncLit:
			if fn.Body != nil && pos >= fn.Body.Pos() && pos <= fn.Body.End() {
				body = fn.Body
			}
		}
		return true
	})
	return body
}

// checkGitFlagExprs inspects a sequence of Git argument expressions for
// forbidden constant option flags prior to a "--" or "--end-of-options"
// separator, preserving dynamic data and legal operands after a separator.
func checkGitFlagExprs(
	exprs []ast.Expr,
	afterSeparator *bool,
	constStr func(ast.Expr) (string, bool),
	reportFlag func(pos token.Pos, flag string),
) {
	for _, expr := range exprs {
		flag, ok := constStr(expr)
		if !ok {
			continue
		}
		if *afterSeparator {
			continue
		}
		if isGitOptionSeparator(flag) {
			*afterSeparator = true
			continue
		}
		if isForbiddenGitFlag(flag) {
			reportFlag(expr.Pos(), flag)
		}
	}
}

// checkExpandedGitArgs inspects an expanded variadic slice argument
// (inline []string{...} literal or local slice variable built via bounded
// composite literal / append statements in the enclosing block) for forbidden
// constant flags before a "--" or "--end-of-options" separator.
//
// Bounded semantics:
//   - Reassigning the local slice replaces any earlier discarded elements and
//     resets separator state.
//   - A conditional if-branch append inherits the outer separator state without
//     leaking a branch-local separator to subsequent outer statements.
//   - Nested function literals are skipped so unrelated closures cannot alter
//     the surrounding sequence by lexical proximity.
func checkExpandedGitArgs(
	tp *snib.TypedPackage,
	file *ast.File,
	call *ast.CallExpr,
	sliceExpr ast.Expr,
	afterSeparator *bool,
	constStr func(ast.Expr) (string, bool),
	reportFlag func(pos token.Pos, flag string),
) {
	sliceExpr = ast.Unparen(sliceExpr)
	if lit, ok := sliceExpr.(*ast.CompositeLit); ok {
		checkGitFlagExprs(lit.Elts, afterSeparator, constStr, reportFlag)
		return
	}
	id, ok := sliceExpr.(*ast.Ident)
	if !ok {
		return
	}
	obj := tp.Info.ObjectOf(id)
	if obj == nil {
		return
	}
	body := enclosingFuncBody(file, call.Pos())
	if body == nil {
		return
	}
	isSameObj := func(expr ast.Expr) bool {
		ident, ok := ast.Unparen(expr).(*ast.Ident)
		return ok && tp.Info.ObjectOf(ident) == obj
	}
	hasSeparator := func(exprs []ast.Expr) bool {
		for _, expr := range exprs {
			if s, ok := constStr(expr); ok && isGitOptionSeparator(s) {
				return true
			}
		}
		return false
	}
	extractAppend := func(rhs ast.Expr) ([]ast.Expr, bool) {
		callRHS, ok := ast.Unparen(rhs).(*ast.CallExpr)
		if !ok || len(callRHS.Args) < 2 || !isSameObj(callRHS.Args[0]) {
			return nil, false
		}
		fn, ok := ast.Unparen(callRHS.Fun).(*ast.Ident)
		if !ok {
			return nil, false
		}
		b, ok := tp.Info.Uses[fn].(*types.Builtin)
		if !ok || b.Name() != "append" {
			return nil, false
		}
		return callRHS.Args[1:], true
	}

	var current []ast.Expr
	var branchGroups [][]ast.Expr
	reset := func(elts []ast.Expr) {
		current = append([]ast.Expr(nil), elts...)
		branchGroups = nil
	}
	applyAssign := func(lhs, rhs ast.Expr, conditional bool) {
		if !isSameObj(lhs) {
			return
		}
		if elts, ok := extractAppend(rhs); ok {
			if conditional {
				branchGroups = append(branchGroups, elts)
			} else {
				current = append(current, elts...)
			}
			return
		}
		if lit, ok := ast.Unparen(rhs).(*ast.CompositeLit); ok {
			if !conditional {
				reset(lit.Elts)
			} else {
				branchGroups = append(branchGroups, lit.Elts)
			}
			return
		}
		if !conditional {
			reset(nil)
		}
	}
	var walkBlock func(stmts []ast.Stmt, conditional bool)
	walkBlock = func(stmts []ast.Stmt, conditional bool) {
		for _, stmt := range stmts {
			if stmt.Pos() >= call.Pos() {
				break
			}
			switch s := stmt.(type) {
			case *ast.AssignStmt:
				for i, lhs := range s.Lhs {
					if i < len(s.Rhs) {
						applyAssign(lhs, s.Rhs[i], conditional)
					}
				}
			case *ast.DeclStmt:
				gd, ok := s.Decl.(*ast.GenDecl)
				if !ok || gd.Tok != token.VAR {
					continue
				}
				for _, spec := range gd.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for i, name := range vs.Names {
						if tp.Info.Defs[name] != obj {
							continue
						}
						if i < len(vs.Values) {
							applyAssign(name, vs.Values[i], conditional)
						} else if !conditional {
							reset(nil)
						}
					}
				}
			case *ast.IfStmt:
				if s.Body != nil {
					walkBlock(s.Body.List, true)
				}
				switch e := s.Else.(type) {
				case *ast.BlockStmt:
					walkBlock(e.List, true)
				case *ast.IfStmt:
					walkBlock([]ast.Stmt{e}, true)
				}
			}
		}
	}
	walkBlock(body.List, false)

	// Evaluate the outer sequence first, then each conditional branch starting
	// from the outer separator state so a branch-local separator never leaks
	// into later outer appends.
	outerSep := *afterSeparator
	checkGitFlagExprs(current, &outerSep, constStr, reportFlag)
	for _, group := range branchGroups {
		branchSep := *afterSeparator || hasSeparator(current)
		checkGitFlagExprs(group, &branchSep, constStr, reportFlag)
	}
	*afterSeparator = outerSep
}

func isExecCmdType(t types.Type, allowPointer bool) bool {
	if t == nil {
		return false
	}
	u := types.Unalias(t)
	if allowPointer {
		if ptr, ok := u.(*types.Pointer); ok {
			u = types.Unalias(ptr.Elem())
		}
	}
	named, ok := u.(*types.Named)
	if !ok || named.Obj() == nil || named.Obj().Pkg() == nil {
		return false
	}
	return named.Obj().Pkg().Path() == "os/exec" && named.Obj().Name() == "Cmd"
}

// forwardsParameters requires the checked verb and argument slice to be
// forwarded in order. A same-named local is a different object.
func forwardsParameters(info *types.Info, file *ast.File, call *ast.CallExpr) bool {
	if len(call.Args) != 2 || !call.Ellipsis.IsValid() {
		return false
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || call.Pos() < fn.Pos() || call.End() > fn.End() {
			continue
		}
		// Object identity survives assignment. Require the call to be the
		// first operation so neither parameter can change or escape first.
		first, ok := fn.Body.List[0].(*ast.AssignStmt)
		if !ok || len(first.Rhs) != 1 || ast.Unparen(first.Rhs[0]).Pos() != call.Pos() {
			return false
		}
		for _, target := range first.Lhs {
			if _, ok := target.(*ast.Ident); !ok {
				return false
			}
		}
		sig, ok := info.TypeOf(fn.Name).(*types.Signature)
		if !ok || sig.Params().Len() != len(call.Args) {
			return false
		}
		for i, arg := range call.Args {
			id, ok := ast.Unparen(arg).(*ast.Ident)
			if !ok || info.ObjectOf(id) != sig.Params().At(i) {
				return false
			}
		}
		return true
	}
	return false
}

// checkDirectCmdConstructionAndMutation rejects direct os/exec.Cmd construction
// (composite literals, new(exec.Cmd), zero-value var declarations, including
// through type aliases) everywhere in production code, and rejects direct
// selector assignments to Cmd.{Path,Args,Env,Dir} outside gitCommand.
//
// Scope limitation: this check inspects direct constructions and direct field
// assignments rather than full inter-procedural dataflow (for example, mutating
// the backing array of Cmd.Args or Cmd.Env via an aliased slice variable or
// reflection is outside static AST/type checking and remains backed by
// inert_repository_test.go).
//
// Note: arch.ConstructionBoundary requires at least one active owner and flags
// unused owners as stale_exemption; because gitCommand constructs *exec.Cmd via
// exec.Command("git", ...) rather than a direct Cmd literal, direct construction
// is forbidden everywhere while arch.ExclusiveOwner enforces processExecTargets
// ownership and build-context / unexamined-file coverage.
func checkDirectCmdConstructionAndMutation(r *invariants.Run, tp *snib.TypedPackage, f *snib.GoFile, syn *ast.File, door *ast.FuncDecl, reportOnce func(*snib.GoFile, token.Pos, invariants.ID, string, ...any)) {
	inDoor := func(pos token.Pos) bool {
		return door != nil && pos >= door.Pos() && pos <= door.End()
	}

	ast.Inspect(syn, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.ImportSpec:
			return false
		case *ast.CompositeLit:
			if isExecCmdType(tp.Info.TypeOf(node), false) || (node.Type == nil && isExecCmdType(tp.Info.TypeOf(node), true)) {
				site := f.Site(node.Pos())
				reportOnce(f, node.Pos(), invariants.ID{Call: "cmd_boundary", Finding: "construction", Key: site + ":os/exec.Cmd"}, "direct construction of os/exec.Cmd outside exec.Command")
			}
		case *ast.CallExpr:
			if id, ok := ast.Unparen(node.Fun).(*ast.Ident); ok && len(node.Args) == 1 {
				if b, ok := tp.Info.Uses[id].(*types.Builtin); ok && b.Name() == "new" {
					if tv := tp.Info.Types[node.Args[0]]; tv.IsType() && isExecCmdType(tv.Type, false) {
						site := f.Site(node.Pos())
						reportOnce(f, node.Pos(), invariants.ID{Call: "cmd_boundary", Finding: "construction", Key: site + ":os/exec.Cmd"}, "direct new(os/exec.Cmd) outside exec.Command")
					}
				}
			}
		case *ast.GenDecl:
			if node.Tok != token.VAR {
				return true
			}
			for _, spec := range node.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok || len(vs.Values) > 0 {
					continue
				}
				for _, name := range vs.Names {
					obj := tp.Info.Defs[name]
					if obj != nil && isExecCmdType(obj.Type(), false) {
						site := f.Site(name.Pos())
						reportOnce(f, name.Pos(), invariants.ID{Call: "cmd_boundary", Finding: "construction", Key: site + ":os/exec.Cmd"}, "direct zero-value os/exec.Cmd declaration outside exec.Command")
					}
				}
			}
		case *ast.AssignStmt:
			if inDoor(node.Pos()) {
				return true
			}
			for _, lhs := range node.Lhs {
				sel, ok := ast.Unparen(lhs).(*ast.SelectorExpr)
				if !ok || !forbiddenCmdMutatedFields[sel.Sel.Name] {
					continue
				}
				if isExecCmdType(tp.Info.TypeOf(sel.X), true) {
					site := f.Site(sel.Pos())
					reportOnce(f, sel.Pos(), invariants.ID{Call: "cmd_boundary", Finding: "cmd_mutation", Key: site + ":Cmd." + sel.Sel.Name}, "mutating os/exec.Cmd.%s outside gitCommand", sel.Sel.Name)
				}
			}
		}
		return true
	})
}

func checkProcessesGoThroughGitDoor(r *invariants.Run) {
	enginePkg := r.Go().Pkg("internal/engine")
	door := r.FuncDecl("internal/engine", "gitCommand")

	// Enforce process-execution ownership across all Layout.Contexts
	// and fail closed on any unexamined production file.
	arch.ExclusiveOwner(r, "git_door_exec", productionScope, processExecTargets,
		arch.Func(invariants.Identity{Pkg: enginePkg, Name: "gitCommand"}, "permanent: gitCommand starts Git with a restricted environment and fixed executable."),
	)

	targets := append(
		append([]invariants.Identity(nil), processExecTargets...),
		invariants.Identity{Pkg: enginePkg, Name: "git"},
		invariants.Identity{Pkg: enginePkg, Name: "gitCommand"},
	)
	targetSet := make(map[invariants.Identity]bool, len(targets))
	for _, t := range targets {
		targetSet[t] = true
	}
	constStringInPkg := func(tp *snib.TypedPackage, expr ast.Expr) (string, bool) {
		tv, ok := tp.Info.Types[expr]
		if !ok || tv.Value == nil || tv.Value.Kind() != constant.String {
			return "", false
		}
		return constant.StringVal(tv.Value), true
	}

	seenFindings := map[string]bool{}
	reportOnce := func(f *snib.GoFile, pos token.Pos, id invariants.ID, format string, args ...any) {
		p := r.Go().Fset.Position(pos)
		k := f.Rel + ":" + strconv.Itoa(p.Line) + ":" + strconv.Itoa(p.Column) + ":" + id.Call + ":" + id.Finding + ":" + id.Key
		if seenFindings[k] {
			return
		}
		seenFindings[k] = true
		r.ReportAt(pos, id, format, args...)
	}

	// Evaluate every file in every build context (deduplicating identical findings
	// rather than skipping files after context 0) so an untagged file that resolves
	// to a different declaration or constant in another context is checked there too.
	for _, prog := range r.Corpus.Programs() {
		for _, pkgPath := range prog.Order {
			pkg := prog.Packages[pkgPath]
			for i, f := range pkg.Files {
				if f.IsTest || strings.HasPrefix(f.Rel, "test/") {
					continue
				}
				syn := pkg.Syntax()[i]
				checkDirectCmdConstructionAndMutation(r, pkg, f, syn, door, reportOnce)
				r.RefsInPackage(pkg, f, syn, func(ref invariants.Reference) {
					if !targetSet[ref.Object] {
						return
					}
					id := ref.Object
					site := f.Site(ref.Pos)
					if ref.Use != snib.RefCall {
						if id.Pkg != enginePkg && (ref.Pos < door.Pos() || ref.Pos > door.End()) {
							return
						}
						reportOnce(f, ref.Pos, invariants.ID{Call: "calls_to", Finding: "value_use", Key: site}, "call process and Git functions directly")
						return
					}
					call := ref.Node.(*ast.CallExpr)
					if id.Pkg != enginePkg {
						if call.Pos() < door.Pos() || call.End() > door.End() {
							return
						}
						if id.Pkg != "os/exec" || (id.Name != "Command" && id.Name != "CommandContext") {
							reportOnce(f, call.Pos(), invariants.ID{Call: "git_door", Finding: "wrong_exec_api", Key: site}, "gitCommand must use os/exec.Command, not %s", id)
							return
						}
						index := 0
						if id.Name == "CommandContext" {
							index = 1
						}
						arg := r.Argument(call, index)
						exe, ok := constStringInPkg(pkg, arg)
						if !ok {
							reportOnce(f, arg.Pos(), invariants.ID{Call: "string_value", Finding: "not_constant", Key: site}, "use a constant Git executable")
							return
						}
						if exe != "git" {
							reportOnce(f, arg.Pos(), invariants.ID{Call: "git_door", Finding: "non_git_executable", Key: site}, "gitCommand must execute git, got %q", exe)
						}
						return
					}

					// git forwards the subcommand checked at its callers.
					if r.Exempt(invariants.ID{Call: "git_door", Finding: "forward", Key: site + ":forward"}) {
						if id.Name != "gitCommand" || !forwardsParameters(pkg.Info, syn, call) {
							reportOnce(f, call.Pos(), invariants.ID{Call: "git_door", Finding: "invalid_forward", Key: site}, "forward the checked verb and arguments directly to gitCommand")
						}
						return
					}
					arg := r.Argument(call, 0)
					subcmd, ok := constStringInPkg(pkg, arg)
					if !ok {
						reportOnce(f, arg.Pos(), invariants.ID{Call: "string_value", Finding: "not_constant", Key: site}, "use a constant read-only Git verb")
						return
					}
					if !allowedReadOnlyGitSubcommands[subcmd] {
						reportOnce(f, arg.Pos(), invariants.ID{Call: "git_door", Finding: "disallowed_subcommand", Key: site + ":" + subcmd}, "%s subcommand %q is not in the read-only Git allowlist", id.Name, subcmd)
					}
					constStr := func(expr ast.Expr) (string, bool) { return constStringInPkg(pkg, expr) }
					reportFlag := func(pos token.Pos, flag string) {
						reportOnce(f, pos, invariants.ID{Call: "git_door", Finding: "forbidden_flag", Key: site + ":" + flag}, "%s passes forbidden Git flag %q", id.Name, flag)
					}
					afterSeparator := false
					directArgs := call.Args[1:]
					var expandedArg ast.Expr
					if call.Ellipsis.IsValid() && len(directArgs) > 0 {
						expandedArg = directArgs[len(directArgs)-1]
						directArgs = directArgs[:len(directArgs)-1]
					}
					checkGitFlagExprs(directArgs, &afterSeparator, constStr, reportFlag)
					if expandedArg != nil {
						checkExpandedGitArgs(pkg, syn, call, expandedArg, &afterSeparator, constStr, reportFlag)
					}
				})
			}
		}
	}
}
