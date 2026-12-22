package graph

import (
	"slices"
	"strings"
)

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
	if guard == nil || guard.IterKind != IteratorShortest || len(guard.IterSources) < 2 {
		return nil, false
	}
	var dyns []*Value
	var lit *Value
	for _, arg := range guard.IterSources {
		if arg.ShapeKind == SequenceLiteral || arg.Kind == "collection" {
			if len(arg.Args) >= 2 {
				lit = arg
			}
			continue
		}
		dyns = append(dyns, arg)
	}
	if len(dyns) != 1 || lit == nil {
		return nil, false
	}
	return dyns[0], true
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
			if c.Kind == "length" && len(c.Operands) > 0 && SameView(c.Operands[0], dyn) {
				constrained = true
				break
			}
			if c.Kind == "equal" && c.Variant != "negated" && len(c.Operands) >= 2 &&
				!slices.Contains(l.Checks, c) && !SameView(c.Operands[0], c.Operands[1]) &&
				(SameView(c.Operands[0], dyn) || SameView(c.Operands[1], dyn)) {
				constrained = true
				break
			}
			for _, op := range c.Operands {
				if sz := SizeOf(op); sz != nil && SameView(sz, dyn) {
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
