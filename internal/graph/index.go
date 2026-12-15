package graph

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Index retains Go-owned facts only. Add files concurrently, then call Tests.
type Index struct {
	mu    sync.Mutex
	files map[string]module
}
type module struct {
	modulePath string
	framework  string
	defs       []unit
	imports    map[string]string
}

func (idx *Index) Add(path string, data []byte) error {
	if len(data) > 4<<20 {
		return fmt.Errorf("file exceeds 4 MiB")
	}
	if filepath.Base(path) == "go.mod" {
		idx.store(path, module{modulePath: modulePath(data)})
		return nil
	}
	lang := Language(path)
	if lang == "" {
		return nil
	}
	s := source{path: path, lang: lang, data: data, bindings: &jsBindings{}}
	p := parsers{}
	defer p.close()
	tree, err := p.parse(s)
	if err != nil {
		return err
	}
	defer tree.Close()
	root := tree.RootNode()
	m := module{defs: s.discover(root), imports: s.imports(root)}
	if TestFile(path) {
		m.framework = s.framework(root)
	}
	for i := range m.defs {
		m.defs[i].pack()
	}
	idx.store(path, m)
	if root.HasError() {
		return fmt.Errorf("incomplete parse")
	}
	return nil
}
func (idx *Index) store(path string, m module) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if idx.files == nil {
		idx.files = map[string]module{}
	}
	idx.files[path] = m
}

func (s source) imports(root *node) map[string]string {
	if s.lang == "go" {
		return s.goImports(root)
	}
	out := map[string]string{}
	add := func(local, path, name string) {
		if local == "" || name == "" || path == "" {
			return
		}
		key := filepath.ToSlash(filepath.Clean(filepath.Join(filepath.Dir(s.path), path))) + "\x00" + name
		if _, exists := out[local]; exists {
			key = ""
		}
		out[local] = key
	}
	for _, stmt := range children(root) {
		switch kind(stmt) {
		case "import_statement":
			path := trim(s.text(field(stmt, "source")))
			if !strings.HasPrefix(path, ".") {
				continue
			}
			traverse(stmt, func(n *node) bool {
				if kind(n) == "import_specifier" {
					orig := s.text(field(n, "name"))
					local := s.text(field(n, "alias"))
					if local == "" {
						local = orig
					}
					add(local, path, orig)
				}
				return true
			})
		case "import_from_statement":
			moduleName := field(stmt, "module_name")
			if moduleName == nil {
				continue
			}
			base := s.text(moduleName)
			if strings.HasPrefix(base, "..") {
				continue
			}
			for _, x := range children(stmt) {
				if x.Id() == moduleName.Id() {
					continue
				}
				orig, local := s.text(x), s.text(x)
				if kind(x) == "aliased_import" {
					orig = s.text(field(x, "name"))
					local = s.text(field(x, "alias"))
				}
				add(local, strings.ReplaceAll(strings.TrimPrefix(base, "."), ".", "/")+".py", orig)
			}
		}
	}
	return out
}

type program struct {
	files   map[string]module
	defs    map[string]*unit
	tracked map[string]bool
}

func (p *program) resolve(caller *unit, name string) *unit {
	key, imported := p.files[caller.Path].imports[name]
	if caller.lang == "go" || !imported {
		return p.defs[caller.scope+"\x00"+name]
	}
	path, symbol, ok := strings.Cut(key, "\x00")
	if !ok {
		return nil
	}
	var found *unit
	for _, ext := range []string{"", ".ts", ".js", ".tsx", ".jsx", "/index.ts", "/index.js"} {
		candidate := path + ext + "\x00" + symbol
		if u, ok := p.defs[candidate]; ok {
			if u == nil || found != nil {
				return nil
			}
			found = u
		}
	}
	return found
}

// Tests visits one independent graph per declaration or statically expanded row.
func (idx *Index) Tests(tracked map[string]bool, visit func(*Test)) {
	lower := idx.Lowerer(tracked)
	var paths []string
	for path := range idx.files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		for _, t := range lower(path) {
			visit(t)
		}
	}
}

// Lowerer shares the frozen definition index across independent file analyses.
func (idx *Index) Lowerer(tracked map[string]bool) func(string) []*Test {
	p := program{files: idx.files, tracked: tracked, defs: map[string]*unit{}}

	for _, m := range idx.files {

		for i := range m.defs {
			u := &m.defs[i]
			if u.test {
				continue
			}
			key := u.scope + "\x00" + u.name
			if _, ok := p.defs[key]; ok {
				p.defs[key] = nil
			} else {
				p.defs[key] = u
			}
		}
	}
	return func(path string) []*Test {
		var tests []*Test
		visit := func(t *Test) { tests = append(tests, t) }
		m := p.files[path]
		for i := range m.defs {
			u := &m.defs[i]
			if !u.test {
				continue
			}
			if len(u.rows) == 0 {
				visit(p.lower(u, nil, u.name))
				continue
			}
			for index, row := range u.rows {
				visit(p.lower(u, row, u.name+"["+strconv.Itoa(index)+"]"))
			}
		}
		return tests
	}
}
