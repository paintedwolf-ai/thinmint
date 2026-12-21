package graph

import (
	"maps"
	"slices"
)

// Lower text-preserving projections separately from semantic parsers. A
// search on a parsed JSON field, for instance, does not search source text.
func (s source) javascriptRead(n, fn *node, t *term, depth int) {
	if kind(fn) == "member_expression" {
		obj := field(fn, "object")
		method := s.text(field(fn, "property"))
		if (webBindingIndex{s}).role(obj, 0) == "screen" {
			t.receiver = renderedView
		}
		switch method {
		case "slice", "substring", "substr", "trim", "trimStart", "trimEnd", "toLowerCase", "toUpperCase", "match", "matchAll", "split", "join":
			if method == "join" && kind(obj) != "call_expression" && kind(obj) != "array" {
				break
			}
			t.name = "." + method
			t.args = append([]term{s.term(obj, depth+1)}, t.args...)
			return
		case "exec":
			if kind(obj) == "regex" && len(t.args) == 1 {
				t.name = ".regexpExec"
			}
			return
		case "map":
			args := children(field(n, "arguments"))
			if len(args) != 1 || kind(args[0]) != "arrow_function" {
				return
			}
			cb := args[0]
			names := s.params(cb)
			if id := field(cb, "parameter"); id != nil {
				names = []string{s.text(id)}
			}
			body := field(cb, "body")
			if len(names) != 1 || kind(body) != "call_expression" {
				return
			}
			call := s.term(body, depth+1)
			if call.name != "readFileSync" && call.name != "fs.readFileSync" {
				return
			}
			t.kind, t.name = "map-read", names[0]
			t.args = []term{s.term(obj, depth+1), call}
			return
		}
	}
	switch t.name {
	case "readFileSync", "fs.readFileSync", "readFile", "fs.readFile":
	default:
		if s.moduleBindings(n).ops[t.name] == "" {
			return
		}
		t.kind, t.name = "path", "node."+s.bindings.ops[t.name]
	}
	if len(t.args) == 0 {
		return
	}
	bindings := s.moduleBindings(n)
	ops, constants := bindings.ops, bindings.constants
	if bindings.expanding == nil {
		limit := 64
		bindings.expanding = &limit
		defer func() { bindings.expanding = nil }()
	}
	var expand func(*term)
	expand = func(arg *term) {
		*bindings.expanding--
		if *bindings.expanding < 0 {
			return
		}
		if arg.kind == "id" {
			decl := constants[arg.raw]
			if decl == nil || decl.StartByte() >= uint(arg.at.Start) {
				return
			}
			switch kind(decl) {
			case "call_expression":
				if ops[s.text(field(decl, "function"))] == "" {
					return
				}
			case "string", "template_string", "identifier":
			default:
				return
			}
			arg.args = []term{s.term(decl, depth+1)}
			if arg.args[0].kind == "id" {
				expand(&arg.args[0])
			}
		}
	}
	for i := range t.args {
		expand(&t.args[i])
	}
}

func (f *frame) mapRead(x term) *Value {
	v := &Value{Span: x.at, Raw: x.raw, Kind: "collection", Name: "map-read", Unknown: true}
	items := f.resolve(x.args[0])
	if !items.Unknown && items.Kind == "collection" && len(items.Args) > 0 && len(items.Args) <= 64 {
		original := f.vars
		defer func() { f.vars = original }()
		for _, item := range items.Args {
			if _, ok := item.StringValue(); !ok {
				return f.add(v)
			}
			f.vars = maps.Clone(original)
			f.vars[x.name] = item
			read := f.resolve(x.args[1])
			if len(read.Reads) == 0 {
				return f.add(v)
			}
			v.Args = append(v.Args, read)
		}
		v.Unknown = false
		v.Deps = slices.Clone(v.Args)
		for _, read := range v.Args {
			for _, src := range read.Reads {
				if !slices.Contains(v.Reads, src) {
					v.Reads = append(v.Reads, src)
				}
			}
		}
	}
	return f.add(v)
}

// Syntax nodes are scoped to a single parse and never retained by Index.
type jsBindings struct {
	web       *webFile
	ops       map[string]string
	constants map[string]*node
	captured  map[uint]term
	expanding *int
}

func (s source) moduleBindings(n *node) *jsBindings {
	if s.bindings.ops != nil {
		return s.bindings
	}
	root := n
	for root.Parent() != nil {
		root = root.Parent()
	}
	// Resolve only named imports from the platform's path and URL modules
	// and immutable module declarations. Local bindings win during lowering.
	ops := map[string]string{"path.join": "join", "path.dirname": "dirname", "url.fileURLToPath": "fileURLToPath"}
	constants := map[string]*node{}
	for _, stmt := range children(root) {
		switch kind(stmt) {
		case "import_statement":
			mod := trim(s.text(field(stmt, "source")))
			if mod != "node:url" && mod != "url" && mod != "node:path" && mod != "path" {
				continue
			}
			traverse(stmt, func(x *node) bool {
				if kind(x) == "import_specifier" {
					name := s.text(field(x, "name"))
					local := s.text(field(x, "alias"))
					if local == "" {
						local = name
					}
					if (mod == "node:url" || mod == "url") && name == "fileURLToPath" || (mod == "node:path" || mod == "path") && (name == "join" || name == "dirname" || name == "resolve") {
						ops[local] = name
					}
				}
				return true
			})
		case "lexical_declaration":
			if s.text(stmt.Child(0)) != "const" {
				continue
			}
			for _, decl := range children(stmt) {
				if id := field(decl, "name"); kind(id) == "identifier" {
					constants[s.text(id)] = field(decl, "value")
				}
			}
		}
	}
	s.bindings.ops, s.bindings.constants = ops, constants
	return s.bindings
}
