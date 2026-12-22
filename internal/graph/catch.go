package graph

import (
	"strconv"
	"strings"
)

type catchScope uint8

const (
	catchNarrow    catchScope = iota // narrow, framework-specific, or unresolved handler -> unknown
	catchAssertion                   // proven language-standard assertion handler (Python builtin AssertionError, unshadowed JVM Error/AssertionError)
	catchException                   // proven standard Exception handler (catches assertions and proven Exception throws, not non-Exception roots or unresolved throws)
	catchAll                         // guaranteed language root catch-all (catches every throwable value)
)

type throwKind uint8

const (
	throwUnknown   throwKind = iota // explicit throw whose compatibility with non-root handlers is unproven
	throwException                  // explicit throw proven to be a standard Exception subclass
	throwAssertion                  // assertion-synthesized throw
	throwRethrow                    // bare rethrow of the enclosing handler's active exception
)

func catchScopeVariant(s catchScope) string {
	switch s {
	case catchAll:
		return "all"
	case catchException:
		return "exception"
	case catchAssertion:
		return "assertion"
	default:
		return "unknown"
	}
}

func parseCatchScope(variant string) catchScope {
	switch variant {
	case "all":
		return catchAll
	case "exception":
		return catchException
	case "assertion":
		return catchAssertion
	default:
		return catchNarrow
	}
}

func (b *builder) inspectCatch(c *node) (param string, scope catchScope) {
	if b.adapter.catchClause != nil {
		return b.adapter.catchClause(b, c)
	}
	if p := field(c, "parameter"); p != nil {
		param = b.text(p)
	}
	return param, catchAll
}

func cleanCatchType(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimSuffix(s, "?")
	s = strings.TrimSpace(strings.TrimRight(s, "&*"))
	return s
}

func (pe pythonExpectedFailure) pythonRaiseBuiltin(expr *node) (string, bool) {
	if expr == nil {
		return "", false
	}
	typeNode := expr
	if kind(expr) == "call" {
		typeNode = field(expr, "function")
	}
	builtin, _, ok := pe.pythonBuiltinIdentity(typeNode)
	return builtin, ok
}

func (b *builder) pythonRaiseIsExceptionSubclass(expr *node) bool {
	builtin, ok := (pythonExpectedFailure{b}).pythonRaiseBuiltin(expr)
	if !ok {
		return false
	}
	if builtin == "Exception" {
		return true
	}
	return isKnownNarrowPythonBuiltin(builtin) && builtin != "SystemExit" && builtin != "KeyboardInterrupt" && builtin != "GeneratorExit"
}

func pythonCatchClause(b *builder, c *node) (string, catchScope) {
	if c.NamedChildCount() <= 1 {
		return "", catchAll
	}
	first := c.NamedChild(0)
	var param string
	typeNode := first
	if kind(first) == "as_pattern" && first.NamedChildCount() >= 2 {
		typeNode = first.NamedChild(0)
		param = b.text(first.NamedChild(1))
	}
	classify := func(n *node) catchScope {
		builtin, _, ok := (pythonExpectedFailure{b}).pythonBuiltinIdentity(n)
		if !ok {
			return catchNarrow
		}
		switch builtin {
		case "BaseException":
			return catchAll
		case "Exception":
			return catchException
		case "AssertionError":
			return catchAssertion
		}
		return catchNarrow
	}
	if kind(typeNode) == "tuple" {
		best := catchNarrow
		for _, item := range children(typeNode) {
			if sc := classify(item); sc > best {
				best = sc
			}
		}
		return param, best
	}
	return param, classify(typeNode)
}

func jvmCatchTypeScope(resolved string) catchScope {
	switch resolved {
	case "Throwable", "java.lang.Throwable", "kotlin.Throwable":
		return catchAll
	case "Error", "java.lang.Error", "kotlin.Error",
		"AssertionError", "java.lang.AssertionError", "kotlin.AssertionError":
		return catchAssertion
	}
	return catchNarrow
}

