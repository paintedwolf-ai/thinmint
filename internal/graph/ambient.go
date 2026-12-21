package graph

import "strings"

func isAmbientRead(name, raw string) bool {
	for _, s := range []string{name, raw} {
		s = strings.TrimSpace(s)
		s = strings.TrimPrefix(s, "not ")
		s = strings.TrimPrefix(s, "!")
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if strings.HasPrefix(s, "os.environ") ||
			strings.HasPrefix(s, "os.getenv") ||
			strings.HasPrefix(s, "sys.platform") ||
			strings.HasPrefix(s, "process.env") ||
			strings.HasPrefix(s, "os.Getenv") ||
			strings.HasPrefix(s, "os.LookupEnv") ||
			strings.HasPrefix(s, "env::var") ||
			strings.HasPrefix(s, "std::env::var") ||
			strings.HasPrefix(s, "System.getenv") ||
			strings.HasPrefix(s, "Environment.GetEnvironmentVariable") ||
			strings.HasPrefix(s, "ENV[") ||
			strings.HasPrefix(s, "ENV.fetch") ||
			s == "getenv" {
			return true
		}
	}
	return false
}

func pythonHasStrictTrue(s source, decExpr *node) bool {
	if kind(decExpr) != "call" {
		return false
	}
	for _, arg := range children(field(decExpr, "arguments")) {
		if kind(arg) == "keyword_argument" && s.text(field(arg, "name")) == "strict" {
			if strings.TrimSpace(s.text(field(arg, "value"))) == "True" {
				return true
			}
		}
	}
	return false
}

func isTruncatingZip(guard *Value) (*Value, bool) {
	if guard == nil || guard.Kind != "call" || guard.Name != "zip" || len(guard.Args) < 2 {
		return nil, false
	}
	var dyn, lit *Value
	for _, arg := range guard.Args {
		raw := strings.TrimSpace(arg.Raw)
		if strings.HasPrefix(raw, "strict=") || strings.HasPrefix(raw, "strict ") {
			if strings.HasSuffix(raw, "True") {
				return nil, false
			}
			continue
		}
		if (arg.ShapeKind == SequenceLiteral || arg.Kind == "collection") && len(arg.Args) >= 2 {
			lit = arg
		} else {
			dyn = arg
		}
	}
	if dyn == nil || lit == nil {
		return nil, false
	}
	return dyn, true
}

func (t *Test) markTruncatingLoops() {
	for _, l := range t.Loops {
		dyn, ok := isTruncatingZip(l.Guard)
		if !ok {
			continue
		}
		constrained := false
		for _, c := range t.Checks {
			if t.IsIdle(c) || c.Kind == "inert" {
				continue
			}
			if c.Kind == "length" && len(c.Operands) > 0 && c.Operands[0] == dyn {
				constrained = true
				break
			}
			for _, op := range c.Operands {
				if SizeOf(op) == dyn {
					constrained = true
					break
				}
			}
			if constrained {
				break
			}
		}
		if !constrained {
			l.Truncating = true
		}
	}
}
