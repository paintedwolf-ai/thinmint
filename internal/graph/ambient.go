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

type ambientScope struct {
	lang     string
	path     string
	unitName string
	params   []string
	vars     map[string]*Value
	mod      module
	hasMod   bool
}

func (as ambientScope) shadowed(name string) bool {
	if slices.Contains(as.params, name) {
		return true
	}
	bound := as.vars[name]
	if bound != nil && (bound.Kind != "id" || bound.Raw != name || bound.Unknown) {
		return true
	}
	if as.hasMod && (as.lang == "js" || as.lang == "ts" || as.lang == "tsx") {
		if slices.Contains(as.mod.globals, as.path+"\x00"+name) {
			return true
		}
	}
	return false
}

func (as ambientScope) resolve(v *Value) (canonical string, ok bool) {
	return ambientTarget(as.lang, as.unitName, v, as.shadowed, as.mod, as.hasMod)
}

func (as ambientScope) evalNonCall(v *Value, writeState int) (op *Operation, impure bool) {
	canonical, ok := as.resolve(v)
	if !ok {
		return nil, false
	}
	v.Ambient = true
	pure, total := ambientSemantics(canonical, v)
	if total {
		return nil, false
	}
	o := &Operation{
		Span:       v.Span,
		Name:       canonical,
		Arguments:  v.Args,
		Results:    []*Value{v},
		Target:     "ambient:" + canonical,
		Pure:       pure,
		Total:      false,
		WriteState: writeState,
	}
	v.Origin = o
	return o, !pure
}

func makeAmbientScope(lang, path, unitName string, params []string, vars map[string]*Value, files map[string]module) ambientScope {
	var mod module
	var hasMod bool
	if files != nil {
		mod, hasMod = files[path]
	}
	return ambientScope{lang: lang, path: path, unitName: unitName, params: params, vars: vars, mod: mod, hasMod: hasMod}
}

// ambientTarget resolves whether v names an ambient environment read based on
// language identity, explicit module imports, and lexical shadowing.
func ambientTarget(lang, unitName string, v *Value, shadowed func(string) bool, mod module, hasMod bool) (canonical string, ok bool) {
	if v == nil {
		return "", false
	}
	switch lang {
	case "py":
		if !hasMod || mod.pyImports == nil {
			return "", false
		}
		pyResolve := func(name string) string {
			base, suffix, _ := strings.Cut(name, ".")
			if shadowed(base) {
				return ""
			}
			target := mod.pyImports[base]
			if target == "" {
				return ""
			}
			if suffix != "" {
				return target + "." + suffix
			}
			return target
		}
		if v.Kind == "call" {
			if r := pyResolve(v.Name); r == "os.getenv" || r == "os.environ.get" {
				return r, len(v.Args) == 1 || len(v.Args) == 2
			}
			return "", false
		}
		if v.Kind == "member" && len(v.Args) == 1 && v.Args[0] != nil {
			if pyResolve(v.Args[0].Raw) == "sys" && v.Name == "platform" {
				return "sys.platform", true
			}
			if pyResolve(v.Args[0].Raw) == "os" && v.Name == "environ" {
				return "os.environ", true
			}
		}
		if v.Kind == "expression" && v.Name == "index" && len(v.Args) >= 1 && v.Args[0] != nil {
			base := v.Args[0]
			if base.Kind == "member" && base.Name == "environ" && len(base.Args) == 1 && base.Args[0] != nil && pyResolve(base.Args[0].Raw) == "os" {
				return "os.environ[]", true
			}
		}
	case "rb":
		if v.Kind == "call" && v.Name == "ENV.fetch" && !shadowed("ENV") {
			return "ENV.fetch", true
		}
		if v.Kind == "expression" && v.Name == "index" && len(v.Args) >= 1 && v.Args[0] != nil && v.Args[0].Raw == "ENV" && !shadowed("ENV") {
			return "ENV[]", true
		}
	case "js", "ts", "tsx":
		isDirectProcessEnv := func(x *Value) bool {
			return x != nil && x.Kind == "member" && x.Name == "env" && len(x.Args) == 1 && x.Args[0] != nil && x.Args[0].Raw == "process" && !shadowed("process")
		}
		if v.Kind == "member" && len(v.Args) == 1 && v.Args[0] != nil {
			if v.Args[0].Raw == "process" && v.Name == "env" && !shadowed("process") {
				return "process.env", true
			}
			if isDirectProcessEnv(v.Args[0]) {
				return "process.env.prop", true
			}
			if v.Args[0].Ambient {
				// Chained access like process.env.KEY.deep can throw TypeError when KEY is absent.
				return "process.env.deep", true
			}
		}
		if v.Kind == "expression" && v.Name == "index" && len(v.Args) >= 1 && v.Args[0] != nil {
			if isDirectProcessEnv(v.Args[0]) {
				return "process.env[]", true
			}
			if v.Args[0].Ambient {
				return "process.env.deep", true
			}
		}
	case "go":
		if v.Kind == "call" && len(v.Args) == 1 && hasMod {
			if base, method, hasDot := strings.Cut(v.Name, "."); hasDot && !shadowed(base) && (method == "Getenv" || method == "LookupEnv") && mod.imports[base] == "os" {
				return "os." + method, true
			}
		}
	case "rs":
		if v.Kind == "call" && len(v.Args) == 1 && (v.Name == "std::env::var" || v.Name == "::std::env::var") {
			return "std::env::var", true
		}
	case "java", "kt":
		if v.Kind == "call" && !shadowed("System") && (len(v.Args) == 0 || len(v.Args) == 1) && (v.Name == "System.getenv" || v.Name == "java.lang.System.getenv") {
			if hasMod && mod.typeImports != nil {
				if imported, exists := mod.typeImports["System"]; exists && imported != "java.lang.System" {
					return "", false
				}
			}
			return "System.getenv", true
		}
	case "cs":
		if v.Kind == "call" && (len(v.Args) == 1 || len(v.Args) == 2) {
			if (v.Name == "System.Environment.GetEnvironmentVariable" || v.Name == "global::System.Environment.GetEnvironmentVariable") && !shadowed("System") {
				return "System.Environment.GetEnvironmentVariable", true
			}
			if v.Name == "Environment.GetEnvironmentVariable" && !shadowed("Environment") && hasMod && mod.typeImports != nil {
				if alias, exists := mod.typeImports["Environment"]; exists {
					return "System.Environment.GetEnvironmentVariable", strings.TrimPrefix(alias, "global::") == "System.Environment"
				}
				if mod.typeImports["using:System"] == "System" {
					return "System.Environment.GetEnvironmentVariable", true
				}
			}
		}
	case "cpp":
		if v.Kind == "call" && !shadowed("getenv") && len(v.Args) == 1 {
			if v.Name == "std::getenv" || v.Name == "::getenv" {
				return "getenv", true
			}
			if v.Name == "getenv" && !strings.Contains(unitName, "::") {
				return "getenv", true
			}
		}
	case "php":
		if v.Kind == "call" && !shadowed("getenv") && len(v.Args) == 1 {
			if v.Name == `\getenv` {
				return "getenv", true
			}
			if v.Name == "getenv" {
				if hasMod && mod.typeImports != nil {
					if fn, imported := mod.typeImports["func:getenv"]; imported {
						return "getenv", fn == "getenv"
					}
				}
				if !hasMod || mod.pkg == "" {
					return "getenv", true
				}
			}
		}
	}
	return "", false
}

