package resolve

import (
	"cmp"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Program links the trees of one scan. It is safe for concurrent use, and
// remembers its answers.
type Program struct {
	names   Names
	paths   *paths
	unread  []string
	failed  map[string]string // the files that could not be linked, with the reason
	linking string            // the file that is being linked
	files   map[string]*file
	order   []*file // by path

	top      *space              // what files declare under their packages and namespaces
	byDir    map[string][]*space // the modules that directories make
	extends  map[string][]*added // additions to other types, by the last part of the type's name
	globals  map[string][]*decl  // variables of the whole program
	members  map[string][]*decl  // assignments to members, by the member's name
	modules  *modules
	packages map[string]string // the names of packages outside the tree, by path
	refined  map[string]bool   // members that some file changes for those that ask for it

	answers sync.Map // ask, visit or Binding to a stored answer
	lines   sync.Map // line to []step
	loads   sync.Map // *file to map[*file]arrival
	uses    sync.Map // spelled, passesOf or heldIn to remembered
	touches sync.Map // syntax.Node to Touch
	words   func() words
	heirs   func() heirs
}

type added struct {
	*decl
	file *file
}

// New links trees. support holds files that are not source, by path, such as
// go.mod and Cargo.toml. unread lists the source files that have no tree. What
// one of them may declare is unknown, and not outside the tree. A file that
// cannot be linked counts as one of those too, and Failed gives the reason.
func New(trees []*syntax.Tree, support map[string][]byte, names Names, unread []string) *Program {
	failed := map[string]string{}
	for {
		p, why := linked(trees, support, names, unread)
		if why == "" {
			p.failed = failed
			return p
		}
		failed[p.linking] = why
		unread = append(slices.Clone(unread), p.linking)
		trees = slices.DeleteFunc(slices.Clone(trees), func(t *syntax.Tree) bool { return t.Path() == p.linking })
	}
}

// Failed gives the files that could not be linked, with the reason.
func (p *Program) Failed() map[string]string { return maps.Clone(p.failed) }

// linked links trees, or stops with the reason at the file that p.linking names.
func linked(trees []*syntax.Tree, support map[string][]byte, names Names, unread []string) (p *Program, why string) {
	p = &Program{
		names: names, files: map[string]*file{}, order: make([]*file, len(trees)),
		byDir: map[string][]*space{}, extends: map[string][]*added{}, globals: map[string][]*decl{}, members: map[string][]*decl{}, refined: map[string]bool{},
	}
	failed := make([]string, len(trees))
	parallel(len(trees), func(i int) {
		defer func() { failed[i] = reason(recover()) }()
		p.order[i] = newFile(trees[i])
	})
	if i := slices.IndexFunc(failed, func(why string) bool { return why != "" }); i >= 0 {
		p.linking = trees[i].Path()
		return p, failed[i]
	}
	defer func() {
		if why = reason(recover()); why != "" && p.linking == "" {
			panic(why) // no file is the cause
		}
	}()
	slices.SortFunc(p.order, func(a, b *file) int { return strings.Compare(a.path, b.path) })
	known := make([]string, len(p.order))
	var packages bool
	for i, f := range p.order {
		known[i] = f.path
		packages = packages || f.rules.ImportPath.By == language.Package
		p.files[f.path] = f
	}
	p.paths = newPaths(append(known, unread...), support, packages)
	p.unread = unread
	p.link()
	p.grow()
	p.rename()
	p.words = sync.OnceValue(p.index)
	p.heirs = sync.OnceValue(p.inherit)
	p.settle()
	p.rename()
	p.heirs = sync.OnceValue(p.inherit)
	return p, ""
}

func reason(cause any) string {
	if cause == nil {
		return ""
	}
	return fmt.Sprintf("the file could not be linked: %v", cause)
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
		p.linking = f.path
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
		p.linking = f.path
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
				name = p.packages[id.Module]
			}
			if name == "" || name == d.name {
				continue
			}
			names := f.scopes[d.home].names
			names[d.name] = slices.DeleteFunc(names[d.name], func(other *decl) bool { return other == d })
			d.name = name
			names[d.name] = append(names[d.name], d)
		}
		f.owned = sync.OnceValue(f.listOwned) // it may have asked for the old names
	}
}

// words are the nodes that write each name, in all files and in each.
type words struct {
	all   map[string][]syntax.Node
	in    map[*syntax.Tree]map[string][]syntax.Node
	taken map[string][]syntax.Node // those whose address is taken, or that of a part
}

func (p *Program) index() words {
	found := make([]map[string][]syntax.Node, len(p.order))
	parallel(len(p.order), func(i int) {
		here := map[string][]syntax.Node{}
		var walk func(syntax.Node)
		walk = func(n syntax.Node) {
			if n.Kind() == syntax.Name || n.Kind() == syntax.Pattern {
				if name := n.Name(); name != "" {
					here[name] = append(here[name], n)
				}
			}
			for _, c := range n.Children() {
				walk(c)
			}
		}
		walk(p.order[i].root)
		for _, nodes := range here {
			slices.SortStableFunc(nodes, func(a, b syntax.Node) int { return cmp.Compare(a.Span().Start, b.Span().Start) })
		}
		found[i] = here
	})
	out := words{all: map[string][]syntax.Node{}, in: map[*syntax.Tree]map[string][]syntax.Node{}, taken: map[string][]syntax.Node{}}
	for i, here := range found {
		out.in[p.order[i].tree] = here
		for name, nodes := range here {
			out.all[name] = append(out.all[name], nodes...)
			for _, n := range nodes {
				if pointed(n) {
					out.taken[name] = append(out.taken[name], n)
				}
			}
		}
	}
	return out
}

// that lists the nodes that may write the name of a binding. Those of a local
// variable stand in its scope.
func (w words) that(b Binding) []syntax.Node {
	if !local(b) {
		return w.all[b.Name]
	}
	nodes, at := w.in[b.Scope.Tree()][b.Name], b.Scope.Span()
	first := sort.Search(len(nodes), func(i int) bool { return nodes[i].Span().Start >= at.Start })
	after := sort.Search(len(nodes), func(i int) bool { return nodes[i].Span().Start >= at.End })
	return nodes[first:after]
}

// local says that only the code in its scope can name a variable.
func local(b Binding) bool {
	if b.Scope.Valid() {
		switch b.Scope.Kind() {
		case syntax.Function, syntax.Lambda, syntax.Block, syntax.Loop, syntax.Arm, syntax.Comprehension:
			return true
		}
	}
	return false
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