func javaCatchClause(b *builder, c *node) (string, catchScope) {
	var param string
	for _, ch := range children(c) {
		if kind(ch) != "catch_formal_parameter" {
			continue
		}
		if name := field(ch, "name"); name != nil {
			param = b.text(name)
		}
		best := catchNarrow
		for _, sub := range children(ch) {
			if kind(sub) != "catch_type" {
				continue
			}
			for _, typNode := range children(sub) {
				typ := cleanCatchType(b.text(typNode))
				if !strings.Contains(typ, ".") && b.javaImports != nil {
					if b.javaImports.localTypes[typ] {
						continue
					}
					if fqn, ok := b.javaImports.types[typ]; ok {
						typ = fqn
					}
				}
				if sc := jvmCatchTypeScope(typ); sc > best {
					best = sc
				}
			}
		}
		return param, best
	}
	return param, catchNarrow
}

func kotlinCatchClause(b *builder, c *node) (string, catchScope) {
	var param string
	best := catchNarrow
	for _, ch := range children(c) {
		switch kind(ch) {
		case "identifier":
			if param == "" {
				param = b.text(ch)
			}
		case "type", "user_type", "nullable_type":
			typ := cleanCatchType(b.text(ch))
			if !strings.Contains(typ, ".") && b.kotlinImports != nil {
				if b.kotlinImports.localTypes[typ] {
					continue
				}
				if ki, ok := b.kotlinImports.imports[typ]; ok && ki.owner != "" && ki.member != "" {
					typ = ki.owner + "." + ki.member
				}
			}
			if sc := jvmCatchTypeScope(typ); sc > best {
				best = sc
			}
		}
	}
	return param, best
}

func csharpCatchClause(b *builder, c *node) (string, catchScope) {
	var decl *node
	hasFilter := false
	for _, ch := range children(c) {
		switch kind(ch) {
		case "catch_declaration":
			decl = ch
		case "catch_filter_clause":
			hasFilter = true
		}
	}
	if decl == nil {
		if hasFilter {
			return "", catchNarrow
		}
		return "", catchAll
	}
	var param string
	if name := field(decl, "name"); name != nil {
		param = b.text(name)
	}
	if hasFilter {
		return param, catchNarrow
	}
	raw := cleanCatchType(b.text(field(decl, "type")))
	if raw == "global::System.Exception" {
		return param, catchAll
	}
	imp := b.csharpImports
	if raw == "System.Exception" {
		if imp != nil {
			if _, aliased := imp.aliases["System"]; aliased || imp.localTypes["System"] {
				return param, catchNarrow
			}
		}
		return param, catchAll
	}
	if raw == "Exception" && imp != nil {
		if alias, ok := imp.aliases["Exception"]; ok {
			if strings.TrimPrefix(alias, "global::") == "System.Exception" {
				return param, catchAll
			}
			return param, catchNarrow
		}
		if imp.localTypes["Exception"] {
			return param, catchNarrow
		}
		if imp.hasNamespace("System") {
			return param, catchAll
		}
	}
	return param, catchNarrow
}

func rubyCatchClause(b *builder, c *node) (string, catchScope) {
	var param string
	if v := field(c, "variable"); v != nil && v.NamedChildCount() > 0 {
		param = b.text(v.NamedChild(0))
	}
	excs := field(c, "exceptions")
	if excs == nil {
		// Bare rescue catches StandardError, not Minitest::Assertion or RSpec::Expectations::ExpectationNotMetError.
		return param, catchNarrow
	}
	for _, item := range children(excs) {
		if cleanCatchType(b.text(item)) == "::Exception" {
			return param, catchAll
		}
	}
	return param, catchNarrow
}

