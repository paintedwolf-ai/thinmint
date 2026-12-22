package graph

import "strings"

// classifyAmbient resolves whether v is an ambient environment read based on
// language identity, lexical shadowing, and overload/argument contracts.
// It returns (ambient, total), where total is true only when the read cannot
// raise/throw under missing keys or fallible fallback blocks/arguments.
func (f *frame) classifyAmbient(v *Value) (ambient, total bool) {
	if v == nil || f == nil || f.u == nil {
		return false, false
	}
	shadowed := func(name string) bool {
		return f.vars[name] != nil
	}
	switch f.u.lang {
	case "py":
		pyModuleOK := func(local, want string) bool {
			if shadowed(local) {
				return false
			}
			if f.p != nil {
				if m, ok := f.p.files[f.u.scope]; ok && m.pyImports != nil {
					if target, seen := m.pyImports[local]; seen {
						return target == want
					}
					return false
				}
			}
			return true
		}
		if v.Kind == "call" {
			switch v.Name {
			case "os.getenv":
				if pyModuleOK("os", "os") && (len(v.Args) == 1 || len(v.Args) == 2) {
					return true, len(v.Args) == 1 || v.Args[1].Origin == nil
				}
			case "os.environ.get":
				if pyModuleOK("os", "os") && (len(v.Args) == 1 || len(v.Args) == 2) {
					return true, len(v.Args) == 1 || v.Args[1].Origin == nil
				}
			}
			return false, false
		}
		if v.Kind == "member" && len(v.Args) == 1 && v.Args[0].Kind == "id" {
			if v.Args[0].Raw == "sys" && v.Name == "platform" && pyModuleOK("sys", "sys") {
				return true, true
			}
			if v.Args[0].Raw == "os" && v.Name == "environ" && pyModuleOK("os", "os") {
				return true, true
			}
		}
		if v.Kind == "expression" && v.Name == "index" && len(v.Args) >= 1 {
			base := v.Args[0]
			if base.Kind == "member" && base.Name == "environ" && len(base.Args) == 1 && base.Args[0].Raw == "os" && pyModuleOK("os", "os") {
				// Python os.environ[key] raises KeyError when key is absent.
				return true, false
			}
		}
	case "rb":
		if v.Kind == "call" && v.Name == "ENV.fetch" && !shadowed("ENV") {
			// ENV.fetch(k) raises KeyError; ENV.fetch(k) { ... } may raise in the block;
			// only ENV.fetch(k, default) with a non-closure, non-call default is total.
			isTotal := len(v.Args) == 2 && v.Args[1].Kind != "closure" && v.Args[1].Origin == nil
			return true, isTotal
		}
		if v.Kind == "expression" && v.Name == "index" && len(v.Args) >= 1 && v.Args[0].Kind == "id" && v.Args[0].Raw == "ENV" && !shadowed("ENV") {
			return true, true
		}
	case "js", "ts", "tsx":
		if v.Kind == "member" && len(v.Args) == 1 {
			if v.Args[0].Kind == "id" && v.Args[0].Raw == "process" && v.Name == "env" && !shadowed("process") {
				return true, true
			}
			if v.Args[0].Ambient {
				return true, true
			}
		}
		if v.Kind == "expression" && v.Name == "index" && len(v.Args) >= 1 && v.Args[0].Ambient {
			return true, true
		}
	case "go":
		if v.Kind == "call" && !shadowed("os") && len(v.Args) == 1 && (v.Name == "os.Getenv" || v.Name == "os.LookupEnv") {
			return true, true
		}
	case "rs":
		if v.Kind == "call" && len(v.Args) == 1 && (v.Name == "env::var" || v.Name == "std::env::var") {
			return true, true
		}
	case "java", "kt":
		if v.Kind == "call" && !shadowed("System") && (len(v.Args) == 0 || len(v.Args) == 1) && v.Name == "System.getenv" {
			return true, true
		}
	case "cs":
		if v.Kind == "call" && !shadowed("Environment") && (len(v.Args) == 1 || len(v.Args) == 2) && (v.Name == "Environment.GetEnvironmentVariable" || v.Name == "System.Environment.GetEnvironmentVariable") {
			return true, true
		}
	case "cpp", "php":
		if v.Kind == "call" && !shadowed("getenv") && len(v.Args) == 1 && (v.Name == "getenv" || v.Name == "std::getenv") {
			return true, true
		}
	}
	return false, false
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
