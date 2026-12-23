package resolve

import (
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Program links the trees of one scan. It is safe for concurrent use, and
// remembers its answers.
type Program struct {
	names  Names
	paths  *paths
	unread []string
	files  map[string]*file
	order  []*file // by path

	top     *space              // what files declare under their packages and namespaces
	byDir   map[string][]*space // the modules that directories make
	extends map[string][]*added // additions to other types, by the last part of the type's name
	globals map[string][]*decl  // variables of the whole program
	members map[string][]*decl  // assignments to members, by the member's name
	modules *modules
	settled map[string]string // the names of packages outside the tree, by path
	refined map[string]bool   // members that some file changes for those that ask for it

	answers sync.Map // ask to Identity
	lines   sync.Map // line to []step
	loads   sync.Map // *file to map[*file]arrival
	words   func() map[string][]syntax.Node
	heirs   func() heirs
}

type added struct {
	*decl
	file *file
}

// New links trees. support holds files that are not source, by path, such as
// go.mod and Cargo.toml. unread lists the source files that have no tree. What
// one of them may declare is unknown, and not outside the tree.
func New(trees []*syntax.Tree, support map[string][]byte, names Names, unread []string) *Program {
	p := &Program{
		names: names, files: map[string]*file{}, order: make([]*file, len(trees)),
		byDir: map[string][]*space{}, extends: map[string][]*added{}, globals: map[string][]*decl{}, members: map[string][]*decl{}, refined: map[string]bool{},
	}
	parallel(len(trees), func(i int) { p.order[i] = newFile(trees[i]) })
	slices.SortFunc(p.order, func(a, b *file) int { return strings.Compare(a.path, b.path) })
	known := make([]string, len(p.order))
	for i, f := range p.order {
		known[i] = f.path
		p.files[f.path] = f
	}
	p.paths = newPaths(append(known, unread...), support)
	p.unread = unread
	p.link()
	p.grow()
	p.rename()
	p.settle()
	p.rename()
	p.words = sync.OnceValue(p.index)
	p.heirs = sync.OnceValue(p.inherit)
	return p
}

func parallel(n int, do func(int)) {
	var wg sync.WaitGroup
	next := make(chan int)
	for range min(n, runtime.GOMAXPROCS(0)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				do(i)
			}
		}()
	}
	for i := range n {
		next <- i
	}
	close(next)
	wg.Wait()
}

// link joins what the files say separately.
func (p *Program) link() {
	p.top = &space{}
	for _, f := range p.order {
		for _, d := range f.added {
			name := lastName(d.typ)
			p.extends[name] = append(p.extends[name], &added{d, f})
		}
		for _, d := range f.globals {
			p.globals[d.name] = append(p.globals[d.name], d)
		}
		for name, ds := range f.members {
			p.members[name] = append(p.members[name], ds...)
		}
		for _, name := range f.refined {
			p.refined[name] = true
		}
		if f.shares() {
			p.top.within(f.packageName()).declare(f, f.root)
		}
		if f.rules.ImportPath.By == language.Directory {
			s := p.folder(f)
			s.parts = append(s.parts, part{f, f.root})
		}
	}
}

// rename gives each import the name that the package states, or that its
// uses prove, where the path of a directory does not say it.
func (p *Program) rename() {
	q := p.query()
	for _, f := range p.order {
		if f.rules.ImportPath.By != language.Directory {
			continue
		}
		for _, d := range f.imports {
			if d.name == "" {
				continue
			}
			id := q.imports(f, d.from)
			name := ""
			if id.space != nil {
				name = id.space.name
			} else if f.namedByPath(d, id) {
				name = p.settled[id.Module]
			}
			if name == "" || name == d.name {
				continue
			}
			names := f.scopes[d.home].names
			names[d.name] = slices.DeleteFunc(names[d.name], func(other *decl) bool { return other == d })
			d.name = name
			names[d.name] = append(names[d.name], d)
		}
	}
}

// index lists the nodes that write each name.
func (p *Program) index() map[string][]syntax.Node {
	found := make([]map[string][]syntax.Node, len(p.order))
	parallel(len(p.order), func(i int) {
		words := map[string][]syntax.Node{}
		var walk func(syntax.Node)
		walk = func(n syntax.Node) {
			if n.Kind() == syntax.Name || n.Kind() == syntax.Pattern {
				if name := n.Name(); name != "" {
					words[name] = append(words[name], n)
				}
			}
			for _, c := range n.Children() {
				walk(c)
			}
		}
		walk(p.order[i].root)
		found[i] = words
	})
	all := map[string][]syntax.Node{}
	for _, words := range found {
		for name, nodes := range words {
			all[name] = append(all[name], nodes...)
		}
	}
	return all
}

func (p *Program) fileOf(n syntax.Node) *file { return p.files[n.Tree().Path()] }

// Tree returns the tree of a file.
func (p *Program) Tree(path string) (*syntax.Tree, bool) {
	f, ok := p.files[path]
	if !ok {
		return nil, false
	}
	return f.tree, true
}
