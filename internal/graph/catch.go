package graph

import (
	"slices"
	"strings"
)

func (s source) inspectCatch(c *node) (param string, broad bool) {
	if s.adapter.catchClause != nil {
		return s.adapter.catchClause(s, c)
	}
	if p := field(c, "parameter"); p != nil {
		param = s.text(p)
	}
	return param, true
}

func catchBaseName(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "global::")
	s = strings.TrimPrefix(s, "::")
	s = strings.TrimPrefix(s, "\\")
	s = strings.TrimSuffix(s, "?")
	s = strings.TrimSpace(strings.TrimRight(s, "&*"))
	if i := strings.LastIndexAny(s, ".\\:"); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimSpace(s)
}

func pythonCatchClause(s source, c *node) (string, bool) {
	if c.NamedChildCount() <= 1 {
		return "", true
	}
	first := c.NamedChild(0)
	var param string
	typeNode := first
	if kind(first) == "as_pattern" && first.NamedChildCount() >= 2 {
		typeNode = first.NamedChild(0)
		param = s.text(first.NamedChild(1))
	}
	isBroad := func(n *node) bool {
		return slices.Contains([]string{"AssertionError", "Exception", "BaseException"}, strings.TrimSpace(s.text(n)))
	}
	if kind(typeNode) == "tuple" {
		for _, item := range children(typeNode) {
			if isBroad(item) {
				return param, true
			}
		}
		return param, false
	}
	return param, isBroad(typeNode)
}

func javaCatchClause(s source, c *node) (string, bool) {
	var param string
	for _, ch := range children(c) {
		if kind(ch) != "catch_formal_parameter" {
			continue
		}
		if name := field(ch, "name"); name != nil {
			param = s.text(name)
		}
		for _, sub := range children(ch) {
			if kind(sub) != "catch_type" {
				continue
			}
			for _, typ := range children(sub) {
				switch catchBaseName(s.text(typ)) {
				case "Throwable", "Error", "AssertionError", "AssertionFailedError", "ComparisonFailure":
					return param, true
				}
			}
		}
		return param, false
	}
	return param, false
}

func kotlinCatchClause(s source, c *node) (string, bool) {
	var param string
	broad := false
	for _, ch := range children(c) {
		switch kind(ch) {
		case "identifier":
			if param == "" {
				param = s.text(ch)
			}
		case "type", "user_type", "nullable_type":
			switch catchBaseName(s.text(ch)) {
			case "Throwable", "Error", "AssertionError", "AssertionFailedError", "ComparisonFailure":
				broad = true
			}
		}
	}
	return param, broad
}

func csharpCatchClause(s source, c *node) (string, bool) {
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
		return "", !hasFilter
	}
	var param string
	if name := field(decl, "name"); name != nil {
		param = s.text(name)
	}
	if hasFilter {
		return param, false
	}
	switch catchBaseName(s.text(field(decl, "type"))) {
	case "Exception", "SystemException", "AssertionException", "AssertFailedException", "XunitException", "ShouldAssertException":
		return param, true
	}
	return param, false
}

func rubyCatchClause(s source, c *node) (string, bool) {
	var param string
	if v := field(c, "variable"); v != nil && v.NamedChildCount() > 0 {
		param = s.text(v.NamedChild(0))
	}
	excs := field(c, "exceptions")
	if excs == nil {
		// Bare rescue catches StandardError, not Minitest::Assertion or RSpec::Expectations::ExpectationNotMetError.
		return param, false
	}
	for _, item := range children(excs) {
		switch catchBaseName(s.text(item)) {
		case "Exception", "Assertion", "ExpectationNotMetError":
			return param, true
		}
	}
	return param, false
}

func phpCatchClause(s source, c *node) (string, bool) {
	var param string
	if name := field(c, "name"); name != nil {
		param = s.text(name)
	}
	typeList := field(c, "type")
	if typeList == nil {
		return param, false
	}
	for _, item := range children(typeList) {
		switch catchBaseName(s.text(item)) {
		case "Throwable", "Error", "Exception", "AssertionError", "AssertionFailedError", "ExpectationFailedException":
			return param, true
		}
	}
	return param, false
}

func swiftCatchClause(s source, c *node) (string, bool) {
	for _, ch := range children(c) {
		if kind(ch) == "where_clause" {
			return "", false
		}
	}
	errPat := field(c, "error")
	if errPat == nil {
		return "", true
	}
	txt := strings.TrimSpace(s.text(errPat))
	if txt == "_" {
		return "", true
	}
	if name, ok := strings.CutPrefix(txt, "let "); ok {
		name = strings.TrimSpace(name)
		if !strings.ContainsAny(name, ".(: ") {
			return name, true
		}
	}
	if !strings.ContainsAny(txt, ".(: ") {
		return txt, true
	}
	return "", false
}

func cppCatchClause(s source, c *node) (string, bool) {
	params := field(c, "parameters")
	if params == nil {
		return "", false
	}
	if strings.TrimSpace(strings.Trim(strings.TrimSpace(s.text(params)), "()")) == "..." {
		return "", true
	}
	for _, ch := range children(params) {
		switch kind(ch) {
		case "variadic_parameter_declaration":
			return "", true
		case "parameter_declaration":
			var param string
			if decl := field(ch, "declarator"); decl != nil {
				if id := cppDeclaratorIdent(decl); id != nil {
					param = s.text(id)
				}
			}
			if catchBaseName(s.text(field(ch, "type"))) == "exception" {
				return param, true
			}
		}
	}
	return "", false
}
