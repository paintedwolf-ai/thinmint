package graph

import "strings"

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

func inspectCatch(b *builder, c *node) (param string, scope catchScope) {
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

func pythonRaiseIsExceptionSubclass(b *builder, expr *node) bool {
	if expr == nil {
		return false
	}
	typeNode := expr
	if kind(expr) == "call" {
		typeNode = field(expr, "function")
	}
	builtin, _, ok := (pythonExpectedFailure{b}).pythonBuiltinIdentity(typeNode)
	if !ok {
		return false
	}
	if builtin == "Exception" {
		return true
	}
	return isKnownNarrowPythonBuiltin(builtin) && builtin != "SystemExit" && builtin != "KeyboardInterrupt" && builtin != "GeneratorExit"
}

func raiseEventVariant(b *builder, n *node) string {
	if n.NamedChildCount() == 0 {
		return "rethrow"
	}
	if b.lang == "py" && pythonRaiseIsExceptionSubclass(b, n.NamedChild(0)) {
		return "exception"
	}
	return ""
}

func lowerAssertStatement(b *builder, n *node, add func(event)) {
	addThrow := func(ev event) {
		if ev.op == "check" {
			ev.throws = true
		}
		add(ev)
	}
	if chain, ok := b.comparisonChain(n.NamedChild(0)); ok {
		addThrow(chain)
		return
	}
	b.predicates(n.NamedChild(0), false, addThrow)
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
