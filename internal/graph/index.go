package graph

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

// Index retains Go-owned facts only. Add files concurrently, then call Tests.
type Index struct {
	// Compiler enables optional, source-only compiler bindings before Add.
	Compiler   bool
	TypeScript string
	// Frameworks holds the convention tables. Nil means the builtin tables.
	Frameworks *frameworks.Set
	tsSize     int
	tsOverflow bool
	mu         sync.Mutex
	settle     sync.Once
	files      map[string]module
}
type module struct {
	contextHash    [32]byte
	collections    map[string]Span
	globals        []string
	classes        map[int]classScope
	bases          map[string]string
	tsSource       string
	tsTargets      map[tsCall]string
	exports        map[string]string
	qualifiers     map[int]string
	bindingFailure string
	modulePath     string
	framework      string
	defs           []unit
	imports        map[string]string
	pkg            string
	lossy          bool
	losses         []lossSetup
}

func (idx *Index) Add(path string, data []byte) error {
	if len(data) > 4<<20 {
		return fmt.Errorf("file exceeds 4 MiB")
	}
	if filepath.Base(path) == "go.mod" {
		idx.store(path, module{modulePath: modulePath(data)})
		return nil
	}
	a := adapterForPath(path)
	if a == nil {
		return nil
	}
	conventions := idx.Frameworks
	if conventions == nil {
		conventions = frameworks.Builtin()
	}
	s := source{path: path, lang: a.name, adapter: a, data: data, bindings: &jsBindings{}, fw: conventions}
	p := parsers{}
	defer p.close()
	tree, err := p.parse(s)
	if err != nil {
		return err
	}
	defer tree.Close()
	root := tree.RootNode()
	m := module{collections: s.collections(root), defs: s.discover(root), imports: s.imports(root)}
	if a.indexModule != nil {
		a.indexModule(idx, s, root, &m)
	}
	if TestFile(path) {
		m.framework = s.framework(root)
		m.hashContext(data)
	}
	s.confineLoss(root, &m)
	for i := range m.defs {
		m.defs[i].pack()
	}
	idx.store(path, m)
	return nil
}
func (idx *Index) store(path string, m module) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if idx.files == nil {
		idx.files = map[string]module{}
	}
	idx.tsSize += len(m.tsSource)
	if idx.tsSize > 64<<20 {
		idx.tsOverflow = true
		m.tsSource = ""
	}
	idx.files[path] = m
}

func (s source) imports(root *node) map[string]string {
	return s.adapter.imports(s, root)
}

type program struct {
	collections map[string]Span
	globals     map[string]bool
	files       map[string]module
	defs        map[string]*unit
	tracked     map[string]bool
}

func (p *program) resolve(caller *unit, name string) *unit {
	return adapterFor(caller.lang).resolveDef(p, caller, name)
}

func (p *program) lookupImport(caller *unit, name string) (string, bool) {
	imports := p.files[caller.Path].imports
	key, imported := imports[name]
	if prefix, symbol, ok := strings.Cut(name, "."); ok && strings.HasSuffix(imports[prefix], "\x00*") {
		key = strings.TrimSuffix(imports[prefix], "*") + symbol
		imported = true
	}
	return key, imported
}

func (p *program) resolveImportedDef(key string) *unit {
	path, symbol, ok := strings.Cut(key, "\x00")
	if !ok {
		return nil
	}
	var found *unit
	for _, ext := range []string{"", ".ts", ".js", ".tsx", ".jsx", "/index.ts", "/index.js"} {
		sym := symbol
		if exports := p.files[path+ext].exports; exports != nil {
			sym = exports[symbol]
			if sym == "" {
				continue
			}
		}
		candidate := path + ext + "\x00" + sym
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
	idx.settleLoss()
	p := program{collections: map[string]Span{}, globals: map[string]bool{}, files: idx.files, tracked: tracked, defs: map[string]*unit{}}

	for _, m := range idx.files {
		for key, span := range m.collections {
			if _, ok := p.collections[key]; ok {
				span = Span{}
			}
			p.collections[key] = span
		}
		for _, name := range m.globals {
			p.globals[name] = true
		}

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

// Keep shared setup separate from declaration bytes. A sibling edit
// can shift every later span without changing its contents.
func (m *module) hashContext(data []byte) {
	h := sha256.New()
	add := func(data []byte) {
		if gap := bytes.TrimSpace(data); len(gap) > 0 {
			fmt.Fprintf(h, "%d:", len(gap))
			h.Write(gap)
		}
	}
	var spans []Span
	for i := range m.defs {
		if u := &m.defs[i]; u.test {
			spans = append(spans, u.Span)
		}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].Start < spans[j].Start })
	pos := 0
	for i, u := range spans {
		// Outer tests can own nested declarations. Retain the setup that
		// precedes their callbacks as shared file context.
		if i+1 < len(spans) && spans[i+1].End <= u.End {
			continue
		}
		if u.Start > pos {
			add(data[pos:u.Start])
		}
		pos = max(pos, u.End)
	}
	add(data[pos:])
	copy(m.contextHash[:], h.Sum(nil))
}