func phpCatchClause(b *builder, c *node) (string, catchScope) {
	var param string
	if name := field(c, "name"); name != nil {
		param = b.text(name)
	}
	typeList := field(c, "type")
	if typeList == nil {
		return param, catchNarrow
	}
	imp := b.phpImports
	for _, item := range children(typeList) {
		raw := cleanCatchType(b.text(item))
		if raw == `\Throwable` {
			return param, catchAll
		}
		if raw == "Throwable" && imp != nil {
			if fqn, ok := imp.types["Throwable"]; ok {
				if strings.TrimPrefix(fqn, `\`) == "Throwable" {
					return param, catchAll
				}
				continue
			}
			if imp.ns == "" && !imp.localTypes["Throwable"] {
				return param, catchAll
			}
		}
	}
	return param, catchNarrow
}

func swiftCatchClause(b *builder, c *node) (string, catchScope) {
	for _, ch := range children(c) {
		if kind(ch) == "where_clause" {
			return "", catchNarrow
		}
	}
	errPat := field(c, "error")
	if errPat == nil {
		return "", catchAll
	}
	txt := strings.TrimSpace(b.text(errPat))
	if txt == "_" {
		return "", catchAll
	}
	if name, ok := strings.CutPrefix(txt, "let "); ok {
		name = strings.TrimSpace(name)
		if !strings.ContainsAny(name, ".(: ") {
			return name, catchAll
		}
	}
	if !strings.ContainsAny(txt, ".(: ") {
		return txt, catchAll
	}
	return "", catchNarrow
}

func cppCatchClause(b *builder, c *node) (string, catchScope) {
	params := field(c, "parameters")
	if params == nil {
		return "", catchNarrow
	}
	if strings.TrimSpace(strings.Trim(strings.TrimSpace(b.text(params)), "()")) == "..." {
		return "", catchAll
	}
	for _, ch := range children(params) {
		if kind(ch) == "variadic_parameter_declaration" {
			return "", catchAll
		}
	}
	return "", catchNarrow
}

type catchClause struct {
	at     Span
	scope  catchScope
	caught *Value
	body   []instruction
	region *Region
}

type clauseMatchKind uint8

const (
	clauseNo clauseMatchKind = iota
	clauseUncertain
	clauseDefinite
)

func matchCatchClause(scope catchScope, kind throwKind) clauseMatchKind {
	switch scope {
	case catchAll:
		return clauseDefinite
	case catchException:
		if kind == throwAssertion || kind == throwException {
			return clauseDefinite
		}
		return clauseUncertain
	case catchAssertion:
		if kind == throwAssertion {
			return clauseDefinite
		}
		return clauseUncertain
	default:
		return clauseUncertain
	}
}

func pythonBuiltinMaySubtype(sub, sup string) bool {
	if sub == sup {
		return true
	}
	switch sup {
	case "BaseException":
		return true
	case "Exception":
		return sub != "SystemExit" && sub != "KeyboardInterrupt" && sub != "GeneratorExit"
	case "ArithmeticError":
		return sub == "ZeroDivisionError" || sub == "OverflowError" || sub == "FloatingPointError"
	case "LookupError":
		return sub == "IndexError" || sub == "KeyError"
	case "OSError":
		return sub == "FileNotFoundError" || sub == "PermissionError" || sub == "IsADirectoryError" || sub == "FileExistsError" || sub == "TimeoutError" || sub == "ConnectionError"
	case "ValueError":
		return sub == "UnicodeError"
	case "ImportError":
		return sub == "ModuleNotFoundError"
	case "RuntimeError":
		return sub == "NotImplementedError" || sub == "RecursionError"
	}
	return false
}

// matchExpectedFailure compares the unified expected-failure contract for a
// Python expected_failure block against an explicit throw. Warning managers do
// not catch exceptions; unresolved, shadowed, or filtered contracts return
// clauseUncertain.
func matchExpectedFailure(variant string, expectedFailures []string, thrownBuiltin string, kind throwKind) clauseMatchKind {
	if variant == "warning" {
		return clauseNo
	}
	if variant == "root_failure" {
		if kind == throwException || kind == throwAssertion {
			return clauseDefinite
		}
		return clauseUncertain
	}
	if variant == "unknown_failure" || len(expectedFailures) == 0 {
		return clauseUncertain
	}
	uncertain := false
	for _, ef := range expectedFailures {
		expectedType, ok := strings.CutPrefix(ef, "py:builtin:")
		if !ok || expectedType == "" {
			uncertain = true
			continue
		}
		if expectedType == "AssertionError" && kind == throwAssertion {
			return clauseDefinite
		}
		if thrownBuiltin != "" && isKnownNarrowPythonBuiltin(expectedType) && isKnownNarrowPythonBuiltin(thrownBuiltin) {
			if expectedType == thrownBuiltin {
				return clauseDefinite
			}
			if pythonBuiltinMaySubtype(thrownBuiltin, expectedType) {
				uncertain = true
			}
			continue
		}
		uncertain = true
	}
	if uncertain {
		return clauseUncertain
	}
	return clauseNo
}

func hasThrowsCheckWithArgs(steps []instruction) bool {
	for _, s := range steps {
		if s.op == "check" && s.check != nil && s.check.Kind == "throws" && len(s.check.Operands) > 0 {
			return true
		}
	}
	return false
}

func parseNumericNonZero(raw string) (bool, bool) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "_", "")
	if iv, err := strconv.ParseInt(s, 0, 64); err == nil {
		return iv != 0, true
	}
	if fv, err := strconv.ParseFloat(s, 64); err == nil {
		return fv != 0, true
	}
	return false, false
}

// guardValue evaluates a constant condition value under the surface language's
// truthiness semantics, returning (false, false) when the coercion is unknown.
func guardValue(lang string, v *Value) (bool, bool) {
	if v == nil || v.Unknown {
		return false, false
	}
	if v.Kind == "expression" && (v.Name == "!" || v.Name == "not") && len(v.Args) == 1 {
		if inner, ok := guardValue(lang, v.Args[0]); ok {
			return !inner, true
		}
		return false, false
	}
	if v.Kind == "bool" {
		return strings.EqualFold(v.Raw, "true"), true
	}
	switch lang {
	case "rb":
		switch v.Kind {
		case "null":
			return false, true
		case "number", "text":
			// In Ruby only false and nil are falsy; 0, 0.0, and "" are truthy.
			return true, true
		default:
			return false, false
		}
	case "php":
		switch v.Kind {
		case "null":
			return false, true
		case "number":
			return parseNumericNonZero(v.Raw)
		case "text":
			// In PHP both "" and "0" are falsy.
			s, ok := v.StringValue()
			return s != "" && s != "0", ok
		default:
			return false, false
		}
	case "py", "js", "ts", "tsx":
		switch v.Kind {
		case "null":
			return false, true
		case "number":
			return parseNumericNonZero(v.Raw)
		case "text":
			s, ok := v.StringValue()
			return s != "", ok
		default:
			return false, false
		}
	case "cpp":
		switch v.Kind {
		case "null":
			return false, true
		case "number":
			return parseNumericNonZero(v.Raw)
		default:
			return false, false
		}
	default:
		// Statically typed languages without modeled non-boolean truthiness stay unknown.
		return false, false
	}
}

// hasMayThrowOp reports whether any executed operation in ops is not proven
// non-throwing (it has failure exits, is unresolved/unknown, or lacks a complete summary).
func hasMayThrowOp(ops []*Operation) bool {
	for _, op := range ops {
		if op == nil || op.Total {
			continue
		}
		if len(op.FailureExits) > 0 || op.Unknown || op.Summary == nil {
			return true
		}
		if !op.Summary.Complete && len(op.Summary.Effects) > 0 {
			return true
		}
	}
	return false
}

func (fc frameControlFlow) lowerTryClauses(e event) []catchClause {
	f := fc.f
	var clauses []catchClause
	recordedNarrow := false
	for _, cl := range e.other {
		var caught *Value
		if cl.expr != "" {
			caught = f.add(&Value{Span: cl.at, Kind: "caught", Raw: cl.expr})
		}
		scope := parseCatchScope(cl.variant)
		if scope == catchNarrow && !recordedNarrow {
			f.test.constructUnknown("narrow exception handler", e.at)
			recordedNarrow = true
		}
		clauses = append(clauses, catchClause{
			at:     cl.at,
			scope:  scope,
			caught: caught,
			body:   fc.branch(cl.body, nil, cl.expr, caught).steps,
		})
	}
	return clauses
}

func (w *walker) enterCatchClause(cl catchClause, branch route, tryAt Span, catch bool) []route {
	sentinelMsg, isSentinel := sentinelErrorMessage(branch.thrown)
	markCaughtThrow(&branch, tryAt)
	if cl.region != nil {
		branch.Regions = append(branch.Regions, cl.region)
	}
	prevKind, prevThrown, prevBuiltin, prevCheck := branch.activeThrowKind, branch.activeThrown, branch.activeThrownBuiltin, branch.activeThrowCheck
	branch.activeThrowKind = branch.thrownKind
	branch.activeThrown = branch.thrown
	branch.activeThrownBuiltin = branch.thrownBuiltin
	branch.activeThrowCheck = branch.thrownCheck
	branch.exit = ""
	branch.thrownKind = throwUnknown
	branch.thrown = nil
	branch.thrownBuiltin = ""
	branch.thrownCheck = nil
	before := len(branch.Checks)
	branches := w.execute(cl.body, []route{branch}, catch)
	for k := range branches {
		branches[k].activeThrowKind = prevKind
		branches[k].activeThrown = prevThrown
		branches[k].activeThrownBuiltin = prevBuiltin
		branches[k].activeThrowCheck = prevCheck
	}
	if isSentinel && cl.caught != nil {
		for k := range branches {
			if sentinelRefuted(branches[k].Checks[before:], cl.caught, sentinelMsg) {
				branches[k].failed = true
				branches[k].Exits = append(branches[k].Exits, &Exit{Kind: "fail", Span: tryAt})
			}
		}
	}
	return branches
}

func (w *walker) executeTry(i instruction, r route, catch bool) []route {
	if i.region != nil {
		r.Regions = append(r.Regions, i.region)
	}
	canCatchAssertion := false
	for _, cl := range i.clauses {
		if cl.scope >= catchAssertion {
			canCatchAssertion = true
			break
		}
	}
	prevForkCall := w.forkCallThrows
	if len(i.clauses) > 0 {
		w.forkCallThrows = true
	}
	bodyRoutes := w.execute(i.body, []route{r}, canCatchAssertion || catch)
	w.forkCallThrows = prevForkCall

	var out []route
	for _, branch := range bodyRoutes {
		var branches []route
		switch {
		case branch.exit == "throw" && len(i.clauses) > 0:
			definitelyCaught := false
			for _, cl := range i.clauses {
				switch matchCatchClause(cl.scope, branch.thrownKind) {
				case clauseDefinite:
					branches = append(branches, w.enterCatchClause(cl, branch, i.at, catch)...)
					definitelyCaught = true
				case clauseUncertain:
					// Do not fabricate a caught failure path when handler compatibility is unproven.
					// Mark uncertainty on branch so both uncaught and any later definite handler stay uncertain.
					branch.Unknown = true
					branch.Construct = true
				}
				if definitelyCaught {
					break
				}
			}
			if !definitelyCaught {
				branches = append(branches, branch)
			}
		case branch.exit == "call_throw" && len(i.clauses) > 0:
			definitelyCaught := false
			for _, cl := range i.clauses {
				switch matchCatchClause(cl.scope, throwException) {
				case clauseDefinite:
					hb := branch
					hb.exit = ""
					if cl.region != nil {
						hb.Regions = append(hb.Regions, cl.region)
					}
					branches = append(branches, w.execute(cl.body, []route{hb}, catch)...)
					definitelyCaught = true
				case clauseUncertain:
					branch.Unknown = true
					branch.Construct = true
					if hb, ok := w.fork(branch); ok {
						hb.exit = ""
						if cl.region != nil {
							hb.Regions = append(hb.Regions, cl.region)
						}
						branches = append(branches, w.execute(cl.body, []route{hb}, catch)...)
					}
				}
				if definitelyCaught {
					break
				}
			}
			if !definitelyCaught {
				// Preserve unmatched call_throw through cleanup (finally) and any outer handler.
				branches = append(branches, branch)
			}
		default:
			branches = []route{branch}
		}
		for _, b := range branches {
			if i.cleanupRegion != nil {
				b.Regions = append(b.Regions, i.cleanupRegion)
			}
			out = append(out, w.finish(i.cleanup, b, catch)...)
		}
	}
	return out
}