// ambientSemantics classifies purity and totality for a resolved ambient read
// from its canonical operation identity and argument contract.
func ambientSemantics(canonical string, v *Value) (pure, total bool) {
	switch canonical {
	case "os.getenv", "os.environ.get":
		keyOK := len(v.Args) >= 1 && v.Args[0] != nil && v.Args[0].Kind == "text" && !v.Args[0].Unknown
		defOK := len(v.Args) == 1 || isLiteralAmbientArg(v.Args[1])
		return true, keyOK && defOK
	case "os.environ[]":
		return true, false
	case "ENV.fetch":
		if len(v.Args) >= 2 && v.Args[len(v.Args)-1] != nil && v.Args[len(v.Args)-1].Kind == "closure" {
			return false, false
		}
		if len(v.Args) == 2 {
			keyOK := v.Args[0] != nil && v.Args[0].Kind == "text" && !v.Args[0].Unknown
			return true, keyOK && isLiteralAmbientArg(v.Args[1])
		}
		return true, false
	case "ENV[]":
		keyOK := len(v.Args) >= 2 && v.Args[1] != nil && v.Args[1].Kind == "text" && !v.Args[1].Unknown
		return true, keyOK
	case "System.getenv":
		return true, len(v.Args) == 0 || (v.Args[0] != nil && v.Args[0].Kind == "text" && !v.Args[0].Unknown)
	case "System.Environment.GetEnvironmentVariable":
		keyOK := len(v.Args) >= 1 && v.Args[0] != nil && v.Args[0].Kind == "text" && !v.Args[0].Unknown
		return true, keyOK
	case "getenv":
		keyOK := len(v.Args) == 1 && v.Args[0] != nil && v.Args[0].Kind == "text" && !v.Args[0].Unknown
		return true, keyOK
	case "process.env", "process.env.prop", "sys.platform", "os.environ", "os.Getenv", "os.LookupEnv", "std::env::var":
		return true, true
	case "process.env[]":
		if len(v.Args) >= 2 && isLiteralAmbientArg(v.Args[1]) {
			return true, true
		}
		return false, false
	case "process.env.deep":
		return true, false
	default:
		return false, false
	}
}

// pythonUnconditionalLenientMark reports whether a pytest xfail-style mark
// establishes unconditional leniency (non-strict, unconditional, unrestricted
// failure acceptance that still runs the test).
func pythonUnconditionalLenientMark(s source, decExpr *node) bool {
	if kind(decExpr) != "call" {
		return true
	}
	posIdx := 0
	for _, arg := range children(field(decExpr, "arguments")) {
		switch kind(arg) {
		case "list_splat", "dictionary_splat":
			return false
		case "keyword_argument":
			name := s.text(field(arg, "name"))
			val := strings.TrimSpace(s.text(field(arg, "value")))
			switch name {
			case "reason":
				continue
			case "condition":
				if val != "True" {
					return false
				}
			case "strict":
				if val != "False" {
					return false
				}
			case "raises":
				if val != "None" {
					return false
				}
			case "run":
				if val != "True" {
					return false
				}
			default:
				return false
			}
		default:
			if posIdx == 0 {
				if strings.TrimSpace(s.text(arg)) != "True" {
					return false
				}
			} else {
				return false
			}
			posIdx++
		}
	}
	return true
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
			if onPath, known := t.OnModeledPath(c); known && !onPath {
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
