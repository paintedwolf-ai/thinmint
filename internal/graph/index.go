package graph

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"slices"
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
	contextHash [32]byte
	// production digests the bytes that can define production code, and
	// is empty for files that only hold tests and their helpers.
	production     string
	collections    map[string]Span
	globals        []string
	classes        map[int]classScope
	bases          map[string]string
	interfaces     map[string]bool
	typeImports    map[string]string
	truthHooks     map[string]bool
	tsSource       string
	tsTargets      map[tsCall]string
	exports        map[string]string
	qualifiers     map[int]string
	bindingFailure string
	modulePath     string
	framework      string
	defs           []unit
	imports        map[string]string
	rustMacros     map[string]rustForward
	crateRoot      bool
	pyImports      map[string]string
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
	if filepath.Base(path) == "Cargo.toml" {
		idx.store(path, module{crateRoot: true})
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
	m := module{collections: s.collections(root), defs: s.discover(root), imports: s.imports(root), interfaces: s.collectInterfaces(root)}
	if a.indexModule != nil {
		a.indexModule(idx, s, root, &m)
	}
	if TestFile(path) {
		m.framework = s.framework(root)
		m.hashContext(data)
		// Rust keeps unit tests beside the code they test, so the bytes
		// outside test declarations are production source. Cargo builds
		// files under a tests directory as integration tests, whose other
		// code is test support.
		if a.name == "rs" && !cargoIntegrationTest(path) {
			m.production = fmt.Sprintf("%x", m.contextHash)
		}
	} else {
		m.production = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	s.confineLoss(root, &m)
	for i := range m.defs {
		m.defs[i].pack()
	}
	idx.store(path, m)
	return nil
}

func cargoIntegrationTest(path string) bool {
	return strings.HasPrefix(path, "tests/") || strings.Contains(path, "/tests/")
}

// Production returns digests of the production source in each indexed file.
// Two revisions differ in production source exactly when the maps differ.
func (idx *Index) Production() map[string]string {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	out := map[string]string{}
	for path, m := range idx.files {
		if m.production != "" {
			out[path] = m.production
		}
	}
	return out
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

// Reuse shares a parsed module from another index for a path with identical
// content. Call before BindTypeScript or Lowerer runs on either index.
func (idx *Index) Reuse(from *Index, path string) bool {
	if from == nil || (idx.TypeScript != "" && from.tsOverflow) {
		return false
	}
	from.mu.Lock()
	m, ok := from.files[path]
	from.mu.Unlock()
	if !ok {
		return false
	}
	m.defs = slices.Clone(m.defs)
	m.tsTargets = nil
	idx.store(path, m)
	return true
}

// DirectDeps returns tracked paths that the already-indexed file at path
// may resolve symbols, collections or helpers from.
func (idx *Index) DirectDeps(path string, tracked map[string]bool) []string {
	idx.mu.Lock()
	m, ok := idx.files[path]
	idx.mu.Unlock()
	if !ok {
		return nil
	}
	var out []string
	add := func(p string) {
		if p != path && tracked[p] {
			out = append(out, p)
		}
	}
	switch Language(path) {
	case "go":
		dir := filepath.Dir(path)
		for p := range tracked {
			if Language(p) != "go" {
				continue
			}
			d := filepath.Dir(p)
			if d == dir {
				add(p)
				continue
			}
			for _, imp := range m.imports {
				if d != "." && (imp == d || strings.HasSuffix(imp, "/"+d)) {
					add(p)
					break
				}
			}
		}
	case "js", "ts", "tsx":
		exts := []string{"", ".ts", ".js", ".tsx", ".jsx", "/index.ts", "/index.js"}
		for _, binding := range m.imports {
			base, _, ok := strings.Cut(binding, "\x00")
			if !ok || base == "" {
				continue
			}
			for _, ext := range exts {
				add(base + ext)
			}
		}
	case "py":
		dir := filepath.Dir(path)
		for p := range tracked {
			if Language(p) == "py" && filepath.Dir(p) == dir {
				add(p)
			}
		}
		for _, binding := range m.imports {
			base, _, ok := strings.Cut(binding, "\x00")
			if !ok || base == "" {
				continue
			}
			add(base)
			add(strings.TrimSuffix(base, ".py") + "/__init__.py")
		}
	case "rs":
		for p := range tracked {
			if Language(p) == "rs" {
				add(p)
			}
		}
	}
	return out
}

// MayDependOn conservatively reports whether any test declaration in path
// can record a dependency on a path in changed.
func (idx *Index) MayDependOn(path string, changed map[string]bool) bool {
	if !TestFile(path) {
		return false
	}
	if changed[path] {
		return true
	}
	lang := Language(path)
	var changedCode []string
	for c := range changed {
		if Language(c) == "" && filepath.Base(c) != "go.mod" {
			return true
		}
		changedCode = append(changedCode, c)
	}
	if len(changedCode) == 0 {
		return false
	}
	switch lang {
	case "go":
		for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
			mod := "go.mod"
			if dir != "." {
				mod = dir + "/go.mod"
			}
			if changed[mod] {
				return true
			}
			if dir == "." || dir == "/" {
				break
			}
		}
		byDir := map[string][]string{}
		for p := range idx.files {
			if Language(p) == "go" {
				d := filepath.Dir(p)
				byDir[d] = append(byDir[d], p)
			}
		}
		changedDirs := map[string]bool{}
		for _, c := range changedCode {
			if Language(c) == "go" {
				changedDirs[filepath.Dir(c)] = true
			}
		}
		if len(changedDirs) == 0 {
			return false
		}
		visitedDirs := map[string]bool{}
		queue := []string{filepath.Dir(path)}
		for len(queue) > 0 {
			dir := queue[0]
			queue = queue[1:]
			if visitedDirs[dir] {
				continue
			}
			visitedDirs[dir] = true
			if changedDirs[dir] {
				return true
			}
			for _, p := range byDir[dir] {
				for _, imp := range idx.files[p].imports {
					for cd := range changedDirs {
						if cd != "." && (imp == cd || strings.HasSuffix(imp, "/"+cd)) {
							return true
						}
					}
					for d := range byDir {
						if !visitedDirs[d] && d != "." && (imp == d || strings.HasSuffix(imp, "/"+d)) {
							queue = append(queue, d)
						}
					}
				}
			}
		}
		return false
	case "js", "ts", "tsx":
		if idx.TypeScript != "" {
			for _, c := range changedCode {
				if l := Language(c); l == "js" || l == "ts" || l == "tsx" {
					return true
				}
			}
			return false
		}
		seen := map[string]bool{path: true}
		queue := []string{path}
		exts := []string{"", ".ts", ".js", ".tsx", ".jsx", "/index.ts", "/index.js"}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, binding := range idx.files[cur].imports {
				base, _, ok := strings.Cut(binding, "\x00")
				if !ok || base == "" {
					continue
				}
				for _, ext := range exts {
					cand := base + ext
					if changed[cand] {
						return true
					}
					if _, exists := idx.files[cand]; exists && !seen[cand] {
						seen[cand] = true
						queue = append(queue, cand)
					}
				}
			}
		}
		return false
	case "py":
		seen := map[string]bool{path: true}
		queue := []string{path}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			dir := filepath.Dir(cur)
			for _, c := range changedCode {
				if Language(c) == "py" && filepath.Dir(c) == dir {
					return true
				}
			}
			for _, binding := range idx.files[cur].imports {
				base, _, ok := strings.Cut(binding, "\x00")
				if !ok || base == "" {
					continue
				}
				for _, cand := range []string{base, strings.TrimSuffix(base, ".py") + "/__init__.py"} {
					if changed[cand] {
						return true
					}
					if _, exists := idx.files[cand]; exists && !seen[cand] {
						seen[cand] = true
						queue = append(queue, cand)
					}
				}
			}
		}
		return false
	case "rs":
		for _, c := range changedCode {
			if Language(c) == "rs" {
				return true
			}
		}
		return false
	}
	return false
}

