package graph

import "strings"

type catchScope uint8

const (
	catchNarrow    catchScope = iota // specific or unresolved handler -> unknown
	catchAssertion                   // proven assertion-compatible only (not arbitrary explicit throws)
	catchAll                         // proven catch-all (catches both assertion and explicit throws)
)

func catchScopeVariant(s catchScope) string {
	switch s {
	case catchAll:
		return "all"
	case catchAssertion:
		return "assertion"
	default:
		return "unknown"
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
		builtin, _, ok := b.pythonBuiltinIdentity(n)
		if !ok {
			return catchNarrow
		}
		switch builtin {
		case "Exception", "BaseException":
			return catchAll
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

func jvmCatchTypeScope(raw string) catchScope {
	switch cleanCatchType(raw) {
	case "Throwable", "java.lang.Throwable":
		return catchAll
	case "Error", "java.lang.Error",
		"AssertionError", "java.lang.AssertionError",
		"AssertionFailedError", "org.opentest4j.AssertionFailedError", "junit.framework.AssertionFailedError",
		"ComparisonFailure", "org.junit.ComparisonFailure":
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
			for _, typ := range children(sub) {
				if sc := jvmCatchTypeScope(b.text(typ)); sc > best {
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
			if sc := jvmCatchTypeScope(b.text(ch)); sc > best {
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
	typ := strings.TrimPrefix(cleanCatchType(b.text(field(decl, "type"))), "global::")
	switch typ {
	case "Exception", "System.Exception", "SystemException", "System.SystemException":
		return param, catchAll
	case "AssertionException", "NUnit.Framework.AssertionException",
		"AssertFailedException", "Microsoft.VisualStudio.TestTools.UnitTesting.AssertFailedException",
		"XunitException", "Xunit.Sdk.XunitException",
		"ShouldAssertException", "Shouldly.ShouldAssertException":
		return param, catchAssertion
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
	best := catchNarrow
	for _, item := range children(excs) {
		typ := strings.TrimPrefix(cleanCatchType(b.text(item)), "::")
		switch typ {
		case "Exception":
			if catchAll > best {
				best = catchAll
			}
		case "Minitest::Assertion", "RSpec::Expectations::ExpectationNotMetError":
			if catchAssertion > best {
				best = catchAssertion
			}
		}
	}
	return param, best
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
	best := catchNarrow
	for _, item := range children(typeList) {
		typ := strings.TrimPrefix(cleanCatchType(b.text(item)), "\\")
		switch typ {
		case "Throwable", "Exception":
			if catchAll > best {
				best = catchAll
			}
		case "Error", "AssertionError",
			"PHPUnit\\Framework\\AssertionFailedError",
			"PHPUnit\\Framework\\ExpectationFailedException":
			if catchAssertion > best {
				best = catchAssertion
			}
		}
	}
	return param, best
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
