package graph

import (
	"slices"
	"strings"
)

func isLiteralAmbientArg(v *Value) bool {
	if v == nil || v.Unknown || v.Origin != nil {
		return false
	}
	switch v.Kind {
	case "text", "number", "float", "bool", "null":
		return true
	}
	return false
}

// classifyAmbient resolves whether v is an ambient environment read based on
// language identity, explicit module imports, lexical shadowing, and
// overload/argument contracts.
// It returns (ambient, pure, total) separately:
// - ambient: reads ambient process/environment state
// - pure: does not mutate state (may still raise/throw)
// - total: guaranteed not to raise/throw under missing keys or argument types
func (f *frame) classifyAmbient(v *Value) (ambient, pure, total bool) {
	if v == nil || f == nil || f.u == nil {
		return false, false, false
	}
	shadowed := func(name string) bool {
		if slices.Contains(f.u.params, name) {
			return true
		}
		if bound := f.vars[name]; bound != nil && (bound.Kind != "id" || bound.Raw != name || bound.Unknown) {
			return true
		}
		return false
	}
	fileMod := func() (module, bool) {
		if f.p == nil {
			return module{}, false
		}
		m, ok := f.p.files[f.u.Path]
		return m, ok
	}
	switch f.u.lang {
	case "py":
		m, ok := fileMod()
		if !ok || m.pyImports == nil {
			return false, false, false
		}
		pyResolve := func(name string) string {
			base, suffix, _ := strings.Cut(name, ".")
			if shadowed(base) {
				return ""
			}
			target := m.pyImports[base]
			if target == "" {
				return ""
			}
			if suffix != "" {
				return target + "." + suffix
			}
			return target
		}
		if v.Kind == "call" {
			resolved := pyResolve(v.Name)
			switch resolved {
			case "os.getenv", "os.environ.get":
				if len(v.Args) == 1 || len(v.Args) == 2 {
					// Key must be a proven text literal and any default must be a pure literal
					// before claiming totality (non-string keys can raise TypeError).
					keyOK := v.Args[0] != nil && v.Args[0].Kind == "text" && !v.Args[0].Unknown
					defOK := len(v.Args) == 1 || isLiteralAmbientArg(v.Args[1])
					return true, true, keyOK && defOK
				}
			}
			return false, false, false
		}
		if v.Kind == "member" && len(v.Args) == 1 && v.Args[0] != nil {
			if pyResolve(v.Args[0].Raw) == "sys" && v.Name == "platform" {
				return true, true, true
			}
			if pyResolve(v.Args[0].Raw) == "os" && v.Name == "environ" {
				return true, true, true
			}
		}
		if v.Kind == "expression" && v.Name == "index" && len(v.Args) >= 1 && v.Args[0] != nil {
			base := v.Args[0]
			if base.Kind == "member" && base.Name == "environ" && len(base.Args) == 1 && base.Args[0] != nil && pyResolve(base.Args[0].Raw) == "os" {
				// Python os.environ[key] raises KeyError when key is absent (pure, not total).
				return true, true, false
			}
		}
	case "rb":
		if v.Kind == "call" && v.Name == "ENV.fetch" && !shadowed("ENV") {
			hasBlock := len(v.Args) >= 2 && v.Args[len(v.Args)-1] != nil && v.Args[len(v.Args)-1].Kind == "closure"
			if hasBlock {
				// Block fallback may both mutate state and raise.
				return true, false, false
			}
			if len(v.Args) == 2 {
				keyOK := v.Args[0] != nil && v.Args[0].Kind == "text" && !v.Args[0].Unknown
				defOK := isLiteralAmbientArg(v.Args[1])
				return true, true, keyOK && defOK
			}
			// 1-arg ENV.fetch(k) does not mutate state (pure) but raises KeyError (not total).
			return true, true, false
		}
		if v.Kind == "expression" && v.Name == "index" && len(v.Args) >= 1 && v.Args[0] != nil && v.Args[0].Raw == "ENV" && !shadowed("ENV") {
			keyOK := len(v.Args) >= 2 && v.Args[1] != nil && v.Args[1].Kind == "text" && !v.Args[1].Unknown
			return true, true, keyOK
		}
	case "js", "ts", "tsx":
		if v.Kind == "member" && len(v.Args) == 1 && v.Args[0] != nil {
			if v.Args[0].Raw == "process" && v.Name == "env" && !shadowed("process") {
				return true, true, true
			}
			if v.Args[0].Ambient {
				return true, true, true
			}
		}
		if v.Kind == "expression" && v.Name == "index" && len(v.Args) >= 1 && v.Args[0] != nil && v.Args[0].Ambient {
			return true, true, true
		}
	case "go":
		if v.Kind == "call" && len(v.Args) == 1 {
			base, method, hasDot := strings.Cut(v.Name, ".")
			if hasDot && !shadowed(base) && (method == "Getenv" || method == "LookupEnv") {
				if m, ok := fileMod(); ok && m.imports[base] == "os" {
					return true, true, true
				}
			}
		}
	case "rs":
		if v.Kind == "call" && len(v.Args) == 1 && (v.Name == "std::env::var" || v.Name == "::std::env::var") {
			return true, true, true
		}
	case "java", "kt":
		if v.Kind == "call" && !shadowed("System") && (len(v.Args) == 0 || len(v.Args) == 1) && (v.Name == "System.getenv" || v.Name == "java.lang.System.getenv") {
			if m, ok := fileMod(); ok && m.typeImports != nil {
				if imported, exists := m.typeImports["System"]; exists && imported != "java.lang.System" {
					return false, false, false
				}
			}
			return true, true, len(v.Args) == 0 || (v.Args[0] != nil && v.Args[0].Kind == "text" && !v.Args[0].Unknown)
		}
	case "cs":
		if v.Kind == "call" && (len(v.Args) == 1 || len(v.Args) == 2) {
			keyOK := v.Args[0] != nil && v.Args[0].Kind == "text" && !v.Args[0].Unknown
			if (v.Name == "System.Environment.GetEnvironmentVariable" || v.Name == "global::System.Environment.GetEnvironmentVariable") && !shadowed("System") {
				return true, true, keyOK
			}
			if v.Name == "Environment.GetEnvironmentVariable" && !shadowed("Environment") {
				if m, ok := fileMod(); ok && m.typeImports != nil {
					if alias, exists := m.typeImports["Environment"]; exists {
						if strings.TrimPrefix(alias, "global::") == "System.Environment" {
							return true, true, keyOK
						}
						return false, false, false
					}
					if m.typeImports["using:System"] == "System" {
						return true, true, keyOK
					}
				}
			}
		}
	case "cpp", "php":
		if v.Kind == "call" && !shadowed("getenv") && len(v.Args) == 1 && (v.Name == "getenv" || v.Name == "std::getenv" || v.Name == "::getenv" || v.Name == `\getenv`) {
			return true, true, true
		}
	}
	return false, false, false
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