func (s source) imports(root *node) map[string]string {
	return s.adapter.imports(s, root)
}

type program struct {
	fw          *frameworks.Set
	collections map[string]Span
	globals     map[string]bool
	files       map[string]module
	defs        map[string]*unit
	types       map[string]string
	typesByPkg  map[string]string
	typesByLang map[string]string
	methods     map[string]*unit
	tracked     map[string]bool
	rustMacros  map[string]map[string]rustForward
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
	conventions := idx.Frameworks
	if conventions == nil {
		conventions = frameworks.Builtin()
	}
	p := program{fw: conventions, collections: map[string]Span{}, globals: map[string]bool{}, files: idx.files, tracked: tracked, defs: map[string]*unit{}, rustMacros: map[string]map[string]rustForward{}}

	for file, m := range idx.files {
		for key, span := range m.collections {
			if _, ok := p.collections[key]; ok {
				span = Span{}
			}
			p.collections[key] = span
		}
		for _, name := range m.globals {
			p.globals[name] = true
		}
		if len(m.rustMacros) > 0 && (tracked == nil || tracked[file]) {
			root := p.crateRoot(file)
			bucket := p.rustMacros[root]
			if bucket == nil {
				bucket = map[string]rustForward{}
				p.rustMacros[root] = bucket
			}
			for name, f := range m.rustMacros {
				if _, exists := bucket[name]; exists {
					bucket[name] = rustForward{}
				} else {
					bucket[name] = f
				}
			}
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
	p.buildMethodIndex()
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
